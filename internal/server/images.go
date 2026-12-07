package server

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const maxImageBytes = 10 << 20

var (
	imageTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/webp": true, "image/gif": true}
	imageIDRe  = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

func (s *Server) imagePath(id string) string { return filepath.Join(s.dataDir, "images", id) }

// uploadImage takes the raw image bytes as the request body.
func (s *Server) uploadImage(w http.ResponseWriter, r *http.Request, u *User) error {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImageBytes))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return errf(http.StatusRequestEntityTooLarge, "圖片不可超過 10 MB")
		}
		return errf(http.StatusBadRequest, "上傳失敗")
	}
	mime := http.DetectContentType(data)
	if !imageTypes[mime] {
		return errf(http.StatusBadRequest, "只支援 PNG、JPEG、WebP、GIF 圖片")
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	id := hex.EncodeToString(raw)
	if err := os.WriteFile(s.imagePath(id), data, 0o600); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(r.Context(),
		`INSERT INTO images(id, owner_id, mime, created_at) VALUES(?,?,?,?)`, id, u.ID, mime, nowMs()); err != nil {
		os.Remove(s.imagePath(id))
		return err
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": id})
	return nil
}

// getImage serves an image to any signed-in user who knows its unguessable id.
func (s *Server) getImage(w http.ResponseWriter, r *http.Request, _ *User) error {
	id := r.PathValue("id")
	if !imageIDRe.MatchString(id) {
		return errf(http.StatusNotFound, "not found")
	}
	var mime string
	err := s.db.QueryRowContext(r.Context(), `SELECT mime FROM images WHERE id = ?`, id).Scan(&mime)
	if errors.Is(err, sql.ErrNoRows) {
		return errf(http.StatusNotFound, "not found")
	}
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeFile(w, r, s.imagePath(id))
	return nil
}

// gcImages deletes images no message references. Uploads younger than an hour are kept,
// since they may be attached to a message that has not been sent yet.
func (s *Server) gcImages() {
	cutoff := time.Now().Add(-time.Hour).UnixMilli()
	rows, err := s.db.Query(
		`DELETE FROM images WHERE created_at < ? AND id NOT IN (SELECT image_id FROM message_images) RETURNING id`, cutoff)
	if err != nil {
		log.Printf("image gc: %v", err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil && imageIDRe.MatchString(id) {
			os.Remove(s.imagePath(id))
		}
	}
}
