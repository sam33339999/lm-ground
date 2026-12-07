package server

import (
	"encoding/json"
	"net/http"
	"strconv"
)

const maxStatRecords = 20000

// statRecord is one generation (one answer, including superseded and failed ones) with its timing.
type statRecord struct {
	ID               int64  `json:"id"`
	ConversationID   string `json:"conversation_id"`
	Title            string `json:"title"`
	OwnerID          int64  `json:"owner_id"`
	Owner            string `json:"owner"`
	Shared           bool   `json:"shared"`
	Turn             int    `json:"turn"`
	Superseded       bool   `json:"superseded"`
	CreatedAt        int64  `json:"created_at"`
	Endpoint         string `json:"endpoint"`
	Model            string `json:"model"`
	TtftMs           *int64 `json:"ttft_ms"`
	TotalMs          *int64 `json:"total_ms"`
	ToolMs           int64  `json:"tool_ms"` // time spent running tools, not generating
	PromptTokens     *int64 `json:"prompt_tokens"`
	CompletionTokens *int64 `json:"completion_tokens"`
	Error            string `json:"error"`
	Aborted          bool   `json:"aborted"`
}

// stats returns raw generation records; the frontend aggregates them.
// scope: "mine" (own conversations), "visible" (own + shared by others, default), "all" (admin only).
func (s *Server) stats(w http.ResponseWriter, r *http.Request, u *User) error {
	q := r.URL.Query()
	where, args := `(c.owner_id = ? OR c.shared = 1)`, []any{u.ID}
	switch q.Get("scope") {
	case "mine":
		where = `c.owner_id = ?`
	case "all":
		if !u.IsAdmin {
			return errf(http.StatusForbidden, "只有管理員可以檢視全站統計")
		}
		where, args = `1 = 1`, nil
	}
	if from, err := strconv.ParseInt(q.Get("from"), 10, 64); err == nil {
		where += ` AND m.created_at >= ?`
		args = append(args, from)
	}
	args = append(args, maxStatRecords+1)
	rows, err := s.db.QueryContext(r.Context(),
		`SELECT m.id, c.uid, c.title, c.owner_id, u.username, c.shared, m.turn, m.superseded, m.created_at, m.meta
		 FROM messages m JOIN conversations c ON c.id = m.conversation_id JOIN users u ON u.id = c.owner_id
		 WHERE m.role = 'assistant' AND `+where+` ORDER BY m.id DESC LIMIT ?`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	records := []statRecord{}
	for rows.Next() {
		var rec statRecord
		var metaJSON string
		if err := rows.Scan(&rec.ID, &rec.ConversationID, &rec.Title, &rec.OwnerID, &rec.Owner, &rec.Shared,
			&rec.Turn, &rec.Superseded, &rec.CreatedAt, &metaJSON); err != nil {
			return err
		}
		var meta struct {
			Endpoint string `json:"endpoint"`
			Model    string `json:"model"`
			TtftMs   *int64 `json:"ttft_ms"`
			TotalMs  *int64 `json:"total_ms"`
			ToolMs   int64  `json:"tool_ms"`
			Usage    struct {
				PromptTokens     *int64 `json:"prompt_tokens"`
				CompletionTokens *int64 `json:"completion_tokens"`
			} `json:"usage"`
			Error   string `json:"error"`
			Aborted bool   `json:"aborted"`
		}
		_ = json.Unmarshal([]byte(metaJSON), &meta) // a malformed meta just yields an empty record
		rec.Endpoint, rec.Model = meta.Endpoint, meta.Model
		rec.TtftMs, rec.TotalMs, rec.ToolMs = meta.TtftMs, meta.TotalMs, meta.ToolMs
		rec.PromptTokens, rec.CompletionTokens = meta.Usage.PromptTokens, meta.Usage.CompletionTokens
		rec.Error, rec.Aborted = snippet([]byte(meta.Error), 300), meta.Aborted
		records = append(records, rec)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	truncated := len(records) > maxStatRecords
	if truncated {
		records = records[:maxStatRecords]
	}
	writeJSON(w, http.StatusOK, map[string]any{"records": records, "truncated": truncated})
	return nil
}
