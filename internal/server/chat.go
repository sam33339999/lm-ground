package server

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

// Sampling parameters a conversation may set; anything else in params is ignored.
var allowedParams = []string{"temperature", "top_p", "max_tokens"}

// streamChunk is the subset of an OpenAI chat.completion.chunk we read.
type streamChunk struct {
	Choices []struct {
		Delta struct {
			Content          *string `json:"content"`
			ReasoningContent *string `json:"reasoning_content"` // vLLM, llama.cpp, DeepSeek
			Reasoning        *string `json:"reasoning"`         // Ollama, OpenRouter
			ToolCalls        []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage json.RawMessage `json:"usage"`
	Error json.RawMessage `json:"error"`
}

func isSet(raw json.RawMessage) bool {
	return len(raw) > 0 && !bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// buildHistory assembles the chat messages for one target up to and including the given turn.
// Earlier turns are included only if this target answered them, so roles always alternate
// (a target added mid-conversation starts from the turn it first answers).
// The second return value is the same payload with image data elided, for storing in message meta.
func (s *Server) buildHistory(ctx context.Context, c *Conversation, targetID int64, turn int) (full, redacted []map[string]any, err error) {
	msgs, err := s.loadMessages(ctx,
		`m.conversation_id = ? AND m.turn <= ? AND m.superseded = 0 AND (m.target_id IS NULL OR m.target_id = ?)`, c.ID, turn, targetID)
	if err != nil {
		return nil, nil, err
	}
	answers := map[int]string{}
	found := false
	for _, m := range msgs {
		if m.Role == "assistant" && m.Turn < turn && m.Content != "" {
			answers[m.Turn] = m.Content
		}
		if m.Role == "user" && m.Turn == turn {
			found = true
		}
	}
	if !found {
		return nil, nil, errf(http.StatusBadRequest, "找不到這一輪的使用者訊息")
	}
	add := func(f, r map[string]any) {
		full = append(full, f)
		redacted = append(redacted, r)
	}
	if strings.TrimSpace(c.SystemPrompt) != "" {
		m := map[string]any{"role": "system", "content": c.SystemPrompt}
		add(m, m)
	}
	for _, m := range msgs {
		if m.Role != "user" {
			continue
		}
		answer, answered := answers[m.Turn]
		if m.Turn != turn && !answered {
			continue
		}
		if len(m.Images) == 0 {
			um := map[string]any{"role": "user", "content": m.Content}
			add(um, um)
		} else {
			var parts, rparts []map[string]any
			if m.Content != "" {
				tp := map[string]any{"type": "text", "text": m.Content}
				parts, rparts = append(parts, tp), append(rparts, tp)
			}
			for _, id := range m.Images {
				url, size, err := s.imageDataURL(ctx, id)
				if err != nil {
					return nil, nil, err
				}
				parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{"url": url}})
				rparts = append(rparts, map[string]any{"type": "image_url", "image_url": map[string]any{
					"url": fmt.Sprintf("<圖片 %s，%d bytes，以 base64 data URL 送出>", id, size)}})
			}
			add(map[string]any{"role": "user", "content": parts}, map[string]any{"role": "user", "content": rparts})
		}
		if answered {
			am := map[string]any{"role": "assistant", "content": answer}
			add(am, am)
		}
	}
	return full, redacted, nil
}

func (s *Server) imageDataURL(ctx context.Context, id string) (string, int, error) {
	var mime string
	err := s.db.QueryRowContext(ctx, `SELECT mime FROM images WHERE id = ?`, id).Scan(&mime)
	if err == nil {
		var data []byte
		if data, err = os.ReadFile(s.imagePath(id)); err == nil {
			return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data), len(data), nil
		}
	}
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, os.ErrNotExist) {
		return "", 0, errf(http.StatusBadRequest, "對話中的圖片檔案已遺失")
	}
	return "", 0, err
}

// maxModelCalls bounds the tool loop: the model is called at most this many times for one answer.
// On the last call it is given no tools, so it has to answer with what it has.
const maxModelCalls = 6

