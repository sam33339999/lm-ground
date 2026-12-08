package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
)

const defaultTitle = "新對話"

type Conversation struct {
	ID           int64           `json:"-"`  // internal row id, used by foreign keys
	UID          string          `json:"id"` // public ULID, used in URLs and the API
	OwnerID      int64           `json:"owner_id"`
	Owner        string          `json:"owner"`
	Title        string          `json:"title"`
	SystemPrompt string          `json:"system_prompt"`
	Params       json.RawMessage `json:"params"`
	Shared       bool            `json:"shared"`
	UpdatedAt    int64           `json:"updated_at"`
	ToolIDs      []int64         `json:"tool_ids"` // tools the models may call in this conversation
}

type Target struct {
	ID           int64  `json:"id"`
	EndpointID   *int64 `json:"endpoint_id"`
	EndpointName string `json:"endpoint_name"`
	Model        string `json:"model"`
	Usable       bool   `json:"usable"` // false if the endpoint is gone or private to someone else
	thinkingOptions
}

// thinkingOptions is how hard one target's model should think. Servers disagree on the knob, so
// there are two, and each is sent only when set.
type thinkingOptions struct {
	// ReasoningEffort is sent in the endpoint's effort format. The accepted values differ per server
	// and model, so it is not checked against a list.
	ReasoningEffort string `json:"reasoning_effort"`
	// Thinking is "on" or "off", sent as chat_template_kwargs for the model's chat template (llama.cpp, vLLM).
	Thinking string `json:"thinking"`
}

var reasoningEffortPattern = regexp.MustCompile(`^[a-z0-9_-]{0,32}$`)

func (o *thinkingOptions) validate() error {
	o.ReasoningEffort = strings.ToLower(strings.TrimSpace(o.ReasoningEffort))
	if !reasoningEffortPattern.MatchString(o.ReasoningEffort) {
		return errf(http.StatusBadRequest, "思考強度只能使用英數字、底線與連字號，最多 32 個字元")
	}
	if o.Thinking != "" && o.Thinking != "on" && o.Thinking != "off" {
		return errf(http.StatusBadRequest, "思考開關只能是 on 或 off")
	}
	return nil
}

// apply adds the options that are set to a chat completion request, with the effort in the
// endpoint's format.
func (o thinkingOptions) apply(body map[string]any, effortFormat string) {
	if o.ReasoningEffort != "" {
		if effortFormat == effortObject {
			body["reasoning"] = map[string]any{"effort": o.ReasoningEffort}
		} else {
			body["reasoning_effort"] = o.ReasoningEffort
		}
	}
	if o.Thinking != "" {
		// Chat templates name the switch differently (Qwen, Gemma: enable_thinking; Granite,
		// DeepSeek-V3.1: thinking). A template reads the one it knows and ignores the other.
		on := o.Thinking == "on"
		body["chat_template_kwargs"] = map[string]any{"enable_thinking": on, "thinking": on}
	}
}

type Message struct {
	ID        int64           `json:"id"`
	TargetID  *int64          `json:"target_id"`
	Turn      int             `json:"turn"`
	Role      string          `json:"role"`
	Content   string          `json:"content"`
	Reasoning string          `json:"reasoning"`
	Images    []string        `json:"images"`
	Meta      json.RawMessage `json:"meta"`
	CreatedAt int64           `json:"created_at"`
	// Superseded marks an answer that was later regenerated. Only the newest answer per
	// (target, turn) is live; older ones are kept for history and statistics.
	Superseded bool `json:"superseded"`
}

type targetInput struct {
	EndpointID int64  `json:"endpoint_id"`
	Model      string `json:"model"`
	thinkingOptions
}

// loadConv returns a conversation the user can see (own or shared).
// With write=true the user must be the owner.
func (s *Server) loadConv(ctx context.Context, uid string, u *User, write bool) (*Conversation, error) {
	var c Conversation
	var params, toolIDs string
	err := s.db.QueryRowContext(ctx,
		`SELECT c.id, c.uid, c.owner_id, u.username, c.title, c.system_prompt, c.params, c.shared, c.updated_at, c.tool_ids
		 FROM conversations c JOIN users u ON u.id = c.owner_id WHERE c.uid = ?`, strings.ToUpper(uid),
	).Scan(&c.ID, &c.UID, &c.OwnerID, &c.Owner, &c.Title, &c.SystemPrompt, &params, &c.Shared, &c.UpdatedAt, &toolIDs)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && c.OwnerID != u.ID && !c.Shared) {
		return nil, errf(http.StatusNotFound, "找不到對話")
	}
	if err != nil {
		return nil, err
	}
	if write && c.OwnerID != u.ID {
		return nil, errf(http.StatusForbidden, "這是別人共用的對話，請先複製成自己的對話")
	}
	c.Params = json.RawMessage(params)
	if json.Unmarshal([]byte(toolIDs), &c.ToolIDs) != nil || c.ToolIDs == nil {
		c.ToolIDs = []int64{}
	}
	return &c, nil
}

