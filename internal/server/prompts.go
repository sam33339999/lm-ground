package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

// The prompt library: prompts worth keeping, each with the answers different models gave to it.
// A prompt is private to its owner unless shared.

type Prompt struct {
	ID          int64          `json:"id"`
	OwnerID     int64          `json:"owner_id"`
	Owner       string         `json:"owner"`
	Title       string         `json:"title"`
	Content     string         `json:"content"`
	Note        string         `json:"note"`
	Shared      bool           `json:"shared"`
	CreatedAt   int64          `json:"created_at"`
	UpdatedAt   int64          `json:"updated_at"`
	OutputCount int            `json:"output_count"`
	Outputs     []PromptOutput `json:"outputs,omitempty"` // only on the detail call
}

// PromptOutput is one model's saved answer to a prompt, with the speed data it had in the conversation.
type PromptOutput struct {
	ID        int64           `json:"id"`
	Model     string          `json:"model"`
	Endpoint  string          `json:"endpoint"`
	Content   string          `json:"content"`
	Reasoning string          `json:"reasoning"`
	Meta      json.RawMessage `json:"meta"`
	CreatedAt int64           `json:"created_at"`
}

type promptInput struct {
	Title   string `json:"title"`
	Content string `json:"content"`
	Note    string `json:"note"`
	Shared  bool   `json:"shared"`
	// When set, the prompt text and the outputs are taken from this turn of a conversation.
	ConversationID string `json:"conversation_id"`
	Turn           int    `json:"turn"`
}

func (in *promptInput) validate() error {
	in.Title = strings.TrimSpace(in.Title)
	if strings.TrimSpace(in.Content) == "" {
		return errf(http.StatusBadRequest, "提示詞內容不可為空")
	}
	if len(in.Content) > 200_000 || len(in.Note) > 20_000 {
		return errf(http.StatusBadRequest, "內容過長")
	}
	if in.Title == "" {
		in.Title = autoTitle(in.Content)
	}
	in.Title = truncateRunes(in.Title, 100)
	return nil
}

const promptCols = `p.id, p.owner_id, u.username, p.title, p.content, p.note, p.shared, p.created_at, p.updated_at,
	(SELECT COUNT(*) FROM prompt_outputs o WHERE o.prompt_id = p.id)`

func scanPrompt(sc interface{ Scan(...any) error }) (Prompt, error) {
	var p Prompt
	err := sc.Scan(&p.ID, &p.OwnerID, &p.Owner, &p.Title, &p.Content, &p.Note, &p.Shared, &p.CreatedAt, &p.UpdatedAt, &p.OutputCount)
	return p, err
}

// visiblePrompt returns a prompt the user can see: their own or a shared one.
func (s *Server) visiblePrompt(ctx context.Context, id int64, u *User) (Prompt, error) {
	p, err := scanPrompt(s.db.QueryRowContext(ctx,
		`SELECT `+promptCols+` FROM prompts p JOIN users u ON u.id = p.owner_id
		 WHERE p.id = ? AND (p.shared = 1 OR p.owner_id = ?)`, id, u.ID))
	if errors.Is(err, sql.ErrNoRows) {
		return p, errf(http.StatusNotFound, "找不到提示詞")
	}
	return p, err
}

// editablePrompt returns a prompt the user may change: their own, or a shared one for an admin.
func (s *Server) editablePrompt(r *http.Request, u *User) (Prompt, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return Prompt{}, err
	}
	p, err := s.visiblePrompt(r.Context(), id, u)
	if err == nil && p.OwnerID != u.ID && !u.IsAdmin {
		return p, errf(http.StatusForbidden, "只有建立者或管理員可以修改這個提示詞")
	}
	return p, err
}