// generate starts producing one target's answer for one turn and streams it to the caller.
// The work runs as a server-side job (see jobs.go): closing the connection only stops watching.
// A previous answer for that (target, turn) is marked superseded, not deleted.
//
// Events: {"type":"snapshot",content,reasoning,tools,timeline}, then {"type":"content"|"reasoning","text":...},
// {"type":"tool","call":{...}} and {"type":"timeline","timeline":[...]}, and a final {"type":"done","message":{...}} or {"type":"error"}.
func (s *Server) generate(w http.ResponseWriter, r *http.Request, u *User) error {
	c, err := s.convFromPath(r, u, true)
	if err != nil {
		return err
	}
	var in runningCell
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	j, err := s.startGeneration(r.Context(), u, c, in.TargetID, in.Turn)
	if err != nil {
		return err
	}
	watchJob(w, r, j)
	return nil
}

// startGeneration starts the job that answers one turn for one target, as the given user. ctx only
// covers the setup; the job itself runs until it finishes or is stopped. Used by the generate
// request and by schedule runs, so both produce answers the same way.
func (s *Server) startGeneration(ctx context.Context, u *User, c *Conversation, targetID int64, turn int) (*job, error) {
	g := &generation{s: s, user: u, conv: c, targetID: targetID, turn: turn}
	var endpointID sql.NullInt64
	err := s.db.QueryRowContext(ctx,
		`SELECT model, endpoint_id, reasoning_effort, thinking FROM targets WHERE id = ? AND conversation_id = ?`, targetID, c.ID,
	).Scan(&g.model, &endpointID, &g.thinking.ReasoningEffort, &g.thinking.Thinking)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errf(http.StatusNotFound, "找不到這個模型欄位")
	}
	if err != nil {
		return nil, err
	}
	if !endpointID.Valid {
		return nil, errf(http.StatusBadRequest, "這個欄位的端點已被刪除")
	}
	if g.up, err = s.usableEndpoint(ctx, endpointID.Int64, u); err != nil {
		return nil, err
	}
	if g.messages, g.redacted, err = s.buildHistory(ctx, c, targetID, turn); err != nil {
		return nil, err
	}
	if g.tools, err = s.conversationTools(ctx, c, u); err != nil {
		return nil, err
	}

	key := jobKey{conv: c.ID, target: targetID, turn: turn}
	jobCtx, cancel := context.WithCancel(context.Background())
	g.job = &job{cancel: cancel, start: time.Now(), subs: map[chan []byte]struct{}{}, done: make(chan struct{})}
	if !s.jobs.add(key, g.job) {
		cancel()
		return nil, errf(http.StatusConflict, "這個回應正在生成中")
	}
	// Regenerating keeps the previous answer as history instead of deleting it.
	if _, err := s.db.ExecContext(ctx,
		`UPDATE messages SET superseded = 1 WHERE conversation_id = ? AND target_id = ? AND turn = ?`, c.ID, targetID, turn); err != nil {
		s.jobs.remove(key)
		cancel()
		return nil, err
	}
	go func() {
		defer cancel()
		final := g.run(jobCtx)
		// The answer is in the database before the job disappears, so a client that finds
		// no job can always load the result instead.
		s.jobs.remove(key)
		g.job.finish(final)
	}()
	return g.job, nil
}

// generation is the state of one running answer.
type generation struct {
	s        *Server
	job      *job
	user     *User
	conv     *Conversation
	targetID int64
	turn     int
	model    string
	thinking thinkingOptions
	up       *upstream
	tools    map[string]*Tool // enabled tools by kind
	// The chat messages sent to the model, growing as tools are called; redacted is the same
	// with image data elided, for the request log.
	messages, redacted []map[string]any
}

// modelCall is the outcome of one request to the LLM server.
type modelCall struct {
	content, reasoning string
	calls              []pendingToolCall
	finish             string
	status             int
	errMsg             string
	usage              json.RawMessage
	header             http.Header
	raw                cappedBuffer
	started            time.Time
}

type pendingToolCall struct {
	id, name string
	args     strings.Builder
}

