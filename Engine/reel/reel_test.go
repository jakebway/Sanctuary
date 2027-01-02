//go:build reel && reeltest

package reel

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Each file must come out with every frame once, in order, without holes in the sound, wherever you jump in.
func TestFilms(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("needs ffmpeg")
	}
	picture := "testsrc2=size=320x180:rate=24000/1001:duration=20"
	for name, how := range map[string]string{
		"h264.mkv":  "-map 0 -map 1 -map 1 -c:v libx264 -preset ultrafast -bf 3 -g 60 -c:a:0 ac3 -c:a:1 flac -metadata:s:a:0 language=eng -metadata:s:a:1 language=ger",
		"plain.mp4": "-map 0 -map 1 -c:v libx264 -preset ultrafast -bf 3 -g 60 -c:a aac",
		"aac.mkv":   "-map 0 -map 1 -c:v libx264 -preset ultrafast -c:a aac",
		"blind.mkv": "-map 0 -map 1 -c:v libx264 -preset ultrafast -g 48 -c:a aac -live 1",
		"divx.avi":  "-map 0 -map 1 -c:v mpeg4 -bf 2 -c:a mp3",
		"old.mpg":   "-map 0 -map 1 -c:v mpeg2video -c:a mp2",
		"tv.ts":     "-map 0 -map 1 -c:v libx264 -preset ultrafast -g 48 -c:a aac",
		"w.wmv":     "-map 0 -map 1 -c:v wmv2 -b:v 2M -c:a wmav2",
		"flash.flv": "-map 0 -map 1 -c:v flv -ar 44100 -c:a mp3",
		"song.ogg":  "-map 1 -c:a libvorbis",
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), name)
			args := append([]string{"-v", "error", "-f", "lavfi", "-i", picture, "-f", "lavfi", "-i", "sine=frequency=440:duration=20:sample_rate=48000"}, append(strings.Fields(how), path)...)
			if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
				t.Skipf("can't make the sample: %s", out)
			}
			check(t, path, 479, 20)
		})
	}
}

// TestFile looks at real files: SANCTUARY_FILES=a.mkv,b.avi
func TestFile(t *testing.T) {
	for _, path := range strings.Split(os.Getenv("SANCTUARY_FILES"), ",") {
		if path != "" {
			t.Run(filepath.Base(path), func(t *testing.T) { check(t, path, 0, 0) })
		}
	}
}

func get(t *testing.T, url string) []byte {
	t.Helper()
	r, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	data, _ := io.ReadAll(r.Body)
	if r.StatusCode != 200 {
		t.Fatalf("%s: %d %s", url, r.StatusCode, data)
	}
	return data
}

func check(t *testing.T, path string, frames int, length float64) {
	url, err := Open(path, true, []Text{{Name: "English", Language: "en", Chosen: true, Read: func() (string, error) { return "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nHello\n", nil }}})
	if err != nil {
		t.Fatal(err)
	}
	defer Close()
	f := now
	base := url[:strings.LastIndex(url, "/")+1]
	t.Logf("%.2f s, %d pieces\n%s", f.length, len(f.starts), get(t, url))
	if f.picture != nil {
		if got := string(get(t, base+"s0.vtt")); got != "WEBVTT\nX-TIMESTAMP-MAP=MPEGTS:900000,LOCAL:00:00:00.000\n\n00:00:01.000 --> 00:00:02.000\nHello\n" || !strings.Contains(string(get(t, base+"s0.m3u8")), "s0.vtt") {
			t.Errorf("captions: %q", got)
		}
	}
	for _, k := range append([]*track{f.picture}, f.sounds...) {
		if k == nil {
			continue
		}
		t.Logf("%s: %s, copied %v", k.name, k.codec, k.copied)
		whole := get(t, base+k.name+"/head.mp4")
		separate := append([]byte{}, whole...)
		sizes := 0
		for i := range f.starts {
			piece := get(t, fmt.Sprintf("%s%s/%d.m4s", base, k.name, i))
			whole = append(whole, piece...)
			sizes += len(piece)
		}
		for i := len(f.starts) - 1; i >= 0; i-- { // backwards, so that each one is a jump
			piece := get(t, fmt.Sprintf("%s%s/%d.m4s", base, k.name, i))
			separate = append(separate, piece...)
		}
		file := filepath.Join(t.TempDir(), k.name+".mp4")
		os.WriteFile(file, whole, 0o644)
		if dir := os.Getenv("SANCTUARY_KEEP"); dir != "" {
			os.WriteFile(filepath.Join(dir, filepath.Base(path)+"."+k.name+".mp4"), whole, 0o644)
		}
		count, first, last := walk(t, file, k == f.picture)
		t.Logf("%s: %d packets from %.3f to %.3f", k.name, count, first, last)
		if k == f.picture && frames > 0 && (count < frames-1 || count > frames+1) {
			t.Errorf("%d frames instead of %d", count, frames)
		}
		if length > 0 && (last-first < length-0.3 || last-first > length+4.1) {
			t.Errorf("%s lasts %.2f s", k.name, last-first)
		}
		os.WriteFile(file, separate, 0o644)
		if n := len(packets(t, file)); n < count-len(f.starts) || n > count+len(f.starts) {
			t.Errorf("%s: %d packets when jumping, %d in a row", k.name, n, count)
		}
		if out, err := exec.Command("ffmpeg", "-v", "error", "-i", file, "-f", "null", "-").CombinedOutput(); err != nil || strings.Contains(string(out), "rror while decoding") {
			t.Errorf("%s: %v %s", k.name, err, out)
		}
	}
}

func packets(t *testing.T, file string) [][3]float64 {
	out, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "packet=pts_time,dts_time,duration_time", "-of", "csv=p=0", file).Output()
	if err != nil {
		t.Fatal(err)
	}
	var all [][3]float64
	for _, line := range strings.Fields(string(out)) {
		var p [3]float64
		for i, s := range strings.SplitN(line, ",", 4) {
			if i < 3 {
				p[i], _ = strconv.ParseFloat(s, 64)
			}
		}
		all = append(all, p)
	}
	return all
}

func walk(t *testing.T, file string, picture bool) (count int, first, last float64) {
	all := packets(t, file)
	holes, usual := 0, 0.0
	if len(all) > 2 {
		usual = (all[len(all)-1][1] - all[0][1]) / float64(len(all)-1)
	}
	seen := map[int]bool{}
	for i, p := range all {
		if i == 0 {
			first = p[0]
		}
		first, last = min(first, p[0]), max(last, p[0]+p[2])
		if seen[int(p[0]*1000+0.5)] && picture {
			t.Errorf("two frames at %.3f", p[0])
		}
		seen[int(p[0]*1000+0.5)] = true
		if i > 0 {
			d := p[1] - all[i-1][1] - all[i-1][2]
			if all[i-1][2] == 0 { // ffprobe doesn't always tell
				d -= usual
			}
			if d < -0.002 || d > 0.003 {
				if holes++; holes < 5 {
					t.Logf("at %.3f: %+.4f s off", p[0], d)
				}
			}
		}
	}
	if holes > 0 {
		t.Errorf("%d holes or overlaps", holes)
	}
	return len(all), first, last
}
