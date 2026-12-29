package media

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// Lines captions up with the voices, the way ffsubsync does (github.com/smacke/ffsubsync): work out when people talk,
// slide the captions back and forth, and keep the position where "somebody talks" and "a caption shows" agree best.
// It also tries the usual frame-rate mix-ups, which make captions drift further off as the movie goes on.

// Ear plays part of a file's sound to hear, as 8000 mono samples a second. The app provides it, because iPhones can
// decode sound and Go can't. False means it couldn't.
type Ear func(path string, start, length float64, hear func([]int16)) bool

// Timing says how to correct captions: new time = old time * Scale + Shift.
type Timing struct {
	Scale float64 `json:"scale"`
	Shift float64 `json:"shift"` // seconds
	Sure  bool    `json:"sure"`
}

const (
	ticks     = 25 // a second. Finer than anyone can notice.
	farthest  = 90 // seconds to try in each direction
	sureScore = 5  // in tests on real films, the right captions scored 5 to 9 and wrong ones up to 4
)

// voices is how much each tick sounds like talking: above 0 more than usual, below 0 less, exactly 0 unknown.
type voices []float32

// listener turns sound into loudness per tick, in the range of voices.
type listener struct {
	out            []float64
	sum            float64
	n              int
	x1, x2, y1, y2 [2]float64
}

func (l *listener) hear(samples []int16) {
	// Two high-pass filters at 300 Hz take out rumble and most of the music's bass.
	const b0, b1, b2, a1, a2 = 0.8463, -1.6926, 0.8463, -1.6689, 0.7163
	for _, s := range samples {
		v := float64(s)
		for i := range 2 {
			y := b0*v + b1*l.x1[i] + b2*l.x2[i] - a1*l.y1[i] - a2*l.y2[i]
			l.x2[i], l.x1[i], l.y2[i], l.y1[i] = l.x1[i], v, l.y1[i], y
			v = y
		}
		l.sum += v * v
		if l.n++; l.n == 8000/ticks {
			l.out = append(l.out, math.Log(l.sum/float64(l.n)+30))
			l.sum, l.n = 0, 0
		}
	}
}

// write compares every tick with its surroundings, so loud scenes don't drown quiet ones, and puts it in v.
func (l *listener) write(v voices, at int) {
	n := len(l.out)
	total := make([]float64, n+1)
	for i, e := range l.out {
		total[i+1] = total[i] + e
	}
	around := func(i int) float64 {
		from, to := max(0, i-6*ticks), min(n, i+6*ticks+1)
		return (total[to] - total[from]) / float64(to-from)
	}
	var spread, middle float64
	for i, e := range l.out {
		spread += math.Pow(e-around(i), 2)
	}
	spread = math.Sqrt(spread/float64(max(n, 1))) + 1e-6
	rel := make([]float64, n)
	for i, e := range l.out {
		rel[i] = math.Max(-1.5, math.Min(1.5, (e-around(i))/spread))
		middle += rel[i]
	}
	middle /= float64(max(n, 1))
	for i, r := range rel {
		if j := at + i; j >= 0 && j < len(v) {
			v[j] = float32(r-middle) + 1e-6
		}
	}
}

