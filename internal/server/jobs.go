package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// A job is one answer being generated. It belongs to the server, not to the HTTP request that
// started it: the browser can close, lose its network, or reload, and the job keeps running and
// saves its answer. Any number of clients can watch a job; each gets a snapshot of what has been
// produced so far, then live events.

type jobKey struct {
	conv   int64
	target int64
	turn   int
}

// toolCall is one tool invocation made while answering, as shown in the UI and stored in the answer's meta.
type toolCall struct {
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	Query   string         `json:"query"`
	Status  string         `json:"status"` // running | done | error
	Results []searchResult `json:"results,omitempty"`
	Error   string         `json:"error,omitempty"`
	Ms      int64          `json:"ms,omitempty"`
}

// phase is one stretch of producing an answer: the model thinking, the model writing, or a tool
// running. Together, in order, they are the answer's timeline.
type phase struct {
	Kind    string `json:"kind"`              // reasoning | content | tool
	ToolID  string `json:"tool_id,omitempty"` // which toolCall, for a tool phase
	At      int64  `json:"at"`                // ms since the answer was started
	Ms      int64  `json:"ms"`                // how long it took; 0 while running
	Running bool   `json:"running,omitempty"`
}

type job struct {
	cancel context.CancelFunc
	start  time.Time

	mu        sync.Mutex
	content   strings.Builder
	reasoning strings.Builder
	tools     []toolCall
	phases    []phase
	subs      map[chan []byte]struct{}
	final     []byte        // the last event; set once the job has finished
	done      chan struct{} // closed once the job has finished and its answer is saved
}

func encodeEvent(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return b
}

// broadcast sends an event to every watcher. A watcher that cannot keep up is dropped;
// its connection ends and the client re-attaches from a fresh snapshot.
func (j *job) broadcast(ev []byte) {
	for ch := range j.subs {
		select {
		case ch <- ev:
		default:
			delete(j.subs, ch)
			close(ch)
		}
	}
}

func (j *job) delta(kind, text string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if kind == "reasoning" {
		j.reasoning.WriteString(text)
	} else {
		j.content.WriteString(text)
	}
	j.enterPhase(kind, "")
	j.broadcast(encodeEvent(map[string]string{"type": kind, "text": text}))
}

// enterPhase ends the phase in progress and, unless kind is "", starts the next one. More output
// of the kind already in progress changes nothing. The caller holds mu.
func (j *job) enterPhase(kind, toolID string) {
	at := time.Since(j.start).Milliseconds()
	if n := len(j.phases); n > 0 && j.phases[n-1].Running {
		p := &j.phases[n-1]
		if p.Kind == kind && p.ToolID == toolID {
			return
		}
		p.Running, p.Ms = false, at-p.At
	} else if kind == "" {
		return
	}
	if kind != "" {
		j.phases = append(j.phases, phase{Kind: kind, ToolID: toolID, At: at, Running: true})
	}
	j.broadcast(encodeEvent(map[string]any{"type": "timeline", "timeline": j.phases}))
}

// setPhase is enterPhase for callers that do not hold mu.
func (j *job) setPhase(kind, toolID string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.enterPhase(kind, toolID)
}

// setTool adds or updates a tool call (matched by id).
func (j *job) setTool(tc toolCall) {
	j.mu.Lock()
	defer j.mu.Unlock()
	found := false
	for i := range j.tools {
		if j.tools[i].ID == tc.ID {
			j.tools[i], found = tc, true
		}
	}
	if !found {
		j.tools = append(j.tools, tc)
	}
	j.broadcast(encodeEvent(map[string]any{"type": "tool", "call": tc}))
}

func (j *job) finish(ev any) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.final = encodeEvent(ev)
	j.broadcast(j.final)
	for ch := range j.subs {
		close(ch)
	}
	j.subs = nil
	close(j.done)
}

// subscribe returns the events that bring a new watcher up to date and, unless the job has
// already finished, a channel of the events that follow. The channel is closed when the job ends.
func (j *job) subscribe() (initial [][]byte, ch chan []byte) {
	j.mu.Lock()
	defer j.mu.Unlock()
	tools := j.tools
	if tools == nil {
		tools = []toolCall{}
	}
	phases := j.phases
	if phases == nil {
		phases = []phase{}
	}
	initial = append(initial, encodeEvent(map[string]any{
		"type": "snapshot", "content": j.content.String(), "reasoning": j.reasoning.String(), "tools": tools, "timeline": phases,
	}))
	if j.final != nil {
		return append(initial, j.final), nil
	}
	ch = make(chan []byte, 1024)
	j.subs[ch] = struct{}{}
	return initial, ch
}

