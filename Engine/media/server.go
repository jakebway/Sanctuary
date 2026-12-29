package media

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/json"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed web
var webFiles embed.FS

// Config is where things live on the phone.
type Config struct {
	MediaDir string `json:"mediaDir"` // the library
	ArtDir   string `json:"artDir"`   // cover pictures
	StateDir string `json:"stateDir"` // private: watch positions, network identity
	Password string `json:"password"`
	Secret   string `json:"secret"` // random, never leaves the phone
}

// Server answers the browser.
type Server struct {
	Library *Library

	gate     gate
	mux      *http.ServeMux
	stateDir string

	bytes    atomic.Int64
	watching sync.Map // visitor -> time.Time of the last media request

	posMu     sync.Mutex
	positions map[string]Position
}

// Position is how far into a video somebody got.
type Position struct {
	At       float64 `json:"at"`
	Duration float64 `json:"duration"`
	When     int64   `json:"when"`
}

// Stats is shown in the app.
type Stats struct {
	Bytes    int64 `json:"bytes"`
	Watching int   `json:"watching"`
}

func New(c Config) *Server {
	s := &Server{
		Library:   &Library{Root: c.MediaDir, ArtDir: c.ArtDir},
		stateDir:  c.StateDir,
		mux:       http.NewServeMux(),
		positions: map[string]Position{},
	}
	s.gate.set(c.Secret, c.Password)
	if data, err := os.ReadFile(s.positionsFile()); err == nil {
		json.Unmarshal(data, &s.positions)
		if s.positions == nil {
			s.positions = map[string]Position{}
		}
	}

	pages, _ := fs.Sub(webFiles, "web")
	s.mux.Handle("GET /", http.FileServerFS(pages))
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "sanctuary ok") })
	s.mux.HandleFunc("POST /api/login", s.login)
	s.mux.HandleFunc("POST /api/logout", s.logout)
	s.mux.HandleFunc("GET /api/library", s.members(s.library))
	s.mux.HandleFunc("POST /api/position/{id}", s.members(s.savePosition))
	s.mux.HandleFunc("GET /api/speed", s.members(s.speed))
	s.mux.HandleFunc("GET /media/{id}", s.members(s.file))
	s.mux.HandleFunc("GET /art/{id}", s.members(s.art))
	s.mux.HandleFunc("GET /subs/{id}", s.members(s.subs))
	return s
}

// SetPassword changes the password and signs everybody out.
func (s *Server) SetPassword(secret, password string) { s.gate.set(secret, password) }

func (s *Server) Stats() Stats {
	st := Stats{Bytes: s.bytes.Load()}
	s.watching.Range(func(k, v any) bool {
		if time.Since(v.(time.Time)) < 45*time.Second {
			st.Watching++
		} else {
			s.watching.Delete(k)
		}
		return true
	})
	return st
}

type visitorKey struct{}

// HTTPServer wraps the site with safe timeouts. visitor names whoever is behind a connection.
func (s *Server) HTTPServer(visitor func(net.Conn) string) *http.Server {
	return &http.Server{
		Handler:           s,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			return context.WithValue(ctx, visitorKey{}, visitor(c))
		},
	}
}

func visitorOf(r *http.Request) string {
	if v, _ := r.Context().Value(visitorKey{}).(string); v != "" {
		return v
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return host
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Cache-Control", "no-cache")
	h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; worker-src 'self' blob:; "+
		"media-src 'self' blob:; img-src 'self' data:; style-src 'self' 'unsafe-inline'; connect-src 'self' data: blob:; frame-ancestors 'none'; base-uri 'none'")
	s.mux.ServeHTTP(&counter{ResponseWriter: w, total: &s.bytes}, r)
}

// counter adds up what was sent. Unwrap lets Go's server keep its fast paths.
type counter struct {
	http.ResponseWriter
	total *atomic.Int64
}

func (c *counter) Write(p []byte) (int, error) {
	n, err := c.ResponseWriter.Write(p)
	c.total.Add(int64(n))
	return n, err
}
func (c *counter) Unwrap() http.ResponseWriter { return c.ResponseWriter }

