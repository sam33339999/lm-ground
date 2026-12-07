package server

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// Maintenance operations for the command line. They work on the database directly, so they do
// not need a running server (and a few of them need it stopped).

var ErrNoUser = errors.New("no such user")

type UserInfo struct {
	ID        int64
	Username  string
	IsAdmin   bool
	CreatedAt time.Time
}

func ListUsers(db *sql.DB) ([]UserInfo, error) {
	rows, err := db.Query(`SELECT id, username, is_admin, created_at FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var users []UserInfo
	for rows.Next() {
		var u UserInfo
		var created int64
		if err := rows.Scan(&u.ID, &u.Username, &u.IsAdmin, &created); err != nil {
			return nil, err
		}
		u.CreatedAt = time.UnixMilli(created)
		users = append(users, u)
	}
	return users, rows.Err()
}

// ResetPassword sets a user's password and signs them out everywhere.
func ResetPassword(db *sql.DB, username, password string) error {
	if len(password) < 6 || len(password) > 200 {
		return errors.New("the password must be 6 to 200 characters long")
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int64
	if err := tx.QueryRow(`UPDATE users SET pw_hash = ? WHERE username = ? RETURNING id`, hash, username).Scan(&id); errors.Is(err, sql.ErrNoRows) {
		return ErrNoUser
	} else if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM sessions WHERE user_id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// SetAdmin grants or removes the admin role. The last admin cannot be demoted.
func SetAdmin(db *sql.DB, username string, admin bool) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int64
	var was bool
	if err := tx.QueryRow(`SELECT id, is_admin FROM users WHERE username = ?`, username).Scan(&id, &was); errors.Is(err, sql.ErrNoRows) {
		return ErrNoUser
	} else if err != nil {
		return err
	}
	if was && !admin {
		var others int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM users WHERE is_admin AND id <> ?`, id).Scan(&others); err != nil {
			return err
		}
		if others == 0 {
			return errors.New("this is the only admin; promote someone else first")
		}
	}
	if _, err := tx.Exec(`UPDATE users SET is_admin = ? WHERE id = ?`, admin, id); err != nil {
		return err
	}
	return tx.Commit()
}

// QuickCheck runs SQLite's own consistency check.
func QuickCheck(db *sql.DB) error {
	var result string
	if err := db.QueryRow(`PRAGMA quick_check`).Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return errors.New(result)
	}
	return nil
}

// StoredKey describes one saved API key without revealing it.
type StoredKey struct {
	Kind  string // "endpoint" or "tool"
	Name  string
	State string // "ok", "plain" (not yet encrypted) or "broken" (cannot be decrypted with this key)
}

var secretTables = []struct{ table, kind string }{{"endpoints", "endpoint"}, {"tools", "tool"}}

