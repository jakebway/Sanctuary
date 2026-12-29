package media

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Finds captions online with the two free services the Stremio player uses, neither of which needs an account:
// Cinemeta says which movie or episode a file is, and Stremio's OpenSubtitles add-on lists captions for it.
// They're told the title being looked for and a fingerprint of the file, never who's asking or what's in the library.

// Finder talks to them. The addresses are fields so tests can stand in for them.
type Finder struct {
	Titles, Captions string
	Hosts            []string // where captions may be downloaded from
	Client           *http.Client

	mu    sync.Mutex
	lists map[string]foundList
}

type foundList struct {
	when time.Time
	list []Online
}

func newFinder() *Finder {
	return &Finder{
		Titles:   "https://v3-cinemeta.strem.io",
		Captions: "https://opensubtitles-v3.strem.io",
		Hosts:    []string{"strem.io", "opensubtitles.org", "opensubtitles.com"},
		Client:   &http.Client{Timeout: 25 * time.Second},
		lists:    map[string]foundList{},
	}
}

// Match is the movie or episode a file turned out to be.
type Match struct {
	IMDb    string `json:"imdb"`
	Name    string `json:"name"`
	Year    string `json:"year"`
	Series  bool   `json:"series"`
	Season  int    `json:"season"`
	Episode int    `json:"episode"`
}

// Online is one captions file on offer.
type Online struct {
	ID      string  `json:"id"`
	Lang    string  `json:"lang"`
	Release string  `json:"release"`
	Exact   bool    `json:"exact"` // made for this very file
	FPS     float64 `json:"fps"`
	url     string
	score   int
}

// ---- What is this file?

type guess struct {
	name            string
	year            int
	season, episode int
}

var (
	episodeMark = regexp.MustCompile(`(?i)\bs(\d{1,2})[ ._-]*e(\d{1,3})\b|\b(\d{1,2})x(\d{2,3})\b|\bseason[ ._-]*(\d{1,2})[ ._-]*episode[ ._-]*(\d{1,3})\b`)
	yearMark    = regexp.MustCompile(`\b(19[1-9]\d|20[0-4]\d)\b`)
	seasonOnly  = regexp.MustCompile(`(?i)^(season|series|s)[ ._-]*\d+$`)
	labels      = regexp.MustCompile(`(?i)\b(2160p|1080[pi]|720p|576p|480p|4k|uhd|blu-?ray|b[dr]-?rip|web-?dl|web-?rip|web|hdtv|dvd-?rip|dvd|hdrip|remux|x26[45]|h ?26[45]|hevc|avc|xvid|divx|hdr10?|dv|10bit|aac|ac3|dts|ddp?5|proper|repack|extended|unrated|remastered|theatrical|director'?s cut|imax|multi|yts|amzn|nf)\b`)
	brackets    = regexp.MustCompile(`\[[^\]]*\]`)
)

// guessFrom reads a title such as "The.Office.S02E03.720p.WEB" or "Big Buck Bunny (2008)".
func guessFrom(s string) guess {
	s = strings.NewReplacer(".", " ", "_", " ", "(", " ", ")", " ", "{", " ", "}", " ").Replace(brackets.ReplaceAllString(s, " "))
	g, end := guess{}, len(s)
	if m := episodeMark.FindStringSubmatchIndex(s); m != nil {
		for i := 2; i < len(m); i += 4 {
			if m[i] >= 0 {
				g.season, _ = strconv.Atoi(s[m[i]:m[i+1]])
				g.episode, _ = strconv.Atoi(s[m[i+2]:m[i+3]])
			}
		}
		end = m[0]
	}
	if m := labels.FindStringIndex(s); m != nil && m[0] > 0 {
		end = min(end, m[0])
	}
	years := yearMark.FindAllStringIndex(s[:end], -1)
	if n := len(years); n > 0 && strings.TrimSpace(s[:years[n-1][0]]) != "" { // "1917" and "2012" are titles, too
		g.year, _ = strconv.Atoi(s[years[n-1][0]:years[n-1][1]])
		end = years[n-1][0]
	}
	g.name = strings.Join(strings.Fields(strings.Trim(s[:end], " -–:,")), " ")
	return g
}

// guesses are the ways to read a file's title, name and folder, best first.
func guesses(it Item) []guess {
	file := guessFrom(strings.TrimSuffix(filepath.Base(it.File), filepath.Ext(it.File)))
	all := []guess{guessFrom(it.Title), file}
	folders := strings.Split(it.Folder, "/")
	for i := len(folders) - 1; i >= 0; i-- { // "The Office/Season 2/S02E03.mkv"
		if f := folders[i]; f != "" && !seasonOnly.MatchString(f) && !strings.EqualFold(f, "Movies") {
			all = append(all, guessFrom(f))
			break
		}
	}
	out, seen := []guess{}, map[string]bool{}
	for _, g := range all {
		if g.episode == 0 {
			g.season, g.episode = file.season, file.episode
		}
		if g.year == 0 && plain(g.name) == plain(file.name) {
			g.year = file.year
		}
		if key := plain(g.name); key != "" && !seen[key] {
			seen[key] = true
			out = append(out, g)
		}
	}
	return out
}

