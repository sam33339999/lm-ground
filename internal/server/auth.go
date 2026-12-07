package server

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	sessionCookie = "lmg_session"
	sessionTTL    = 30 * 24 * time.Hour
	pbkdf2Iter    = 600_000
)

type User struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	IsAdmin  bool   `json:"is_admin"`
}

func hashPassword(pw string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, pw, salt, pbkdf2Iter, 32)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(salt) + "$" + hex.EncodeToString(key), nil
}

func checkPassword(stored, pw string) bool {
	saltHex, keyHex, ok := strings.Cut(stored, "$")
	if !ok {
		return false
	}
	salt, err1 := hex.DecodeString(saltHex)
	want, err2 := hex.DecodeString(keyHex)
	if err1 != nil || err2 != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, pw, salt, pbkdf2Iter, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s *Server) userFromRequest(r *http.Request) (*User, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return nil, nil
	}
	var u User
	err = s.db.QueryRowContext(r.Context(),
		`SELECT u.id, u.username, u.is_admin FROM sessions s JOIN users u ON u.id = s.user_id
		 WHERE s.token_hash = ? AND s.expires_at > ?`, hashToken(c.Value), nowMs(),
	).Scan(&u.ID, &u.Username, &u.IsAdmin)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *Server) startSession(ctx context.Context, w http.ResponseWriter, userID int64) error {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	token := hex.EncodeToString(raw)
	expires := time.Now().Add(sessionTTL)
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, nowMs()); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO sessions(token_hash, user_id, expires_at) VALUES(?,?,?)`,
		hashToken(token), userID, expires.UnixMilli()); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", Expires: expires,
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
	return nil
}

func (s *Server) signupAllowed(ctx context.Context) (bool, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'allow_signup'`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	return v == "1", err
}

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (c *credentials) validate() error {
	c.Username = strings.TrimSpace(c.Username)
	if n := utf8.RuneCountInString(c.Username); n < 1 || n > 32 {
		return errf(http.StatusBadRequest, "帳號長度需為 1–32 個字元")
	}
	return validatePassword(c.Password)
}

func validatePassword(pw string) error {
	if len(pw) < 6 || len(pw) > 200 {
		return errf(http.StatusBadRequest, "密碼長度需為 6–200 個字元")
	}
	return nil
}

// insertUser creates a user; the very first user becomes admin.
func (s *Server) insertUser(ctx context.Context, c credentials) (*User, error) {
	hash, err := hashPassword(c.Password)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE username = ?)`, c.Username).Scan(&exists); err != nil {
		return nil, err
	}
	if exists {
		return nil, errf(http.StatusConflict, "帳號已存在")
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO users(username, pw_hash, is_admin, created_at)
		 VALUES(?, ?, NOT EXISTS(SELECT 1 FROM users), ?)`, c.Username, hash, nowMs())
	if err != nil {
		return nil, err
	}
	u := &User{Username: c.Username}
	u.ID, _ = res.LastInsertId()
	if err := tx.QueryRowContext(ctx, `SELECT is_admin FROM users WHERE id = ?`, u.ID).Scan(&u.IsAdmin); err != nil {
		return nil, err
	}
	return u, tx.Commit()
}

