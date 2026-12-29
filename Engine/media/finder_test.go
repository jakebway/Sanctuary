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

func TestGuesses(t *testing.T) {
	for in, want := range map[string]guess{
		"Big.Buck.Bunny.2008.1080p.BluRay.x264-GRP": {name: "Big Buck Bunny", year: 2008},
		"Big Buck Bunny (2008)":                     {name: "Big Buck Bunny", year: 2008},
		"The.Office.US.S02E03.720p.WEB-DL":          {name: "The Office US", season: 2, episode: 3},
		"The Office - 2x03 - The Fire":              {name: "The Office", season: 2, episode: 3},
		"1917":                                      {name: "1917"},
		"2012 (2009)":                               {name: "2012", year: 2009},
		"Blade Runner 2049 2017 2160p":              {name: "Blade Runner 2049", year: 2017},
		"[Group] Some Show S01E12 [1080p]":          {name: "Some Show", season: 1, episode: 12},
		"IMG_1234":                                  {name: "IMG 1234"},
		"WebMaster":                                 {name: "WebMaster"},
	} {
		if got := guessFrom(in); got != want {
			t.Errorf("%q: got %+v, want %+v", in, got, want)
		}
	}
	g := guesses(Item{Title: "S02E03", File: "Movies/The Office/Season 2/S02E03.mkv", Folder: "Movies/The Office/Season 2"})
	if len(g) != 1 || g[0] != (guess{name: "The Office", season: 2, episode: 3}) {
		t.Errorf("from folders: %+v", g)
	}
}

// standIn plays the part of both online services.
func standIn(t *testing.T, asked *[]string) *httptest.Server {
	mux := http.NewServeMux()
	var self *httptest.Server
	mux.HandleFunc("/catalog/", func(w http.ResponseWriter, r *http.Request) {
		*asked = append(*asked, r.URL.Path)
		if strings.Contains(r.URL.Path, "/movie/") {
			io.WriteString(w, `{"metas":[{"id":"tt9999999","name":"Lake Day","releaseInfo":"1950"},{"id":"tt1111111","name":"The Lake Day!","releaseInfo":"2020"},{"id":"evil","name":"Lake Day"}]}`)
		} else {
			io.WriteString(w, `{"metas":[{"id":"tt2222222","name":"Lake Show","releaseInfo":"2001-2005"}]}`)
		}
	})
	mux.HandleFunc("/subtitles/", func(w http.ResponseWriter, r *http.Request) {
		*asked = append(*asked, r.URL.Path)
		json.NewEncoder(w).Encode(map[string]any{"subtitles": []map[string]any{
			{"id": "1", "url": self.URL + "/file/1", "lang": "eng", "m": "i", "movieReleaseName": "Lake.Day.Other", "fpsMilli": 24000},
			{"id": "2", "url": self.URL + "/file/2", "lang": "eng", "m": "h", "movieReleaseName": "Whatever"},
			{"id": "3", "url": "https://evil.example/x", "lang": "eng", "m": "h"},
			{"id": "4", "url": self.URL + "/file/4", "lang": "fre", "m": "i", "movieReleaseName": "Lake.Day.2020.1080p.GRP"},
		}})
	})
	mux.HandleFunc("/file/", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "1\n00:00:01,000 --> 00:00:02,000\nOnline "+strings.TrimPrefix(r.URL.Path, "/file/")+"\n")
	})
	self = httptest.NewServer(mux)
	t.Cleanup(self.Close)
	return self
}

