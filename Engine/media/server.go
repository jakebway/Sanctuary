package media

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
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
	SmallDir string `json:"smallDir"` // smaller copies for slow connections
	StateDir string `json:"stateDir"` // private: titles, captions, watch positions, network identity
	Password string `json:"password"`
	Secret   string `json:"secret"` // random, never leaves the phone
}

// Server answers the browser.
type Server struct {
	Library *Library
	Finder  *Finder
	Ear     Ear // nil if there's nothing to listen with

	gate     gate
	mux      *http.ServeMux
	stateDir string

	bytes    atomic.Int64
	watching sync.Map // visitor -> time.Time of the last media request

	pages      sync.Map   // path -> page, squeezed
	tracks     sync.Map   // file -> captions found inside it
	extracting sync.Mutex // held while pulling captions out of a movie

	matchMu      sync.Mutex
	timingMu     sync.Mutex
	contentsMu   sync.Mutex
	contentsKey  string
	contentsMade Contents
	keeping      sync.Mutex // captions files
	choicesMu    sync.Mutex
	playersMu    sync.Mutex
	voicesMu     sync.Mutex // held while listening, since once is work enough
	heard        struct {   // the last movie listened to
		key string
		v   voices
		err error
	}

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
	Players  int   `json:"players"` // browsers that were here in the last month
	Without  int   `json:"without"` // of those, how many can't play the lighter versions
}

func New(c Config) *Server {
	s := &Server{
		Library:   &Library{Config: c},
		Finder:    newFinder(),
		stateDir:  c.StateDir,
		mux:       http.NewServeMux(),
		positions: map[string]Position{},
	}
	s.gate.set(c.Secret, c.Password)
	tidyScratch(c.StateDir)
	readJSON(s.positionsFile(), &s.positions)
	if s.positions == nil {
		s.positions = map[string]Position{}
	}

	s.mux.HandleFunc("GET /", s.page)
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "sanctuary ok") })
	s.mux.HandleFunc("POST /api/login", s.login)
	s.mux.HandleFunc("POST /api/logout", s.logout)
	s.mux.HandleFunc("GET /api/library", s.members(s.library))
	s.mux.HandleFunc("POST /api/position/{id}", s.members(s.savePosition))
	s.mux.HandleFunc("POST /api/rename/{id}", s.members(s.rename))
	s.mux.HandleFunc("POST /api/art/{id}", s.members(s.addArt))
	s.mux.HandleFunc("POST /api/player", s.members(s.player))
	s.mux.HandleFunc("GET /api/choices", s.members(s.choices))
	s.mux.HandleFunc("POST /api/choices", s.members(s.choose))
	s.mux.HandleFunc("GET /api/captions/{id}", s.members(s.listCaptions))
	s.mux.HandleFunc("POST /api/captions/{id}", s.members(s.addCaption))
	s.mux.HandleFunc("DELETE /api/captions/{id}/{key}", s.members(s.deleteCaption))
	s.mux.HandleFunc("GET /api/online/{id}", s.members(s.onlineCaptions))
	s.mux.HandleFunc("POST /api/online/{id}/{online}", s.members(s.attach))
	s.mux.HandleFunc("POST /api/sync/{id}/{key}", s.members(s.sync))
	s.mux.HandleFunc("DELETE /api/sync/{id}/{key}", s.members(s.unsync))
	s.mux.HandleFunc("GET /api/titles", s.members(s.searchTitles))
	s.mux.HandleFunc("POST /api/match/{id}", s.members(s.setMatch))
	s.mux.HandleFunc("GET /captions/{id}/{key}", s.members(s.getCaption))
	s.mux.HandleFunc("GET /api/contents/{id}", s.members(s.contents))
	s.mux.HandleFunc("GET /media/{id}", s.members(s.file))
	s.mux.HandleFunc("GET /art/{id}", s.members(s.art))
	return s
}

type page struct {
	data, small []byte
	kind, tag   string
}

