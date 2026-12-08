// Package server implements the lm-ground HTTP API and serves the embedded frontend.
package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Config holds optional features, set from the environment (see .env.example).
type Config struct {
	// RequestLog records every request sent to an LLM server, with its full body and raw response,
	// for admins to inspect. It exposes all users' conversation content to admins, so it is opt-in.
	RequestLog bool
	// RequestLogDays is how long request log entries are kept.
	RequestLogDays int
	// SecretKey (32 bytes) encrypts the API keys stored for endpoints and tools; see LoadSecretKey.
	SecretKey []byte
}

type Server struct {
	db      *sql.DB
	dataDir string
	static  fs.FS
	cfg     Config
	client  *http.Client // for requests to LLM servers and tool providers
	jobs    jobRegistry  // answers being generated
	sched   scheduler    // runs schedules when they are due
	secrets *sealer      // encrypts stored API keys
}

func New(db *sql.DB, dataDir string, static fs.FS, cfg Config) (*Server, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = (&net.Dialer{Timeout: 10 * time.Second}).DialContext
	// Generous: a server may need to load the model before it sends headers.
	tr.ResponseHeaderTimeout = 10 * time.Minute
	secrets, err := newSealer(cfg.SecretKey)
	if err != nil {
		return nil, fmt.Errorf("secret key: %w", err)
	}
	s := &Server{db: db, dataDir: dataDir, static: static, cfg: cfg, client: &http.Client{Transport: tr}, secrets: secrets}
	if err := s.migrateSecrets(); err != nil {
		return nil, fmt.Errorf("encrypt stored API keys: %w", err)
	}
	s.gcImages()
	go s.pruneRequestLogs()
	if err := s.startScheduler(); err != nil {
		return nil, fmt.Errorf("scheduler: %w", err)
	}
	return s, nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", s.public(s.healthz))
	mux.HandleFunc("GET /api/bootstrap", s.public(s.bootstrap))
	mux.HandleFunc("POST /api/auth/register", s.public(s.register))
	mux.HandleFunc("POST /api/auth/login", s.public(s.login))
	mux.HandleFunc("POST /api/auth/logout", s.public(s.logout))
	mux.HandleFunc("POST /api/auth/password", s.authed(s.changePassword))

	mux.HandleFunc("GET /api/admin/users", s.admin(s.listUsers))
	mux.HandleFunc("POST /api/admin/users", s.admin(s.createUser))
	mux.HandleFunc("DELETE /api/admin/users/{id}", s.admin(s.deleteUser))
	mux.HandleFunc("PUT /api/admin/settings", s.admin(s.updateSettings))
	mux.HandleFunc("PUT /api/prefs", s.authed(s.updatePrefs))
	mux.HandleFunc("GET /api/admin/requests", s.admin(s.listRequestLogs))
	mux.HandleFunc("GET /api/admin/requests/{id}", s.admin(s.getRequestLog))

	mux.HandleFunc("GET /api/endpoints", s.authed(s.listEndpoints))
	mux.HandleFunc("POST /api/endpoints", s.authed(s.createEndpoint))
	mux.HandleFunc("PUT /api/endpoints/{id}", s.authed(s.updateEndpoint))
	mux.HandleFunc("DELETE /api/endpoints/{id}", s.authed(s.deleteEndpoint))
	mux.HandleFunc("GET /api/endpoints/{id}/models", s.authed(s.listModels))

	mux.HandleFunc("GET /api/souls", s.authed(s.listSouls))
	mux.HandleFunc("POST /api/souls", s.authed(s.createSoul))
	mux.HandleFunc("PUT /api/souls/{id}", s.authed(s.updateSoul))
	mux.HandleFunc("DELETE /api/souls/{id}", s.authed(s.deleteSoul))

	mux.HandleFunc("GET /api/prompts", s.authed(s.listPrompts))
	mux.HandleFunc("POST /api/prompts", s.authed(s.createPrompt))
	mux.HandleFunc("GET /api/prompts/{id}", s.authed(s.getPrompt))
	mux.HandleFunc("PUT /api/prompts/{id}", s.authed(s.updatePrompt))
	mux.HandleFunc("DELETE /api/prompts/{id}", s.authed(s.deletePrompt))
	mux.HandleFunc("DELETE /api/prompts/{id}/outputs/{oid}", s.authed(s.deletePromptOutput))

	mux.HandleFunc("GET /api/tools", s.authed(s.listTools))
	mux.HandleFunc("POST /api/tools", s.authed(s.createTool))
	mux.HandleFunc("PUT /api/tools/{id}", s.authed(s.updateTool))
	mux.HandleFunc("DELETE /api/tools/{id}", s.authed(s.deleteTool))
	mux.HandleFunc("POST /api/tools/{id}/test", s.authed(s.testTool))

	mux.HandleFunc("GET /api/conversations", s.authed(s.listConversations))
	mux.HandleFunc("POST /api/conversations", s.authed(s.createConversation))
	mux.HandleFunc("GET /api/conversations/{id}", s.authed(s.getConversation))
	mux.HandleFunc("PATCH /api/conversations/{id}", s.authed(s.updateConversation))
	mux.HandleFunc("DELETE /api/conversations/{id}", s.authed(s.deleteConversation))
	mux.HandleFunc("PUT /api/conversations/{id}/mark", s.authed(s.markConversation))
	mux.HandleFunc("POST /api/conversations/{id}/title", s.authed(s.autoTitleConversation))
	mux.HandleFunc("POST /api/conversations/{id}/fork", s.authed(s.forkConversation))
	mux.HandleFunc("POST /api/conversations/{id}/targets", s.authed(s.addTarget))
	mux.HandleFunc("PATCH /api/conversations/{id}/targets/{tid}", s.authed(s.updateTarget))
	mux.HandleFunc("DELETE /api/conversations/{id}/targets/{tid}", s.authed(s.deleteTarget))
	mux.HandleFunc("POST /api/conversations/{id}/messages", s.authed(s.postMessage))
	mux.HandleFunc("POST /api/conversations/{id}/generate", s.authed(s.generate))
	mux.HandleFunc("GET /api/conversations/{id}/generate", s.authed(s.attachGeneration))
	mux.HandleFunc("POST /api/conversations/{id}/generate/stop", s.authed(s.stopGeneration))

	mux.HandleFunc("GET /api/schedules", s.authed(s.listSchedules))
	mux.HandleFunc("POST /api/schedules", s.authed(s.createSchedule))
	mux.HandleFunc("POST /api/schedules/preview", s.authed(s.previewSchedule))
	mux.HandleFunc("POST /api/schedules/translate", s.authed(s.translateSchedule))
	mux.HandleFunc("GET /api/schedules/{id}", s.authed(s.getSchedule))
	mux.HandleFunc("PUT /api/schedules/{id}", s.authed(s.updateSchedule))
	mux.HandleFunc("DELETE /api/schedules/{id}", s.authed(s.deleteSchedule))
	mux.HandleFunc("POST /api/schedules/{id}/run", s.authed(s.runScheduleNow))

	mux.HandleFunc("GET /api/stats", s.authed(s.stats))

	mux.HandleFunc("POST /api/images", s.authed(s.uploadImage))
	mux.HandleFunc("GET /api/images/{id}", s.authed(s.getImage))

	mux.HandleFunc("/api/", s.public(func(http.ResponseWriter, *http.Request) error {
		return errf(http.StatusNotFound, "not found")
	}))
	mux.Handle("/", s.staticHandler())
	return mux
}