func TestOnlineCaptions(t *testing.T) {
	s, l := setup(t)
	os.Rename(filepath.Join(l.MediaDir, "Trips", "Lake.Day.mp4"), filepath.Join(l.MediaDir, "Trips", "Lake.Day.2020.1080p.GRP.mp4"))
	os.WriteFile(filepath.Join(l.MediaDir, "Trips", "Lake.Day.2020.1080p.GRP.mp4"), make([]byte, 200<<10), 0o644)
	l.Refresh()
	var asked []string
	web := standIn(t, &asked)
	s.Finder.Titles, s.Finder.Captions, s.Finder.Hosts = web.URL, web.URL, []string{"127.0.0.1"}
	id, c := l.Items()[0].ID, signIn(t, s)

	var got struct {
		Match    *Match
		Captions []Online
	}
	json.NewDecoder(ask(s, "GET", "/api/online/"+id, "", c).Body).Decode(&got)
	if got.Match == nil || got.Match.IMDb != "tt1111111" {
		t.Fatalf("wrong movie: %+v (asked %v)", got.Match, asked)
	}
	if len(got.Captions) != 3 || got.Captions[0].ID != "2" || got.Captions[1].ID != "4" {
		t.Fatalf("wrong order or a bad address got in: %+v", got.Captions)
	}
	if last := asked[len(asked)-1]; !strings.HasSuffix(last, "/videoHash=0000000000032000&videoSize=204800.json") {
		t.Errorf("no fingerprint in %q", last)
	}
	if r := ask(s, "POST", "/api/online/"+id+"/3", "", c); r.StatusCode != 404 {
		t.Errorf("a refused address gave %d", r.StatusCode)
	}
	if r := ask(s, "POST", "/api/online/"+id+"/4", "", c); r.StatusCode != 200 {
		t.Fatalf("attaching gave %d", r.StatusCode)
	}
	list := captionList(t, s, id, c)
	if len(list) != 1 || list[0].Source != "found" || list[0].Lang != "fre" || list[0].Name != "Lake.Day.2020.1080p.GRP" {
		t.Fatalf("got %+v", list)
	}
	if v := text(ask(s, "GET", "/captions/"+id+"/"+list[0].Key, "", c)); !strings.Contains(v, "Online 4") {
		t.Errorf("got %q", v)
	}
	if r := ask(s, "DELETE", "/api/captions/"+id+"/"+list[0].Key, "", c); r.StatusCode != 204 {
		t.Errorf("removing gave %d", r.StatusCode)
	}

	// Choosing another title sticks.
	if r := ask(s, "POST", "/api/match/"+id, `{"imdb":"tt2222222","name":"Lake Show","series":true,"season":2,"episode":3}`, c); r.StatusCode != 204 {
		t.Fatalf("choosing gave %d", r.StatusCode)
	}
	ask(s, "GET", "/api/online/"+id, "", c)
	if last := asked[len(asked)-1]; !strings.HasPrefix(last, "/subtitles/series/tt2222222:2:3") {
		t.Errorf("asked %q", last)
	}
	if r := ask(s, "POST", "/api/match/"+id, `{"imdb":"../../x"}`, c); r.StatusCode != 400 {
		t.Errorf("nonsense gave %d", r.StatusCode)
	}
}

func TestHomeVideosStayUnmatched(t *testing.T) {
	s, l := setup(t)
	os.Rename(filepath.Join(l.MediaDir, "Trips", "Lake.Day.mp4"), filepath.Join(l.MediaDir, "Trips", "IMG_1234.mp4"))
	l.Refresh()
	var asked []string
	web := standIn(t, &asked)
	s.Finder.Titles, s.Finder.Captions, s.Finder.Hosts = web.URL, web.URL, []string{"127.0.0.1"}
	v := text(ask(s, "GET", "/api/online/"+l.Items()[0].ID, "", signIn(t, s)))
	if !strings.Contains(v, `"match":null`) || !strings.Contains(v, `"suggestion":"IMG 1234"`) {
		t.Errorf("got %s", v)
	}
}

// Tries the real services. Trouble only shows up as WARNING in the log, since an outage there shouldn't stop a build.
func TestRealServices(t *testing.T) {
	if os.Getenv("CI") == "" {
		t.Skip("needs the internet")
	}
	f, ctx := newFinder(), t.Context()
	for title, want := range map[string]string{"Big Buck Bunny (2008)": "tt1254207", "The.Office.S02E03.720p": "tt0386676", "Inception": "tt1375666"} {
		it := Item{ID: title, Title: title, File: title + ".mkv"}
		m, err := f.identify(ctx, it)
		if err != nil || m == nil || m.IMDb != want {
			t.Logf("WARNING %s: %+v %v", title, m, err)
			continue
		}
		list, err := f.list(ctx, *m, it, "")
		if err != nil || len(list) == 0 {
			t.Logf("WARNING %s: no captions, %v", title, err)
			continue
		}
		data, err := f.get(ctx, list[0].url, maxCaptionFile)
		if err != nil {
			t.Logf("WARNING %s: %v", title, err)
			continue
		}
		vtt, err := toVTT(data)
		t.Logf("%s: %s (%s), %d captions, first: %+v, %d bytes of text, %v", title, m.Name, m.Year, len(list), list[0], len(vtt), err)
		if err != nil {
			t.Logf("WARNING %s: unreadable", title)
		}
	}
}
