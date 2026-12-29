package media

import (
	"encoding/json"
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
	s := New(Config{MediaDir: dir, ArtDir: t.TempDir(), SmallDir: t.TempDir(), StateDir: t.TempDir(), Password: "open sesame", Secret: "s"})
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
	for _, path := range []string{"/api/library", "/media/" + id, "/art/" + id, "/api/captions/" + id, "/captions/" + id + "/f1"} {
		if r := ask(s, "GET", path, "", nil); r.StatusCode != 401 {
			t.Errorf("%s gave %d without signing in", path, r.StatusCode)
		}
	}
	for _, path := range []string{"/api/position/", "/api/rename/", "/api/art/", "/api/captions/"} {
		if r := ask(s, "POST", path+id, "{}", nil); r.StatusCode != 401 {
			t.Errorf("%s gave %d", path, r.StatusCode)
		}
	}
	fake := []*http.Cookie{{Name: cookieName, Value: "9999999999.deadbeef"}}
	if r := ask(s, "GET", "/api/library", "", fake); r.StatusCode != 401 {
		t.Errorf("forged cookie gave %d", r.StatusCode)
	}
}

func TestLibraryOnlyListsMedia(t *testing.T) {
	_, l := setup(t)
	items := l.Items()
	if len(items) != 1 || items[0].Title != "Lake Day" || items[0].Folder != "Trips" {
		t.Fatalf("got %+v", items)
	}
}

