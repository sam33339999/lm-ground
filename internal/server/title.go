package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const titlePrompt = `Write a short title for the conversation below.
Rules: at most 20 characters for Chinese/Japanese/Korean or 8 words otherwise; use the same language as the user; no quotes, no punctuation at the end, no explanation. Reply with the title only.`

var thinkBlock = regexp.MustCompile(`(?s)<think>.*?</think>`)

// cleanTitle turns a model's reply into a one-line title, or "" if there is nothing usable.
func cleanTitle(reply string) string {
	reply = thinkBlock.ReplaceAllString(reply, "")
	if i := strings.LastIndex(reply, "</think>"); i >= 0 { // opening tag missing or cut off
		reply = reply[i+len("</think>"):]
	}
	for _, line := range strings.Split(reply, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#"))
		line = strings.TrimPrefix(strings.TrimPrefix(line, "Title:"), "標題：")
		line = strings.TrimLeft(strings.TrimSpace(line), "\"'`*「『“《 ")
		line = strings.TrimRight(line, "\"'`*」』”》。.！! ")
		if line != "" {
			return truncateRunes(line, 60)
		}
	}
	return ""
}

// autoTitleConversation asks one of the conversation's own models to name it, from its first exchange.
func (s *Server) autoTitleConversation(w http.ResponseWriter, r *http.Request, u *User) error {
	c, err := s.convFromPath(r, u, true)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()

	// The first target whose endpoint this user can still use does the naming.
	rows, err := s.db.QueryContext(ctx, `SELECT id, model, endpoint_id FROM targets WHERE conversation_id = ? ORDER BY id`, c.ID)
	if err != nil {
		return err
	}
	var (
		up       *upstream
		model    string
		targetID int64
	)
	for rows.Next() && up == nil {
		var endpointID sql.NullInt64
		var m string
		var id int64
		if err := rows.Scan(&id, &m, &endpointID); err != nil {
			rows.Close()
			return err
		}
		if endpointID.Valid {
			if e, err := s.usableEndpoint(ctx, endpointID.Int64, u); err == nil {
				up, model, targetID = e, m, id
			}
		}
	}
	rows.Close()
	if up == nil {
		return errf(http.StatusBadRequest, "這個對話沒有可用的模型來產生標題")
	}

	var question, answer string
	err = s.db.QueryRowContext(ctx,
		`SELECT content FROM messages WHERE conversation_id = ? AND role = 'user' ORDER BY turn LIMIT 1`, c.ID).Scan(&question)
	if errors.Is(err, sql.ErrNoRows) {
		return errf(http.StatusBadRequest, "對話還沒有訊息，無法產生標題")
	}
	if err != nil {
		return err
	}
	// Prefer the naming model's own answer; any answer to the first turn will do.
	err = s.db.QueryRowContext(ctx,
		`SELECT content FROM messages WHERE conversation_id = ? AND role = 'assistant' AND superseded = 0 AND content <> ''
		 ORDER BY turn, target_id = ? DESC LIMIT 1`, c.ID, targetID).Scan(&answer)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	excerpt := "User: " + truncateRunes(question, 2000)
	if question == "" {
		excerpt = "User: (sent an image)"
	}
	if answer != "" {
		excerpt += "\n\nAssistant: " + truncateRunes(answer, 2000)
	}
	reply, err := s.chatOnce(ctx, u, up, model, c.UID, []map[string]string{
		{"role": "system", "content": titlePrompt},
		{"role": "user", "content": excerpt},
	})
	if err != nil {
		return errf(http.StatusBadGateway, "%v", err)
	}
	title := cleanTitle(reply)
	if title == "" {
		return errf(http.StatusBadGateway, "模型沒有回傳可用的標題")
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE conversations SET title = ? WHERE id = ?`, title, c.ID); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]string{"title": title})
	return nil
}

// chatOnce sends one non-streaming chat request and returns the model's reply. It is for the small
// jobs the server asks a model to do itself (naming a conversation, turning words into a cron
// expression). convUID is the conversation the request log files it under; it may be empty.
func (s *Server) chatOnce(ctx context.Context, u *User, up *upstream, model, convUID string, messages []map[string]string) (string, error) {
	payload, _ := json.Marshal(map[string]any{"model": model, "stream": false, "messages": messages})
	start := time.Now()
	entry := requestLog{UserID: u.ID, Username: u.Username, ConversationID: convUID, Endpoint: up.Name,
		URL: up.BaseURL + "/chat/completions", Model: model, RequestBody: string(payload)}
	reply, err := func() (string, error) {
		req, err := up.newRequest(ctx, http.MethodPost, "/chat/completions", bytes.NewReader(payload))
		if err != nil {
			return "", errors.New("無效的 Base URL")
		}
		resp, err := s.client.Do(req)
		if err != nil {
			return "", fmt.Errorf("無法連線到端點：%v", err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxLoggedResponse))
		entry.Status, entry.ResponseHeaders, entry.ResponseBody = resp.StatusCode, resp.Header, string(body)
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("端點回應 HTTP %d：%s", resp.StatusCode, snippet(body, 300))
		}
		var parsed struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if json.Unmarshal(body, &parsed) != nil || len(parsed.Choices) == 0 {
			return "", errors.New("端點的回應不是預期的格式")
		}
		return parsed.Choices[0].Message.Content, nil
	}()
	if s.cfg.RequestLog {
		entry.DurationMs = time.Since(start).Milliseconds()
		if err != nil {
			entry.Error = err.Error()
		}
		if _, lerr := s.insertRequestLog(context.WithoutCancel(ctx), entry); lerr != nil {
			log.Printf("request log: %v", lerr)
		}
	}
	return reply, err
}
