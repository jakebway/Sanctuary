// Package media is Sanctuary's web server: it lists the files in the library folder, plays them to a
// browser, and keeps strangers out. It only uses Go's standard library, so it runs and tests anywhere.
package media

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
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
	Subs   bool   `json:"subs"`
	Art    bool   `json:"art"`
}

var kinds = map[string]string{
	".mp4": "video", ".m4v": "video", ".mov": "video", ".mkv": "video", ".webm": "video", ".ts": "video",
	".m2ts": "video", ".mts": "video", ".avi": "video", ".wmv": "video", ".mpg": "video", ".mpeg": "video",
	".mp3": "music", ".m4a": "music", ".aac": "music", ".flac": "music", ".wav": "music", ".ogg": "music", ".opus": "music",
	".m4b": "music",
}

// Library is the folder of media. Scans are cached for a few seconds.
type Library struct {
	Root   string // where the media files are
	ArtDir string // <id>.jpg cover pictures made by the app

	mu      sync.Mutex
	scanned time.Time
	items   []Item
	byID    map[string]Item
	subs    map[string]string // id -> subtitle file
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
	return it, filepath.Join(l.Root, filepath.FromSlash(it.File)), ok
}

func (l *Library) subtitle(id string) (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.scanLocked()
	p, ok := l.subs[id]
	return p, ok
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
	l.subs = map[string]string{}
	subFiles := map[string]string{} // path without extension -> subtitle file
	filepath.WalkDir(l.Root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if path != l.Root && strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() { // also skips links that could point outside the folder
			return nil
		}
		ext := strings.ToLower(filepath.Ext(name))
		if ext == ".srt" || ext == ".vtt" {
			stem := strings.TrimSuffix(path, filepath.Ext(path))
			subFiles[strings.ToLower(stem)] = path
			// "Movie.en.srt" belongs to "Movie.mp4" too
			if lang := filepath.Ext(stem); len(lang) >= 3 && len(lang) <= 4 {
				if key := strings.ToLower(strings.TrimSuffix(stem, lang)); subFiles[key] == "" {
					subFiles[key] = path
				}
			}
			return nil
		}
		kind, ok := kinds[ext]
		if !ok {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(l.Root, path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		folder := filepath.ToSlash(filepath.Dir(rel))
		if folder == "." {
			folder = ""
		}
		l.items = append(l.items, Item{
			ID: itemID(rel), Title: cleanTitle(strings.TrimSuffix(name, filepath.Ext(name))), File: rel, Folder: folder,
			Kind: kind, Ext: strings.TrimPrefix(ext, "."), Size: info.Size(), Added: info.ModTime().Unix(),
			Art: l.ArtDir != "" && fileExists(filepath.Join(l.ArtDir, itemID(rel)+".jpg")),
		})
		return nil
	})
	for i := range l.items {
		it := &l.items[i]
		full := filepath.Join(l.Root, filepath.FromSlash(it.File))
		if p, ok := subFiles[strings.ToLower(strings.TrimSuffix(full, filepath.Ext(full)))]; ok {
			it.Subs = true
			l.subs[it.ID] = p
		}
		l.byID[it.ID] = *it
	}
	sort.SliceStable(l.items, func(i, j int) bool {
		return strings.ToLower(l.items[i].Title) < strings.ToLower(l.items[j].Title)
	})
	l.scanned = time.Now()
}

// cleanTitle turns "My.Home_Movie" into "My Home Movie".
func cleanTitle(s string) string {
	if !strings.Contains(s, " ") {
		s = strings.NewReplacer(".", " ", "_", " ").Replace(s)
	}
	if s = strings.Join(strings.Fields(s), " "); s == "" {
		return "Untitled"
	}
	return s
}