// align finds the timing that fits best, and how clearly it stands out from all others.
func align(v voices, cues []cue) (Timing, float64) {
	sums, known := make([]float64, len(v)+1), make([]int32, len(v)+1)
	for i, x := range v {
		sums[i+1], known[i+1] = sums[i]+float64(x), known[i]
		if x != 0 {
			known[i+1]++
		}
	}
	type span struct{ from, to float64 }
	spans := []span{}
	for _, c := range cues {
		if strings.ContainsAny(c.text, "♪♫") || (strings.HasPrefix(c.text, "[") && strings.HasSuffix(c.text, "]")) {
			continue // music and noises aren't talking
		}
		// Captions linger after the words are over. Nobody needs longer than this to say them.
		most := 0.5 + 0.07*float64(utf8.RuneCountInString(c.text))
		from := c.start.Seconds()
		spans = append(spans, span{from, from + math.Min(most, (c.end-c.start).Seconds())})
	}
	// How well the captions fit at every shift from..to, in ticks.
	fit := func(scale float64, from, to int) []float64 {
		scores := make([]float64, to-from+1)
		for o := range scores {
			sum, count := 0.0, 0
			for _, s := range spans {
				a := min(max(int(s.from*scale*ticks)+from+o, 0), len(v))
				b := min(max(int(s.to*scale*ticks)+from+o, 0), len(v))
				sum += sums[b] - sums[a]
				count += int(known[b] - known[a])
			}
			scores[o] = sum / math.Sqrt(float64(max(count, 20*ticks)))
		}
		return scores
	}
	top := func(scores []float64) (at int) {
		for i, s := range scores {
			if s > scores[at] {
				at = i
			}
		}
		return at
	}

	best, bestScore, bestClear := Timing{Scale: 1}, 0.0, 0.0
	for _, scale := range []float64{1, 24000. / 1001 / 25, 25 / (24000. / 1001), 24. / 25, 25. / 24, 24000. / 1001 / 24, 24 / (24000. / 1001)} {
		scores := fit(scale, -farthest*ticks, farthest*ticks)
		at, mean, spread := top(scores), 0.0, 0.0
		for _, s := range scores {
			mean += s / float64(len(scores))
		}
		for _, s := range scores {
			spread += (s - mean) * (s - mean) / float64(len(scores))
		}
		score := scores[at]
		if scale != 1 {
			score *= 0.92 // only with good reason
		}
		if score > bestScore {
			bestScore, bestClear = score, (scores[at]-mean)/(math.Sqrt(spread)+1e-9)
			best = Timing{Scale: scale, Shift: float64(at)/ticks - farthest}
		}
	}

	// Two mix-ups at once, or an odd transfer, leave a slow drift. Try speeds close to the best one, turning around
	// the middle of the movie.
	if bestScore > 0 && len(spans) > 0 {
		coarse, middle := best, spans[len(spans)/2].from
		most := fit(best.Scale, int(best.Shift*ticks), int(best.Shift*ticks))[0] * 1.015
		for k := -30; k <= 30; k++ {
			scale := coarse.Scale * (1 + float64(k)*0.00005)
			from := int((coarse.Shift+(coarse.Scale-scale)*middle)*ticks) - 5*ticks
			scores := fit(scale, from, from+10*ticks)
			if at := top(scores); scores[at] > most {
				most = scores[at]
				best = Timing{Scale: scale, Shift: float64(from+at) / ticks}
			}
		}
	}
	return best, bestClear
}

func (t Timing) apply(cues []cue) {
	fix := func(d time.Duration) time.Duration {
		return max(0, time.Duration((d.Seconds()*t.Scale+t.Shift)*float64(time.Second)))
	}
	for i := range cues {
		cues[i].start, cues[i].end = fix(cues[i].start), fix(cues[i].end)
	}
}

// ---- Listening to a movie

var (
	errNoSound = errors.New("The iPhone can't listen to this video's sound, so captions can't be synced by themselves. Use Timing to move them.")
	errUnsure  = errors.New("These don't clearly fit this video. Another version may fit better.")
)

// windows picks the parts to listen to: everything if it's short, or else six stretches spread over the movie.
func windows(length float64) [][2]float64 {
	const stretch = 300.0
	if length <= 7*stretch {
		return [][2]float64{{0, length}}
	}
	out := [][2]float64{}
	for i := range 6 {
		out = append(out, [2]float64{length * (0.04 + 0.15*float64(i)), stretch})
	}
	return out
}

// listen works out when people talk in a movie. The result is kept, so trying other captions is quick.
func (s *Server) listen(it Item, path string, tracks []textTrack) (voices, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	s.voicesMu.Lock()
	defer s.voicesMu.Unlock()
	key := it.ID + info.ModTime().String()
	if s.heard.key == key {
		return s.heard.v, s.heard.err
	}
	v, err := s.listenNow(path, info.Size(), tracks)
	s.heard.key, s.heard.v, s.heard.err = key, v, err
	return v, err
}

