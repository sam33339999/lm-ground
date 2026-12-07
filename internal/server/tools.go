package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Tool is something a model may call during a conversation. The server runs it and feeds the
// result back to the model, so tools work with any endpoint that supports function calling,
// including local ones. Like endpoints, a tool is private unless shared and its key stays here.
//
// The only kind so far is "web_search", backed by one of several search providers.
type Tool struct {
	ID       int64  `json:"id"`
	OwnerID  int64  `json:"owner_id"`
	Owner    string `json:"owner"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Provider string `json:"provider"`
	BaseURL  string `json:"base_url"`
	HasKey   bool   `json:"has_key"`
	KeyHint  string `json:"key_hint"` // the key with its middle masked
	Count    int    `json:"count"`    // results returned per search
	Shared   bool   `json:"shared"`

	apiKey string
}

const (
	kindWebSearch    = "web_search"
	providerDeepSeek = "deepseek" // https://api-docs.deepseek.com/guides/search
	providerSearXNG  = "searxng"  // self-hosted metasearch; needs "json" in search.formats
	deepSeekBaseURL  = "https://api.deepseek.com"
	maxToolsPerConv  = 8
)

type toolInput struct {
	Name     string  `json:"name"`
	Provider string  `json:"provider"`
	BaseURL  string  `json:"base_url"`
	APIKey   *string `json:"api_key"` // nil on update = keep the stored key
	Count    int     `json:"count"`
	Shared   bool    `json:"shared"`
}

func (in *toolInput) validate(hasStoredKey bool) error {
	in.Name = strings.TrimSpace(in.Name)
	in.BaseURL = strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	if in.Name == "" || len(in.Name) > 100 {
		return errf(http.StatusBadRequest, "請輸入工具名稱")
	}
	if in.Count == 0 {
		in.Count = 5
	}
	if in.Count < 1 || in.Count > 10 {
		return errf(http.StatusBadRequest, "每次搜尋的結果數需介於 1 到 10")
	}
	hasKey := (in.APIKey != nil && *in.APIKey != "") || (in.APIKey == nil && hasStoredKey)
	switch in.Provider {
	case providerDeepSeek:
		if in.BaseURL == "" {
			in.BaseURL = deepSeekBaseURL
		}
		if !hasKey {
			return errf(http.StatusBadRequest, "DeepSeek 搜尋需要 API Key")
		}
	case providerSearXNG:
		if in.BaseURL == "" {
			return errf(http.StatusBadRequest, "請輸入 SearXNG 的網址，例如 http://192.168.1.10:8080")
		}
	default:
		return errf(http.StatusBadRequest, "不支援的搜尋服務")
	}
	u, err := url.Parse(in.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errf(http.StatusBadRequest, "Base URL 需為 http(s) 網址")
	}
	return nil
}

const toolCols = `t.id, t.owner_id, u.username, t.name, t.kind, t.provider, t.base_url, t.api_key, t.count, t.shared`

func (s *Server) scanTool(sc interface{ Scan(...any) error }) (Tool, error) {
	var t Tool
	var sealed string
	err := sc.Scan(&t.ID, &t.OwnerID, &t.Owner, &t.Name, &t.Kind, &t.Provider, &t.BaseURL, &sealed, &t.Count, &t.Shared)
	t.HasKey, t.KeyHint = sealed != "", s.secrets.keyHint(sealed)
	// A key that cannot be decrypted is left empty; the search then fails with the provider's own error.
	t.apiKey, _ = s.secrets.open(sealed)
	return t, err
}

// usableTool returns a tool the user may use: their own or a shared one.
func (s *Server) usableTool(ctx context.Context, id int64, u *User) (Tool, error) {
	t, err := s.scanTool(s.db.QueryRowContext(ctx,
		`SELECT `+toolCols+` FROM tools t JOIN users u ON u.id = t.owner_id
		 WHERE t.id = ? AND (t.shared = 1 OR t.owner_id = ?)`, id, u.ID))
	if errors.Is(err, sql.ErrNoRows) {
		return t, errf(http.StatusNotFound, "工具不存在，或你沒有使用權限")
	}
	return t, err
}

// editableTool returns a tool the user may change: their own, or a shared one for an admin.
func (s *Server) editableTool(r *http.Request, u *User) (Tool, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return Tool{}, err
	}
	t, err := s.usableTool(r.Context(), id, u)
	if err == nil && t.OwnerID != u.ID && !u.IsAdmin {
		return t, errf(http.StatusForbidden, "只有建立者或管理員可以修改這個工具")
	}
	return t, err
}

func (s *Server) listTools(w http.ResponseWriter, r *http.Request, u *User) error {
	rows, err := s.db.QueryContext(r.Context(),
		`SELECT `+toolCols+` FROM tools t JOIN users u ON u.id = t.owner_id
		 WHERE t.shared = 1 OR t.owner_id = ? ORDER BY t.name COLLATE NOCASE, t.id`, u.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []Tool{}
	for rows.Next() {
		t, err := s.scanTool(rows)
		if err != nil {
			return err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (s *Server) createTool(w http.ResponseWriter, r *http.Request, u *User) error {
	var in toolInput
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(false); err != nil {
		return err
	}
	key := ""
	if in.APIKey != nil {
		key = strings.TrimSpace(*in.APIKey)
	}
	res, err := s.db.ExecContext(r.Context(),
		`INSERT INTO tools(owner_id, name, kind, provider, base_url, api_key, count, shared, created_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		u.ID, in.Name, kindWebSearch, in.Provider, in.BaseURL, s.secrets.seal(key), in.Count, in.Shared, nowMs())
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	t, err := s.usableTool(r.Context(), id, u)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, t)
	return nil
}

