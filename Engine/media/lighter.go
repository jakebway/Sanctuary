package media

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// The app replaces videos with lighter versions (Lightener.swift). What's here makes sure that nothing gets lost.

// Player is a browser that uses the website.
type Player struct {
	Lighter bool  `json:"lighter"` // can it play the lighter versions?
	When    int64 `json:"when"`
}

var playerID = regexp.MustCompile(`^[a-z0-9]{8,40}$`)

func (s *Server) playersFile() string { return filepath.Join(s.stateDir, "players.json") }

// player is how each browser says what it can play.
func (s *Server) player(w http.ResponseWriter, r *http.Request) {
	var p struct {
		ID      string `json:"id"`
		Lighter bool   `json:"lighter"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1000)).Decode(&p) != nil || !playerID.MatchString(p.ID) {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	s.playersMu.Lock()
	defer s.playersMu.Unlock()
	all := s.recentPlayers()
	all[p.ID] = Player{p.Lighter, time.Now().Unix()}
	if data, err := json.Marshal(all); err == nil {
		writeFile(s.playersFile(), data)
	}
	w.WriteHeader(http.StatusNoContent)
}

// recentPlayers leaves out browsers that haven't been here for a month.
func (s *Server) recentPlayers() map[string]Player {
	all := map[string]Player{}
	readJSON(s.playersFile(), &all)
	for id, p := range all {
		if time.Since(time.Unix(p.When, 0)) > 30*24*time.Hour {
			delete(all, id)
		}
	}
	return all
}

// CountPlayers returns how many browsers were here in the last month, and how many of them can't play lighter versions.
func (s *Server) CountPlayers() (all, without int) {
	s.playersMu.Lock()
	defer s.playersMu.Unlock()
	for _, p := range s.recentPlayers() {
		all++
		if !p.Lighter {
			without++
		}
	}
	return all, without
}

// KeepInside saves the captions inside a video to the Captions folder, and returns how many tracks there were.
// It returns -1 if any of them couldn't be saved.
func (s *Server) KeepInside(id string) int {
	it, path, ok := s.Library.find(id)
	if !ok {
		return -1
	}
	info, err := os.Stat(path)
	if err != nil {
		return -1
	}
	tracks := s.insideTracks(path)
	for i, t := range tracks {
		f, err := os.Open(path)
		if err != nil {
			return -1
		}
		s.extracting.Lock()
		cues, err := readTextTrack(f, info.Size(), t)
		s.extracting.Unlock()
		f.Close()
		if err != nil {
			return -1
		}
		if len(cues) == 0 {
			continue
		}
		name := t.name
		if name == "" {
			name = "Subtitles"
		}
		key, err := s.keepCaption(it, name, t.lang, cues)
		if err != nil {
			return -1
		}
		s.rechoose("caption-"+it.ID, insideKey(i), key)
	}
	return len(tracks)
}