func (s *Server) listenNow(path string, size int64, tracks []textTrack) (voices, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// Captions built into the movie already have the right timing, in any language, and need no listening.
	for _, t := range tracks {
		cues, err := readTextTrack(f, size, t)
		if err != nil || len(cues) < 40 {
			continue // too few to go by, such as only signs
		}
		v := make(voices, int((cues[len(cues)-1].end.Seconds()+60)*ticks))
		for i := range v {
			v[i] = -0.4
		}
		for _, c := range cues {
			for i := int(c.start.Seconds() * ticks); i < int(c.end.Seconds()*ticks) && i < len(v); i++ {
				v[i] = 1
			}
		}
		return v, nil
	}
	if s.Ear == nil {
		return nil, errNoSound
	}
	parts, err := soundParts(f, size, path, s.stateDir)
	if err != nil {
		return nil, err
	}
	var v voices
	for _, p := range parts {
		l := &listener{}
		ok := s.Ear(p.path, p.from, p.length, l.hear)
		if p.temporary {
			os.Remove(p.path)
		}
		if !ok || len(l.out) < 10*ticks {
			continue
		}
		at := int(p.at * ticks)
		if need := at + len(l.out); need > len(v) {
			v = append(v, make(voices, need-len(v))...)
		}
		l.write(v, at)
	}
	if len(v) == 0 {
		return nil, errNoSound
	}
	return v, nil
}

// soundPart is a stretch of sound: where to read it, and where in the movie it belongs.
type soundPart struct {
	path         string
	from, length float64 // inside that file
	at           float64 // inside the movie
	temporary    bool
}

func soundParts(f *os.File, size int64, path, scratch string) ([]soundPart, error) {
	head := make([]byte, 4)
	if _, err := f.ReadAt(head, 0); err != nil {
		return nil, err
	}
	if head[0] == 0x1A && head[1] == 0x45 { // iPhones can't open MKV, but they can play the sound taken out of it
		return mkvSound(&window{r: f, size: size}, scratch)
	}
	length := mp4Length(&window{r: f, size: size})
	if length <= 0 {
		return nil, errNoSound
	}
	parts := []soundPart{}
	for _, w := range windows(length) {
		parts = append(parts, soundPart{path: path, from: w[0], length: w[1], at: w[0]})
	}
	return parts, nil
}

// ---- The website's side

func (s *Server) timingFile() string { return filepath.Join(s.stateDir, "timing.json") }

func (s *Server) timing(id, key string) (Timing, bool) {
	s.timingMu.Lock()
	defer s.timingMu.Unlock()
	all := map[string]Timing{}
	readJSON(s.timingFile(), &all)
	t, ok := all[id+" "+key]
	return t, ok
}

func (s *Server) saveTiming(id, key string, t *Timing) {
	s.timingMu.Lock()
	defer s.timingMu.Unlock()
	all := map[string]Timing{}
	readJSON(s.timingFile(), &all)
	if t == nil {
		delete(all, id+" "+key)
	} else {
		all[id+" "+key] = *t
	}
	if data, err := json.Marshal(all); err == nil {
		writeFile(s.timingFile(), data)
	}
}

// sync fits one of a video's captions to its voices. The captions file itself stays as it is.
func (s *Server) sync(w http.ResponseWriter, r *http.Request) {
	it, path, c, ok := s.oneCaption(r)
	if !ok || c.track != nil {
		http.NotFound(w, r)
		return
	}
	data, err := readSmall(c.path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	cues := parseCues(data)
	if len(cues) < 8 {
		http.Error(w, "There are too few captions to sync.", http.StatusUnprocessableEntity)
		return
	}
	v, err := s.listen(it, path, s.insideTracks(path))
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	t, clear := align(v, cues)
	if t.Sure = clear >= sureScore; !t.Sure {
		t = Timing{Scale: 1} // a wrong guess is worse than none
	}
	s.saveTiming(it.ID, c.Key, &t)
	reply(w, t)
}

func (s *Server) unsync(w http.ResponseWriter, r *http.Request) {
	s.saveTiming(r.PathValue("id"), r.PathValue("key"), nil)
	w.WriteHeader(http.StatusNoContent)
}
