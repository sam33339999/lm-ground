package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"
)

// maxLoggedResponse caps how much of one raw response is kept in the request log.
const maxLoggedResponse = 2 << 20

// cappedBuffer keeps the first max bytes written to it and notes whether anything was dropped.
type cappedBuffer struct {
	max       int
	buf       []byte
	truncated bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := b.max - len(b.buf); room >= len(p) {
		b.buf = append(b.buf, p...)
	} else {
		b.buf = append(b.buf, p[:room]...)
		b.truncated = true
	}
	return len(p), nil // never fail: this sits behind a TeeReader on the live stream
}

func (b *cappedBuffer) String() string { return string(b.buf) }

type requestLog struct {
	ID              int64       `json:"id"`
	CreatedAt       int64       `json:"created_at"`
	UserID          int64       `json:"user_id"`
	Username        string      `json:"username"`
	ConversationID  string      `json:"conversation_id"`
	Endpoint        string      `json:"endpoint"`
	URL             string      `json:"url"`
	Model           string      `json:"model"`
	Status          int         `json:"status"` // 0 = no HTTP response (connection failed)
	DurationMs      int64       `json:"duration_ms"`
	Truncated       bool        `json:"truncated"`
	Error           string      `json:"error"`
	Aborted         bool        `json:"aborted"`
	RequestBody     string      `json:"request_body,omitempty"`
	ResponseHeaders http.Header `json:"response_headers,omitempty"`
	ResponseBody    string      `json:"response_body,omitempty"`
}

func (s *Server) insertRequestLog(ctx context.Context, l requestLog) (int64, error) {
	headers, err := json.Marshal(l.ResponseHeaders)
	if err != nil {
		return 0, err
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO request_logs(created_at, user_id, username, conversation_id, endpoint, url, model, status,
		   duration_ms, request_body, response_headers, response_body, truncated, error, aborted)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		nowMs(), l.UserID, l.Username, l.ConversationID, l.Endpoint, l.URL, l.Model, l.Status,
		l.DurationMs, l.RequestBody, string(headers), l.ResponseBody, l.Truncated, l.Error, l.Aborted)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// pruneRequestLogs deletes entries older than the retention period, now and then every six hours.
// It also runs when logging is off, so turning the feature off does not keep old entries forever.
func (s *Server) pruneRequestLogs() {
	days := s.cfg.RequestLogDays
	if days <= 0 {
		return // 0 = keep forever
	}
	for {
		cutoff := time.Now().AddDate(0, 0, -days).UnixMilli()
		if _, err := s.db.Exec(`DELETE FROM request_logs WHERE created_at < ?`, cutoff); err != nil {
			log.Printf("prune request logs: %v", err)
		}
		time.Sleep(6 * time.Hour)
	}
}

func (s *Server) requireRequestLog() error {
	if !s.cfg.RequestLog {
		return errf(http.StatusNotFound, "請求紀錄功能未啟用（LMG_REQUEST_LOG）")
	}
	return nil
}

// listRequestLogs returns entries newest first, without bodies. ?before=<id> pages backwards.
func (s *Server) listRequestLogs(w http.ResponseWriter, r *http.Request, _ *User) error {
	if err := s.requireRequestLog(); err != nil {
		return err
	}
	const pageSize = 100
	where, args := `1 = 1`, []any{}
	if before, err := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64); err == nil {
		where, args = `id < ?`, []any{before}
	}
	args = append(args, pageSize+1)
	rows, err := s.db.QueryContext(r.Context(),
		`SELECT id, created_at, user_id, username, conversation_id, endpoint, url, model, status, duration_ms,
		        truncated, error, aborted
		 FROM request_logs WHERE `+where+` ORDER BY id DESC LIMIT ?`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	logs := []requestLog{}
	for rows.Next() {
		var l requestLog
		if err := rows.Scan(&l.ID, &l.CreatedAt, &l.UserID, &l.Username, &l.ConversationID, &l.Endpoint, &l.URL,
			&l.Model, &l.Status, &l.DurationMs, &l.Truncated, &l.Error, &l.Aborted); err != nil {
			return err
		}
		l.Error = snippet([]byte(l.Error), 200)
		logs = append(logs, l)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	more := len(logs) > pageSize
	if more {
		logs = logs[:pageSize]
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs, "more": more, "retention_days": s.cfg.RequestLogDays})
	return nil
}

func (s *Server) getRequestLog(w http.ResponseWriter, r *http.Request, _ *User) error {
	if err := s.requireRequestLog(); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var l requestLog
	var headers string
	err = s.db.QueryRowContext(r.Context(),
		`SELECT id, created_at, user_id, username, conversation_id, endpoint, url, model, status, duration_ms,
		        truncated, error, aborted, request_body, response_headers, response_body
		 FROM request_logs WHERE id = ?`, id,
	).Scan(&l.ID, &l.CreatedAt, &l.UserID, &l.Username, &l.ConversationID, &l.Endpoint, &l.URL, &l.Model, &l.Status,
		&l.DurationMs, &l.Truncated, &l.Error, &l.Aborted, &l.RequestBody, &headers, &l.ResponseBody)
	if errors.Is(err, sql.ErrNoRows) {
		return errf(http.StatusNotFound, "找不到這筆請求紀錄（可能已超過保留期限）")
	}
	if err != nil {
		return err
	}
	_ = json.Unmarshal([]byte(headers), &l.ResponseHeaders)
	writeJSON(w, http.StatusOK, l)
	return nil
}
