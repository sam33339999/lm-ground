package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
)

// Prefs are display preferences resolved in layers: built-in default, then the
// site default an admin sets, then the user's own override. A nil field means
// "not set at this layer", so the next layer down applies.
type Prefs struct {
	FontSize *int `json:"font_size"` // root font size in px
}

const (
	builtinFontSize = 16
	minFontSize     = 12
	maxFontSize     = 24
)

func (p Prefs) validate() error {
	if p.FontSize != nil && (*p.FontSize < minFontSize || *p.FontSize > maxFontSize) {
		return errf(http.StatusBadRequest, "字體大小需介於 %d 到 %d px", minFontSize, maxFontSize)
	}
	return nil
}

// over returns p with every unset field taken from base.
func (p Prefs) over(base Prefs) Prefs {
	if p.FontSize == nil {
		p.FontSize = base.FontSize
	}
	return p
}

func parsePrefs(raw string) Prefs {
	var p Prefs
	_ = json.Unmarshal([]byte(raw), &p) // a corrupt row just means "nothing set"
	return p
}

// sitePrefs is the admin's defaults laid over the built-in ones; every field is set.
func (s *Server) sitePrefs(ctx context.Context) (Prefs, error) {
	size := builtinFontSize
	builtin := Prefs{FontSize: &size}
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'default_prefs'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return builtin, nil
	}
	if err != nil {
		return Prefs{}, err
	}
	return parsePrefs(raw).over(builtin), nil
}

func (s *Server) setSitePrefs(ctx context.Context, p Prefs) error {
	raw, _ := json.Marshal(p)
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO settings(key, value) VALUES('default_prefs', ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`, string(raw))
	return err
}

// userPrefs is only what the user overrode; unset fields stay nil.
func (s *Server) userPrefs(ctx context.Context, userID int64) (Prefs, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT prefs FROM user_prefs WHERE user_id = ?`, userID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Prefs{}, nil
	}
	if err != nil {
		return Prefs{}, err
	}
	return parsePrefs(raw), nil
}

func (s *Server) updatePrefs(w http.ResponseWriter, r *http.Request, u *User) error {
	var p Prefs
	if err := readJSON(w, r, &p); err != nil {
		return err
	}
	if err := p.validate(); err != nil {
		return err
	}
	raw, _ := json.Marshal(p)
	if _, err := s.db.ExecContext(r.Context(),
		`INSERT INTO user_prefs(user_id, prefs) VALUES(?, ?)
		 ON CONFLICT(user_id) DO UPDATE SET prefs = excluded.prefs`, u.ID, string(raw)); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, p)
	return nil
}
