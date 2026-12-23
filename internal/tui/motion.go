package tui

import (
	"math"
	"strings"
	"time"
)

// WHAT MOVES. Motion here says something: that work is going on, what just changed, where to look.
// Every movement is a function of the time since it started, so a frame that comes late shows
// where the movement is by then instead of falling behind, and a test asks for any moment of it.
//
// Nothing moves without Animate, which needs a terminal that draws hues and a person who has not
// asked for less motion (ui.motion). And nothing costs anything at rest: the input loop only wakes
// for a frame while a movement is under way (see frames), and a frame only writes the rows that
// changed.

// How long each movement takes.
const (
	modeFade   = 320 * time.Millisecond  // the colour of one mode turning into the next one's
	arriveFade = 260 * time.Millisecond  // a message, a panel or a list coming in
	stagger    = 28 * time.Millisecond   // each of their rows after the one above
	flashFade  = 700 * time.Millisecond  // a step that just ended
	endSweep   = 900 * time.Millisecond  // the light that crosses the rule when a turn ends
	gaugeEase  = 600 * time.Millisecond  // the context gauge moving to its new value
	introWave  = 1400 * time.Millisecond // the light that crosses the wordmark
	cometLap   = 1900 * time.Millisecond // the light travelling the rule while a turn runs
	shimmerLap = 1500 * time.Millisecond // the light travelling the status
	breathLap  = 2600 * time.Millisecond // the border of the input while a turn runs
	alertLap   = 1200 * time.Millisecond // the same while the agent waits for an answer
)

// frameEvery is the time between two frames while something moves.
const frameEvery = 40 * time.Millisecond

// maxStagger is how many rows come in one after the other; the rest come with the last of them.
const maxStagger = 9

// moment is when a movement started; the zero value is one that is over.
type moment struct{ since time.Time }

// at is how far a movement of length d has got: 0 when it starts, 1 when it is over.
func (m moment) at(now time.Time, d time.Duration) float64 {
	if m.since.IsZero() {
		return 1
	}
	return min(max(float64(now.Sub(m.since))/float64(d), 0), 1)
}

// motion is the movements under way. Guarded by draw.
type motion struct {
	mode     moment
	modeFrom Screen
	// arrive is the messages from arriveFrom on coming in.
	arrive     moment
	arriveFrom int
	popup      moment
	popupName  string
	side       moment
	sideShown  bool
	end        moment
	endInk     ink
	gauge      moment
	gaugeFrom  float64
	gaugeTo    float64
	intro      moment
	// until is when the last of them is over.
	until time.Time
}

// begin starts a movement of length d and returns its moment. Called with draw held.
func (t *TUI) begin(d time.Duration) moment {
	if !t.Animate {
		return moment{}
	}
	now := t.timeNow()
	if end := now.Add(d); end.After(t.motion.until) {
		t.motion.until = end
	}
	return moment{now}
}

// frames is the channel the input loop waits on for the next frame of a movement: nil, never ready,
// when nothing moves. The turn started here has a beat of its own (see turn.tick); one that is
// followed has none, so its movement is kept here.
func (t *TUI) frames() <-chan time.Time {
	if !t.Animate {
		return nil
	}
	t.draw.Lock()
	defer t.draw.Unlock()
	if t.timeNow().Before(t.motion.until) || t.busy && t.current == nil {
		return time.After(frameEvery)
	}
	return nil
}

// ease is a movement that starts fast and settles.
func ease(k float64) float64 { return 1 - math.Pow(1-k, 3) }

// lap is where a movement that repeats every d is, from 0 to 1.
func (t *TUI) lap(d time.Duration) float64 {
	if !t.Animate {
		return 0
	}
	return float64(t.timeNow().UnixNano()%int64(d)) / float64(d)
}

// breath is a value that goes from 0 to 1 and back every d, in steps, so a border that breathes is
// not a new colour on every frame.
func (t *TUI) breath(d time.Duration) float64 {
	return math.Round((0.5-0.5*math.Cos(2*math.Pi*t.lap(d)))*12) / 12
}

// comingIn draws rows that are coming in: each one a moment after the one above, from nothing,
// through grey, to itself. rows is not written to.
func (t *TUI) comingIn(rows []string, m moment, total time.Duration) []string {
	now := t.timeNow()
	if m.at(now, total) >= 1 {
		return rows
	}
	age := now.Sub(m.since)
	out := make([]string, len(rows))
	for i, row := range rows {
		k := float64(age-time.Duration(min(i, maxStagger))*stagger) / float64(arriveFade)
		out[i] = t.veil(row, k)
	}
	return out
}

// veil is a row at k of the way in: blank, then a grey that grows lighter, then the row.
func (t *TUI) veil(row string, k float64) string {
	switch {
	case k >= 1:
		return row
	case k <= 0:
		return ""
	}
	return t.paint(mix(inkFaint, inkMuted, math.Round(k*4)/4), stripStyle(row))
}

// revealTime is how long comingIn takes for a block of any height.
const revealTime = arriveFade + maxStagger*stagger

// stripStyle is s without its escape sequences.
func stripStyle(s string) string {
	if !strings.ContainsRune(s, 0x1b) {
		return s
	}
	var b strings.Builder
	scanEscapes(s, func(r rune, isEscape bool) {
		if !isEscape {
			b.WriteRune(r)
		}
	})
	return b.String()
}

// shimmer is s in an ink with a light passing over it.
func (t *TUI) shimmer(i ink, s string) string {
	if !t.Animate {
		return t.paint(i, s)
	}
	const halo = 5
	n := len([]rune(s))
	head := t.lap(shimmerLap)*float64(n+4*halo) - halo
	return t.paintEach(s, func(at int) ink {
		near := 1 - math.Abs(float64(at)-head)/halo
		return mix(i, inkGlow, 0.75*math.Round(max(near, 0)*5)/5)
	})
}

// headRule is the line under the header. At rest it is the mode's colour fading out to the right.
// While a turn runs a comet travels it, and when the turn ends a wave in the colour of how it ended
// crosses it once.
func (t *TUI) headRule(w int) string {
	n := max(w-leftMargin-1, 1)
	if !t.rich() {
		return t.rule(w)
	}
	base, now := t.accent(), t.timeNow()
	line := strings.Repeat(t.ruleGlyph(), n)
	rest := func(i int) ink { return mix(base, inkFaint, math.Round(float64(i)/float64(n)*24)/24) }
	at := rest
	switch k := t.motion.end.at(now, endSweep); {
	case t.busy && t.Animate:
		const tail = 28
		head := t.lap(cometLap) * float64(n+tail)
		at = func(i int) ink { return comet(rest(i), base, head-float64(i), tail) }
	case k < 1:
		front, fade := ease(k)*float64(n), 1-k
		at = func(i int) ink {
			if float64(i) > front {
				return rest(i)
			}
			return mix(rest(i), t.motion.endInk, math.Round(fade*8)/8)
		}
	default:
		// At rest.
	}
	return strings.Repeat(" ", leftMargin) + t.paintEach(line, at)
}

// comet is the colour of a point that the comet's head passed `behind` cells ago: its light, then
// its tail in the mode's colour, then the line as it is at rest.
func comet(rest, base ink, behind, tail float64) ink {
	if behind < 0 || behind > tail {
		return rest
	}
	k := math.Round((1-behind/tail)*8) / 8
	return mix(rest, mix(base, inkGlow, k*k), k)
}

// ruleGlyph is the stroke of the header's rule: a heavy one where the font can be trusted with it.
func (t *TUI) ruleGlyph() string {
	if t.SmoothMotion {
		return "\u2501" // ━
	}
	return glyphRule
}