func (s *Server) updateTool(w http.ResponseWriter, r *http.Request, u *User) error {
	t, err := s.editableTool(r, u)
	if err != nil {
		return err
	}
	var in toolInput
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(t.HasKey); err != nil {
		return err
	}
	key := t.apiKey
	if in.APIKey != nil {
		key = strings.TrimSpace(*in.APIKey)
	}
	if _, err := s.db.ExecContext(r.Context(),
		`UPDATE tools SET name = ?, provider = ?, base_url = ?, api_key = ?, count = ?, shared = ? WHERE id = ?`,
		in.Name, in.Provider, in.BaseURL, s.secrets.seal(key), in.Count, in.Shared, t.ID); err != nil {
		return err
	}
	t, err = s.usableTool(r.Context(), t.ID, u)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, t)
	return nil
}

func (s *Server) deleteTool(w http.ResponseWriter, r *http.Request, u *User) error {
	t, err := s.editableTool(r, u)
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(r.Context(), `DELETE FROM tools WHERE id = ?`, t.ID); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	return nil
}

// testTool runs one real search so the user can check the configuration.
func (s *Server) testTool(w http.ResponseWriter, r *http.Request, u *User) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	t, err := s.usableTool(r.Context(), id, u)
	if err != nil {
		return err
	}
	var in struct {
		Query string `json:"query"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if strings.TrimSpace(in.Query) == "" {
		in.Query = "今天的新聞"
	}
	results, err := s.webSearch(r.Context(), &t, in.Query)
	if err != nil {
		return errf(http.StatusBadGateway, "%v", err)
	}
	writeJSON(w, http.StatusOK, results)
	return nil
}

// ---- web search ----

type searchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"` // short, for the UI
	Site    string `json:"site,omitempty"`
	Date    string `json:"date,omitempty"`

	text string // longer text for the model, when the provider has one
}

func truncateRunes(s string, max int) string {
	if r := []rune(s); len(r) > max {
		return string(r[:max])
	}
	return s
}

