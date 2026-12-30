package media

import (
	"strings"
	"testing"
)

func TestAsk(t *testing.T) {
	s, l := setup(t)
	id := l.Items()[0].ID
	if code, text := s.Ask("GET", "/api/library", ""); code != 200 || !strings.Contains(text, id) {
		t.Errorf("got %d %s", code, text)
	}
	if code, _ := s.Ask("POST", "/api/position/"+id, `{"at":60,"duration":600}`); code != 204 {
		t.Errorf("saving a position: %d", code)
	}
	if _, text := s.Ask("GET", "/api/library", ""); !strings.Contains(text, `"at":60`) {
		t.Errorf("the position is missing: %s", text)
	}
	if s.Stats().Watching != 0 {
		t.Error("counts the app itself as somebody watching the website")
	}
	if code, _ := s.Ask("GET", "/api/captions/nothing", ""); code != 404 {
		t.Errorf("missing video: %d", code)
	}
	if ask(s, "GET", "/api/library", "", nil).StatusCode != 401 {
		t.Error("lets strangers in")
	}
}
