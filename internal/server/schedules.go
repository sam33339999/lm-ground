package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // schedules name IANA time zones; the container image has no zoneinfo of its own

	"github.com/robfig/cron/v3"
)

// A schedule sends a fixed prompt to chosen models at the times a cron expression gives. Every run
// is an ordinary conversation owned by the schedule's owner, answered through the same jobs as a
// chat (see startGeneration), so it can be read, continued and measured like any other.
//
// Schedules are private to their owner. A run may use only the tools its schedule lists, and only
// the endpoints and tools its owner can still use when it starts.

const (
	maxSchedulesPerUser = 50
	// minScheduleInterval keeps a mistyped (or mistranslated) expression from hammering an endpoint.
	minScheduleInterval = 5 * time.Minute
	// missedGrace is how late a run may start. Anything older was missed (the server was down) and
	// is skipped, so a restart never fires a backlog. It is below minScheduleInterval on purpose.
	missedGrace       = 4 * time.Minute
	schedulerTick     = 20 * time.Second
	scheduleRunsShown = 30
	previewRuns       = 5
)

// scheduleTarget is one model a schedule asks, with what the reader needs to show it.
type scheduleTarget struct {
	targetInput
	EndpointName string `json:"endpoint_name"`
	Usable       bool   `json:"usable"` // false if the endpoint is gone or no longer shared with the owner
}

type Schedule struct {
	ID           int64            `json:"id"`
	OwnerID      int64            `json:"owner_id"`
	Name         string           `json:"name"`
	Cron         string           `json:"cron"`
	Timezone     string           `json:"timezone"`
	Prompt       string           `json:"prompt"`
	SystemPrompt string           `json:"system_prompt"`
	Targets      []scheduleTarget `json:"targets"`
	ToolIDs      []int64          `json:"tool_ids"`
	Enabled      bool             `json:"enabled"`
	NextRunAt    *int64           `json:"next_run_at"` // null while disabled
	LastRunAt    *int64           `json:"last_run_at"`
	LastError    string           `json:"last_error"`
	Running      bool             `json:"running"`
	UpdatedAt    int64            `json:"updated_at"`
}

// scheduleRun is one past run: the conversation it produced and how it went.
type scheduleRun struct {
	ID        string `json:"id"` // the conversation's public id
	Title     string `json:"title"`
	CreatedAt int64  `json:"created_at"`
	Running   bool   `json:"running"`
	Answers   int    `json:"answers"`
	Errors    int    `json:"errors"`
}

// ---- cron ----

// parseCron reads a standard 5-field expression (or a descriptor such as @daily) and the time zone
// it is meant in. The returned expression has its whitespace normalised.
func parseCron(expr, tz string) (string, cron.Schedule, *time.Location, error) {
	expr = strings.Join(strings.Fields(expr), " ")
	if expr == "" {
		return "", nil, nil, errf(http.StatusBadRequest, "請輸入 cron 表達式")
	}
	// The zone is its own field, and "@every" counts from whenever it is asked rather than naming times.
	if strings.Contains(expr, "TZ=") || strings.HasPrefix(expr, "@every") {
		return "", nil, nil, errf(http.StatusBadRequest, "請使用 5 個欄位的 cron 表達式（分 時 日 月 星期），時區請另外選擇")
	}
	tz = strings.TrimSpace(tz)
	if tz == "" || tz == "Local" {
		return "", nil, nil, errf(http.StatusBadRequest, "請選擇時區")
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return "", nil, nil, errf(http.StatusBadRequest, "不認得的時區「%s」，請使用像 Asia/Taipei 的名稱", tz)
	}
	sched, err := cron.ParseStandard(expr)
	if err != nil {
		return "", nil, nil, errf(http.StatusBadRequest, "無效的 cron 表達式：%v", err)
	}
	return expr, sched, loc, nil
}

// nextRuns lists up to n run times after from. It is shorter when the expression runs out
// (one that names a date that never comes has none).
func nextRuns(sched cron.Schedule, loc *time.Location, from time.Time, n int) []time.Time {
	out := make([]time.Time, 0, n)
	t := from.In(loc)
	for len(out) < n {
		if t = sched.Next(t); t.IsZero() {
			break
		}
		out = append(out, t)
	}
	return out
}