func (g *generation) append(m map[string]any) {
	g.messages = append(g.messages, m)
	g.redacted = append(g.redacted, m)
}

// run produces the answer, calling tools as the model asks for them, saves it and returns the final event.
func (g *generation) run(ctx context.Context) any {
	s := g.s
	var (
		start      = g.job.start
		ttft       time.Duration
		gotFirst   bool
		chunks     int
		toolTime   time.Duration
		usages     []json.RawMessage
		last       *modelCall
		lastLogID  int64
		modelCalls int
	)
	onDelta := func(kind, text string) {
		if !gotFirst {
			gotFirst, ttft = true, time.Since(start)
		}
		chunks++
		g.job.delta(kind, text)
	}

	for {
		modelCalls++
		withTools := len(g.tools) > 0 && modelCalls < maxModelCalls
		payload, logged, err := g.requestBody(withTools)
		if err != nil {
			last = &modelCall{errMsg: "無法建立請求：" + err.Error(), started: time.Now()}
			break
		}
		last = g.callModel(ctx, payload, onDelta)
		g.job.setPhase("", "") // waiting for the next step is not part of the last one
		if isSet(last.usage) {
			usages = append(usages, last.usage)
		}
		if s.cfg.RequestLog {
			saveCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			id, err := s.insertRequestLog(saveCtx, requestLog{
				UserID: g.user.ID, Username: g.user.Username, ConversationID: g.conv.UID, Endpoint: g.up.Name,
				URL: g.up.BaseURL + "/chat/completions", Model: g.model, Status: last.status,
				DurationMs: time.Since(last.started).Milliseconds(), RequestBody: string(logged),
				ResponseHeaders: last.header, ResponseBody: last.raw.String(), Truncated: last.raw.truncated,
				Error: last.errMsg, Aborted: ctx.Err() != nil,
			})
			cancel()
			if err != nil {
				log.Printf("request log: %v", err)
			} else {
				lastLogID = id
			}
		}
		if last.errMsg != "" || ctx.Err() != nil || len(last.calls) == 0 || !withTools {
			break
		}

		// The model asked for tools: record its request, run them, and call it again with the results.
		calls := make([]map[string]any, len(last.calls))
		for i := range last.calls {
			pc := &last.calls[i]
			if pc.id == "" {
				pc.id = fmt.Sprintf("call_%d_%d", modelCalls, i)
			}
			calls[i] = map[string]any{"id": pc.id, "type": "function",
				"function": map[string]any{"name": pc.name, "arguments": pc.args.String()}}
		}
		am := map[string]any{"role": "assistant", "content": last.content, "tool_calls": calls}
		if last.reasoning != "" {
			am["reasoning_content"] = last.reasoning // some servers (e.g. DeepSeek thinking) require it back
		}
		g.append(am)
		for i := range last.calls {
			t0 := time.Now()
			g.job.setPhase("tool", last.calls[i].id)
			result := g.runTool(ctx, &last.calls[i])
			g.job.setPhase("", "")
			toolTime += time.Since(t0)
			g.append(map[string]any{"role": "tool", "tool_call_id": last.calls[i].id, "content": result})
		}
		if ctx.Err() != nil {
			break
		}
	}

	g.job.mu.Lock()
	content, reasoning := g.job.content.String(), g.job.reasoning.String()
	tools := append([]toolCall(nil), g.job.tools...)
	phases := append([]phase(nil), g.job.phases...)
	g.job.mu.Unlock()

	aborted := ctx.Err() != nil
	meta := map[string]any{
		"endpoint": g.up.Name,
		"model":    g.model,
		"total_ms": time.Since(start).Milliseconds(),
		"chunks":   chunks,
	}
	// What was asked for, so answers given at different settings can be told apart later.
	if g.thinking.ReasoningEffort != "" {
		meta["reasoning_effort"] = g.thinking.ReasoningEffort
	}
	if g.thinking.Thinking != "" {
		meta["thinking"] = g.thinking.Thinking
	}
	if gotFirst {
		meta["ttft_ms"] = ttft.Milliseconds()
	}
	if last.status != 0 {
		meta["status"] = last.status
	}
	if u := mergeUsage(usages); u != nil {
		meta["usage"] = u
	}
	if last.finish != "" {
		meta["finish_reason"] = last.finish
	}
	if len(tools) > 0 {
		meta["tool_calls"] = tools
		meta["tool_ms"] = toolTime.Milliseconds() // not model time; statistics subtract it
	}
	if len(phases) > 0 {
		meta["timeline"] = phases
	}
	if aborted {
		meta["aborted"] = true
	} else if last.errMsg != "" {
		meta["error"] = last.errMsg
	}
	if lastLogID != 0 {
		meta["log_id"] = lastLogID
	}
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return map[string]string{"type": "error", "error": "回應無法儲存"}
	}
	saveCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	now := nowMs()
	res, err := s.db.ExecContext(saveCtx,
		`INSERT INTO messages(conversation_id, target_id, turn, role, content, reasoning, meta, created_at)
		 VALUES(?,?,?,'assistant',?,?,?,?)`,
		g.conv.ID, g.targetID, g.turn, content, reasoning, string(metaJSON), now)
	if err != nil {
		// Typically the conversation or target was deleted while generating.
		return map[string]string{"type": "error", "error": "回應無法儲存：對話或欄位可能已被刪除"}
	}
	s.db.ExecContext(saveCtx, `UPDATE conversations SET updated_at = ? WHERE id = ?`, now, g.conv.ID)
	id, _ := res.LastInsertId()
	return map[string]any{"type": "done", "message": Message{
		ID: id, TargetID: &g.targetID, Turn: g.turn, Role: "assistant",
		Content: content, Reasoning: reasoning, Images: []string{},
		Meta: metaJSON, CreatedAt: now,
	}}
}