// plain makes "The Office: U.S." and "office us" comparable.
func plain(s string) string {
	s = strings.ToLower(strings.ReplaceAll(s, "&", " and "))
	s = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return r
		}
		if r == '\'' || r == '’' || r == '.' {
			return -1
		}
		return ' '
	}, s)
	return strings.TrimPrefix(strings.Join(strings.Fields(s), " "), "the ")
}

func (f *Finder) get(ctx context.Context, address string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Sanctuary (github.com/jakebway/Sanctuary)")
	res, err := f.Client.Do(req)
	if err != nil {
		return nil, errOffline
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, errOffline
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if int64(len(data)) > limit {
		return nil, errOffline
	}
	return data, err
}

var errOffline = errors.New("The captions service isn't answering. Try again in a minute.")

// search lists movies or shows with a name.
func (f *Finder) search(ctx context.Context, name string, series bool) ([]Match, error) {
	kind := "movie"
	if series {
		kind = "series"
	}
	data, err := f.get(ctx, f.Titles+"/catalog/"+kind+"/top/search="+url.PathEscape(name)+".json", 4<<20)
	if err != nil {
		return nil, err
	}
	var in struct {
		Metas []struct{ ID, Name, ReleaseInfo string }
	}
	if json.Unmarshal(data, &in) != nil {
		return nil, errOffline
	}
	list := []Match{}
	for _, m := range in.Metas {
		if imdbID.MatchString(m.ID) {
			list = append(list, Match{IMDb: m.ID, Name: m.Name, Year: m.ReleaseInfo, Series: series})
		}
	}
	return list, nil
}

var imdbID = regexp.MustCompile(`^tt\d{5,10}$`)

// identify works out what a file is. It only answers when the name really fits, so home videos stay unmatched.
func (f *Finder) identify(ctx context.Context, it Item) (*Match, error) {
	for _, g := range guesses(it) {
		list, err := f.search(ctx, g.name, g.episode > 0)
		if err != nil {
			return nil, err
		}
		var same *Match
		for i := range list {
			m := &list[i]
			if plain(m.Name) != plain(g.name) {
				continue
			}
			first, _ := strconv.Atoi(m.Year[:min(4, len(m.Year))])
			if g.year > 0 && !m.Series && (first < g.year-1 || first > g.year+1) {
				continue
			}
			if same == nil || first == g.year {
				same = m
			}
			if g.year == 0 || first == g.year {
				break // the service lists the best known first
			}
		}
		if same != nil {
			same.Season, same.Episode = g.season, g.episode
			return same, nil
		}
	}
	return nil, nil
}

// ---- Which captions are there?

// fingerprint is the hash OpenSubtitles uses to recognise a file: its size plus the numbers in its first and last 64 KB.
func fingerprint(path string) (hash string, size int64, err error) {
	file, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", 0, err
	}
	const part = 64 << 10
	size = info.Size()
	if size < 2*part {
		return "", size, errors.New("too small")
	}
	sum := uint64(size)
	block := make([]byte, part)
	for _, at := range []int64{0, size - part} {
		if _, err := file.ReadAt(block, at); err != nil && err != io.EOF {
			return "", size, err
		}
		for i := 0; i < part; i += 8 {
			sum += binary.LittleEndian.Uint64(block[i:])
		}
	}
	return fmt.Sprintf("%016x", sum), size, nil
}

func (f *Finder) list(ctx context.Context, m Match, it Item, path string) ([]Online, error) {
	kind, id := "movie", m.IMDb
	if m.Series {
		kind, id = "series", fmt.Sprintf("%s:%d:%d", m.IMDb, m.Season, m.Episode)
	}
	key := it.ID + " " + id
	f.mu.Lock()
	known, ok := f.lists[key]
	f.mu.Unlock()
	if ok && time.Since(known.when) < 20*time.Minute {
		return known.list, nil
	}
	extra := ""
	if hash, size, err := fingerprint(path); err == nil {
		extra = fmt.Sprintf("/videoHash=%s&videoSize=%d", hash, size)
	}
	data, err := f.get(ctx, f.Captions+"/subtitles/"+kind+"/"+url.PathEscape(id)+extra+".json", 8<<20)
	if err != nil {
		return nil, err
	}
	var in struct {
		Subtitles []struct {
			ID, URL, Lang, M                   string
			SubtitleFileName, MovieReleaseName string
			FpsMilli                           float64
		}
	}
	if json.Unmarshal(data, &in) != nil {
		return nil, errOffline
	}
	list := []Online{}
	mine := words(it.File)
	for _, s := range in.Subtitles {
		if s.ID == "" || !f.allowed(s.URL) {
			continue
		}
		o := Online{ID: s.ID, Lang: s.Lang, Release: strings.TrimSpace(s.MovieReleaseName), Exact: s.M == "h", FPS: s.FpsMilli / 1000, url: s.URL}
		if o.Release == "" {
			o.Release = strings.TrimSuffix(s.SubtitleFileName, filepath.Ext(s.SubtitleFileName))
		}
		if o.Exact {
			o.score = 1000
		}
		for w := range words(o.Release + " " + s.SubtitleFileName) {
			if mine[w] {
				o.score += 10 // same source, resolution or release group: likely the same timing
			}
		}
		if strings.Contains(strings.ToLower(o.Release+s.SubtitleFileName), "forced") {
			o.score -= 200 // only covers foreign parts
		}
		list = append(list, o)
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].score > list[j].score })
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.lists) > 50 {
		clear(f.lists)
	}
	f.lists[key] = foundList{time.Now(), list}
	return list, nil
}