// staticHandler serves the embedded SPA, falling back to index.html for unknown paths.
func (s *Server) staticHandler() http.Handler {
	files := http.FileServerFS(s.static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p != "" {
			if _, err := fs.Stat(s.static, p); err != nil {
				r = r.Clone(r.Context())
				r.URL.Path = "/"
				p = ""
			}
		}
		if strings.HasPrefix(p, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}

// ---- handler plumbing ----

type apiError struct {
	code int
	msg  string
}

func (e *apiError) Error() string { return e.msg }

func errf(code int, format string, a ...any) error {
	return &apiError{code: code, msg: fmt.Sprintf(format, a...)}
}

type handler func(w http.ResponseWriter, r *http.Request, u *User) error

func (s *Server) public(h func(w http.ResponseWriter, r *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := h(w, r); err != nil {
			writeError(w, r, err)
		}
	}
}

func (s *Server) authed(h handler) http.HandlerFunc {
	return s.public(func(w http.ResponseWriter, r *http.Request) error {
		u, err := s.userFromRequest(r)
		if err != nil {
			return err
		}
		if u == nil {
			return errf(http.StatusUnauthorized, "請先登入")
		}
		return h(w, r, u)
	})
}

func (s *Server) admin(h handler) http.HandlerFunc {
	return s.authed(func(w http.ResponseWriter, r *http.Request, u *User) error {
		if !u.IsAdmin {
			return errf(http.StatusForbidden, "需要管理員權限")
		}
		return h(w, r, u)
	})
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	var ae *apiError
	if errors.As(err, &ae) {
		writeJSON(w, ae.code, map[string]string{"error": ae.msg})
		return
	}
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "內容過大"})
		return
	}
	log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "伺服器內部錯誤"})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("write json: %v", err)
	}
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return err
		}
		return errf(http.StatusBadRequest, "無效的 JSON")
	}
	return nil
}

func pathID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil {
		return 0, errf(http.StatusNotFound, "not found")
	}
	return id, nil
}