// requestBody builds the chat completion request, and the copy of it that goes in the request log.
func (g *generation) requestBody(withTools bool) (payload, logged []byte, err error) {
	body := map[string]any{"model": g.model, "stream": true, "stream_options": map[string]any{"include_usage": true}}
	var params map[string]any
	if json.Unmarshal(g.conv.Params, &params) == nil {
		for _, k := range allowedParams {
			if v, ok := params[k]; ok && v != nil {
				body[k] = v
			}
		}
	}
	g.thinking.apply(body, g.up.EffortFormat)
	if withTools {
		var defs []any
		if g.tools[kindWebSearch] != nil {
			defs = append(defs, webSearchFunction)
		}
		body["tools"] = defs
	}
	body["messages"] = g.messages
	if payload, err = json.Marshal(body); err != nil {
		return nil, nil, err
	}
	body["messages"] = g.redacted
	logged, err = json.Marshal(body)
	return payload, logged, err
}

// callModel sends one streaming request and forwards text as it arrives.
func (g *generation) callModel(ctx context.Context, payload []byte, onDelta func(kind, text string)) *modelCall {
	mc := &modelCall{raw: cappedBuffer{max: maxLoggedResponse}, started: time.Now()}
	req, err := g.up.newRequest(ctx, http.MethodPost, "/chat/completions", bytes.NewReader(payload))
	if err != nil {
		mc.errMsg = "無效的 Base URL"
		return mc
	}
	resp, err := g.s.client.Do(req)
	if err != nil {
		mc.errMsg = "無法連線到端點：" + err.Error()
		return mc
	}
	defer resp.Body.Close()
	mc.status, mc.header = resp.StatusCode, resp.Header
	var stream io.Reader = resp.Body
	if g.s.cfg.RequestLog {
		stream = io.TeeReader(resp.Body, &mc.raw) // keep the response exactly as the server sent it
	}
	if mc.status >= 400 {
		b, _ := io.ReadAll(io.LimitReader(stream, 64<<10))
		mc.errMsg = fmt.Sprintf("HTTP %d：%s", mc.status, snippet(b, 2000))
		return mc
	}
	var content, reasoning strings.Builder
	sc := bufio.NewScanner(stream)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	for sc.Scan() {
		data, ok := strings.CutPrefix(sc.Text(), "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			break
		}
		var ch streamChunk
		if json.Unmarshal([]byte(data), &ch) != nil {
			continue
		}
		if isSet(ch.Usage) {
			mc.usage = ch.Usage
		}
		if isSet(ch.Error) {
			mc.errMsg = "端點回報錯誤：" + snippet(ch.Error, 2000)
		}
		for _, choice := range ch.Choices {
			rtext := ""
			if choice.Delta.ReasoningContent != nil {
				rtext = *choice.Delta.ReasoningContent
			} else if choice.Delta.Reasoning != nil {
				rtext = *choice.Delta.Reasoning
			}
			if rtext != "" {
				reasoning.WriteString(rtext)
				onDelta("reasoning", rtext)
			}
			if choice.Delta.Content != nil && *choice.Delta.Content != "" {
				content.WriteString(*choice.Delta.Content)
				onDelta("content", *choice.Delta.Content)
			}
			// A tool call arrives in pieces: the id and name once, the JSON arguments in fragments.
			for _, tc := range choice.Delta.ToolCalls {
				for len(mc.calls) <= tc.Index && tc.Index < 16 {
					mc.calls = append(mc.calls, pendingToolCall{})
				}
				if tc.Index < 0 || tc.Index >= len(mc.calls) {
					continue
				}
				pc := &mc.calls[tc.Index]
				if tc.ID != "" {
					pc.id = tc.ID
				}
				if tc.Function.Name != "" {
					pc.name = tc.Function.Name
				}
				pc.args.WriteString(tc.Function.Arguments)
			}
			if choice.FinishReason != nil && *choice.FinishReason != "" {
				mc.finish = *choice.FinishReason
			}
		}
	}
	if err := sc.Err(); err != nil && mc.errMsg == "" && ctx.Err() == nil {
		mc.errMsg = "串流中斷：" + err.Error()
	}
	mc.content, mc.reasoning = content.String(), reasoning.String()
	return mc
}