func words(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }) {
		out[w] = true
	}
	return out
}

func (f *Finder) allowed(address string) bool {
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "https" && !strings.HasPrefix(u.Host, "127.0.0.1:")) {
		return false
	}
	for _, h := range f.Hosts {
		if u.Hostname() == h || strings.HasSuffix(u.Hostname(), "."+h) {
			return true
		}
	}
	return false
}

// ---- The website's side

func (s *Server) matchesFile() string { return filepath.Join(s.stateDir, "matches.json") }

func (s *Server) savedMatch(id string) *Match {
	s.matchMu.Lock()
	defer s.matchMu.Unlock()
	all := map[string]Match{}
	readJSON(s.matchesFile(), &all)
	if m, ok := all[id]; ok {
		return &m
	}
	return nil
}

func (s *Server) saveMatch(id string, m Match) {
	s.matchMu.Lock()
	defer s.matchMu.Unlock()
	all := map[string]Match{}
	readJSON(s.matchesFile(), &all)
	all[id] = m
	if data, err := json.Marshal(all); err == nil {
		writeFile(s.matchesFile(), data)
	}
}

func trouble(w http.ResponseWriter, err error) {
	http.Error(w, err.Error(), http.StatusBadGateway)
}

// onlineCaptions says what the file is and which captions exist for it. "match" is null if nobody can tell.
func (s *Server) onlineCaptions(w http.ResponseWriter, r *http.Request) {
	it, path, ok := s.Library.find(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	m := s.savedMatch(it.ID)
	if m == nil {
		found, err := s.Finder.identify(r.Context(), it)
		if err != nil {
			trouble(w, err)
			return
		}
		if m = found; m != nil {
			s.saveMatch(it.ID, *m)
		}
	}
	list, hint := []Online{}, guess{}
	if m != nil {
		var err error
		if list, err = s.Finder.list(r.Context(), *m, it, path); err != nil {
			trouble(w, err)
			return
		}
	} else if g := guesses(it); len(g) > 0 {
		hint = g[0]
	}
	reply(w, map[string]any{"match": m, "captions": list,
		"suggestion": hint.name, "season": hint.season, "episode": hint.episode})
}

func (s *Server) searchTitles(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" || len(name) > 200 {
		http.Error(w, "Type a title first.", http.StatusBadRequest)
		return
	}
	var lists [2][]Match
	var errs [2]error
	var both sync.WaitGroup
	for i := range lists {
		both.Go(func() { lists[i], errs[i] = s.Finder.search(r.Context(), name, i == 1) })
	}
	both.Wait()
	if errs[0] != nil && errs[1] != nil {
		trouble(w, errs[0])
		return
	}
	// The best few of each kind, exact names first.
	all := append(lists[0][:min(len(lists[0]), 12)], lists[1][:min(len(lists[1]), 12)]...)
	sort.SliceStable(all, func(i, j int) bool { return plain(all[i].Name) == plain(name) && plain(all[j].Name) != plain(name) })
	reply(w, append([]Match{}, all...))
}

func (s *Server) setMatch(w http.ResponseWriter, r *http.Request) {
	it, _, ok := s.Library.find(r.PathValue("id"))
	var m Match
	if !ok || json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&m) != nil || !imdbID.MatchString(m.IMDb) ||
		m.Season < 0 || m.Season > 999 || m.Episode < 0 || m.Episode > 9999 {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	s.saveMatch(it.ID, m)
	w.WriteHeader(http.StatusNoContent)
}

// attach downloads one of the captions from the list and keeps it with the video.
func (s *Server) attach(w http.ResponseWriter, r *http.Request) {
	it, path, ok := s.Library.find(r.PathValue("id"))
	m := s.savedMatch(r.PathValue("id"))
	if !ok || m == nil {
		http.NotFound(w, r)
		return
	}
	list, err := s.Finder.list(r.Context(), *m, it, path)
	if err != nil {
		trouble(w, err)
		return
	}
	for _, o := range list {
		if o.ID != r.PathValue("online") {
			continue
		}
		data, err := s.Finder.get(r.Context(), o.url, maxCaptionFile)
		if err != nil {
			trouble(w, err)
			return
		}
		text, err := toVTT(data)
		if err != nil {
			http.Error(w, "That one is empty or broken. Try another.", http.StatusUnprocessableEntity)
			return
		}
		key, err := s.keepCaption(it.ID, "found-", o.Release, o.Lang, text)
		if err != nil {
			http.Error(w, "The iPhone couldn't save it.", http.StatusInternalServerError)
			return
		}
		reply(w, map[string]string{"key": key})
		return
	}
	http.NotFound(w, r)
}