func (s *Server) bootstrap(w http.ResponseWriter, r *http.Request) error {
	u, err := s.userFromRequest(r)
	if err != nil {
		return err
	}
	allow, err := s.signupAllowed(r.Context())
	if err != nil {
		return err
	}
	var hasUsers bool
	if err := s.db.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM users)`).Scan(&hasUsers); err != nil {
		return err
	}
	site, err := s.sitePrefs(r.Context())
	if err != nil {
		return err
	}
	prefs := Prefs{}
	if u != nil {
		if prefs, err = s.userPrefs(r.Context(), u.ID); err != nil {
			return err
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": u, "allow_signup": allow || !hasUsers, "has_users": hasUsers,
		"request_log": s.cfg.RequestLog, "site_prefs": site, "prefs": prefs})
	return nil
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) error {
	var c credentials
	if err := readJSON(w, r, &c); err != nil {
		return err
	}
	if err := c.validate(); err != nil {
		return err
	}
	allow, err := s.signupAllowed(r.Context())
	if err != nil {
		return err
	}
	if !allow {
		var hasUsers bool
		if err := s.db.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM users)`).Scan(&hasUsers); err != nil {
			return err
		}
		if hasUsers {
			return errf(http.StatusForbidden, "目前不開放註冊，請聯絡管理員")
		}
	}
	u, err := s.insertUser(r.Context(), c)
	if err != nil {
		return err
	}
	if err := s.startSession(r.Context(), w, u.ID); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, u)
	return nil
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) error {
	var c credentials
	if err := readJSON(w, r, &c); err != nil {
		return err
	}
	var u User
	var hash string
	err := s.db.QueryRowContext(r.Context(),
		`SELECT id, username, is_admin, pw_hash FROM users WHERE username = ?`, strings.TrimSpace(c.Username),
	).Scan(&u.ID, &u.Username, &u.IsAdmin, &hash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	// Always run the hash check so a missing user is not distinguishable by timing.
	if !checkPassword(hash, c.Password) || err != nil {
		if err != nil {
			checkPassword("00$00", c.Password)
		}
		return errf(http.StatusUnauthorized, "帳號或密碼錯誤")
	}
	if err := s.startSession(r.Context(), w, u.ID); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, u)
	return nil
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) error {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if _, err := s.db.ExecContext(r.Context(), `DELETE FROM sessions WHERE token_hash = ?`, hashToken(c.Value)); err != nil {
			return err
		}
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	return nil
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request, u *User) error {
	var in struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if err := validatePassword(in.New); err != nil {
		return err
	}
	var hash string
	if err := s.db.QueryRowContext(r.Context(), `SELECT pw_hash FROM users WHERE id = ?`, u.ID).Scan(&hash); err != nil {
		return err
	}
	if !checkPassword(hash, in.Current) {
		return errf(http.StatusForbidden, "目前的密碼不正確")
	}
	newHash, err := hashPassword(in.New)
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(r.Context(), `UPDATE users SET pw_hash = ? WHERE id = ?`, newHash, u.ID); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	return nil
}

// ---- admin ----

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request, _ *User) error {
	rows, err := s.db.QueryContext(r.Context(), `SELECT id, username, is_admin FROM users ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	users := []User{}
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Username, &u.IsAdmin); err != nil {
			return err
		}
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, users)
	return nil
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request, _ *User) error {
	var c credentials
	if err := readJSON(w, r, &c); err != nil {
		return err
	}
	if err := c.validate(); err != nil {
		return err
	}
	u, err := s.insertUser(r.Context(), c)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, u)
	return nil
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request, u *User) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if id == u.ID {
		return errf(http.StatusBadRequest, "無法刪除自己的帳號")
	}
	if _, err := s.db.ExecContext(r.Context(), `DELETE FROM users WHERE id = ?`, id); err != nil {
		return err
	}
	s.gcImages()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	return nil
}

// updateSettings changes only the site settings present in the request body.
func (s *Server) updateSettings(w http.ResponseWriter, r *http.Request, _ *User) error {
	var in struct {
		AllowSignup  *bool  `json:"allow_signup"`
		DefaultPrefs *Prefs `json:"default_prefs"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.AllowSignup != nil {
		v := "0"
		if *in.AllowSignup {
			v = "1"
		}
		if _, err := s.db.ExecContext(r.Context(),
			`INSERT INTO settings(key, value) VALUES('allow_signup', ?)
			 ON CONFLICT(key) DO UPDATE SET value = excluded.value`, v); err != nil {
			return err
		}
	}
	if in.DefaultPrefs != nil {
		if err := in.DefaultPrefs.validate(); err != nil {
			return err
		}
		if err := s.setSitePrefs(r.Context(), *in.DefaultPrefs); err != nil {
			return err
		}
	}
	allow, err := s.signupAllowed(r.Context())
	if err != nil {
		return err
	}
	site, err := s.sitePrefs(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"allow_signup": allow, "site_prefs": site})
	return nil
}