func (s *Server) convFromPath(r *http.Request, u *User, write bool) (*Conversation, error) {
	return s.loadConv(r.Context(), r.PathValue("id"), u, write)
}

func (s *Server) loadTargets(ctx context.Context, convID int64, u *User) ([]Target, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT t.id, t.endpoint_id, COALESCE(e.name, ''), t.model, t.reasoning_effort, t.thinking,
		        e.id IS NOT NULL AND (e.shared = 1 OR e.owner_id = ?)
		 FROM targets t LEFT JOIN endpoints e ON e.id = t.endpoint_id
		 WHERE t.conversation_id = ? ORDER BY t.id`, u.ID, convID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Target{}
	for rows.Next() {
		var t Target
		if err := rows.Scan(&t.ID, &t.EndpointID, &t.EndpointName, &t.Model, &t.ReasoningEffort, &t.Thinking, &t.Usable); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Server) loadMessages(ctx context.Context, where string, args ...any) ([]Message, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT m.id, m.target_id, m.turn, m.role, m.content, m.reasoning, m.meta, m.created_at, m.superseded
		 FROM messages m WHERE `+where+` ORDER BY m.turn, m.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	index := map[int64]int{}
	for rows.Next() {
		var m Message
		var meta string
		if err := rows.Scan(&m.ID, &m.TargetID, &m.Turn, &m.Role, &m.Content, &m.Reasoning, &meta, &m.CreatedAt, &m.Superseded); err != nil {
			return nil, err
		}
		m.Meta = json.RawMessage(meta)
		m.Images = []string{}
		index[m.ID] = len(out)
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	imgs, err := s.db.QueryContext(ctx,
		`SELECT mi.message_id, mi.image_id FROM message_images mi JOIN messages m ON m.id = mi.message_id
		 WHERE `+where+` ORDER BY mi.message_id, mi.position`, args...)
	if err != nil {
		return nil, err
	}
	defer imgs.Close()
	for imgs.Next() {
		var mid int64
		var iid string
		if err := imgs.Scan(&mid, &iid); err != nil {
			return nil, err
		}
		if i, ok := index[mid]; ok {
			out[i].Images = append(out[i].Images, iid)
		}
	}
	return out, imgs.Err()
}

func (s *Server) listConversations(w http.ResponseWriter, r *http.Request, u *User) error {
	rows, err := s.db.QueryContext(r.Context(),
		`SELECT c.id, c.uid, c.owner_id, u.username, c.title, c.shared, c.updated_at,
		        COALESCE(k.pinned, 0), COALESCE(k.archived, 0), c.schedule_id IS NOT NULL
		 FROM conversations c JOIN users u ON u.id = c.owner_id
		 LEFT JOIN conversation_marks k ON k.conversation_id = c.id AND k.user_id = ?
		 WHERE c.owner_id = ? OR c.shared = 1 ORDER BY c.updated_at DESC`, u.ID, u.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	type item struct {
		ID        string `json:"id"`
		OwnerID   int64  `json:"owner_id"`
		Owner     string `json:"owner"`
		Title     string `json:"title"`
		Shared    bool   `json:"shared"`
		UpdatedAt int64  `json:"updated_at"`
		Running   bool   `json:"running"`   // an answer is being generated right now
		Pinned    bool   `json:"pinned"`    // by this user
		Archived  bool   `json:"archived"`  // by this user
		Scheduled bool   `json:"scheduled"` // produced by a run of a schedule
	}
	running := s.jobs.runningConversations()
	out := []item{}
	for rows.Next() {
		var it item
		var pk int64
		if err := rows.Scan(&pk, &it.ID, &it.OwnerID, &it.Owner, &it.Title, &it.Shared, &it.UpdatedAt, &it.Pinned, &it.Archived, &it.Scheduled); err != nil {
			return err
		}
		it.Running = running[pk]
		out = append(out, it)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (s *Server) writeConversation(w http.ResponseWriter, r *http.Request, u *User, uid string) error {
	c, err := s.loadConv(r.Context(), uid, u, false)
	if err != nil {
		return err
	}
	targets, err := s.loadTargets(r.Context(), c.ID, u)
	if err != nil {
		return err
	}
	msgs, err := s.loadMessages(r.Context(), `m.conversation_id = ?`, c.ID)
	if err != nil {
		return err
	}
	// running: answers still being generated; the client attaches to them to follow along.
	writeJSON(w, http.StatusOK, map[string]any{"conversation": c, "targets": targets, "messages": msgs,
		"running": s.jobs.running(c.ID)})
	return nil
}

func (s *Server) getConversation(w http.ResponseWriter, r *http.Request, u *User) error {
	return s.writeConversation(w, r, u, r.PathValue("id"))
}

func (s *Server) createConversation(w http.ResponseWriter, r *http.Request, u *User) error {
	var in struct {
		Targets []targetInput `json:"targets"`
		ToolIDs []int64       `json:"tool_ids"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	// Like targets, the tool list is a convenience default: drop what is no longer usable.
	toolIDs := []int64{}
	for _, id := range in.ToolIDs {
		if _, err := s.usableTool(r.Context(), id, u); err == nil && len(toolIDs) < maxToolsPerConv {
			toolIDs = append(toolIDs, id)
		}
	}
	toolJSON, _ := json.Marshal(toolIDs)
	if len(in.Targets) > 8 {
		in.Targets = in.Targets[:8]
	}
	// Silently skip targets whose endpoint is no longer usable; this list is only a convenience default.
	var usable []targetInput
	for _, t := range in.Targets {
		t.Model = strings.TrimSpace(t.Model)
		if _, err := s.usableEndpoint(r.Context(), t.EndpointID, u); err == nil && t.Model != "" && t.validate() == nil {
			usable = append(usable, t)
		}
	}
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := nowMs()
	uid := newULID(now)
	res, err := tx.ExecContext(r.Context(),
		`INSERT INTO conversations(uid, owner_id, title, tool_ids, created_at, updated_at) VALUES(?,?,?,?,?,?)`,
		uid, u.ID, defaultTitle, string(toolJSON), now, now)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	for _, t := range usable {
		if _, err := tx.ExecContext(r.Context(),
			`INSERT INTO targets(conversation_id, endpoint_id, model, reasoning_effort, thinking) VALUES(?,?,?,?,?)`,
			id, t.EndpointID, t.Model, t.ReasoningEffort, t.Thinking); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return s.writeConversation(w, r, u, uid)
}

func (s *Server) updateConversation(w http.ResponseWriter, r *http.Request, u *User) error {
	c, err := s.convFromPath(r, u, true)
	if err != nil {
		return err
	}
	var in struct {
		Title        *string          `json:"title"`
		SystemPrompt *string          `json:"system_prompt"`
		Params       *json.RawMessage `json:"params"`
		Shared       *bool            `json:"shared"`
		ToolIDs      *[]int64         `json:"tool_ids"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.Title != nil {
		if t := strings.TrimSpace(*in.Title); t != "" {
			c.Title = t
		}
	}
	if in.SystemPrompt != nil {
		c.SystemPrompt = *in.SystemPrompt
	}
	if in.Params != nil {
		var obj map[string]any
		if err := json.Unmarshal(*in.Params, &obj); err != nil || obj == nil {
			return errf(http.StatusBadRequest, "params 必須是 JSON 物件")
		}
		c.Params = *in.Params
	}
	if in.Shared != nil {
		c.Shared = *in.Shared
	}
	if in.ToolIDs != nil {
		if len(*in.ToolIDs) > maxToolsPerConv {
			return errf(http.StatusBadRequest, "一個對話最多 %d 個工具", maxToolsPerConv)
		}
		for _, id := range *in.ToolIDs {
			if _, err := s.usableTool(r.Context(), id, u); err != nil {
				return err
			}
		}
		c.ToolIDs = append([]int64{}, *in.ToolIDs...)
	}
	toolJSON, _ := json.Marshal(c.ToolIDs)
	if _, err := s.db.ExecContext(r.Context(),
		`UPDATE conversations SET title = ?, system_prompt = ?, params = ?, shared = ?, tool_ids = ? WHERE id = ?`,
		c.Title, c.SystemPrompt, string(c.Params), c.Shared, string(toolJSON), c.ID); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, c)
	return nil
}

// markConversation pins or archives a conversation for the calling user only.
func (s *Server) markConversation(w http.ResponseWriter, r *http.Request, u *User) error {
	c, err := s.convFromPath(r, u, false)
	if err != nil {
		return err
	}
	var in struct {
		Pinned   *bool `json:"pinned"`
		Archived *bool `json:"archived"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	var pinned, archived bool
	err = s.db.QueryRowContext(r.Context(),
		`SELECT pinned, archived FROM conversation_marks WHERE user_id = ? AND conversation_id = ?`, u.ID, c.ID).Scan(&pinned, &archived)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if in.Pinned != nil {
		pinned = *in.Pinned
	}
	if in.Archived != nil {
		archived = *in.Archived
	}
	if archived {
		pinned = false // an archived conversation is out of the way, not at the top
	}
	if _, err := s.db.ExecContext(r.Context(),
		`INSERT INTO conversation_marks(user_id, conversation_id, pinned, archived) VALUES(?,?,?,?)
		 ON CONFLICT(user_id, conversation_id) DO UPDATE SET pinned = excluded.pinned, archived = excluded.archived`,
		u.ID, c.ID, pinned, archived); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]bool{"pinned": pinned, "archived": archived})
	return nil
}

