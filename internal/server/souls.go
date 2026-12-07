package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
)

// Soul is a reusable persona: a named system prompt. Like endpoints, a soul is private to
// its owner unless shared. Choosing one copies its prompt into the conversation, so later
// edits to the soul do not rewrite existing conversations.
type Soul struct {
	ID      int64  `json:"id"`
	OwnerID int64  `json:"owner_id"`
	Owner   string `json:"owner"`
	Name    string `json:"name"`
	Prompt  string `json:"prompt"`
	Shared  bool   `json:"shared"`
}

type soulInput struct {
	Name   string `json:"name"`
	Prompt string `json:"prompt"`
	Shared bool   `json:"shared"`
}

func (in *soulInput) validate() error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 100 {
		return errf(http.StatusBadRequest, "請輸入人設名稱")
	}
	if strings.TrimSpace(in.Prompt) == "" {
		return errf(http.StatusBadRequest, "請輸入人設內容")
	}
	if len(in.Prompt) > 100_000 {
		return errf(http.StatusBadRequest, "人設內容過長")
	}
	return nil
}

const soulCols = `s.id, s.owner_id, u.username, s.name, s.prompt, s.shared`

func scanSoul(sc interface{ Scan(...any) error }) (Soul, error) {
	var so Soul
	err := sc.Scan(&so.ID, &so.OwnerID, &so.Owner, &so.Name, &so.Prompt, &so.Shared)
	return so, err
}

func (s *Server) getSoul(ctx context.Context, id int64) (Soul, error) {
	so, err := scanSoul(s.db.QueryRowContext(ctx,
		`SELECT `+soulCols+` FROM souls s JOIN users u ON u.id = s.owner_id WHERE s.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return so, errf(http.StatusNotFound, "找不到人設")
	}
	return so, err
}

// editableSoul returns a soul the user may change: their own, or a shared one for an admin.
func (s *Server) editableSoul(r *http.Request, u *User) (Soul, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return Soul{}, err
	}
	so, err := s.getSoul(r.Context(), id)
	if err == nil && so.OwnerID != u.ID && !so.Shared {
		return so, errf(http.StatusNotFound, "找不到人設") // someone else's private soul: do not reveal it exists
	}
	if err == nil && so.OwnerID != u.ID && !u.IsAdmin {
		return so, errf(http.StatusForbidden, "只有建立者或管理員可以修改這個人設")
	}
	return so, err
}

func (s *Server) listSouls(w http.ResponseWriter, r *http.Request, u *User) error {
	rows, err := s.db.QueryContext(r.Context(),
		`SELECT `+soulCols+` FROM souls s JOIN users u ON u.id = s.owner_id
		 WHERE s.owner_id = ? OR s.shared = 1 ORDER BY s.name COLLATE NOCASE, s.id`, u.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []Soul{}
	for rows.Next() {
		so, err := scanSoul(rows)
		if err != nil {
			return err
		}
		out = append(out, so)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (s *Server) createSoul(w http.ResponseWriter, r *http.Request, u *User) error {
	var in soulInput
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	res, err := s.db.ExecContext(r.Context(),
		`INSERT INTO souls(owner_id, name, prompt, shared, created_at) VALUES(?,?,?,?,?)`,
		u.ID, in.Name, in.Prompt, in.Shared, nowMs())
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	so, err := s.getSoul(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, so)
	return nil
}

func (s *Server) updateSoul(w http.ResponseWriter, r *http.Request, u *User) error {
	so, err := s.editableSoul(r, u)
	if err != nil {
		return err
	}
	var in soulInput
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(r.Context(),
		`UPDATE souls SET name = ?, prompt = ?, shared = ? WHERE id = ?`, in.Name, in.Prompt, in.Shared, so.ID); err != nil {
		return err
	}
	so.Name, so.Prompt, so.Shared = in.Name, in.Prompt, in.Shared
	writeJSON(w, http.StatusOK, so)
	return nil
}

func (s *Server) deleteSoul(w http.ResponseWriter, r *http.Request, u *User) error {
	so, err := s.editableSoul(r, u)
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(r.Context(), `DELETE FROM souls WHERE id = ?`, so.ID); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	return nil
}