func TestSeeking(t *testing.T) {
	s, l := setup(t)
	id, c := l.Items()[0].ID, signIn(t, s)
	r := ask(s, "GET", "/media/"+id, "", c, "Range", "bytes=3-5")
	body, _ := io.ReadAll(r.Body)
	if r.StatusCode != 206 || string(body) != "345" || r.Header.Get("Content-Range") != "bytes 3-5/10" {
		t.Errorf("range gave %d %q %q", r.StatusCode, body, r.Header.Get("Content-Range"))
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
	again := New(Config{MediaDir: l.MediaDir, StateDir: s.stateDir, Password: "open sesame", Secret: "s"})
	body, _ := io.ReadAll(ask(again, "GET", "/api/library", "", c).Body)
	if !strings.Contains(string(body), `"at":60`) {
		t.Errorf("position lost: %s", body)
	}
}

func text(r *http.Response) string { b, _ := io.ReadAll(r.Body); return string(b) }

func captionList(t *testing.T, s *Server, id string, c []*http.Cookie) []Caption {
	t.Helper()
	var list []Caption
	if err := json.NewDecoder(ask(s, "GET", "/api/captions/"+id, "", c).Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	return list
}

func TestCaptionFiles(t *testing.T) {
	s, l := setup(t)
	id, c := l.Items()[0].ID, signIn(t, s)
	list := captionList(t, s, id, c)
	if len(list) != 1 || list[0].Lang != "en" || list[0].Source != "file" {
		t.Fatalf("got %+v", list)
	}
	if v := text(ask(s, "GET", "/captions/"+id+"/"+list[0].Key, "", c)); !strings.Contains(v, "00:00:01.500 --> 00:00:02.000\nHi") {
		t.Errorf("got %q", v)
	}
	if r := ask(s, "DELETE", "/api/captions/"+id+"/"+list[0].Key, "", c); r.StatusCode != 404 {
		t.Error("the website must not delete the owner's files")
	}
	if r := ask(s, "POST", "/api/captions/"+id+"?name=x.srt", "just some words", c); r.StatusCode != 422 {
		t.Errorf("nonsense gave %d", r.StatusCode)
	}
	r := ask(s, "POST", "/api/captions/"+id+"?name=..%2F..%2FMy%20French.srt", "1\n00:00:01,000 --> 00:00:02,000\n<script>x</script>Oui\n", c)
	if r.StatusCode != 200 {
		t.Fatalf("adding gave %d", r.StatusCode)
	}
	list = captionList(t, s, id, c)
	if len(list) != 2 || list[1].Source != "added" || !strings.HasSuffix(list[1].Name, "My French") {
		t.Fatalf("got %+v", list)
	}
	if v := text(ask(s, "GET", "/captions/"+id+"/"+list[1].Key, "", c)); strings.Contains(v, "<script") || !strings.Contains(v, "Oui") {
		t.Errorf("got %q", v)
	}
	if got, _ := filepath.Glob(filepath.Join(l.MediaDir, "Captions", filepath.FromSlash(l.Items()[0].File), "*.srt")); len(got) != 1 {
		t.Errorf("not in the Captions folder: %v", got)
	}
	ask(s, "POST", "/api/captions/"+id+"?name=..%2F..%2FMy%20French.srt", "1\n00:00:01,000 --> 00:00:02,000\nNon & oui\n", c)
	list = captionList(t, s, id, c)
	if len(list) != 3 {
		t.Fatalf("captions with the same name replaced each other: %+v", list)
	}
	ask(s, "DELETE", "/api/captions/"+id+"/"+list[2].Key, "", c)
	ask(s, "DELETE", "/api/captions/"+id+"/"+list[1].Key, "", c)
	if _, err := os.Stat(filepath.Join(l.MediaDir, "Captions")); err == nil {
		t.Error("left an empty folder behind")
	}
	if list = captionList(t, s, id, c); len(list) != 1 {
		t.Errorf("not deleted: %+v", list)
	}
}

func TestCaptionsInsideMovies(t *testing.T) {
	s, l := setup(t)
	for _, name := range []string{"captions.mkv", "captions.mp4"} {
		data, _ := os.ReadFile("testdata/" + name)
		os.WriteFile(filepath.Join(l.MediaDir, name), data, 0o644)
	}
	l.Refresh()
	c := signIn(t, s)
	for _, it := range l.Items() {
		if !strings.HasPrefix(it.File, "captions.") {
			continue
		}
		list := captionList(t, s, it.ID, c)
		want := map[string]int{"mkv": 3, "mp4": 2}[it.Ext]
		if len(list) != want || list[0].Lang != "eng" || list[want-1].Lang != "spa" {
			t.Fatalf("%s: %+v", it.File, list)
		}
		for range 2 { // the second time comes from the saved copy
			for _, one := range list {
				v := text(ask(s, "GET", "/captions/"+it.ID+"/"+one.Key, "", c))
				if one.Lang == "spa" {
					if !strings.Contains(v, "00:00:01.000 --> 00:00:02.000\nHola") {
						t.Errorf("%s spa: %q", it.File, v)
					}
				} else if !strings.Contains(v, "00:00:01.000 --> 00:00:02.500\nHello ") || !strings.Contains(v, "Tom &amp; Jerry\nsecond line") {
					t.Errorf("%s %s: %q", it.File, one.Lang, v)
				}
			}
		}
	}
}

func TestDamagedMoviesDontCrash(t *testing.T) {
	for _, name := range []string{"captions.mkv", "captions.mp4"} {
		good, _ := os.ReadFile("testdata/" + name)
		for i := 0; i < len(good); i += 7 {
			for _, v := range []byte{0, 0x7F, 0xFF} {
				bad := append([]byte{}, good...)
				bad[i] = v
				r := strings.NewReader(string(bad))
				tracks, _ := findTextTracks(r, int64(len(bad)))
				for _, t := range tracks {
					readTextTrack(r, int64(len(bad)), t)
				}
			}
		}
	}
}

func TestOldEncodings(t *testing.T) {
	v := writeVTT(parseCues([]byte("1\n00:00:01,000 --> 00:00:02,000\ncaf\xe9\n")))
	if !strings.Contains(v, "café") {
		t.Errorf("%q", v)
	}
}

func TestTidyTitles(t *testing.T) {
	for in, want := range map[string]string{
		"You Can See Everything_1080p":     "You Can See Everything",
		"Big.Buck.Bunny.2008.1080p.BluRay": "Big Buck Bunny (2008)",
		"The.Office.S02E03.720p.WEB":       "The Office S02E03",
		"My.Home_Movie":                    "My Home Movie",
		"Beach day 2019":                   "Beach day 2019",
		"1080p":                            "1080p",
	} {
		if got := cleanTitle(in); got != want {
			t.Errorf("%q became %q, want %q", in, got, want)
		}
	}
}

func TestRename(t *testing.T) {
	s, l := setup(t)
	id, c := l.Items()[0].ID, signIn(t, s)
	if r := ask(s, "POST", "/api/rename/"+id, `{"title":"  S.W.A.T:  The /Lake/ "}`, c); r.StatusCode != 204 {
		t.Fatalf("rename gave %d", r.StatusCode)
	}
	if it := l.Items()[0]; it.Title != "S.W.A.T: The /Lake/" || it.ID != id || it.File != "Trips/Lake.Day.mp4" {
		t.Errorf("got %+v", it)
	}
	ask(s, "POST", "/api/rename/"+id, `{"title":""}`, c)
	if it := l.Items()[0]; it.Title != "Lake Day" {
		t.Errorf("empty title gave %q", it.Title)
	}
}

func TestSmallCopyAndArt(t *testing.T) {
	s, l := setup(t)
	id, c := l.Items()[0].ID, signIn(t, s)
	os.WriteFile(l.SmallFile(id), []byte("small"), 0o644)
	l.Refresh()
	if it := l.Items()[0]; it.Small != 5 {
		t.Fatalf("got %+v", it)
	}
	if v := text(ask(s, "GET", "/media/"+id+"?v=small", "", c)); v != "small" {
		t.Errorf("got %q", v)
	}
	if v := text(ask(s, "GET", "/media/"+id, "", c)); v != "0123456789" {
		t.Errorf("got %q", v)
	}
	if r := ask(s, "POST", "/api/art/"+id, "<html>", c); r.StatusCode != 400 {
		t.Errorf("not a picture gave %d", r.StatusCode)
	}
	if r := ask(s, "POST", "/api/art/"+id, "\xff\xd8\xff....", c); r.StatusCode != 204 {
		t.Errorf("picture gave %d", r.StatusCode)
	}
	if !l.Items()[0].Art {
		t.Error("picture not kept")
	}
}

func TestOldCaptionsMoveToTheLibrary(t *testing.T) {
	s, l := setup(t)
	id, c := l.Items()[0].ID, signIn(t, s)
	os.MkdirAll(s.cacheDir(id), 0o700)
	os.WriteFile(filepath.Join(s.cacheDir(id), "found-A%2FB.eng.vtt"), []byte("WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nHello &amp; bye\n"), 0o600)
	list := captionList(t, s, id, c)
	if len(list) != 2 || list[1].Source != "found" || list[1].Lang != "eng" || list[1].Name != "A B" {
		t.Fatalf("got %+v", list)
	}
	if v := text(ask(s, "GET", "/captions/"+id+"/"+list[1].Key, "", c)); !strings.Contains(v, "Hello &amp; bye") {
		t.Errorf("got %q", v)
	}
}

func TestChoicesAreShared(t *testing.T) {
	s, _ := setup(t)
	c := signIn(t, s)
	if ask(s, "GET", "/api/choices", "", nil).StatusCode != 401 {
		t.Error("strangers can read choices")
	}
	ask(s, "POST", "/api/choices", `{"caption-auto":true,"caption-language":"fr"}`, c)
	ask(s, "POST", "/api/choices", `{"caption-language":null,"caption-look":{"size":1.2}}`, c)
	if got := strings.TrimSpace(text(ask(s, "GET", "/api/choices", "", c))); got != `{"caption-auto":true,"caption-look":{"size":1.2}}` {
		t.Errorf("got %s", got)
	}
	if ask(s, "POST", "/api/choices", `{"password":"x"}`, c).StatusCode != 400 {
		t.Error("stored something else")
	}
}