// checkCron is parseCron plus the rules a schedule must meet: it runs at some point, and never
// more often than minScheduleInterval.
func checkCron(expr, tz string, now time.Time) (string, cron.Schedule, *time.Location, error) {
	expr, sched, loc, err := parseCron(expr, tz)
	if err != nil {
		return "", nil, nil, err
	}
	runs := nextRuns(sched, loc, now, 60)
	if len(runs) == 0 {
		return "", nil, nil, errf(http.StatusBadRequest, "這個 cron 表達式永遠不會執行")
	}
	for i := 1; i < len(runs); i++ {
		if runs[i].Sub(runs[i-1]) < minScheduleInterval {
			return "", nil, nil, errf(http.StatusBadRequest, "排程最短只能每 %d 分鐘執行一次", int(minScheduleInterval.Minutes()))
		}
	}
	return expr, sched, loc, nil
}

func millis(ts []time.Time) []int64 {
	out := make([]int64, len(ts))
	for i, t := range ts {
		out[i] = t.UnixMilli()
	}
	return out
}

const cronPrompt = `Convert the schedule description below into one standard 5-field cron expression (minute hour day-of-month month day-of-week).
Rules: the times are in the user's own time zone, do not convert them; no seconds field and no year field; if no time of day is given, use 09:00; it must not run more often than every 5 minutes. Reply with the cron expression only, on one line, with no explanation. If the description is not a repeating schedule, or one cron expression cannot express it, reply with the single word IMPOSSIBLE.`

var (
	errCronImpossible = errors.New("impossible")
	backticked        = regexp.MustCompile("`([^`\n]+)`")
)

// extractCron finds the cron expression in a model's reply. Models add thinking, code fences and
// remarks however firmly they are told not to, so every line and every back-ticked span is tried,
// last first, and the first that parses wins.
func extractCron(reply string) (string, error) {
	reply = thinkBlock.ReplaceAllString(reply, "")
	if i := strings.LastIndex(reply, "</think>"); i >= 0 { // opening tag missing or cut off
		reply = reply[i+len("</think>"):]
	}
	lines := strings.Split(reply, "\n")
	impossible := false
	for i := len(lines) - 1; i >= 0; i-- {
		candidates := []string{lines[i]}
		for _, m := range backticked.FindAllStringSubmatch(lines[i], -1) {
			candidates = append(candidates, m[1])
		}
		for _, c := range candidates {
			// Not "*" in the cutset: an expression may begin and end with one. Markdown bold is "**".
			c = strings.Trim(strings.TrimSpace(c), "`\"'。. ")
			c = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(c, "**"), "**"))
			if strings.EqualFold(c, "IMPOSSIBLE") {
				impossible = true
				continue
			}
			if c == "" || strings.HasPrefix(c, "@every") {
				continue
			}
			if _, err := cron.ParseStandard(c); err == nil {
				return strings.Join(strings.Fields(c), " "), nil
			}
		}
	}
	if impossible {
		return "", errCronImpossible
	}
	return "", fmt.Errorf("模型沒有回傳可用的 cron 表達式：%s", snippet([]byte(strings.TrimSpace(reply)), 200))
}

// ---- storage ----

const scheduleCols = `id, owner_id, name, cron, timezone, prompt, system_prompt, targets, tool_ids, enabled, next_run_at, last_run_at, last_error, updated_at`

func scanSchedule(sc interface{ Scan(...any) error }) (*Schedule, error) {
	var (
		out            Schedule
		targets, tools string
		next, last     sql.NullInt64
		inputs         []targetInput
	)
	if err := sc.Scan(&out.ID, &out.OwnerID, &out.Name, &out.Cron, &out.Timezone, &out.Prompt, &out.SystemPrompt,
		&targets, &tools, &out.Enabled, &next, &last, &out.LastError, &out.UpdatedAt); err != nil {
		return nil, err
	}
	if next.Valid {
		out.NextRunAt = &next.Int64
	}
	if last.Valid {
		out.LastRunAt = &last.Int64
	}
	_ = json.Unmarshal([]byte(targets), &inputs)
	out.Targets = make([]scheduleTarget, len(inputs))
	for i, in := range inputs {
		out.Targets[i] = scheduleTarget{targetInput: in}
	}
	if json.Unmarshal([]byte(tools), &out.ToolIDs) != nil || out.ToolIDs == nil {
		out.ToolIDs = []int64{}
	}
	return &out, nil
}