// runTool executes one tool call and returns the text handed back to the model.
// Failures are reported to the model as text too, so it can carry on without the tool.
func (g *generation) runTool(ctx context.Context, pc *pendingToolCall) string {
	tc := toolCall{ID: pc.id, Name: pc.name, Status: "running"}
	start := time.Now()
	fail := func(msg string) string {
		tc.Status, tc.Error, tc.Ms = "error", msg, time.Since(start).Milliseconds()
		g.job.setTool(tc)
		return "Tool error: " + msg
	}
	tool := g.tools[pc.name]
	if pc.name != kindWebSearch || tool == nil {
		return fail("未知的工具 " + pc.name)
	}
	var args struct {
		Query string `json:"query"`
	}
	if err := json.Unmarshal([]byte(pc.args.String()), &args); err != nil || strings.TrimSpace(args.Query) == "" {
		return fail("模型送出的搜尋參數無效")
	}
	tc.Query = args.Query
	g.job.setTool(tc)
	results, err := g.s.webSearch(ctx, tool, args.Query)
	if err != nil {
		return fail(err.Error())
	}
	tc.Status, tc.Results, tc.Ms = "done", results, time.Since(start).Milliseconds()
	g.job.setTool(tc)
	return searchResultsForModel(args.Query, results)
}

// mergeUsage returns the usage of a single model call unchanged, or the token totals over several.
func mergeUsage(usages []json.RawMessage) any {
	switch len(usages) {
	case 0:
		return nil
	case 1:
		return usages[0]
	}
	var total struct {
		PromptTokens     int64 `json:"prompt_tokens"`
		CompletionTokens int64 `json:"completion_tokens"`
		TotalTokens      int64 `json:"total_tokens"`
	}
	for _, raw := range usages {
		u := total
		u.PromptTokens, u.CompletionTokens, u.TotalTokens = 0, 0, 0
		if json.Unmarshal(raw, &u) == nil {
			total.PromptTokens += u.PromptTokens
			total.CompletionTokens += u.CompletionTokens
			total.TotalTokens += u.TotalTokens
		}
	}
	return total
}
