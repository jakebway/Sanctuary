package reel

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"
)

type track struct {
	name, codec, language, title string
	stream, channels             int
	copied, chosen               bool
	mu                           sync.Mutex
	lane                         unsafe.Pointer
	closed                       bool

	jobMu sync.Mutex
	jobs  map[int]*job
}

// job is one piece in the making. Apple's player gives up on a piece after about 4 seconds and asks again, so the work
// goes on without it, and the next request finds it done.
type job struct {
	head, piece []byte
	err         error
	done        chan struct{}
	stop        context.CancelFunc
	waiting     int
}

// justHead stands for a piece that's only made for its head.
const justHead = -1

// steady makes a piece that takes work, and keeps it until other ones are asked for.
func (f *film) steady(ctx context.Context, t *track, n int) (head, piece []byte, err error) {
	t.jobMu.Lock()
	j := t.jobs[n]
	if j != nil {
		select {
		case <-j.done:
			if j.err != nil {
				j = nil // another try
			}
		default:
		}
	}
	if j == nil {
		for k, old := range t.jobs {
			if old.waiting == 0 {
				old.stop()
				delete(t.jobs, k)
			}
		}
		if t.jobs == nil {
			t.jobs = map[int]*job{}
		}
		work, stop := context.WithCancel(f.ctx)
		j = &job{done: make(chan struct{}), stop: stop}
		t.jobs[n] = j
		go func(j *job) {
			defer stop()
			defer close(j.done)
			j.err = f.cut(work, t, n, func(h, p []byte) { j.head, j.piece = bytes.Clone(h), bytes.Clone(p) })
		}(j)
	}
	j.waiting++
	t.jobMu.Unlock()
	defer func() {
		t.jobMu.Lock()
		j.waiting--
		t.jobMu.Unlock()
	}()
	select {
	case <-j.done:
		return j.head, j.piece, j.err
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
}

// Text is one set of captions for the player's own menu. Read gives them in WebVTT when they're asked for.
type Text struct {
	Name, Language string
	Chosen         bool
	Apart          bool    // never picked by the player itself
	Shift          float64 // seconds to show them later
	Read           func() (string, error)
}

type film struct {
	texts          []Text
	path           string
	info           unsafe.Pointer
	length, fps    float64
	width, height  int
	transfer       int
	profile, level int
	dolby          bool
	picture        *track
	sounds         []*track
	starts         []float64       // where each piece starts
	ctx            context.Context // ends when the film is closed
	stop           context.CancelFunc
	headMu         sync.Mutex
	heads          map[string][]byte
}

// plan decides where the pieces start. A copied picture can only be cut at the marks.
func (f *film) plan(marks []float64) {
	f.starts = []float64{0}
	if f.picture != nil && f.picture.copied && len(marks) > 0 {
		f.starts[0] = marks[0]
		for _, m := range marks[1:] {
			if m >= f.starts[len(f.starts)-1]+5 && m < f.length {
				f.starts = append(f.starts, m)
			}
		}
		return
	}
	long := 4.0
	if f.picture != nil {
		long = 2 // takes work, so that there's something to see sooner
	}
	for at := long; at < f.length-1; at += long {
		f.starts = append(f.starts, at)
	}
}

func (f *film) end(n int) float64 {
	if n+1 < len(f.starts) {
		return f.starts[n+1]
	}
	return math.Max(f.length, f.starts[n]+0.1)
}

func (f *film) track(name string) *track {
	if f.picture != nil && f.picture.name == name {
		return f.picture
	}
	for _, t := range f.sounds {
		if t.name == name {
			return t
		}
	}
	return nil
}

func (f *film) index() string {
	var b strings.Builder
	b.WriteString("#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-INDEPENDENT-SEGMENTS\n")
	names := map[string]bool{}
	for _, t := range f.sounds {
		name := t.title
		if name == "" {
			name = languageName(t.language)
		}
		name = clean(name)
		if name == "" {
			name = "Sound"
		}
		for base, n := name, 2; names[name]; n++ {
			name = fmt.Sprintf("%s %d", base, n)
		}
		names[name] = true
		fmt.Fprintf(&b, "#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"a\",NAME=\"%s\"", name)
		if code := languageCode(t.language); code != "" {
			fmt.Fprintf(&b, ",LANGUAGE=\"%s\"", code)
		}
		yes := "NO"
		if t.chosen {
			yes = "YES"
		}
		fmt.Fprintf(&b, ",DEFAULT=%s,AUTOSELECT=YES,CHANNELS=\"%d\",URI=\"%s.m3u8\"\n", yes, t.channels, t.name)
	}
	for i, t := range f.texts {
		yes := "NO"
		if t.Chosen {
			yes = "YES"
		}
		fmt.Fprintf(&b, "#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID=\"s\",NAME=\"%s\"", clean(t.Name))
		if t.Language != "" {
			fmt.Fprintf(&b, ",LANGUAGE=\"%s\"", clean(t.Language))
		}
		auto := "YES"
		if t.Apart {
			auto = "NO"
		}
		fmt.Fprintf(&b, ",DEFAULT=%s,AUTOSELECT=%s,FORCED=NO,URI=\"s%d.m3u8\"\n", yes, auto, i)
	}
	fmt.Fprintf(&b, "#EXT-X-STREAM-INF:BANDWIDTH=20000000,RESOLUTION=%dx%d,FRAME-RATE=%.3f", f.width, f.height, f.fps)
	switch { // H.273: 16 is PQ, 18 is HLG
	case f.transfer == 16 || f.dolby:
		b.WriteString(",VIDEO-RANGE=PQ")
	case f.transfer == 18:
		b.WriteString(",VIDEO-RANGE=HLG")
	}
	if codecs := f.codecs(); codecs != "" {
		fmt.Fprintf(&b, ",CODECS=\"%s\"", codecs)
	}
	if len(f.sounds) > 0 {
		b.WriteString(",AUDIO=\"a\"")
	}
	if len(f.texts) > 0 {
		b.WriteString(",SUBTITLES=\"s\"")
	}
	b.WriteString("\nv.m3u8\n")
	return b.String()
}

func clean(name string) string {
	return strings.Map(func(r rune) rune {
		if r == '"' || r < ' ' {
			return -1
		}
		return r
	}, name)
}

// serveText answers for s0.m3u8, which is the list for the first captions, and s0.vtt, all of their words.
func (f *film) serveText(w http.ResponseWriter, path string) bool {
	name, kind, _ := strings.Cut(path, ".")
	number, ok := strings.CutPrefix(name, "s")
	n, err := strconv.Atoi(number)
	if !ok || err != nil || n < 0 || n >= len(f.texts) {
		return false
	}
	if kind == "m3u8" {
		long := f.end(len(f.starts)-1) - f.starts[0]
		fmt.Fprintf(w, "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:%d\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXTINF:%.5f,\ns%d.vtt\n#EXT-X-ENDLIST\n", int(math.Ceil(long)), long, n)
		return true
	}
	if kind != "vtt" {
		return false
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.WriteHeader(http.StatusOK) // right away, since captions inside a large file take a moment
	http.NewResponseController(w).Flush()
	text, err := f.texts[n].Read()
	if err != nil {
		panic(http.ErrAbortHandler)
	}
	// The film's own zero is at 10 seconds in the pieces (SHIFT in reel.c).
	zero, early := 10+f.texts[n].Shift, 0.0
	if zero < 0 {
		zero, early = 0, -zero
	}
	_, rest, _ := strings.Cut(strings.ReplaceAll(text, "\r", ""), "\n")
	fmt.Fprintf(w, "WEBVTT\nX-TIMESTAMP-MAP=MPEGTS:%d,LOCAL:%02d:%02d:%06.3f\n\n%s", int64(zero*90000), int(early)/3600, int(early)/60%60, math.Mod(early, 60), strings.TrimLeft(rest, "\n"))
	return true
}

// codecs describes films with more than 8 bits, such as HDR. The player can find out about others by itself.
func (f *film) codecs() string {
	all := []string{}
	switch {
	case f.dolby:
		all = append(all, "dvh1.05.06")
	case f.picture.copied && f.picture.codec == "hevc" && f.profile == 2 && f.level > 0:
		all = append(all, fmt.Sprintf("hvc1.2.4.L%d.B0", f.level))
	case !f.picture.copied && (f.transfer == 16 || f.transfer == 18):
		all = append(all, "hvc1.2.4.L153.B0")
	default:
		return ""
	}
	for _, t := range f.sounds {
		name := "fLaC"
		if t.copied {
			name = map[string]string{"ac3": "ac-3", "eac3": "ec-3", "aac": "mp4a.40.2"}[t.codec]
		}
		if !slices.Contains(all, name) {
			all = append(all, name)
		}
	}
	return strings.Join(all, ",")
}

func (f *film) pieces(t *track) string {
	var b strings.Builder
	longest := 10.0 // at least, since the player is more patient with long pieces
	for i := range f.starts {
		longest = math.Max(longest, f.end(i)-f.starts[i])
	}
	fmt.Fprintf(&b, "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:%d\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXT-X-INDEPENDENT-SEGMENTS\n#EXT-X-MAP:URI=\"%s/head.mp4\"\n", int(math.Ceil(longest)), t.name)
	for i := range f.starts {
		fmt.Fprintf(&b, "#EXTINF:%.5f,\n%s/%d.m4s\n", f.end(i)-f.starts[i], t.name, i)
	}
	b.WriteString("#EXT-X-ENDLIST\n")
	return b.String()
}

func (f *film) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	begin := time.Now()
	defer func() { fmt.Fprintf(os.Stderr, "   . %s %dms %v\n", r.URL.Path, time.Since(begin).Milliseconds(), r.Context().Err()) }()
	path := strings.TrimPrefix(r.URL.Path, "/")
	if list, ok := strings.CutSuffix(path, ".m3u8"); ok {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		if list == "index" {
			fmt.Fprint(w, f.index())
		} else if t := f.track(list); t != nil {
			fmt.Fprint(w, f.pieces(t))
		} else if f.serveText(w, path) {
			return
		} else {
			http.NotFound(w, r)
		}
		return
	}
	if f.serveText(w, path) {
		return
	}
	name, file, _ := strings.Cut(path, "/")
	t := f.track(name)
	if t == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", map[bool]string{true: "video/mp4", false: "audio/mp4"}[t == f.picture])
	slow := t == f.picture && !t.copied
	// The player waits only about two seconds for an answer. So it gets one right away, and the contents when they're made.
	early := func() {
		w.WriteHeader(http.StatusOK)
		http.NewResponseController(w).Flush()
	}
	fail := func(err error) {
		if slow {
			panic(http.ErrAbortHandler) // too late for an error code, so break off
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
	if file == "head.mp4" {
		f.headMu.Lock()
		head := f.heads[name]
		f.headMu.Unlock()
		if head == nil {
			var err error
			if slow {
				early()
				head, _, err = f.steady(r.Context(), t, justHead)
			} else {
				err = f.cut(r.Context(), t, 0, func(h, _ []byte) { head = bytes.Clone(h) })
			}
			if err != nil {
				fail(err)
				return
			}
			f.headMu.Lock()
			f.heads[name] = head
			f.headMu.Unlock()
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(head)))
		w.Write(head)
		return
	}
	number, ok := strings.CutSuffix(file, ".m4s")
	n, err := strconv.Atoi(number)
	if !ok || err != nil || n < 0 || n >= len(f.starts) {
		http.NotFound(w, r)
		return
	}
	send := func(_, piece []byte) {
		w.Header().Set("Content-Length", strconv.Itoa(len(piece)))
		w.Write(piece)
	}
	if slow {
		early()
		var piece []byte
		if _, piece, err = f.steady(r.Context(), t, n); err == nil {
			send(nil, piece)
		}
	} else {
		err = f.cut(r.Context(), t, n, send)
	}
	if err != nil {
		fail(err)
	}
}

// Only one film plays at a time.
var (
	mu     sync.Mutex
	server *http.Server
	now    *film
)

// Open gets a file ready and returns the address for the player. av1 says whether this iPhone plays AV1.
func Open(path string, av1 bool, texts []Text) (string, error) {
	f, err := look(path, av1)
	if err != nil {
		return "", err
	}
	f.texts = texts
	// Only this iPhone can reach 127.0.0.1, and other apps can't guess the address.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		f.free()
		return "", err
	}
	secret := make([]byte, 16)
	rand.Read(secret)
	key := "/" + hex.EncodeToString(secret)
	s := &http.Server{Handler: http.StripPrefix(key, f), ReadHeaderTimeout: 10 * time.Second}
	Close()
	mu.Lock()
	server, now = s, f
	mu.Unlock()
	go s.Serve(l)
	first := "index"
	if f.picture == nil {
		for _, t := range f.sounds {
			if first == "index" || t.chosen {
				first = t.name
			}
		}
	}
	return fmt.Sprintf("http://%s%s/%s.m3u8", l.Addr(), key, first), nil
}

// Close stops serving.
func Close() {
	mu.Lock()
	s, f := server, now
	server, now = nil, nil
	mu.Unlock()
	if s != nil {
		s.Close() // ends the requests that are still going, and with them their cuts
		f.free()
	}
}