func (s *Server) writePrompt(w http.ResponseWriter, r *http.Request, u *User, id int64, extra map[string]any) error {
	p, err := s.visiblePrompt(r.Context(), id, u)
	if err != nil {
		return err
	}
	rows, err := s.db.QueryContext(r.Context(),
		`SELECT id, model, endpoint, content, reasoning, meta, created_at FROM prompt_outputs WHERE prompt_id = ? ORDER BY id`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	p.Outputs = []PromptOutput{}
	for rows.Next() {
		var o PromptOutput
		var meta string
		if err := rows.Scan(&o.ID, &o.Model, &o.Endpoint, &o.Content, &o.Reasoning, &meta, &o.CreatedAt); err != nil {
			return err
		}
		o.Meta = json.RawMessage(meta)
		p.Outputs = append(p.Outputs, o)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	out := map[string]any{"prompt": p}
	for k, v := range extra {
		out[k] = v
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (s *Server) listPrompts(w http.ResponseWriter, r *http.Request, u *User) error {
	rows, err := s.db.QueryContext(r.Context(),
		`SELECT `+promptCols+` FROM prompts p JOIN users u ON u.id = p.owner_id
		 WHERE p.shared = 1 OR p.owner_id = ? ORDER BY p.updated_at DESC`, u.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []Prompt{}
	for rows.Next() {
		p, err := scanPrompt(rows)
		if err != nil {
			return err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (s *Server) getPrompt(w http.ResponseWriter, r *http.Request, u *User) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return s.writePrompt(w, r, u, id, nil)
}

// createPrompt saves a prompt, either typed in or taken from one turn of a conversation together
// with the models' current answers. Saving text the user already has in their library adds the
// new answers to that prompt instead of creating a duplicate, so outputs accumulate per prompt.
func (s *Server) createPrompt(w http.ResponseWriter, r *http.Request, u *User) error {
	var in promptInput
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	ctx := r.Context()
	var outputs []PromptOutput
	if in.ConversationID != "" {
		c, err := s.loadConv(ctx, in.ConversationID, u, false)
		if err != nil {
			return err
		}
		err = s.db.QueryRowContext(ctx,
			`SELECT content FROM messages WHERE conversation_id = ? AND turn = ? AND role = 'user'`, c.ID, in.Turn).Scan(&in.Content)
		if errors.Is(err, sql.ErrNoRows) {
			return errf(http.StatusBadRequest, "找不到這一輪的訊息")
		}
		if err != nil {
			return err
		}
		rows, err := s.db.QueryContext(ctx,
			`SELECT t.model, COALESCE(e.name, ''), m.content, m.reasoning, m.meta, m.created_at
			 FROM messages m JOIN targets t ON t.id = m.target_id LEFT JOIN endpoints e ON e.id = t.endpoint_id
			 WHERE m.conversation_id = ? AND m.turn = ? AND m.role = 'assistant' AND m.superseded = 0 AND m.content <> ''
			 ORDER BY t.id`, c.ID, in.Turn)
		if err != nil {
			return err
		}
		for rows.Next() {
			var o PromptOutput
			var meta string
			if err := rows.Scan(&o.Model, &o.Endpoint, &o.Content, &o.Reasoning, &meta, &o.CreatedAt); err != nil {
				rows.Close()
				return err
			}
			o.Meta = json.RawMessage(meta)
			outputs = append(outputs, o)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	if err := in.validate(); err != nil {
		return err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := nowMs()
	var id int64
	merged := false
	err = tx.QueryRowContext(ctx, `SELECT id FROM prompts WHERE owner_id = ? AND content = ? ORDER BY id LIMIT 1`, u.ID, in.Content).Scan(&id)
	switch {
	case err == nil:
		merged = true
		if _, err := tx.ExecContext(ctx, `UPDATE prompts SET updated_at = ? WHERE id = ?`, now, id); err != nil {
			return err
		}
	case errors.Is(err, sql.ErrNoRows):
		res, err := tx.ExecContext(ctx,
			`INSERT INTO prompts(owner_id, title, content, note, shared, created_at, updated_at) VALUES(?,?,?,?,?,?,?)`,
			u.ID, in.Title, in.Content, in.Note, in.Shared, now, now)
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
	default:
		return err
	}
	added := 0
	for _, o := range outputs {
		// The same answer saved twice (the same turn bookmarked again) is kept once.
		var dup bool
		if err := tx.QueryRowContext(ctx,
			`SELECT EXISTS(SELECT 1 FROM prompt_outputs WHERE prompt_id = ? AND model = ? AND content = ?)`, id, o.Model, o.Content).Scan(&dup); err != nil {
			return err
		}
		if dup {
			continue
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO prompt_outputs(prompt_id, model, endpoint, content, reasoning, meta, created_at) VALUES(?,?,?,?,?,?,?)`,
			id, o.Model, o.Endpoint, o.Content, o.Reasoning, string(o.Meta), o.CreatedAt); err != nil {
			return err
		}
		added++
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return s.writePrompt(w, r, u, id, map[string]any{"merged": merged, "added_outputs": added})
}

func (s *Server) updatePrompt(w http.ResponseWriter, r *http.Request, u *User) error {
	p, err := s.editablePrompt(r, u)
	if err != nil {
		return err
	}
	var in promptInput
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(r.Context(),
		`UPDATE prompts SET title = ?, content = ?, note = ?, shared = ?, updated_at = ? WHERE id = ?`,
		in.Title, in.Content, in.Note, in.Shared, nowMs(), p.ID); err != nil {
		return err
	}
	return s.writePrompt(w, r, u, p.ID, nil)
}

func (s *Server) deletePrompt(w http.ResponseWriter, r *http.Request, u *User) error {
	p, err := s.editablePrompt(r, u)
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(r.Context(), `DELETE FROM prompts WHERE id = ?`, p.ID); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	return nil
}

func (s *Server) deletePromptOutput(w http.ResponseWriter, r *http.Request, u *User) error {
	p, err := s.editablePrompt(r, u)
	if err != nil {
		return err
	}
	oid, err := pathID(r, "oid")
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(r.Context(), `DELETE FROM prompt_outputs WHERE id = ? AND prompt_id = ?`, oid, p.ID); err != nil {
		return err
	}
	return s.writePrompt(w, r, u, p.ID, nil)
}
