package media

import (
	"math"
	"math/rand"
	"testing"
	"time"
)

// talk makes up a conversation and the noise it would make: a louder tone whenever somebody speaks.
func talk(seed int64, length float64) ([]cue, []int16) {
	r := rand.New(rand.NewSource(seed))
	sound := make([]int16, int(length*8000))
	for i := range sound {
		sound[i] = int16(r.NormFloat64()*300 + 1500*math.Sin(2*math.Pi*80*float64(i)/8000)) // hiss and a deep hum
	}
	cues := []cue{}
	for t := 5.0; t < length-10; {
		d := 1 + r.Float64()*3
		for i := int(t * 8000); i < int((t+d)*8000); i++ {
			sound[i] += int16(1200 * math.Sin(2*math.Pi*700*float64(i)/8000))
		}
		at := func(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }
		cues = append(cues, cue{start: at(t), end: at(t + d + 0.4), text: "These words take a good while to say, more or less"})
		t += d + 0.5 + r.ExpFloat64()*4
	}
	return cues, sound
}

func TestSync(t *testing.T) {
	const length = 900
	cues, sound := talk(1, length)
	l := &listener{}
	l.hear(sound)
	v := make(voices, len(l.out))
	l.write(v, 0)

	for _, off := range []Timing{{Scale: 1}, {Scale: 1, Shift: 12.5}, {Scale: 1, Shift: -41}, {Scale: 25 / (24000. / 1001), Shift: 3}, {Scale: 1.0012, Shift: 2}} {
		wrong := append([]cue{}, cues...)
		off.apply(wrong)
		if off.Shift < 0 { // what starts before the beginning is lost
			for len(wrong) > 0 && wrong[0].start <= 0 {
				wrong = wrong[1:]
			}
		}
		fixed, clear := align(v, wrong)
		if clear < sureScore {
			t.Errorf("%+v: unsure about the right captions (%.1f)", off, clear)
		}
		fixed.apply(wrong)
		for i, c := range wrong {
			if d := (c.start - cues[len(cues)-len(wrong)+i].start).Seconds(); math.Abs(d) > 0.35 {
				t.Errorf("%+v: caption %d is off by %.2f seconds after %+v", off, i, d, fixed)
				break
			}
		}
	}
	for seed := int64(2); seed < 8; seed++ {
		other, _ := talk(seed, length)
		if _, clear := align(v, other); clear >= sureScore {
			t.Errorf("another movie's captions seemed right (%.1f)", clear)
		}
	}
}