// webSearch runs one query against the tool's provider. Errors are written for the user to read.
func (s *Server) webSearch(ctx context.Context, t *Tool, query string) ([]searchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("搜尋字串是空的")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var req *http.Request
	var err error
	switch t.Provider {
	case providerDeepSeek:
		// The API rejects queries longer than 128 characters.
		body, _ := json.Marshal(map[string]any{"query": truncateRunes(query, 128), "count": t.Count})
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, t.BaseURL+"/v1/tools/search", bytes.NewReader(body))
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
		}
	case providerSearXNG:
		req, err = http.NewRequestWithContext(ctx, http.MethodGet,
			t.BaseURL+"/search?"+url.Values{"q": {query}, "format": {"json"}}.Encode(), nil)
	default:
		return nil, fmt.Errorf("不支援的搜尋服務 %q", t.Provider)
	}
	if err != nil {
		return nil, errors.New("搜尋服務的 Base URL 無效")
	}
	if t.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+t.apiKey)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("無法連線到搜尋服務：%v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode != http.StatusOK {
		hint := ""
		if t.Provider == providerSearXNG && resp.StatusCode == http.StatusForbidden {
			hint = "（SearXNG 需在 settings.yml 的 search.formats 加入 json）"
		}
		return nil, fmt.Errorf("搜尋服務回應 HTTP %d%s：%s", resp.StatusCode, hint, snippet(raw, 300))
	}
	// Both providers answer {"results": [...]}; the field names differ.
	var parsed struct {
		Results []struct {
			Title         string `json:"title"`
			URL           string `json:"url"`
			Snippet       string `json:"snippet"`       // DeepSeek: short
			Summary       string `json:"summary"`       // DeepSeek: longer, meant for models
			SiteName      string `json:"site_name"`     // DeepSeek
			Date          string `json:"date"`          // DeepSeek
			Content       string `json:"content"`       // SearXNG: the snippet
			PublishedDate string `json:"publishedDate"` // SearXNG
		} `json:"results"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, errors.New("搜尋服務的回應不是預期的 JSON 格式")
	}
	out := []searchResult{}
	for _, r := range parsed.Results {
		if r.URL == "" || len(out) >= t.Count {
			continue
		}
		res := searchResult{Title: r.Title, URL: r.URL, Site: r.SiteName, Date: r.Date}
		if t.Provider == providerSearXNG {
			res.Snippet, res.text, res.Date = r.Content, r.Content, r.PublishedDate
		} else {
			res.Snippet, res.text = r.Snippet, r.Summary
			if res.text == "" {
				res.text = r.Snippet
			}
		}
		res.Snippet = truncateRunes(res.Snippet, 300)
		out = append(out, res)
	}
	return out, nil
}

// searchResultsForModel renders results as the tool message the model reads.
func searchResultsForModel(query string, results []searchResult) string {
	if len(results) == 0 {
		return fmt.Sprintf("No results found for %q.", query)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Search results for %q:\n", query)
	for i, r := range results {
		fmt.Fprintf(&b, "\n[%d] %s\nURL: %s\n", i+1, r.Title, r.URL)
		if r.Date != "" {
			fmt.Fprintf(&b, "Date: %s\n", r.Date)
		}
		b.WriteString(truncateRunes(r.text, 1500))
		b.WriteString("\n")
	}
	return b.String()
}

// webSearchFunction is the function definition sent to the model.
var webSearchFunction = map[string]any{
	"type": "function",
	"function": map[string]any{
		"name":        kindWebSearch,
		"description": "Search the web for current or factual information. Returns titles, URLs and summaries of the top results. Cite the URLs you rely on.",
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "description": "The search query, in the language most likely to find good results."},
			},
			"required": []string{"query"},
		},
	},
}

// conversationTools resolves a conversation's enabled tools to the ones this user may actually use,
// keeping one per kind (a model gets a single web_search function).
func (s *Server) conversationTools(ctx context.Context, c *Conversation, u *User) (map[string]*Tool, error) {
	out := map[string]*Tool{}
	for _, id := range c.ToolIDs {
		t, err := s.usableTool(ctx, id, u)
		if err != nil {
			var ae *apiError
			if errors.As(err, &ae) {
				continue // deleted, or no longer shared with this user
			}
			return nil, err
		}
		if _, dup := out[t.Kind]; !dup {
			out[t.Kind] = &t
		}
	}
	return out, nil
}