func (j *job) unsubscribe(ch chan []byte) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if _, ok := j.subs[ch]; ok {
		delete(j.subs, ch)
		close(ch)
	}
}

// ---- registry ----

type jobRegistry struct {
	mu   sync.Mutex
	jobs map[jobKey]*job
	wg   sync.WaitGroup
}

// add registers a new job, or returns false if that answer is already being generated.
func (r *jobRegistry) add(key jobKey, j *job) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.jobs == nil {
		r.jobs = map[jobKey]*job{}
	}
	if _, running := r.jobs[key]; running {
		return false
	}
	r.jobs[key] = j
	r.wg.Add(1)
	return true
}

func (r *jobRegistry) get(key jobKey) *job {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.jobs[key]
}

func (r *jobRegistry) remove(key jobKey) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.jobs, key)
	r.wg.Done()
}

type runningCell struct {
	TargetID int64 `json:"target_id"`
	Turn     int   `json:"turn"`
}

// running lists the answers of a conversation that are being generated right now.
func (r *jobRegistry) running(conv int64) []runningCell {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []runningCell{}
	for k := range r.jobs {
		if k.conv == conv {
			out = append(out, runningCell{TargetID: k.target, Turn: k.turn})
		}
	}
	return out
}

// runningConversations is the set of conversations with an answer being generated.
func (r *jobRegistry) runningConversations() map[int64]bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[int64]bool{}
	for k := range r.jobs {
		out[k.conv] = true
	}
	return out
}

// Shutdown stops the scheduler and every running generation, and waits (up to ctx) for the partial
// answers to be saved.
func (s *Server) Shutdown(ctx context.Context) {
	s.sched.stop()
	s.jobs.mu.Lock()
	for _, j := range s.jobs.jobs {
		j.cancel()
	}
	s.jobs.mu.Unlock()
	done := make(chan struct{})
	go func() {
		s.jobs.wg.Wait()
		s.sched.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// ---- HTTP ----

// watchJob streams a job to one client as server-sent events until the job ends or the client leaves.
// Leaving does not affect the job.
func watchJob(w http.ResponseWriter, r *http.Request, j *job) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	write := func(ev []byte) {
		fmt.Fprintf(w, "data: %s\n\n", ev)
		if flusher != nil {
			flusher.Flush()
		}
	}
	initial, ch := j.subscribe()
	for _, ev := range initial {
		write(ev)
	}
	if ch == nil {
		return
	}
	defer j.unsubscribe(ch)
	// Comment lines keep proxies from closing a stream that is quiet while a model loads or a tool runs.
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return
			}
			write(ev)
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			if flusher != nil {
				flusher.Flush()
			}
		case <-r.Context().Done():
			return
		}
	}
}

func (s *Server) cellFromQuery(r *http.Request, c *Conversation) (jobKey, error) {
	var target int64
	var turn int
	if _, err := fmt.Sscan(r.URL.Query().Get("target_id"), &target); err != nil {
		return jobKey{}, errf(http.StatusBadRequest, "缺少 target_id")
	}
	if _, err := fmt.Sscan(r.URL.Query().Get("turn"), &turn); err != nil {
		return jobKey{}, errf(http.StatusBadRequest, "缺少 turn")
	}
	return jobKey{conv: c.ID, target: target, turn: turn}, nil
}

// attachGeneration lets anyone who can see the conversation watch an answer that is being generated.
// If it is no longer running the client gets a single "gone" event and should reload the conversation,
// where the finished answer now is.
func (s *Server) attachGeneration(w http.ResponseWriter, r *http.Request, u *User) error {
	c, err := s.convFromPath(r, u, false)
	if err != nil {
		return err
	}
	key, err := s.cellFromQuery(r, c)
	if err != nil {
		return err
	}
	j := s.jobs.get(key)
	if j == nil {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"type\":\"gone\"}\n\n")
		return nil
	}
	watchJob(w, r, j)
	return nil
}

// stopGeneration ends a running answer; what was produced so far is saved, marked as stopped.
func (s *Server) stopGeneration(w http.ResponseWriter, r *http.Request, u *User) error {
	c, err := s.convFromPath(r, u, true)
	if err != nil {
		return err
	}
	var in runningCell
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if j := s.jobs.get(jobKey{conv: c.ID, target: in.TargetID, turn: in.Turn}); j != nil {
		j.cancel()
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	return nil
}