// StoredKeys reports whether each saved API key can be read with the given secret key.
func StoredKeys(db *sql.DB, key []byte) ([]StoredKey, error) {
	seal, err := newSealer(key)
	if err != nil {
		return nil, err
	}
	var out []StoredKey
	for _, t := range secretTables {
		rows, err := db.Query(`SELECT name, api_key FROM ` + t.table + ` WHERE api_key <> '' ORDER BY id`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var name, stored string
			if err := rows.Scan(&name, &stored); err != nil {
				rows.Close()
				return nil, err
			}
			k := StoredKey{Kind: t.kind, Name: name, State: "ok"}
			if len(stored) < len(sealedPrefix) || stored[:len(sealedPrefix)] != sealedPrefix {
				k.State = "plain"
			} else if _, err := seal.open(stored); err != nil {
				k.State = "broken"
			}
			out = append(out, k)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Rekey re-encrypts every saved API key from oldKey to newKey in one transaction. If any key
// cannot be read with oldKey nothing is changed. It returns how many keys were re-encrypted.
// The server must not be running: it would keep writing with the old key.
func Rekey(db *sql.DB, oldKey, newKey []byte) (int, error) {
	from, err := newSealer(oldKey)
	if err != nil {
		return 0, err
	}
	to, err := newSealer(newKey)
	if err != nil {
		return 0, err
	}
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	n := 0
	for _, t := range secretTables {
		rows, err := tx.Query(`SELECT id, name, api_key FROM ` + t.table + ` WHERE api_key <> ''`)
		if err != nil {
			return 0, err
		}
		plain := map[int64]string{}
		for rows.Next() {
			var id int64
			var name, stored string
			if err := rows.Scan(&id, &name, &stored); err != nil {
				rows.Close()
				return 0, err
			}
			if plain[id], err = from.open(stored); err != nil {
				rows.Close()
				return 0, fmt.Errorf("the API key of %s %q cannot be read with the current secret key; nothing was changed", t.kind, name)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return 0, err
		}
		for id, key := range plain {
			if _, err := tx.Exec(`UPDATE `+t.table+` SET api_key = ? WHERE id = ?`, to.seal(key), id); err != nil {
				return 0, err
			}
			n++
		}
	}
	return n, tx.Commit()
}

type EndpointCheck struct {
	Name    string
	BaseURL string
	Models  int
	Err     error
}

// CheckEndpoints asks every configured endpoint for its model list, the same request the UI makes.
func CheckEndpoints(ctx context.Context, db *sql.DB, key []byte, timeout time.Duration) ([]EndpointCheck, error) {
	seal, err := newSealer(key)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT name, base_url, api_key FROM endpoints ORDER BY id`)
	if err != nil {
		return nil, err
	}
	var ups []upstream
	for rows.Next() {
		var up upstream
		if err := rows.Scan(&up.Name, &up.BaseURL, &up.APIKey); err != nil {
			rows.Close()
			return nil, err
		}
		ups = append(ups, up)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: timeout}
	out := make([]EndpointCheck, 0, len(ups))
	for _, up := range ups {
		c := EndpointCheck{Name: up.Name, BaseURL: up.BaseURL}
		c.Models, c.Err = func() (int, error) {
			apiKey, err := seal.open(up.APIKey)
			if err != nil {
				return 0, err
			}
			up.APIKey = apiKey
			req, err := up.newRequest(ctx, http.MethodGet, "/models", nil)
			if err != nil {
				return 0, errors.New("invalid base URL")
			}
			resp, err := client.Do(req)
			if err != nil {
				return 0, err
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
			if resp.StatusCode != http.StatusOK {
				return 0, fmt.Errorf("HTTP %d: %s", resp.StatusCode, snippet(body, 120))
			}
			var parsed struct {
				Data []json.RawMessage `json:"data"`
			}
			if err := json.Unmarshal(body, &parsed); err != nil {
				return 0, errors.New("/models did not return the expected JSON")
			}
			return len(parsed.Data), nil
		}()
		out = append(out, c)
	}
	return out, nil
}

// Backup writes a gzipped tar of the data directory to w: a consistent snapshot of the database
// (taken with VACUUM INTO, so it is safe while the server is running), the uploaded images and,
// if includeKey is set, secret.key. Paths are relative to the data directory, so extracting the
// archive into an empty directory gives a usable data directory.
func Backup(ctx context.Context, db *sql.DB, dataDir string, w io.Writer, includeKey bool) error {
	tmp, err := os.MkdirTemp(dataDir, ".backup-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	snapshot := filepath.Join(tmp, "lm-ground.db")
	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, snapshot); err != nil {
		return fmt.Errorf("snapshot database: %w", err)
	}

	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	add := func(path, name string) error {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return err
		}
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: st.Size(), ModTime: st.ModTime()}); err != nil {
			return err
		}
		// CopyN: an image still being written must not overrun the size in its header.
		_, err = io.CopyN(tw, f, st.Size())
		return err
	}
	if err := add(snapshot, "lm-ground.db"); err != nil {
		return err
	}
	images := filepath.Join(dataDir, "images")
	if err := tw.WriteHeader(&tar.Header{Name: "images/", Typeflag: tar.TypeDir, Mode: 0o700, ModTime: time.Now()}); err != nil {
		return err
	}
	err = filepath.WalkDir(images, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil // no images directory, or an image deleted while we were walking
			}
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(dataDir, path)
		if err != nil {
			return err
		}
		if err := add(path, filepath.ToSlash(rel)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	if includeKey {
		if err := add(filepath.Join(dataDir, "secret.key"), "secret.key"); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

// healthz answers whether the server can reach its database. It needs no login, so it says nothing else.
func (s *Server) healthz(w http.ResponseWriter, r *http.Request) error {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.db.PingContext(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
		return nil
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	return nil
}