// page serves the site's own files. They're compressed and remembered by browsers, because a phone's upload is slow.
func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" {
		name = "index.html"
	}
	v, ok := s.pages.Load(name)
	if !ok {
		data, err := webFiles.ReadFile("web/" + name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		sum := sha256.Sum256(data)
		p := page{data: data, kind: mime.TypeByExtension(filepath.Ext(name)), tag: fmt.Sprintf(`"%x"`, sum[:8])}
		switch filepath.Ext(name) { // don't depend on what the phone thinks these are
		case ".js":
			p.kind = "text/javascript; charset=utf-8"
		case ".css":
			p.kind = "text/css; charset=utf-8"
		case ".html":
			p.kind = "text/html; charset=utf-8"
		case ".woff2":
			p.kind = "font/woff2"
		}
		var squeezed bytes.Buffer
		z, _ := gzip.NewWriterLevel(&squeezed, gzip.BestCompression)
		z.Write(data)
		z.Close()
		if squeezed.Len() < len(data)*9/10 {
			p.small = squeezed.Bytes()
		}
		v, _ = s.pages.LoadOrStore(name, p)
	}
	p := v.(page)
	h := w.Header()
	h.Set("Content-Type", p.kind)
	h.Set("ETag", p.tag)
	h.Set("Vary", "Accept-Encoding")
	if strings.HasPrefix(name, "fonts/") || strings.HasPrefix(name, "player/") && name != "player/player.js" {
		h.Set("Cache-Control", "public, max-age=31536000, immutable") // their names change whenever they do
	}
	if r.Header.Get("If-None-Match") == p.tag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	body := p.data
	if p.small != nil && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		h.Set("Content-Encoding", "gzip")
		body = p.small
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.Write(body)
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
	st.Players, st.Without = s.CountPlayers()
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
		if !isOwner(r) && !s.gate.allows(r) {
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
	name := it.Title + "." + it.Ext
	if r.URL.Query().Get("v") == "small" && it.Small > 0 {
		path, it.Ext = s.Library.SmallFile(it.ID), "mp4"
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
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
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
	http.ServeFile(w, r, s.Library.ArtFile(it.ID))
}

// addArt keeps a picture the browser took while playing a video the iPhone can't look inside (such as MKV).
func (s *Server) addArt(w http.ResponseWriter, r *http.Request) {
	it, _, ok := s.Library.find(r.PathValue("id"))
	if !ok || it.Art {
		http.Error(w, "No picture needed", http.StatusConflict)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil || !bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}) {
		http.Error(w, "Bad picture", http.StatusBadRequest)
		return
	}
	if writeFile(s.Library.ArtFile(it.ID), data) != nil {
		http.Error(w, "The iPhone couldn't save it.", http.StatusInternalServerError)
		return
	}
	s.Library.Refresh()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) rename(w http.ResponseWriter, r *http.Request) {
	var in struct{ Title string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	if err := s.Library.Rename(r.PathValue("id"), in.Title); err != nil {
		http.Error(w, "The iPhone couldn't rename it.", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) positionsFile() string { return filepath.Join(s.stateDir, "positions.json") }

func (s *Server) savePosition(w http.ResponseWriter, r *http.Request) {
	var p Position
	id := r.PathValue("id")
	if _, _, ok := s.Library.find(id); !ok || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&p) != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	if !isOwner(r) {
		s.watching.Store(visitorOf(r), time.Now())
	}
	p.When = time.Now().Unix()
	s.posMu.Lock()
	defer s.posMu.Unlock()
	if p.At < 10 || (p.Duration > 0 && p.At > p.Duration*0.95) {
		delete(s.positions, id) // barely started, or finished
	} else {
		s.positions[id] = p
	}
	if data, err := json.Marshal(s.positions); err == nil {
		writeFile(s.positionsFile(), data)
	}
	w.WriteHeader(http.StatusNoContent)
}
