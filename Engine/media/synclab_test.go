package media

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// SYNCLAB is a folder of NAME.s16 (8 kHz mono sound) and NAME*.srt
func TestSyncLab(t *testing.T) {
	dir := os.Getenv("SYNCLAB")
	if dir == "" {
		t.Skip()
	}
	films, _ := filepath.Glob(dir + "/*.s16")
	heard := map[string]voices{}
	for _, f := range films {
		raw, _ := os.ReadFile(f)
		pcm := make([]int16, len(raw)/2)
		for i := range pcm {
			pcm[i] = int16(binary.LittleEndian.Uint16(raw[2*i:]))
		}
		length := float64(len(pcm)) / 8000
		v := make(voices, int(length*ticks)+50)
		for _, w := range windows(length) {
			l := &listener{}
			a := int(w[0] * 8000)
			l.hear(pcm[a:min(len(pcm), a+int(w[1]*8000))])
			l.write(v, int(w[0]*ticks))
		}
		heard[strings.TrimSuffix(filepath.Base(f), ".s16")] = v
		t.Logf("LAB %s: %.0f min", filepath.Base(f), length/60)
	}
	subs, _ := filepath.Glob(dir + "/*.srt")
	for _, sub := range subs {
		data, _ := os.ReadFile(sub)
		name := strings.TrimSuffix(filepath.Base(sub), ".srt")
		film, _, _ := strings.Cut(name, "__")
		for other, v := range heard {
			cues := parseCues(data)
			began := time.Now()
			fit, clear := align(v, cues)
			took := time.Since(began)
			if other != film {
				t.Logf("LAB   WRONG FILM %-28s on %-10s clear %.1f", name, other, clear)
				continue
			}
			t.Logf("LAB %-34s %4d cues: scale %.4f shift %6.2f clear %.1f (%s)", name, len(cues), fit.Scale, fit.Shift, clear, took.Round(time.Millisecond))
			for _, bad := range []Timing{{Scale: 1, Shift: 12.3}, {Scale: 1, Shift: -41}, {Scale: 25 / (24000. / 1001), Shift: 3}} {
				c := parseCues(data)
				bad.apply(c)
				got, cl := align(v, c)
				worst := 0.0
				orig := parseCues(data)
				for i := range c {
					if c[i].start == 0 {
						continue
					}
					now := c[i].start.Seconds()*got.Scale + got.Shift
					worst = max(worst, math.Abs(now-(orig[i].start.Seconds()*fit.Scale+fit.Shift)))
				}
				t.Logf("LAB      broken by %.4f %+.1f -> off by at most %.2f s, clear %.1f", bad.Scale, bad.Shift, worst, cl)
			}
		}
	}
}

func TestLabFetch(t *testing.T) {
	dir := os.Getenv("SYNCLAB")
	if dir == "" {
		t.Skip()
	}
	f, ctx := newFinder(), t.Context()
	for name, m := range map[string]Match{"living": {IMDb: "tt0063350"}, "charade": {IMDb: "tt0056923"}, "friday": {IMDb: "tt0032599"}} {
		if _, err := os.Stat(dir + "/" + name + ".s16"); err != nil {
			continue
		}
		list, err := f.list(ctx, m, Item{ID: name, File: name}, "")
		t.Logf("LAB %s: %d captions %v", name, len(list), err)
		n := 0
		for _, o := range list {
			if o.Lang != "eng" || n == 4 {
				continue
			}
			data, err := f.get(ctx, o.url, maxCaptionFile)
			if err == nil {
				os.WriteFile(dir+"/"+name+"__"+o.ID+".srt", data, 0o644)
				n++
			}
		}
	}
}
