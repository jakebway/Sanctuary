// Package media is Sanctuary's web server: it lists the files in the library folder, plays them to a
// browser, and keeps strangers out. It only uses Go's standard library, so it runs and tests anywhere.
package media

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Item is one movie or song.
type Item struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	File   string `json:"file"` // path inside the library folder
	Folder string `json:"folder"`
	Kind   string `json:"kind"` // "video" or "music"
	Ext    string `json:"ext"`
	Size   int64  `json:"size"`
	Added  int64  `json:"added"` // unix seconds
	Art    bool   `json:"art"`
	Small  int64  `json:"small"` // size of the lighter version while the original is still there, otherwise 0
	// Lightened says that the app made this video smaller, whether or not the original is still there.
	Lightened bool `json:"lightened"`
}

var kinds = map[string]string{
	".mp4": "video", ".m4v": "video", ".mov": "video", ".mkv": "video", ".webm": "video", ".ts": "video",
	".m2ts": "video", ".mts": "video", ".avi": "video", ".wmv": "video", ".mpg": "video", ".mpeg": "video",
	".vob": "video", ".flv": "video", ".f4v": "video", ".3gp": "video", ".asf": "video", ".divx": "video", ".ogv": "video", ".rm": "video", ".rmvb": "video",
	".mp3": "music", ".m4a": "music", ".aac": "music", ".flac": "music", ".wav": "music", ".ogg": "music", ".opus": "music",
	".m4b": "music", ".wma": "music", ".aif": "music", ".aiff": "music",
}

// Library is the folder of media. Scans are cached for a few seconds.
type Library struct {
	Config
	mu      sync.Mutex
	scanned time.Time
	items   []Item
	byID    map[string]Item
}

func itemID(rel string) string {
	sum := sha256.Sum256([]byte(rel))
	return hex.EncodeToString(sum[:8])
}

// Items lists the library, sorted by title.
func (l *Library) Items() []Item {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.scanLocked()
	return append([]Item{}, l.items...)
}

func (l *Library) find(id string) (Item, string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.byID[id]; !ok {
		l.scanLocked()
	}
	it, ok := l.byID[id]
	return it, filepath.Join(l.MediaDir, filepath.FromSlash(it.File)), ok
}

// Refresh makes the next listing look at the disk again.
func (l *Library) Refresh() {
	l.mu.Lock()
	l.scanned = time.Time{}
	l.mu.Unlock()
}

func (l *Library) scanLocked() {
	if time.Since(l.scanned) < 3*time.Second {
		return
	}
	l.items = []Item{}
	l.byID = map[string]Item{}
	titles := map[string]string{}
	readJSON(l.titlesFile(), &titles)
	lightened := map[string]int64{}
	readJSON(l.lightenedFile(), &lightened)
	filepath.WalkDir(l.MediaDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if path != l.MediaDir && strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() { // also skips links that could point outside the folder
			return nil
		}
		ext := strings.ToLower(filepath.Ext(name))
		kind, ok := kinds[ext]
		if !ok {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(l.MediaDir, path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		folder := filepath.ToSlash(filepath.Dir(rel))
		if folder == "." {
			folder = ""
		}
		id := itemID(rel)
		it := Item{
			ID: id, Title: titles[id], File: rel, Folder: folder, Kind: kind, Ext: strings.TrimPrefix(ext, "."),
			Size: info.Size(), Added: info.ModTime().Unix(), Art: sizeOf(l.ArtFile(id)) > 0, Small: sizeOf(l.SmallFile(id)),
		}
		it.Lightened = it.Small > 0 || (lightened[id] > 0 && lightened[id] == it.Size)
		if it.Title == "" {
			it.Title = cleanTitle(strings.TrimSuffix(name, filepath.Ext(name)))
		}
		l.items = append(l.items, it)
		l.byID[id] = it
		return nil
	})
	sort.SliceStable(l.items, func(i, j int) bool {
		return strings.ToLower(l.items[i].Title) < strings.ToLower(l.items[j].Title)
	})
	l.scanned = time.Now()
}

// Rename changes the title people see. The file keeps its name, so covers, captions and watch positions stay attached.
// An empty title goes back to the file's name.
func (l *Library) Rename(id, title string) error {
	if _, _, ok := l.find(id); !ok && title != "" {
		return fs.ErrNotExist
	}
	title = strings.Join(strings.Fields(title), " ")
	if runes := []rune(title); len(runes) > 200 {
		title = string(runes[:200])
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	titles := map[string]string{}
	readJSON(l.titlesFile(), &titles)
	if title == "" {
		delete(titles, id)
	} else {
		titles[id] = title
	}
	data, err := json.Marshal(titles)
	if err != nil {
		return err
	}
	l.scanned = time.Time{}
	return writeFile(l.titlesFile(), data)
}

// lightenedFile is written by the app: the size of each video that a lighter version took the place of.
func (l *Library) lightenedFile() string { return filepath.Join(l.StateDir, "lightened.json") }

func (l *Library) titlesFile() string         { return filepath.Join(l.StateDir, "titles.json") }
func (l *Library) ArtFile(id string) string   { return filepath.Join(l.ArtDir, id+".jpg") }
func (l *Library) SmallFile(id string) string { return filepath.Join(l.SmallDir, id+".mp4") }

func sizeOf(path string) int64 {
	if info, err := os.Stat(path); err == nil {
		return info.Size()
	}
	return 0
}

// cleanTitle turns "My.Home_Movie" into "My Home Movie".
// It also drops labels such as "1080p", and writes years and episodes the usual way.
func cleanTitle(s string) string {
	if g := guessFrom(s); g.name != "" && (labels.MatchString(strings.ReplaceAll(s, "_", " ")) || g.episode > 0) {
		if g.episode > 0 {
			return fmt.Sprintf("%s S%02dE%02d", g.name, g.season, g.episode)
		}
		if g.year > 0 {
			return fmt.Sprintf("%s (%d)", g.name, g.year)
		}
		return g.name
	}
	if !strings.Contains(s, " ") {
		s = strings.NewReplacer(".", " ", "_", " ").Replace(s)
	}
	if s = strings.Join(strings.Fields(s), " "); s == "" {
		return "Untitled"
	}
	return s
}