func (s *Server) deleteConversation(w http.ResponseWriter, r *http.Request, u *User) error {
	c, err := s.convFromPath(r, u, true)
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(r.Context(), `DELETE FROM conversations WHERE id = ?`, c.ID); err != nil {
		return err
	}
	s.gcImages()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	return nil
}

// forkConversation copies a visible conversation (own or shared) into a new private one owned by the caller.
// Images are referenced, not copied; gcImages only removes files no message points to.
func (s *Server) forkConversation(w http.ResponseWriter, r *http.Request, u *User) error {
	src, err := s.convFromPath(r, u, false)
	if err != nil {
		return err
	}
	ctx := r.Context()
	targets, err := s.loadTargets(ctx, src.ID, u)
	if err != nil {
		return err
	}
	msgs, err := s.loadMessages(ctx, `m.conversation_id = ?`, src.ID)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := nowMs()
	newUID := newULID(now)
	toolJSON, _ := json.Marshal(src.ToolIDs)
	res, err := tx.ExecContext(ctx,
		`INSERT INTO conversations(uid, owner_id, title, system_prompt, params, tool_ids, created_at, updated_at) VALUES(?,?,?,?,?,?,?,?)`,
		newUID, u.ID, src.Title+"（複製）", src.SystemPrompt, string(src.Params), string(toolJSON), now, now)
	if err != nil {
		return err
	}
	newID, _ := res.LastInsertId()
	targetMap := map[int64]int64{}
	for _, t := range targets {
		res, err := tx.ExecContext(ctx,
			`INSERT INTO targets(conversation_id, endpoint_id, model, reasoning_effort, thinking) VALUES(?,?,?,?,?)`,
			newID, t.EndpointID, t.Model, t.ReasoningEffort, t.Thinking)
		if err != nil {
			return err
		}
		targetMap[t.ID], _ = res.LastInsertId()
	}
	for _, m := range msgs {
		var tid *int64
		if m.TargetID != nil {
			mapped, ok := targetMap[*m.TargetID]
			if !ok {
				continue
			}
			tid = &mapped
		}
		res, err := tx.ExecContext(ctx,
			`INSERT INTO messages(conversation_id, target_id, turn, role, content, reasoning, meta, created_at, superseded)
			 VALUES(?,?,?,?,?,?,?,?,?)`, newID, tid, m.Turn, m.Role, m.Content, m.Reasoning, string(m.Meta), m.CreatedAt, m.Superseded)
		if err != nil {
			return err
		}
		mid, _ := res.LastInsertId()
		for i, img := range m.Images {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO message_images(message_id, image_id, position) VALUES(?,?,?)`, mid, img, i); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return s.writeConversation(w, r, u, newUID)
}

func (s *Server) addTarget(w http.ResponseWriter, r *http.Request, u *User) error {
	c, err := s.convFromPath(r, u, true)
	if err != nil {
		return err
	}
	var in targetInput
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	in.Model = strings.TrimSpace(in.Model)
	if in.Model == "" {
		return errf(http.StatusBadRequest, "請選擇或輸入模型名稱")
	}
	if err := in.validate(); err != nil {
		return err
	}
	up, err := s.usableEndpoint(r.Context(), in.EndpointID, u)
	if err != nil {
		return err
	}
	var count int
	if err := s.db.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM targets WHERE conversation_id = ?`, c.ID).Scan(&count); err != nil {
		return err
	}
	if count >= 8 {
		return errf(http.StatusBadRequest, "一個對話最多 8 個模型")
	}
	res, err := s.db.ExecContext(r.Context(),
		`INSERT INTO targets(conversation_id, endpoint_id, model, reasoning_effort, thinking) VALUES(?,?,?,?,?)`,
		c.ID, in.EndpointID, in.Model, in.ReasoningEffort, in.Thinking)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	writeJSON(w, http.StatusOK, Target{ID: id, EndpointID: &in.EndpointID, EndpointName: up.Name, Model: in.Model, Usable: true,
		thinkingOptions: in.thinkingOptions})
	return nil
}

// updateTarget changes how hard a target's model should think. It applies to answers generated from now on.
func (s *Server) updateTarget(w http.ResponseWriter, r *http.Request, u *User) error {
	c, err := s.convFromPath(r, u, true)
	if err != nil {
		return err
	}
	tid, err := pathID(r, "tid")
	if err != nil {
		return err
	}
	var in thinkingOptions
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	res, err := s.db.ExecContext(r.Context(),
		`UPDATE targets SET reasoning_effort = ?, thinking = ? WHERE id = ? AND conversation_id = ?`,
		in.ReasoningEffort, in.Thinking, tid, c.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errf(http.StatusNotFound, "找不到這個模型欄位")
	}
	writeJSON(w, http.StatusOK, in)
	return nil
}

func (s *Server) deleteTarget(w http.ResponseWriter, r *http.Request, u *User) error {
	c, err := s.convFromPath(r, u, true)
	if err != nil {
		return err
	}
	tid, err := pathID(r, "tid")
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(r.Context(), `DELETE FROM targets WHERE id = ? AND conversation_id = ?`, tid, c.ID); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	return nil
}

// postMessage stores a new user message as the next turn. Answers are produced separately, per target, by generate.
func (s *Server) postMessage(w http.ResponseWriter, r *http.Request, u *User) error {
	c, err := s.convFromPath(r, u, true)
	if err != nil {
		return err
	}
	var in struct {
		Content string   `json:"content"`
		Images  []string `json:"images"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if strings.TrimSpace(in.Content) == "" && len(in.Images) == 0 {
		return errf(http.StatusBadRequest, "訊息不可為空")
	}
	if len(in.Images) > 8 {
		return errf(http.StatusBadRequest, "一則訊息最多 8 張圖片")
	}
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, img := range in.Images {
		var ok bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM images WHERE id = ?)`, img).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return errf(http.StatusBadRequest, "圖片不存在，請重新上傳")
		}
	}
	var turn int
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(turn), 0) + 1 FROM messages WHERE conversation_id = ?`, c.ID).Scan(&turn); err != nil {
		return err
	}
	now := nowMs()
	res, err := tx.ExecContext(ctx,
		`INSERT INTO messages(conversation_id, turn, role, content, created_at) VALUES(?,?,'user',?,?)`,
		c.ID, turn, in.Content, now)
	if err != nil {
		return err
	}
	mid, _ := res.LastInsertId()
	for i, img := range in.Images {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO message_images(message_id, image_id, position) VALUES(?,?,?)`, mid, img, i); err != nil {
			return err
		}
	}
	title := c.Title
	if title == defaultTitle {
		title = autoTitle(in.Content)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE conversations SET title = ?, updated_at = ? WHERE id = ?`, title, now, c.ID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	images := in.Images
	if images == nil {
		images = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"message": Message{ID: mid, Turn: turn, Role: "user", Content: in.Content, Images: images,
			Meta: json.RawMessage("{}"), CreatedAt: now},
		"title": title,
	})
	return nil
}

func autoTitle(content string) string {
	t := strings.Join(strings.Fields(content), " ")
	if t == "" {
		return "圖片對話"
	}
	if r := []rune(t); len(r) > 40 {
		t = string(r[:40]) + "…"
	}
	return t
}
