package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Endpoint is an OpenAI-compatible server. The API key never leaves the backend.
type Endpoint struct {
	ID      int64  `json:"id"`
	OwnerID int64  `json:"owner_id"`
	Owner   string `json:"owner"`
	Name    string `json:"name"`
	BaseURL string `json:"base_url"`
	HasKey  bool   `json:"has_key"`
	KeyHint string `json:"key_hint"` // the key with its middle masked, e.g. "sk-a****************9f2c"
	Shared  bool   `json:"shared"`
	// EffortFormat is how this server takes a reasoning effort; see the effort* constants.
	EffortFormat string `json:"effort_format"`
}

const (
	effortFlat   = "reasoning_effort" // {"reasoning_effort": "high"}: OpenAI, Ollama, DeepSeek, vLLM
	effortObject = "reasoning"        // {"reasoning": {"effort": "high"}}: OpenRouter
)

type endpointInput struct {
	Name         string  `json:"name"`
	BaseURL      string  `json:"base_url"`
	APIKey       *string `json:"api_key"` // nil on update = keep the stored key
	Shared       bool    `json:"shared"`
	EffortFormat string  `json:"effort_format"` // empty = effortFlat
}

func (in *endpointInput) validate() error {
	in.Name = strings.TrimSpace(in.Name)
	in.BaseURL = strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	if in.Name == "" || len(in.Name) > 100 {
		return errf(http.StatusBadRequest, "請輸入端點名稱")
	}
	u, err := url.Parse(in.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errf(http.StatusBadRequest, "Base URL 需為 http(s) 網址，例如 http://192.168.1.10:8000/v1")
	}
	if in.EffortFormat == "" {
		in.EffortFormat = effortFlat
	}
	if in.EffortFormat != effortFlat && in.EffortFormat != effortObject {
		return errf(http.StatusBadRequest, "不支援的思考強度格式")
	}
	return nil
}

const endpointCols = `e.id, e.owner_id, u.username, e.name, e.base_url, e.api_key, e.shared, e.effort_format`

func (s *Server) scanEndpoint(sc interface{ Scan(...any) error }) (Endpoint, error) {
	var e Endpoint
	var sealed string
	err := sc.Scan(&e.ID, &e.OwnerID, &e.Owner, &e.Name, &e.BaseURL, &sealed, &e.Shared, &e.EffortFormat)
	e.HasKey, e.KeyHint = sealed != "", s.secrets.keyHint(sealed)
	return e, err
}

func (s *Server) getEndpoint(ctx context.Context, id int64) (Endpoint, error) {
	return s.scanEndpoint(s.db.QueryRowContext(ctx,
		`SELECT `+endpointCols+` FROM endpoints e JOIN users u ON u.id = e.owner_id WHERE e.id = ?`, id))
}

