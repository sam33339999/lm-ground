package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
)

func TestULID(t *testing.T) {
	// Reference encoding of the timestamp part from the ULID spec example.
	if got := newULID(1469918176385)[:10]; got != "01ARYZ6S41" {
		t.Fatalf("timestamp part = %q, want 01ARYZ6S41", got)
	}
	a, b := newULID(1000), newULID(2000)
	if !validULID(a) || !validULID(b) || a >= b {
		t.Fatalf("bad ulids %q %q", a, b)
	}
	if newULID(1000) == a {
		t.Fatal("random part repeated")
	}
	if validULID("01ARYZ6S41TSV4RRFFQ69G5FAU") || validULID("short") {
		t.Fatal("accepted an invalid ulid")
	}
}

func TestCleanTitle(t *testing.T) {
	for in, want := range map[string]string{
		"<think>hmm\nlet me see</think>\n\n「甘特圖範例」。":           "甘特圖範例",
		"reasoning cut off</think>Title: \"Gantt chart demo\"": "Gantt chart demo",
		"## **排序演算法比較**\n\n說明…":                                "排序演算法比較",
		"<think>only thinking</think>":                         "",
	} {
		if got := cleanTitle(in); got != want {
			t.Errorf("cleanTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSecrets(t *testing.T) {
	a, _ := newSealer(make([]byte, 32))
	other := make([]byte, 32)
	other[0] = 1
	b, _ := newSealer(other)
	sealed := a.seal("sk-1234567890abcdefghijklmnop")
	if sealed == "" || sealed == a.seal("sk-1234567890abcdefghijklmnop") || !strings.HasPrefix(sealed, sealedPrefix) || strings.Contains(sealed, "1234567890") {
		t.Fatalf("bad sealed value %q", sealed)
	}
	if got, err := a.open(sealed); err != nil || got != "sk-1234567890abcdefghijklmnop" {
		t.Fatalf("open = %q, %v", got, err)
	}
	if _, err := b.open(sealed); err == nil {
		t.Fatal("opened with the wrong key")
	}
	if got, _ := a.open("legacy-plain"); got != "legacy-plain" {
		t.Fatal("legacy plaintext not passed through")
	}
	if a.seal("") != "" {
		t.Fatal("empty key must stay empty")
	}
	for in, want := range map[string]string{
		"":                              "",
		"short":                         "*****",
		"abcdefghijklmn":                "ab**********mn",
		"sk-1234567890abcdefghijklmnop": "sk-1*********************mnop",
	} {
		if got := maskKey(in); got != want {
			t.Errorf("maskKey(%q) = %q, want %q", in, got, want)
		}
	}
	if a.keyHint(sealed) != "sk-1*********************mnop" || b.keyHint(sealed) != undecryptable {
		t.Fatal("bad key hint")
	}
}

func TestRekeyAndAdmin(t *testing.T) {
	db, err := OpenDB(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	oldKey, newKey := PassphraseKey("old"), PassphraseKey("new")
	seal, _ := newSealer(oldKey)
	for _, name := range []string{"a", "b"} {
		if _, err := db.Exec(`INSERT INTO users(username, pw_hash, is_admin, created_at) VALUES(?, 'x', ?, 0)`, name, name == "a"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO endpoints(owner_id, name, base_url, api_key, created_at) VALUES(1, 'e', 'http://x', ?, 0)`, seal.seal("sk-secret")); err != nil {
		t.Fatal(err)
	}

	if _, err := Rekey(db, newKey, oldKey); err == nil {
		t.Fatal("rekey with the wrong old key succeeded")
	}
	if n, err := Rekey(db, oldKey, newKey); err != nil || n != 1 {
		t.Fatalf("rekey: n=%d err=%v", n, err)
	}
	var stored string
	db.QueryRow(`SELECT api_key FROM endpoints`).Scan(&stored)
	fresh, _ := newSealer(newKey)
	if got, err := fresh.open(stored); err != nil || got != "sk-secret" {
		t.Fatalf("after rekey: %q %v", got, err)
	}
	if keys, _ := StoredKeys(db, oldKey); len(keys) != 1 || keys[0].State != "broken" {
		t.Fatalf("old key should no longer open it: %+v", keys)
	}

	if err := SetAdmin(db, "a", false); err == nil {
		t.Fatal("demoted the only admin")
	}
	if err := SetAdmin(db, "b", true); err != nil {
		t.Fatal(err)
	}
	if err := SetAdmin(db, "a", false); err != nil {
		t.Fatal(err)
	}
	if err := ResetPassword(db, "nobody", "secret1"); err != ErrNoUser {
		t.Fatalf("want ErrNoUser, got %v", err)
	}
	if err := ResetPassword(db, "a", "secret1"); err != nil {
		t.Fatal(err)
	}
	var hash string
	db.QueryRow(`SELECT pw_hash FROM users WHERE username = 'a'`).Scan(&hash)
	if !checkPassword(hash, "secret1") {
		t.Fatal("new password does not verify")
	}
}

func TestThinkingOptions(t *testing.T) {
	body := func(o thinkingOptions, format ...string) string {
		g := &generation{model: "m", thinking: o, up: &upstream{EffortFormat: strings.Join(format, "")}, conv: &Conversation{Params: json.RawMessage(`{"temperature":0.5}`)}}
		payload, _, err := g.requestBody(false)
		if err != nil {
			t.Fatal(err)
		}
		return string(payload)
	}
	if got := body(thinkingOptions{}); strings.Contains(got, "reasoning_effort") || strings.Contains(got, "chat_template_kwargs") {
		t.Errorf("unset options were sent: %s", got)
	}
	got := body(thinkingOptions{ReasoningEffort: "high", Thinking: "off"})
	for _, want := range []string{`"reasoning_effort":"high"`, `"chat_template_kwargs":{"enable_thinking":false,"thinking":false}`, `"temperature":0.5`} {
		if !strings.Contains(got, want) {
			t.Errorf("request body lacks %s: %s", want, got)
		}
	}
	got = body(thinkingOptions{ReasoningEffort: "high"}, effortObject)
	if !strings.Contains(got, `"reasoning":{"effort":"high"}`) || strings.Contains(got, "reasoning_effort") {
		t.Errorf("object effort format: %s", got)
	}

	o := thinkingOptions{ReasoningEffort: " High ", Thinking: "on"}
	if err := o.validate(); err != nil || o.ReasoningEffort != "high" {
		t.Errorf("validate: %+v %v", o, err)
	}
	for _, bad := range []thinkingOptions{{ReasoningEffort: `a"b`}, {ReasoningEffort: strings.Repeat("a", 33)}, {Thinking: "maybe"}} {
		if bad.validate() == nil {
			t.Errorf("accepted %+v", bad)
		}
	}

	// A database from before these columns gains them on open.
	path := filepath.Join(t.TempDir(), "t.db")
	db, err := OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, col := range []string{"targets.reasoning_effort", "targets.thinking", "endpoints.effort_format"} {
		table, name, _ := strings.Cut(col, ".")
		if _, err := db.Exec(`ALTER TABLE ` + table + ` DROP COLUMN ` + name); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	if db, err = OpenDB(path); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`SELECT reasoning_effort, thinking FROM targets`); err != nil {
		t.Errorf("columns were not migrated: %v", err)
	}
	if _, err := db.Exec(`SELECT effort_format FROM endpoints`); err != nil {
		t.Errorf("column was not migrated: %v", err)
	}
}

func TestCron(t *testing.T) {
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC) // a Tuesday
	expr, sched, loc, err := checkCron("  0   9 * * 1-5 ", "Asia/Taipei", now)
	if err != nil || expr != "0 9 * * 1-5" {
		t.Fatalf("checkCron: %q %v", expr, err)
	}
	// 10:00 UTC is 18:00 in Taipei, so the next weekday 09:00 there is 01:00 UTC the day after.
	if got := nextRuns(sched, loc, now, 1)[0].UTC(); !got.Equal(time.Date(2026, 12, 9, 1, 0, 0, 0, time.UTC)) {
		t.Errorf("next run = %v", got)
	}
	for _, bad := range []struct{ expr, tz string }{
		{"* * * * *", "UTC"},             // every minute
		{"0,3 9 * * *", "UTC"},           // two runs three minutes apart
		{"@every 10m", "UTC"},            // not tied to the clock
		{"CRON_TZ=UTC 0 9 * * *", "UTC"}, // the zone is a separate field
		{"0 9 * *", "UTC"},               // four fields
		{"0 0 9 * * *", "UTC"},           // six fields
		{"0 9 30 2 *", "UTC"},            // 30 February never comes
		{"0 9 * * *", ""},                // no zone
		{"0 9 * * *", "Mars/Olympus"},    // unknown zone
	} {
		if _, _, _, err := checkCron(bad.expr, bad.tz, now); err == nil {
			t.Errorf("accepted %q in %q", bad.expr, bad.tz)
		}
	}
	if _, _, _, err := checkCron("*/5 * * * *", "UTC", now); err != nil {
		t.Errorf("every 5 minutes should be allowed: %v", err)
	}

	for in, want := range map[string]string{
		"0 9 * * 1-5": "0 9 * * 1-5",
		"<think>weekdays…\n0 0 * * *</think>\n`0 9 * * 1-5`": "0 9 * * 1-5",
		"The expression is `30 8 * * MON` (every Monday).":   "30 8 * * MON",
		"```\n*/15 * * * *\n```":                             "*/15 * * * *",
		"**0 9 * * ***":                                      "0 9 * * *",
		"@daily":                                             "@daily",
	} {
		if got, err := extractCron(in); err != nil || got != want {
			t.Errorf("extractCron(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := extractCron("IMPOSSIBLE"); !errors.Is(err, errCronImpossible) {
		t.Errorf("IMPOSSIBLE: %v", err)
	}
	if _, err := extractCron("I think that would be every morning."); err == nil || errors.Is(err, errCronImpossible) {
		t.Errorf("prose: %v", err)
	}
}

// A schedule that is due starts a conversation owned by its owner, answered by its model; one whose
// time passed long ago is skipped; and a schedule never runs twice at once.
func TestScheduleRun(t *testing.T) {
	release := make(chan struct{})
	var calls atomic.Int32
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body struct {
			Messages []map[string]any `json:"messages"`
			Tools    []any            `json:"tools"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		if len(body.Messages) != 2 || body.Messages[0]["content"] != "be brief" || body.Messages[1]["content"] != "say hi" || body.Tools != nil {
			t.Errorf("unexpected request: %+v", body)
		}
		<-release
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi there\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer llm.Close()

	dir := t.TempDir()
	db, err := OpenDB(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s, err := New(db, dir, fstest.MapFS{}, Config{SecretKey: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown(context.Background())
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO users(username, pw_hash, is_admin, created_at) VALUES('a', 'x', 1, 0)`)
	exec(`INSERT INTO endpoints(owner_id, name, base_url, created_at) VALUES(1, 'fake', ?, 0)`, llm.URL)
	now := time.Now()
	insert := func(name string, due time.Time) {
		exec(`INSERT INTO schedules(owner_id, name, cron, timezone, prompt, system_prompt, targets, enabled, next_run_at, created_at, updated_at)
		      VALUES(1, ?, '0 9 * * *', 'Asia/Taipei', 'say hi', 'be brief', '[{"endpoint_id":1,"model":"m1"}]', 1, ?, 0, 0)`, name, due.UnixMilli())
	}
	insert("due", now.Add(-time.Second))
	insert("missed", now.Add(-time.Hour))
	insert("later", now.Add(time.Hour))

	s.runDue(now)
	var convs, schedule int
	db.QueryRow(`SELECT COUNT(*), COALESCE(MAX(schedule_id), 0) FROM conversations`).Scan(&convs, &schedule)
	if convs != 1 || schedule != 1 {
		t.Fatalf("after runDue: %d conversations, schedule %d; want 1 from schedule 1", convs, schedule)
	}
	for id := 1; id <= 2; id++ { // both moved on to a time in the future, whether run or skipped
		var next int64
		db.QueryRow(`SELECT next_run_at FROM schedules WHERE id = ?`, id).Scan(&next)
		if next <= now.UnixMilli() {
			t.Errorf("schedule %d was not moved on: next_run_at = %d", id, next)
		}
	}
	if !s.sched.isRunning(1) || s.sched.isRunning(2) {
		t.Fatal("schedule 1 should be running and schedule 2 not")
	}
	sc, err := scanSchedule(db.QueryRow(`SELECT ` + scheduleCols + ` FROM schedules WHERE id = 1`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.startRun(context.Background(), sc); !errors.Is(err, errScheduleBusy) {
		t.Fatalf("second run while the first is going: %v", err)
	}

	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for s.sched.isRunning(1) {
		if time.Now().After(deadline) {
			t.Fatal("run did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
	var title, answer, lastError string
	var owner int64
	db.QueryRow(`SELECT c.title, c.owner_id, m.content FROM conversations c JOIN messages m ON m.conversation_id = c.id WHERE m.role = 'assistant'`).
		Scan(&title, &owner, &answer)
	db.QueryRow(`SELECT last_error FROM schedules WHERE id = 1`).Scan(&lastError)
	if answer != "hi there" || owner != 1 || !strings.HasPrefix(title, "due · ") || lastError != "" || calls.Load() != 1 {
		t.Errorf("answer=%q owner=%d title=%q last_error=%q calls=%d", answer, owner, title, lastError, calls.Load())
	}

	// An endpoint that has gone away is reported on the schedule instead of running.
	exec(`DELETE FROM endpoints`)
	exec(`UPDATE schedules SET next_run_at = ? WHERE id = 1`, now.UnixMilli())
	s.runDue(now)
	db.QueryRow(`SELECT last_error FROM schedules WHERE id = 1`).Scan(&lastError)
	if !strings.Contains(lastError, "沒有可用的模型") || calls.Load() != 1 {
		t.Errorf("last_error=%q calls=%d", lastError, calls.Load())
	}
}

// An answer's timeline is the phases it went through, in order: more output of the same kind
// extends a phase, anything else ends it, and a finished phase is never left running.
func TestJobPhases(t *testing.T) {
	j := &job{start: time.Now(), subs: map[chan []byte]struct{}{}}
	j.delta("reasoning", "a")
	j.delta("reasoning", "b")
	j.setPhase("", "")
	j.setPhase("", "") // nothing in progress: no change
	j.setPhase("tool", "call_1")
	j.setPhase("", "")
	j.delta("content", "c")

	var got []string
	for i, p := range j.phases {
		got = append(got, p.Kind+":"+p.ToolID)
		if last := i == len(j.phases)-1; p.Running != last {
			t.Errorf("phase %d (%s): running = %v", i, p.Kind, p.Running)
		}
		if i > 0 && p.At < j.phases[i-1].At+j.phases[i-1].Ms {
			t.Errorf("phase %d starts before the previous one ended", i)
		}
	}
	if want := "reasoning: tool:call_1 content:"; strings.Join(got, " ") != want {
		t.Errorf("phases = %q, want %q", strings.Join(got, " "), want)
	}
}