// describe fills in what only makes sense at read time: whether it is running, and which of its
// endpoints the owner can still use.
func (s *Server) describe(ctx context.Context, sc *Schedule) error {
	sc.Running = s.sched.isRunning(sc.ID)
	for i := range sc.Targets {
		t := &sc.Targets[i]
		err := s.db.QueryRowContext(ctx,
			`SELECT name FROM endpoints WHERE id = ? AND (shared = 1 OR owner_id = ?)`, t.EndpointID, sc.OwnerID).Scan(&t.EndpointName)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		t.Usable = err == nil
	}
	return nil
}

// ownSchedule returns the schedule named in the path if it belongs to the caller.
func (s *Server) ownSchedule(r *http.Request, u *User) (*Schedule, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	sc, err := scanSchedule(s.db.QueryRowContext(r.Context(),
		`SELECT `+scheduleCols+` FROM schedules WHERE id = ? AND owner_id = ?`, id, u.ID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errf(http.StatusNotFound, "找不到排程")
	}
	return sc, err
}

type scheduleInput struct {
	Name         string        `json:"name"`
	Cron         string        `json:"cron"`
	Timezone     string        `json:"timezone"`
	Prompt       string        `json:"prompt"`
	SystemPrompt string        `json:"system_prompt"`
	Targets      []targetInput `json:"targets"`
	ToolIDs      []int64       `json:"tool_ids"`
	Enabled      bool          `json:"enabled"`
}

// validate checks the input as the given user and returns when it would next run.
// Unlike a conversation's defaults, nothing is silently dropped: a schedule runs unattended, so
// what was saved should be exactly what was asked for.
func (s *Server) validateSchedule(ctx context.Context, in *scheduleInput, u *User) (next time.Time, err error) {
	if strings.TrimSpace(in.Prompt) == "" {
		return next, errf(http.StatusBadRequest, "請輸入要執行的提示詞")
	}
	if in.Name = strings.TrimSpace(in.Name); in.Name == "" {
		in.Name = autoTitle(in.Prompt)
	}
	if len([]rune(in.Name)) > 100 {
		return next, errf(http.StatusBadRequest, "名稱最多 100 個字")
	}
	now := time.Now()
	expr, sched, loc, err := checkCron(in.Cron, in.Timezone, now)
	if err != nil {
		return next, err
	}
	in.Cron, in.Timezone = expr, loc.String()
	if len(in.Targets) == 0 {
		return next, errf(http.StatusBadRequest, "請至少選擇一個模型")
	}
	if len(in.Targets) > 8 {
		return next, errf(http.StatusBadRequest, "一個排程最多 8 個模型")
	}
	for i := range in.Targets {
		t := &in.Targets[i]
		if t.Model = strings.TrimSpace(t.Model); t.Model == "" {
			return next, errf(http.StatusBadRequest, "請選擇或輸入模型名稱")
		}
		if err := t.validate(); err != nil {
			return next, err
		}
		if _, err := s.usableEndpoint(ctx, t.EndpointID, u); err != nil {
			return next, err
		}
	}
	if len(in.ToolIDs) > maxToolsPerConv {
		return next, errf(http.StatusBadRequest, "一個排程最多 %d 個工具", maxToolsPerConv)
	}
	if in.ToolIDs == nil {
		in.ToolIDs = []int64{}
	}
	for _, id := range in.ToolIDs {
		if _, err := s.usableTool(ctx, id, u); err != nil {
			return next, err
		}
	}
	return sched.Next(now.In(loc)), nil
}

// ---- HTTP ----

func (s *Server) listSchedules(w http.ResponseWriter, r *http.Request, u *User) error {
	rows, err := s.db.QueryContext(r.Context(),
		`SELECT `+scheduleCols+` FROM schedules WHERE owner_id = ? ORDER BY name COLLATE NOCASE, id`, u.ID)
	if err != nil {
		return err
	}
	out := []*Schedule{}
	for rows.Next() {
		sc, err := scanSchedule(rows)
		if err != nil {
			rows.Close()
			return err
		}
		out = append(out, sc)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, sc := range out {
		if err := s.describe(r.Context(), sc); err != nil {
			return err
		}
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

// writeSchedule sends a schedule with its most recent runs.
func (s *Server) writeSchedule(w http.ResponseWriter, r *http.Request, id, ownerID int64) error {
	ctx := r.Context()
	sc, err := scanSchedule(s.db.QueryRowContext(ctx, `SELECT `+scheduleCols+` FROM schedules WHERE id = ? AND owner_id = ?`, id, ownerID))
	if errors.Is(err, sql.ErrNoRows) {
		return errf(http.StatusNotFound, "找不到排程")
	}
	if err != nil {
		return err
	}
	if err := s.describe(ctx, sc); err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT c.id, c.uid, c.title, c.created_at,
		        (SELECT COUNT(*) FROM messages m WHERE m.conversation_id = c.id AND m.role = 'assistant' AND m.superseded = 0),
		        (SELECT COUNT(*) FROM messages m WHERE m.conversation_id = c.id AND m.role = 'assistant' AND m.superseded = 0
		           AND json_extract(m.meta, '$.error') IS NOT NULL)
		 FROM conversations c WHERE c.schedule_id = ? ORDER BY c.id DESC LIMIT ?`, sc.ID, scheduleRunsShown)
	if err != nil {
		return err
	}
	defer rows.Close()
	running := s.jobs.runningConversations()
	runs := []scheduleRun{}
	for rows.Next() {
		var run scheduleRun
		var pk int64
		if err := rows.Scan(&pk, &run.ID, &run.Title, &run.CreatedAt, &run.Answers, &run.Errors); err != nil {
			return err
		}
		run.Running = running[pk]
		runs = append(runs, run)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"schedule": sc, "runs": runs})
	return nil
}

func (s *Server) getSchedule(w http.ResponseWriter, r *http.Request, u *User) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return s.writeSchedule(w, r, id, u.ID)
}

func (s *Server) createSchedule(w http.ResponseWriter, r *http.Request, u *User) error {
	var in scheduleInput
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	next, err := s.validateSchedule(r.Context(), &in, u)
	if err != nil {
		return err
	}
	var count int
	if err := s.db.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM schedules WHERE owner_id = ?`, u.ID).Scan(&count); err != nil {
		return err
	}
	if count >= maxSchedulesPerUser {
		return errf(http.StatusBadRequest, "每個帳號最多 %d 個排程", maxSchedulesPerUser)
	}
	targets, _ := json.Marshal(in.Targets)
	tools, _ := json.Marshal(in.ToolIDs)
	var nextAt any
	if in.Enabled {
		nextAt = next.UnixMilli()
	}
	now := nowMs()
	res, err := s.db.ExecContext(r.Context(),
		`INSERT INTO schedules(owner_id, name, cron, timezone, prompt, system_prompt, targets, tool_ids, enabled, next_run_at, created_at, updated_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		u.ID, in.Name, in.Cron, in.Timezone, in.Prompt, in.SystemPrompt, string(targets), string(tools), in.Enabled, nextAt, now, now)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	return s.writeSchedule(w, r, id, u.ID)
}

func (s *Server) updateSchedule(w http.ResponseWriter, r *http.Request, u *User) error {
	sc, err := s.ownSchedule(r, u)
	if err != nil {
		return err
	}
	var in scheduleInput
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	next, err := s.validateSchedule(r.Context(), &in, u)
	if err != nil {
		return err
	}
	targets, _ := json.Marshal(in.Targets)
	tools, _ := json.Marshal(in.ToolIDs)
	var nextAt any
	if in.Enabled {
		nextAt = next.UnixMilli()
	}
	if _, err := s.db.ExecContext(r.Context(),
		`UPDATE schedules SET name = ?, cron = ?, timezone = ?, prompt = ?, system_prompt = ?, targets = ?, tool_ids = ?,
		        enabled = ?, next_run_at = ?, updated_at = ? WHERE id = ?`,
		in.Name, in.Cron, in.Timezone, in.Prompt, in.SystemPrompt, string(targets), string(tools), in.Enabled, nextAt, nowMs(), sc.ID); err != nil {
		return err
	}
	return s.writeSchedule(w, r, sc.ID, u.ID)
}

// deleteSchedule removes the schedule. The conversations its runs produced stay; a run in progress finishes.
func (s *Server) deleteSchedule(w http.ResponseWriter, r *http.Request, u *User) error {
	sc, err := s.ownSchedule(r, u)
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(r.Context(), `DELETE FROM schedules WHERE id = ?`, sc.ID); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	return nil
}

// previewSchedule checks a cron expression and says when it would run next, so it can be confirmed before saving.
func (s *Server) previewSchedule(w http.ResponseWriter, r *http.Request, _ *User) error {
	var in struct {
		Cron     string `json:"cron"`
		Timezone string `json:"timezone"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	now := time.Now()
	expr, sched, loc, err := checkCron(in.Cron, in.Timezone, now)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"cron": expr, "next_runs": millis(nextRuns(sched, loc, now, previewRuns))})
	return nil
}

// translateSchedule asks a model to turn a description in words ("每個工作日早上九點") into a cron
// expression. The answer is never trusted as is: it has to parse and pass the same checks as a
// typed one, and it comes back with its next run times for the user to confirm.
func (s *Server) translateSchedule(w http.ResponseWriter, r *http.Request, u *User) error {
	var in struct {
		Text       string `json:"text"`
		Timezone   string `json:"timezone"`
		EndpointID int64  `json:"endpoint_id"`
		Model      string `json:"model"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	in.Text, in.Model = strings.TrimSpace(in.Text), strings.TrimSpace(in.Model)
	if in.Text == "" {
		return errf(http.StatusBadRequest, "請用文字描述執行的時間")
	}
	if len([]rune(in.Text)) > 500 {
		return errf(http.StatusBadRequest, "描述最多 500 個字")
	}
	if in.Model == "" {
		return errf(http.StatusBadRequest, "請先為排程選擇模型，才能用它轉換時間描述")
	}
	up, err := s.usableEndpoint(r.Context(), in.EndpointID, u)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	reply, err := s.chatOnce(ctx, u, up, in.Model, "", []map[string]string{
		{"role": "system", "content": cronPrompt},
		{"role": "user", "content": in.Text},
	})
	if err != nil {
		return errf(http.StatusBadGateway, "%v", err)
	}
	expr, err := extractCron(reply)
	if errors.Is(err, errCronImpossible) {
		return errf(http.StatusUnprocessableEntity, "模型認為這段描述無法用一個 cron 表達式表示，請換個說法或直接輸入 cron")
	}
	if err != nil {
		return errf(http.StatusBadGateway, "%v", err)
	}
	now := time.Now()
	expr, sched, loc, err := checkCron(expr, in.Timezone, now)
	if err != nil {
		var ae *apiError
		if errors.As(err, &ae) {
			return errf(http.StatusUnprocessableEntity, "模型轉出的「%s」不能使用：%s", expr, ae.msg)
		}
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"cron": expr, "next_runs": millis(nextRuns(sched, loc, now, previewRuns))})
	return nil
}

// runScheduleNow starts a run right away, whether or not the schedule is enabled. It does not move the next scheduled run.
func (s *Server) runScheduleNow(w http.ResponseWriter, r *http.Request, u *User) error {
	sc, err := s.ownSchedule(r, u)
	if err != nil {
		return err
	}
	uid, err := s.startRun(r.Context(), sc)
	if errors.Is(err, errScheduleBusy) {
		return errf(http.StatusConflict, "這個排程的上一次執行還沒結束")
	}
	if err != nil {
		var ae *apiError
		if !errors.As(err, &ae) {
			return err
		}
		return errf(http.StatusBadRequest, "%s", ae.msg)
	}
	writeJSON(w, http.StatusOK, map[string]string{"conversation_id": uid})
	return nil
}

// ---- running ----

// scheduler starts the runs that are due and tracks the ones in progress.
type scheduler struct {
	cancel context.CancelFunc
	ctx    context.Context
	wg     sync.WaitGroup // runs in progress, and the loop itself

	mu      sync.Mutex
	running map[int64]bool // schedules with a run in progress
}

var errScheduleBusy = errors.New("schedule is already running")

func (sd *scheduler) isRunning(id int64) bool {
	sd.mu.Lock()
	defer sd.mu.Unlock()
	return sd.running[id]
}

// claim marks a schedule as running, or returns false if it already is.
func (sd *scheduler) claim(id int64) bool {
	sd.mu.Lock()
	defer sd.mu.Unlock()
	if sd.running[id] {
		return false
	}
	if sd.running == nil {
		sd.running = map[int64]bool{}
	}
	sd.running[id] = true
	return true
}

func (sd *scheduler) release(id int64) {
	sd.mu.Lock()
	defer sd.mu.Unlock()
	delete(sd.running, id)
}

func (sd *scheduler) stop() {
	if sd.cancel != nil {
		sd.cancel()
	}
}

func (s *Server) startScheduler() error {
	s.sched.ctx, s.sched.cancel = context.WithCancel(context.Background())
	s.sched.wg.Add(1)
	go func() {
		defer s.sched.wg.Done()
		tick := time.NewTicker(schedulerTick)
		defer tick.Stop()
		for {
			s.runDue(time.Now())
			select {
			case <-tick.C:
			case <-s.sched.ctx.Done():
				return
			}
		}
	}()
	return nil
}

// runDue starts every schedule whose time has come and moves each on to its next time.
func (s *Server) runDue(now time.Time) {
	ctx := s.sched.ctx
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+scheduleCols+` FROM schedules WHERE enabled = 1 AND next_run_at IS NOT NULL AND next_run_at <= ?`, now.UnixMilli())
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("scheduler: %v", err)
		}
		return
	}
	var due []*Schedule
	for rows.Next() {
		sc, err := scanSchedule(rows)
		if err != nil {
			log.Printf("scheduler: %v", err)
			continue
		}
		due = append(due, sc)
	}
	rows.Close()

	for _, sc := range due {
		if ctx.Err() != nil {
			return
		}
		// Move on first: whatever happens to this run, the schedule must not come due again at once.
		_, sched, loc, err := parseCron(sc.Cron, sc.Timezone)
		if err != nil {
			s.db.ExecContext(ctx, `UPDATE schedules SET next_run_at = NULL, enabled = 0, last_error = ? WHERE id = ?`,
				"排程已停用："+err.Error(), sc.ID)
			continue
		}
		var nextAt any
		if next := sched.Next(now.In(loc)); !next.IsZero() {
			nextAt = next.UnixMilli()
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE schedules SET next_run_at = ? WHERE id = ?`, nextAt, sc.ID); err != nil {
			log.Printf("scheduler: schedule %d: %v", sc.ID, err)
			continue
		}
		if late := now.Sub(time.UnixMilli(*sc.NextRunAt)); late > missedGrace {
			log.Printf("scheduler: schedule %d (%s) missed its run by %s; skipped", sc.ID, sc.Name, late.Round(time.Second))
			continue
		}
		switch _, err := s.startRun(ctx, sc); {
		case errors.Is(err, errScheduleBusy):
			log.Printf("scheduler: schedule %d (%s) is still running; this run is skipped", sc.ID, sc.Name)
		case err != nil:
			var ae *apiError
			if !errors.As(err, &ae) {
				log.Printf("scheduler: schedule %d: %v", sc.ID, err)
			}
			s.db.ExecContext(ctx, `UPDATE schedules SET last_run_at = ?, last_error = ? WHERE id = ?`, now.UnixMilli(), truncateRunes(err.Error(), 500), sc.ID)
		}
	}
}

// startRun creates the conversation for one run of a schedule and starts an answer from each of
// its models, as the schedule's owner. It returns the conversation's public id once the answers
// are under way; how they went is recorded on the schedule when the last one finishes.
func (s *Server) startRun(ctx context.Context, sc *Schedule) (string, error) {
	if !s.sched.claim(sc.ID) {
		return "", errScheduleBusy
	}
	started := false
	defer func() {
		if !started {
			s.sched.release(sc.ID)
		}
	}()

	var owner User
	if err := s.db.QueryRowContext(ctx, `SELECT id, username, is_admin FROM users WHERE id = ?`, sc.OwnerID).
		Scan(&owner.ID, &owner.Username, &owner.IsAdmin); err != nil {
		return "", err
	}
	// What the owner could use when the schedule was saved may be gone by now. A run goes ahead
	// with whatever is left and says what was not.
	var targets []targetInput
	var problems []string
	for _, t := range sc.Targets {
		if _, err := s.usableEndpoint(ctx, t.EndpointID, &owner); err != nil {
			problems = append(problems, t.Model+"：端點已被刪除或不再共用")
			continue
		}
		targets = append(targets, t.targetInput)
	}
	if len(targets) == 0 {
		return "", errf(http.StatusBadRequest, "沒有可用的模型：排程使用的端點已被刪除或不再共用")
	}
	toolIDs := []int64{}
	for _, id := range sc.ToolIDs {
		if _, err := s.usableTool(ctx, id, &owner); err == nil {
			toolIDs = append(toolIDs, id)
		}
	}
	toolJSON, _ := json.Marshal(toolIDs)

	loc, err := time.LoadLocation(sc.Timezone)
	if err != nil {
		loc = time.UTC
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	now := time.Now()
	nowAt := now.UnixMilli()
	uid := newULID(nowAt)
	res, err := tx.ExecContext(ctx,
		`INSERT INTO conversations(uid, owner_id, title, system_prompt, tool_ids, schedule_id, created_at, updated_at) VALUES(?,?,?,?,?,?,?,?)`,
		uid, owner.ID, sc.Name+" · "+now.In(loc).Format("2006-01-02 15:04"), sc.SystemPrompt, string(toolJSON), sc.ID, nowAt, nowAt)
	if err != nil {
		return "", err
	}
	convID, _ := res.LastInsertId()
	targetIDs := make([]int64, len(targets))
	for i, t := range targets {
		res, err := tx.ExecContext(ctx,
			`INSERT INTO targets(conversation_id, endpoint_id, model, reasoning_effort, thinking) VALUES(?,?,?,?,?)`,
			convID, t.EndpointID, t.Model, t.ReasoningEffort, t.Thinking)
		if err != nil {
			return "", err
		}
		targetIDs[i], _ = res.LastInsertId()
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO messages(conversation_id, turn, role, content, created_at) VALUES(?,1,'user',?,?)`, convID, sc.Prompt, nowAt); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE schedules SET last_run_at = ?, last_error = '' WHERE id = ?`, nowAt, sc.ID); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}

	conv, err := s.loadConv(ctx, uid, &owner, true)
	if err != nil {
		return "", err
	}
	var jobs []*job
	for i, tid := range targetIDs {
		if s.sched.ctx != nil && s.sched.ctx.Err() != nil {
			break // shutting down: start nothing more
		}
		j, err := s.startGeneration(ctx, &owner, conv, tid, 1)
		if err != nil {
			problems = append(problems, targets[i].Model+"："+err.Error())
			continue
		}
		jobs = append(jobs, j)
	}

	started = true
	s.sched.wg.Add(1)
	go func() {
		defer s.sched.wg.Done()
		defer s.sched.release(sc.ID)
		for _, j := range jobs {
			<-j.done
		}
		s.finishRun(sc.ID, convID, len(jobs), problems)
	}()
	return uid, nil
}

// finishRun records how a run went: empty if every model answered, otherwise what went wrong for which.
func (s *Server) finishRun(scheduleID, convID int64, started int, problems []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rows, err := s.db.QueryContext(ctx,
		`SELECT COALESCE(json_extract(meta, '$.model'), ''), COALESCE(json_extract(meta, '$.error'), ''), COALESCE(json_extract(meta, '$.aborted'), 0)
		 FROM messages WHERE conversation_id = ? AND role = 'assistant' AND superseded = 0 ORDER BY id`, convID)
	if err != nil {
		log.Printf("scheduler: schedule %d: %v", scheduleID, err)
		return
	}
	saved := 0
	for rows.Next() {
		var model, errMsg string
		var aborted bool
		if err := rows.Scan(&model, &errMsg, &aborted); err != nil {
			continue
		}
		saved++
		if errMsg != "" {
			problems = append(problems, model+"："+errMsg)
		} else if aborted {
			problems = append(problems, model+"：已中止")
		}
	}
	rows.Close()
	if saved < started {
		problems = append(problems, fmt.Sprintf("%d 個回應沒有存下來", started-saved))
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE schedules SET last_error = ? WHERE id = ?`,
		truncateRunes(strings.Join(problems, "；"), 500), scheduleID); err != nil {
		log.Printf("scheduler: schedule %d: %v", scheduleID, err)
	}
}