func (s *Server) members(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.gate.allows(r) {
			http.Error(w, "Please sign in", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Password string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	ok, wait := s.gate.attempt(visitorOf(r), in.Password)
	switch {
	case wait:
		http.Error(w, "Too many tries. Wait 10 minutes, then try again.", http.StatusTooManyRequests)
	case !ok:
		http.Error(w, "That password isn't right.", http.StatusForbidden)
	default:
		http.SetCookie(w, s.gate.cookie(r.TLS != nil))
		reply(w, map[string]bool{"ok": true})
	}
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1, HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) library(w http.ResponseWriter, r *http.Request) {
	items := s.Library.Items()
	s.posMu.Lock()
	defer s.posMu.Unlock()
	reply(w, map[string]any{"items": items, "positions": s.positions})
}

func (s *Server) file(w http.ResponseWriter, r *http.Request) {
	it, path, ok := s.Library.find(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	s.watching.Store(visitorOf(r), time.Now())
	w.Header().Set("Content-Type", contentType(it.Ext))
	if r.URL.Query().Has("download") {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(path)}))
	}
	info, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	http.ServeContent(w, r, "", info.ModTime(), f) // answers the "give me bytes 5000-9000" requests that seeking needs
}

func contentType(ext string) string {
	switch ext {
	case "mp4", "m4v":
		return "video/mp4"
	case "mov":
		return "video/quicktime"
	case "mkv":
		return "video/x-matroska"
	case "webm":
		return "video/webm"
	case "ts", "m2ts", "mts":
		return "video/mp2t"
	case "mp3":
		return "audio/mpeg"
	case "m4a", "m4b":
		return "audio/mp4"
	case "aac":
		return "audio/aac"
	case "flac":
		return "audio/flac"
	case "wav":
		return "audio/wav"
	case "ogg", "opus":
		return "audio/ogg"
	}
	return "application/octet-stream"
}

func (s *Server) art(w http.ResponseWriter, r *http.Request) {
	it, _, ok := s.Library.find(r.PathValue("id"))
	if !ok || !it.Art {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeFile(w, r, filepath.Join(s.Library.ArtDir, it.ID+".jpg"))
}

var srtTime = regexp.MustCompile(`(\d{1,2}:\d{2}:\d{2}),(\d{3})`)

func (s *Server) subs(w http.ResponseWriter, r *http.Request) {
	path, ok := s.Library.subtitle(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) > 8<<20 {
		http.NotFound(w, r)
		return
	}
	text := strings.TrimPrefix(strings.ToValidUTF8(string(data), "?"), "\ufeff")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if !strings.HasPrefix(text, "WEBVTT") {
		text = "WEBVTT\n\n" + srtTime.ReplaceAllString(text, "$1.$2")
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	io.WriteString(w, text)
}

func (s *Server) positionsFile() string { return filepath.Join(s.stateDir, "positions.json") }

func (s *Server) savePosition(w http.ResponseWriter, r *http.Request) {
	var p Position
	id := r.PathValue("id")
	if _, _, ok := s.Library.find(id); !ok || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&p) != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	s.watching.Store(visitorOf(r), time.Now())
	p.When = time.Now().Unix()
	s.posMu.Lock()
	defer s.posMu.Unlock()
	if p.At < 10 || (p.Duration > 0 && p.At > p.Duration*0.95) {
		delete(s.positions, id) // barely started, or finished
	} else {
		s.positions[id] = p
	}
	if data, err := json.Marshal(s.positions); err == nil {
		tmp := s.positionsFile() + ".tmp"
		if os.WriteFile(tmp, data, 0o600) == nil {
			os.Rename(tmp, s.positionsFile())
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// speed sends random data so the page can time the connection.
func (s *Server) speed(w http.ResponseWriter, r *http.Request) {
	mb, _ := strconv.Atoi(r.URL.Query().Get("mb"))
	mb = min(max(mb, 1), 16)
	block := make([]byte, 256<<10)
	rand.Read(block)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(mb<<20))
	for range mb * 4 {
		if _, err := w.Write(block); err != nil {
			return
		}
	}
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }
