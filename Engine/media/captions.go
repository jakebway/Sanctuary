package media

import (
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
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

// Captions come from four places: files next to the movie ("file"), tracks inside the movie ("inside"), files somebody
// added on the website ("added"), and ones found online ("found", see finder.go). The browser always gets WebVTT.

// Caption is one choice in the captions menu.
type Caption struct {
	Key    string  `json:"key"`
	Name   string  `json:"name"` // may be empty
	Lang   string  `json:"lang"` // "en", "eng" or empty
	Source string  `json:"source"`
	Synced *Timing `json:"synced"` // what auto sync worked out, if it has been tried

	path  string // file or added
	track *textTrack
}

type cue struct {
	start, end time.Duration
	text       string
}

var captionTypes = map[string]bool{".srt": true, ".vtt": true, ".ass": true, ".ssa": true}

const maxCaptionFile = 8 << 20

func (s *Server) captionDir(id string) string { return filepath.Join(s.stateDir, "captions", id) }

func (s *Server) captionsFor(it Item, path string) []Caption {
	list := []Caption{}
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	near, _ := os.ReadDir(filepath.Dir(path))
	for _, f := range near {
		name := f.Name()
		ext := filepath.Ext(name)
		if !f.Type().IsRegular() || !captionTypes[strings.ToLower(ext)] {
			continue
		}
		rest := strings.TrimSuffix(name, ext)
		if len(rest) < len(stem) || !strings.EqualFold(rest[:len(stem)], stem) || (len(rest) > len(stem) && rest[len(stem)] != '.') {
			continue
		}
		c := Caption{Key: "f" + itemID(name), Source: "file", path: filepath.Join(filepath.Dir(path), name)}
		for _, part := range strings.Split(strings.Trim(rest[len(stem):], "."), ".") {
			if n := len(part); c.Lang == "" && (n == 2 || n == 3) {
				c.Lang = strings.ToLower(part)
			} else if part != "" {
				c.Name = strings.TrimSpace(c.Name + " " + part)
			}
		}
		list = append(list, c)
	}
	kept, _ := os.ReadDir(s.captionDir(it.ID))
	for _, f := range kept {
		source, rest, _ := strings.Cut(f.Name(), "-")
		if source != "added" && source != "found" || !strings.HasSuffix(rest, ".vtt") {
			continue
		}
		name, _ := url.PathUnescape(strings.TrimSuffix(rest, ".vtt"))
		c := Caption{Key: "a" + itemID(f.Name()), Source: source, path: filepath.Join(s.captionDir(it.ID), f.Name())}
		if m := langEnd.FindStringSubmatch(name); m != nil {
			name, c.Lang = strings.TrimSuffix(name, m[0]), strings.ToLower(m[1])
		}
		c.Name = name
		list = append(list, c)
	}
	for i, t := range s.insideTracks(path) {
		list = append(list, Caption{Key: "t" + strconv.Itoa(i), Name: t.name, Lang: t.lang, Source: "inside", track: &t})
	}
	for i := range list {
		if t, ok := s.timing(it.ID, list[i].Key); ok {
			list[i].Synced = &t
		}
	}
	return list
}

// insideTracks remembers what it found, because opening the menu shouldn't reread the movie.
func (s *Server) insideTracks(path string) []textTrack {
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	key := fmt.Sprint(path, info.Size(), info.ModTime().UnixNano())
	if v, ok := s.tracks.Load(key); ok {
		return v.([]textTrack)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	found, _ := findTextTracks(f, info.Size())
	s.tracks.Store(key, found)
	return found
}

func (s *Server) listCaptions(w http.ResponseWriter, r *http.Request) {
	it, path, ok := s.Library.find(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	reply(w, s.captionsFor(it, path))
}

func (s *Server) oneCaption(r *http.Request) (Item, string, Caption, bool) {
	it, path, ok := s.Library.find(r.PathValue("id"))
	if ok {
		for _, c := range s.captionsFor(it, path) {
			if c.Key == r.PathValue("key") {
				return it, path, c, true
			}
		}
	}
	return it, path, Caption{}, false
}

func (s *Server) getCaption(w http.ResponseWriter, r *http.Request) {
	it, path, c, ok := s.oneCaption(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	text, err := s.captionText(it, path, c)
	if err != nil {
		http.Error(w, "These captions couldn't be read.", http.StatusUnprocessableEntity)
		return
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	io.WriteString(w, text)
}

func (s *Server) captionText(it Item, path string, c Caption) (string, error) {
	if c.track == nil {
		data, err := readSmall(c.path)
		if err != nil {
			return "", err
		}
		cues := parseCues(data)
		if t, ok := s.timing(it.ID, c.Key); ok {
			t.apply(cues)
		}
		if len(cues) == 0 {
			return "", errors.New("no captions in it")
		}
		return writeVTT(cues), nil
	}
	// Pulling captions out of a movie means walking through all of it, so keep the result.
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	saved := filepath.Join(s.captionDir(it.ID), fmt.Sprintf("inside-%s-%x-%x.vtt", c.Key, info.Size(), info.ModTime().Unix()))
	if data, err := os.ReadFile(saved); err == nil {
		return string(data), nil
	}
	s.extracting.Lock() // one at a time, to stay light on memory
	defer s.extracting.Unlock()
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	cues, err := readTextTrack(f, info.Size(), *c.track)
	if err != nil {
		return "", err
	}
	text := writeVTT(cues)
	if os.MkdirAll(filepath.Dir(saved), 0o700) == nil {
		writeFile(saved, []byte(text))
	}
	return text, nil
}

func (s *Server) addCaption(w http.ResponseWriter, r *http.Request) {
	it, _, ok := s.Library.find(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxCaptionFile))
	if err != nil {
		http.Error(w, "That file is too big to be captions.", http.StatusRequestEntityTooLarge)
		return
	}
	text, err := toVTT(data)
	if err != nil {
		http.Error(w, "That isn't a captions file. Choose one ending in .srt, .vtt or .ass.", http.StatusUnprocessableEntity)
		return
	}
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	key, err := s.keepCaption(it.ID, "added-", strings.TrimSuffix(name, filepath.Ext(name)), "", text)
	if err != nil {
		http.Error(w, "The iPhone couldn't save it.", http.StatusInternalServerError)
		return
	}
	reply(w, map[string]string{"key": key})
}

// A name may end in its language: "Movie.eng".
var langEnd = regexp.MustCompile(`\.([A-Za-z]{3})$`)

// keepCaption saves captions with a video and returns their key.
func (s *Server) keepCaption(id, source, name, lang, text string) (string, error) {
	if name == "" {
		name = "Captions"
	}
	if runes := []rune(name); len(runes) > 60 {
		name = string(runes[:60])
	}
	if lang != "" {
		name += "." + lang
	}
	file := source + url.PathEscape(name) + ".vtt"
	if len(file) > 240 {
		file = source + "Captions " + itemID(name) + "." + (lang + "und")[:3] + ".vtt"
	}
	if err := os.MkdirAll(s.captionDir(id), 0o700); err != nil {
		return "", err
	}
	return "a" + itemID(file), writeFile(filepath.Join(s.captionDir(id), file), []byte(text))
}

func (s *Server) deleteCaption(w http.ResponseWriter, r *http.Request) {
	_, _, c, ok := s.oneCaption(r)
	if !ok || (c.Source != "added" && c.Source != "found") { // never touch the owner's own files
		http.NotFound(w, r)
		return
	}
	os.Remove(c.path)
	s.saveTiming(r.PathValue("id"), c.Key, nil)
	w.WriteHeader(http.StatusNoContent)
}

func readSmall(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxCaptionFile+1))
	if len(data) > maxCaptionFile {
		return nil, errors.New("too big")
	}
	return data, err
}

// ---- Text formats

var cueTime = regexp.MustCompile(`(?m)^\s*(?:(\d{1,3}):)?(\d{1,2}):(\d{2})[.,](\d{1,3})\s*-->\s*(?:(\d{1,3}):)?(\d{1,2}):(\d{2})[.,](\d{1,3})[^\n]*$`)

// toVTT accepts SRT, WebVTT and ASS/SSA in the usual encodings.
func toVTT(data []byte) (string, error) {
	cues := parseCues(data)
	if len(cues) == 0 {
		return "", errors.New("no captions in it")
	}
	return writeVTT(cues), nil
}

func parseCues(data []byte) []cue {
	text := strings.NewReplacer("\r\n", "\n", "\r", "\n", "\x00", "").Replace(decodeText(data))
	var cues []cue
	if strings.Contains(text, "[Script Info]") || strings.Contains(text, "\nDialogue:") {
		cues = parseASS(text)
	} else {
		marks := cueTime.FindAllStringSubmatchIndex(text, -1)
		for i, m := range marks {
			end := len(text)
			if i+1 < len(marks) {
				end = marks[i+1][0]
			}
			body := strings.TrimSpace(text[m[1]:end])
			if i+1 < len(marks) { // the line before the next time is that cue's number or name
				if cut := strings.LastIndex(body, "\n\n"); cut >= 0 && !strings.Contains(body[cut+2:], "\n") {
					body = strings.TrimSpace(body[:cut])
				} else if isNumber(body) {
					body = ""
				}
			}
			part := func(n int) string {
				if m[2*n] < 0 {
					return ""
				}
				return text[m[2*n]:m[2*n+1]]
			}
			cues = append(cues, cue{clock(part(1), part(2), part(3), part(4)), clock(part(5), part(6), part(7), part(8)), body})
		}
	}
	return cues
}

func isNumber(s string) bool { _, err := strconv.Atoi(s); return err == nil }

func clock(h, m, s, frac string) time.Duration {
	n := func(t string) time.Duration { v, _ := strconv.Atoi(t); return time.Duration(v) }
	return n(h)*time.Hour + n(m)*time.Minute + n(s)*time.Second + n((frac + "00")[:3])*time.Millisecond
}

func decodeText(b []byte) string {
	if len(b) >= 2 && (b[0] == 0xFF && b[1] == 0xFE || b[0] == 0xFE && b[1] == 0xFF) {
		u := make([]uint16, 0, len(b)/2)
		for i := 2; i+1 < len(b); i += 2 {
			if b[0] == 0xFF {
				u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
			} else {
				u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
			}
		}
		return string(utf16.Decode(u))
	}
	s := strings.TrimPrefix(string(b), "\ufeff")
	if utf8.ValidString(s) {
		return s
	}
	var out strings.Builder // old files: treat as Western European
	for _, c := range b {
		if c >= 0x80 && c < 0xA0 {
			out.WriteRune([]rune("€?‚ƒ„…†‡ˆ‰Š‹Œ?Ž??‘’“”•–—˜™š›œ?žŸ")[c-0x80])
		} else {
			out.WriteRune(rune(c))
		}
	}
	return out.String()
}

func parseASS(text string) []cue {
	var cues []cue
	for _, line := range strings.Split(text, "\n") {
		rest, ok := strings.CutPrefix(line, "Dialogue:")
		if !ok {
			continue
		}
		f := strings.SplitN(rest, ",", 10)
		if len(f) == 10 {
			cues = append(cues, cue{assClock(f[1]), assClock(f[2]), assText(f[9])})
		}
	}
	return cues
}

func assClock(s string) time.Duration {
	p := strings.FieldsFunc(strings.TrimSpace(s), func(r rune) bool { return r == ':' || r == '.' })
	if len(p) != 4 {
		return 0
	}
	return clock(p[0], p[1], p[2], p[3])
}

var assTags = regexp.MustCompile(`\{[^}]*\}`)

func assText(s string) string {
	if strings.Contains(s, `\p1`) { // a drawing, not words
		return ""
	}
	return strings.TrimSpace(strings.NewReplacer(`\N`, "\n", `\n`, "\n", `\h`, " ").Replace(assTags.ReplaceAllString(s, "")))
}

var keepTags = regexp.MustCompile(`(?i)</?[ibu]>`)
var anyTag = regexp.MustCompile(`<[^>\n]*>`)

// cleanCue keeps italics, bold and underline, drops other tags, and escapes the rest.
func cleanCue(s string) string {
	s = strings.NewReplacer("&amp;", "&", "&lt;", "‹", "&gt;", "›", "&nbsp;", " ", "\r", "").Replace(assTags.ReplaceAllString(s, ""))
	var out strings.Builder
	escape := func(t string) {
		t = anyTag.ReplaceAllString(t, "")
		out.WriteString(strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(t))
	}
	at := 0
	for _, m := range keepTags.FindAllStringIndex(s, -1) {
		escape(s[at:m[0]])
		out.WriteString(strings.ToLower(s[m[0]:m[1]]))
		at = m[1]
	}
	escape(s[at:])
	lines := strings.FieldsFunc(out.String(), func(r rune) bool { return r == '\n' }) // a blank line would end the cue
	return strings.Join(lines, "\n")
}

func writeVTT(cues []cue) string {
	sort.SliceStable(cues, func(i, j int) bool { return cues[i].start < cues[j].start })
	stamp := func(d time.Duration) string {
		return fmt.Sprintf("%02d:%02d:%02d.%03d", int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60, d.Milliseconds()%1000)
	}
	var out strings.Builder
	out.WriteString("WEBVTT\n")
	for _, c := range cues {
		if text := cleanCue(c.text); strings.TrimSpace(text) != "" && c.end > c.start {
			fmt.Fprintf(&out, "\n%s --> %s\n%s\n", stamp(c.start), stamp(c.end), text)
		}
	}
	return out.String()
}

func writeFile(path string, data []byte) error {
	if err := os.WriteFile(path+".tmp", data, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

func readJSON(path string, v any) {
	if data, err := os.ReadFile(path); err == nil {
		json.Unmarshal(data, v)
	}
}
