package media

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"regexp"
)

// Caption choices (which ones, language, size, timing) are kept on the iPhone, so every device shows the same.
// The website decides what they mean. This only stores them.

var choiceKey = regexp.MustCompile(`^caption-[a-z0-9-]{1,60}$`)

func (s *Server) choicesFile() string { return filepath.Join(s.stateDir, "choices.json") }

func (s *Server) choices(w http.ResponseWriter, r *http.Request) {
	s.choicesMu.Lock()
	defer s.choicesMu.Unlock()
	all := map[string]json.RawMessage{}
	readJSON(s.choicesFile(), &all)
	reply(w, all)
}

// choose changes the choices it's sent, and leaves the others alone. null removes one.
func (s *Server) choose(w http.ResponseWriter, r *http.Request) {
	some := map[string]json.RawMessage{}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&some) != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	s.choicesMu.Lock()
	defer s.choicesMu.Unlock()
	all := map[string]json.RawMessage{}
	readJSON(s.choicesFile(), &all)
	for key, value := range some {
		if !choiceKey.MatchString(key) || len(value) > 500 {
			http.Error(w, "Bad request", http.StatusBadRequest)
			return
		}
		if string(value) == "null" {
			delete(all, key)
		} else {
			all[key] = value
		}
	}
	data, err := json.Marshal(all)
	if err != nil || len(data) > 4<<20 || writeFile(s.choicesFile(), data) != nil {
		http.Error(w, "The iPhone couldn't save it.", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// rechoose follows a caption file that got a new key.
func (s *Server) rechoose(name, before, after string) {
	s.choicesMu.Lock()
	defer s.choicesMu.Unlock()
	all := map[string]json.RawMessage{}
	readJSON(s.choicesFile(), &all)
	var now string
	if json.Unmarshal(all[name], &now) != nil || now != before {
		return
	}
	all[name], _ = json.Marshal(after)
	if data, err := json.Marshal(all); err == nil {
		writeFile(s.choicesFile(), data)
	}
}
