package media

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setup(t *testing.T) (*Server, *Library) {
	t.Helper()
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "Trips"), 0o755)
	os.WriteFile(filepath.Join(dir, "Trips", "Lake.Day.mp4"), []byte("0123456789"), 0o644)
	os.WriteFile(filepath.Join(dir, "Trips", "Lake.Day.en.srt"), []byte("1\r\n00:00:01,500 --> 00:00:02,000\r\nHi\r\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("private"), 0o644)
	os.WriteFile(filepath.Join(dir, ".hidden.mp4"), []byte("private"), 0o644)
	os.Symlink("/etc/passwd", filepath.Join(dir, "link.mp4"))
	s := New(Config{MediaDir: dir, StateDir: t.TempDir(), Password: "open sesame", Secret: "s"})
	return s, s.Library
}

func ask(s *Server, method, path, body string, cookies []*http.Cookie, header ...string) *http.Response {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	for _, c := range cookies {
		r.AddCookie(c)
	}
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w.Result()
}

func signIn(t *testing.T, s *Server) []*http.Cookie {
	t.Helper()
	r := ask(s, "POST", "/api/login", `{"password":"open sesame"}`, nil)
	if r.StatusCode != 200 {
		t.Fatalf("login gave %d", r.StatusCode)
	}
	return r.Cookies()
}

func TestStrangersSeeNothing(t *testing.T) {
	s, l := setup(t)
	id := l.Items()[0].ID
	for _, path := range []string{"/api/library", "/api/speed", "/media/" + id, "/art/" + id, "/subs/" + id} {
		if r := ask(s, "GET", path, "", nil); r.StatusCode != 401 {
			t.Errorf("%s gave %d without signing in", path, r.StatusCode)
		}
	}
	if r := ask(s, "POST", "/api/position/"+id, "{}", nil); r.StatusCode != 401 {
		t.Errorf("position gave %d", r.StatusCode)
	}
	fake := []*http.Cookie{{Name: cookieName, Value: "9999999999.deadbeef"}}
	if r := ask(s, "GET", "/api/library", "", fake); r.StatusCode != 401 {
		t.Errorf("forged cookie gave %d", r.StatusCode)
	}
}

func TestLibraryOnlyListsMedia(t *testing.T) {
	_, l := setup(t)
	items := l.Items()
	if len(items) != 1 || items[0].Title != "Lake Day" || items[0].Folder != "Trips" || !items[0].Subs {
		t.Fatalf("got %+v", items)
	}
}

func TestSeekingAndSubtitles(t *testing.T) {
	s, l := setup(t)
	id, c := l.Items()[0].ID, signIn(t, s)
	r := ask(s, "GET", "/media/"+id, "", c, "Range", "bytes=3-5")
	body, _ := io.ReadAll(r.Body)
	if r.StatusCode != 206 || string(body) != "345" || r.Header.Get("Content-Range") != "bytes 3-5/10" {
		t.Errorf("range gave %d %q %q", r.StatusCode, body, r.Header.Get("Content-Range"))
	}
	body, _ = io.ReadAll(ask(s, "GET", "/subs/"+id, "", c).Body)
	if !strings.HasPrefix(string(body), "WEBVTT") || !strings.Contains(string(body), "00:00:01.500") {
		t.Errorf("subtitles: %q", body)
	}
	if r := ask(s, "GET", "/media/..%2F..%2Fetc%2Fpasswd", "", c); r.StatusCode != 404 {
		t.Errorf("escape gave %d", r.StatusCode)
	}
}

func TestGuessingIsSlowed(t *testing.T) {
	s, _ := setup(t)
	for range triesEach {
		if r := ask(s, "POST", "/api/login", `{"password":"nope"}`, nil); r.StatusCode != 403 {
			t.Fatalf("wrong password gave %d", r.StatusCode)
		}
	}
	if r := ask(s, "POST", "/api/login", `{"password":"open sesame"}`, nil); r.StatusCode != 429 {
		t.Errorf("after too many tries got %d", r.StatusCode)
	}
}

func TestNewPasswordSignsEveryoneOut(t *testing.T) {
	s, _ := setup(t)
	c := signIn(t, s)
	s.SetPassword("s", "another one")
	if r := ask(s, "GET", "/api/library", "", c); r.StatusCode != 401 {
		t.Errorf("old sign-in still works: %d", r.StatusCode)
	}
	s.SetPassword("s", "")
	if r := ask(s, "POST", "/api/login", `{"password":""}`, nil); r.StatusCode == 200 {
		t.Error("an empty password must never let anyone in")
	}
}

func TestPositionIsRemembered(t *testing.T) {
	s, l := setup(t)
	id, c := l.Items()[0].ID, signIn(t, s)
	ask(s, "POST", "/api/position/"+id, `{"at":60,"duration":600}`, c)
	again := New(Config{MediaDir: l.Root, StateDir: s.stateDir, Password: "open sesame", Secret: "s"})
	body, _ := io.ReadAll(ask(again, "GET", "/api/library", "", c).Body)
	if !strings.Contains(string(body), `"at":60`) {
		t.Errorf("position lost: %s", body)
	}
}
