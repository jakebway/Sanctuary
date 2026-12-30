package media

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestKeepInside(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("needs ffmpeg")
	}
	s, l := setup(t)
	c := signIn(t, s)
	subs := func(name, text string) string {
		p := filepath.Join(t.TempDir(), name)
		os.WriteFile(p, []byte("1\n00:00:01,000 --> 00:00:02,000\n"+text+"\n"), 0o644)
		return p
	}
	film := filepath.Join(l.MediaDir, "Film.mp4")
	out, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "color=size=64x64:duration=3", "-i", subs("a.srt", "Hello & bye"), "-i", subs("b.srt", "Hallo"),
		"-map", "0", "-map", "1", "-map", "2", "-c:s", "mov_text", "-metadata:s:s:0", "language=eng", "-metadata:s:s:1", "language=ger", film).CombinedOutput()
	if err != nil {
		t.Skip(string(out))
	}
	l.Refresh()
	id := ""
	for _, it := range l.Items() {
		if it.File == "Film.mp4" {
			id = it.ID
		}
	}
	ask(s, "POST", "/api/choices", `{"caption-`+id+`":"t1"}`, c)
	if n := s.KeepInside(id); n != 2 {
		t.Fatalf("got %d tracks", n)
	}
	if n := s.KeepInside(id); n != 2 { // a second time adds nothing
		t.Fatalf("got %d tracks the second time", n)
	}
	files, _ := filepath.Glob(filepath.Join(l.MediaDir, "Captions", "Film.mp4", "*"))
	if len(files) != 2 {
		t.Fatalf("got %v", files)
	}
	chosen := text(ask(s, "GET", "/api/choices", "", c))
	for _, caption := range captionList(t, s, id, c) {
		if caption.Lang == "ger" && caption.Source == "added" && !strings.Contains(chosen, caption.Key) {
			t.Errorf("the choice didn't follow: %s, want %s", chosen, caption.Key)
		}
	}
	if s.KeepInside("nothing") != -1 {
		t.Error("found captions in a missing video")
	}
}

func TestLightened(t *testing.T) {
	s, l := setup(t)
	it := l.Items()[0]
	check := func(want bool, why string) {
		t.Helper()
		l.Refresh()
		if got := l.Items()[0].Lightened; got != want {
			t.Errorf("%s: got %v", why, got)
		}
	}
	check(false, "untouched")
	os.WriteFile(l.SmallFile(it.ID), []byte("small"), 0o644)
	check(true, "with a lighter version")
	os.Remove(l.SmallFile(it.ID))
	os.WriteFile(filepath.Join(s.stateDir, "lightened.json"), []byte(`{"`+it.ID+`":10}`), 0o600)
	check(true, "after it took the original's place")
	os.WriteFile(filepath.Join(l.MediaDir, it.File), []byte("another film"), 0o644)
	check(false, "a different file with the same name")
}

func TestPlayers(t *testing.T) {
	s, _ := setup(t)
	c := signIn(t, s)
	ask(s, "POST", "/api/player", `{"id":"aaaaaaaa","lighter":true}`, c)
	ask(s, "POST", "/api/player", `{"id":"bbbbbbbb","lighter":false}`, c)
	if st := s.Stats(); st.Players != 2 || st.Without != 1 {
		t.Errorf("got %+v", st)
	}
	os.WriteFile(s.playersFile(), []byte(`{"bbbbbbbb":{"lighter":false,"when":1}}`), 0o600)
	if st := s.Stats(); st.Players != 0 || st.Without != 0 {
		t.Errorf("remembered too long: %+v", st)
	}
	if ask(s, "POST", "/api/player", `{"id":"../x","lighter":true}`, c).StatusCode != 400 || ask(s, "POST", "/api/player", `{"id":"cccccccc"}`, nil).StatusCode != 401 {
		t.Error("let something through")
	}
}
