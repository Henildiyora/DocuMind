package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/Henildiyora/DocuMind/internal/access"
	"github.com/Henildiyora/DocuMind/internal/chat"
	"github.com/Henildiyora/DocuMind/internal/retrieve"
	"github.com/Henildiyora/DocuMind/internal/store"
	"github.com/Henildiyora/DocuMind/internal/web"
)

const cookieName = "documind_session"

type Server struct {
	Chat       *chat.Service
	Retriever  *retrieve.Retriever
	DB         *store.DB
	Secret     []byte
	EvalToken  string
	limiters   sync.Map
	streams    chan struct{}
	dailyMu    sync.Mutex
	dailyDay   string
	dailyCount int
}

func NewServer(chatSvc *chat.Service, ret *retrieve.Retriever, db *store.DB) *Server {
	secret := os.Getenv("AUTH_HMAC_SECRET")
	if secret == "" {
		secret = "dev-only-change-me"
	}
	return &Server{
		Chat:      chatSvc,
		Retriever: ret,
		DB:        db,
		Secret:    []byte(secret),
		EvalToken: os.Getenv("EVAL_TOKEN"),
		streams:   make(chan struct{}, 8),
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("GET /readyz", s.readyz)
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("GET /api/me", s.me)
	mux.HandleFunc("POST /api/chat", s.chat)
	mux.HandleFunc("GET /api/chunks/{id}", s.chunk)
	mux.HandleFunc("POST /api/search", s.search)
	static, err := fs.Sub(web.Dist, "dist")
	if err == nil {
		mux.Handle("/", http.FileServer(http.FS(static)))
	}
	return s.limit(mux)
}

func (s *Server) healthz(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) }
func (s *Server) readyz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{"ok": true, "nvidia": s.Chat != nil && s.Chat.NVIDIA != nil, "db": s.DB != nil})
}
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Persona string `json:"persona"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "bad json", 400)
		return
	}
	u, ok := access.Personas[in.Persona]
	if !ok {
		http.Error(w, "unknown persona", 400)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: s.sign(u.ID), Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 86400})
	writeJSON(w, u)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	u, err := s.user(r)
	if err != nil {
		http.Error(w, "unauthorized", 401)
		return
	}
	writeJSON(w, u)
}

func (s *Server) chat(w http.ResponseWriter, r *http.Request) {
	u, err := s.user(r)
	if err != nil {
		http.Error(w, "unauthorized", 401)
		return
	}
	var in struct {
		Question string `json:"question"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "bad json", 400)
		return
	}
	in.Question = strings.TrimSpace(in.Question)
	if in.Question == "" || len(in.Question) > 500 {
		http.Error(w, "question must be 1..500 chars", 400)
		return
	}
	day := time.Now().UTC().Format("2006-01-02")
	s.dailyMu.Lock()
	if s.dailyDay != day {
		s.dailyDay, s.dailyCount = day, 0
	}
	okDay := s.dailyCount < 200
	if okDay {
		s.dailyCount++
	}
	s.dailyMu.Unlock()
	if !okDay {
		http.Error(w, "daily request cap reached", 429)
		return
	}
	select {
	case s.streams <- struct{}{}:
		defer func() { <-s.streams }()
	default:
		http.Error(w, "too many concurrent streams", 429)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	send := func(event string, v any) {
		b, _ := json.Marshal(v)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
		flusher.Flush()
	}
	err = s.Chat.Answer(r.Context(), u, in.Question,
		func(chunks []store.ChunkRow) error {
			type src struct {
				N      int      `json:"n"`
				ID     string   `json:"id"`
				Title  string   `json:"title"`
				Text   string   `json:"text"`
				Groups []string `json:"groups"`
			}
			out := make([]src, len(chunks))
			for i, c := range chunks {
				out[i] = src{N: i + 1, ID: c.ID, Title: c.DocTitle, Text: c.Text, Groups: c.Groups}
			}
			send("sources", out)
			return nil
		},
		func(tok string) error {
			send("token", map[string]string{"text": tok})
			return nil
		},
	)
	if err != nil {
		slog.Error("chat", "err", err)
		msg := "upstream error"
		if strings.Contains(err.Error(), "NVIDIA") || strings.Contains(err.Error(), "not configured") {
			msg = "NVIDIA API unavailable — set NVIDIA_API_KEY with Public API Endpoints"
		}
		send("error", map[string]string{"message": msg})
		return
	}
	send("done", map[string]bool{"ok": true})
}

func (s *Server) chunk(w http.ResponseWriter, r *http.Request) {
	u, err := s.user(r)
	if err != nil {
		http.Error(w, "unauthorized", 401)
		return
	}
	id := r.PathValue("id")
	row, err := s.DB.Get(r.Context(), id, u)
	if err != nil {
		http.Error(w, "not found", 404)
		return
	}
	writeJSON(w, row)
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	if s.EvalToken == "" || r.Header.Get("X-Eval-Token") != s.EvalToken {
		http.Error(w, "forbidden", 403)
		return
	}
	u, err := s.user(r)
	if err != nil {
		http.Error(w, "unauthorized", 401)
		return
	}
	var in struct {
		Question string `json:"question"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "bad json", 400)
		return
	}
	mode := retrieve.Mode(r.URL.Query().Get("mode"))
	if mode == "" {
		mode = retrieve.ModeHybridRerank
	}
	res, err := s.Retriever.Search(r.Context(), in.Question, u, mode)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	writeJSON(w, res)
}

func (s *Server) user(r *http.Request) (access.User, error) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return access.User{}, err
	}
	id, ok := s.verify(c.Value)
	if !ok {
		return access.User{}, fmt.Errorf("bad cookie")
	}
	u, ok := access.Personas[id]
	if !ok {
		return access.User{}, fmt.Errorf("unknown user")
	}
	return u, nil
}

func (s *Server) sign(id string) string {
	mac := hmac.New(sha256.New, s.Secret)
	_, _ = mac.Write([]byte(id))
	return id + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Server) verify(val string) (string, bool) {
	parts := strings.Split(val, ".")
	if len(parts) != 2 {
		return "", false
	}
	mac := hmac.New(sha256.New, s.Secret)
	_, _ = mac.Write([]byte(parts[0]))
	want := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(want), []byte(parts[1])) {
		return "", false
	}
	return parts[0], true
}

func (s *Server) limit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.EvalToken != "" && r.Header.Get("X-Eval-Token") == s.EvalToken {
			next.ServeHTTP(w, r)
			return
		}
		ip := r.RemoteAddr
		if i := strings.LastIndex(ip, ":"); i >= 0 {
			ip = ip[:i]
		}
		v, _ := s.limiters.LoadOrStore(ip, rate.NewLimiter(rate.Every(time.Second), 5))
		if !v.(*rate.Limiter).Allow() {
			http.Error(w, "rate limit", 429)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