// Endpoints visible to a user: their own plus everything shared.
func (s *Server) listEndpoints(w http.ResponseWriter, r *http.Request, u *User) error {
	rows, err := s.db.QueryContext(r.Context(),
		`SELECT `+endpointCols+` FROM endpoints e JOIN users u ON u.id = e.owner_id
		 WHERE e.shared = 1 OR e.owner_id = ? ORDER BY e.name COLLATE NOCASE`, u.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []Endpoint{}
	for rows.Next() {
		e, err := s.scanEndpoint(rows)
		if err != nil {
			return err
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (s *Server) createEndpoint(w http.ResponseWriter, r *http.Request, u *User) error {
	var in endpointInput
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	key := ""
	if in.APIKey != nil {
		key = strings.TrimSpace(*in.APIKey)
	}
	res, err := s.db.ExecContext(r.Context(),
		`INSERT INTO endpoints(owner_id, name, base_url, api_key, shared, effort_format, created_at) VALUES(?,?,?,?,?,?,?)`,
		u.ID, in.Name, in.BaseURL, s.secrets.seal(key), in.Shared, in.EffortFormat, nowMs())
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	e, err := s.getEndpoint(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, e)
	return nil
}

// editableEndpoint loads an endpoint the user may modify: its owner, or an admin for shared ones.
func (s *Server) editableEndpoint(r *http.Request, u *User) (Endpoint, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return Endpoint{}, err
	}
	e, err := s.getEndpoint(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && e.OwnerID != u.ID && !e.Shared) {
		return Endpoint{}, errf(http.StatusNotFound, "找不到端點")
	}
	if err != nil {
		return Endpoint{}, err
	}
	if e.OwnerID != u.ID && !u.IsAdmin {
		return Endpoint{}, errf(http.StatusForbidden, "只有建立者或管理員可以修改此端點")
	}
	return e, nil
}

func (s *Server) updateEndpoint(w http.ResponseWriter, r *http.Request, u *User) error {
	e, err := s.editableEndpoint(r, u)
	if err != nil {
		return err
	}
	var in endpointInput
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(r.Context(),
		`UPDATE endpoints SET name = ?, base_url = ?, shared = ?, effort_format = ? WHERE id = ?`,
		in.Name, in.BaseURL, in.Shared, in.EffortFormat, e.ID); err != nil {
		return err
	}
	if in.APIKey != nil {
		if _, err := s.db.ExecContext(r.Context(),
			`UPDATE endpoints SET api_key = ? WHERE id = ?`, s.secrets.seal(strings.TrimSpace(*in.APIKey)), e.ID); err != nil {
			return err
		}
	}
	e, err = s.getEndpoint(r.Context(), e.ID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, e)
	return nil
}

func (s *Server) deleteEndpoint(w http.ResponseWriter, r *http.Request, u *User) error {
	e, err := s.editableEndpoint(r, u)
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(r.Context(), `DELETE FROM endpoints WHERE id = ?`, e.ID); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	return nil
}

// upstream holds what is needed to call an endpoint, including the secret key.
type upstream struct {
	Name         string
	BaseURL      string
	APIKey       string
	EffortFormat string
}

// usableEndpoint returns connection details if the user may use the endpoint.
func (s *Server) usableEndpoint(ctx context.Context, id int64, u *User) (*upstream, error) {
	var up upstream
	err := s.db.QueryRowContext(ctx,
		`SELECT name, base_url, api_key, effort_format FROM endpoints WHERE id = ? AND (shared = 1 OR owner_id = ?)`, id, u.ID,
	).Scan(&up.Name, &up.BaseURL, &up.APIKey, &up.EffortFormat)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errf(http.StatusForbidden, "端點不存在，或你沒有使用權限")
	}
	if err != nil {
		return nil, err
	}
	if up.APIKey, err = s.secrets.open(up.APIKey); err != nil {
		return nil, errf(http.StatusInternalServerError, "端點「%s」的 API Key 無法解密（伺服器的加密金鑰是否變更？），請重新輸入", up.Name)
	}
	return &up, nil
}

func (up *upstream) newRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, up.BaseURL+path, body)
	if err != nil {
		return nil, err
	}
	if up.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+up.APIKey)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

func (s *Server) listModels(w http.ResponseWriter, r *http.Request, u *User) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	up, err := s.usableEndpoint(r.Context(), id, u)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	req, err := up.newRequest(ctx, http.MethodGet, "/models", nil)
	if err != nil {
		return errf(http.StatusBadRequest, "無效的 Base URL")
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return errf(http.StatusBadGateway, "無法連線到端點：%v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != http.StatusOK {
		return errf(http.StatusBadGateway, "端點回應 HTTP %d：%s", resp.StatusCode, snippet(body, 300))
	}
	var parsed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return errf(http.StatusBadGateway, "端點的 /models 回應不是預期的格式")
	}
	models := make([]string, 0, len(parsed.Data))
	for _, m := range parsed.Data {
		if m.ID != "" {
			models = append(models, m.ID)
		}
	}
	sort.Strings(models)
	writeJSON(w, http.StatusOK, models)
	return nil
}

func snippet(b []byte, max int) string {
	s := strings.TrimSpace(string(b))
	if len(s) > max {
		s = fmt.Sprintf("%s…", s[:max])
	}
	return s
}
