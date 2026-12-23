package tui

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/agent"
	"github.com/madkoding/motita/internal/session"
	"github.com/madkoding/motita/internal/termcap"
)

// movingTUI is an interface on a terminal that draws hues and lets things move, with a clock that
// moves only when the test says.
func movingTUI(w, h int) (*TUI, *bytes.Buffer, *time.Time) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	tu, out := newKeyTUI("")
	tu.Width, tu.Height = w, h
	tu.screen = ScreenTask
	tu.Depth, tu.SmoothMotion, tu.Animate = termcap.TrueColor, true, true
	tu.clock = func() time.Time { return now }
	return tu, out, &now
}

// TestAColourIsAsRichAsTheTerminal: the same ink is its own hue where the terminal has it, the
// nearest of 256 where it has those, and a palette colour in sixteen.
func TestAColourIsAsRichAsTheTerminal(t *testing.T) {
	tu := &TUI{}
	for _, c := range []struct {
		depth termcap.Level
		want  string
	}{
		{termcap.TrueColor, "\x1b[38;2;68;173;106mx\x1b[0m"},
		{termcap.ANSI256, "\x1b[38;5;71mx\x1b[0m"},
		{termcap.ANSI16, "\x1b[32mx\x1b[0m"},
	} {
		tu.Depth = c.depth
		if got := tu.paint(inkOK, "x"); got != c.want {
			t.Errorf("depth %v: %q, want %q", c.depth, got, c.want)
		}
	}
	for i, want := range map[ink]int{
		{r: 0, g: 0, b: 0}:             232,
		{r: 255, g: 255, b: 255}:       255,
		{r: 0x5a, g: 0x61, b: 0x70}:    241,
		{r: 0xff, g: 0, b: 0}:          196,
		{r: 0x9b, g: 0x7f, b: 0xf0}:    141,
		{std: 3, r: 40, g: 200, b: 95}: 41,
	} {
		if got := i.cube(); got != want {
			t.Errorf("%+v is %d of the 256, want %d", i, got, want)
		}
	}
	tu.NoColor = true
	if got := tu.paint(inkOK, "x") + tu.paintStrong(inkOK, "x") + tu.paintEach("x", nil); got != "xxx" {
		t.Errorf("without colour: %q", got)
	}
}

// TestThePaletteNumbersBecomeInks: the parts that ask for a colour by its number get the hue of
// that name, and ordinary text stays in the terminal's own colour.
func TestThePaletteNumbersBecomeInks(t *testing.T) {
	tu, _, _ := movingTUI(80, 24)
	for c, want := range map[int]ink{colAccent: inkTask, colSuccess: inkOK, colWarning: inkWarn,
		colError: inkFail, colMuted: inkMuted} {
		if got := tu.color(c, 0, "x"); got != tu.paint(want, "x") {
			t.Errorf("colour %d = %q", c, got)
		}
	}
	if got := tu.color(colBase, 0, "x"); got != "x" {
		t.Errorf("ordinary text = %q", got)
	}
	if got := tu.color(colAccent, colBase, "x"); got != tu.paintStrong(inkTask, "x") {
		t.Errorf("a title = %q", got)
	}
	if got := tu.color(colBase, colAccent, "x"); got != "\x1b[38;2;22;24;29;48;2;229;138;60mx\x1b[0m" {
		t.Errorf("a highlighted row = %q", got)
	}
}

// TestTheModesColourTurnsIntoTheNext: changing mode fades one accent into the other.
func TestTheModesColourTurnsIntoTheNext(t *testing.T) {
	tu, _, now := movingTUI(80, 24)
	if tu.accent() != inkTask {
		t.Fatalf("accent = %+v", tu.accent())
	}
	tu.setScreen(ScreenPlan)
	*now = now.Add(modeFade / 2)
	if got := tu.accent(); got == inkTask || got == inkPlan {
		t.Errorf("half way the accent is %+v", got)
	}
	*now = now.Add(modeFade)
	if tu.accent() != inkPlan {
		t.Errorf("accent = %+v", tu.accent())
	}
	tu.setScreen(ScreenAuto)
	*now = now.Add(time.Second)
	if tu.accent() != inkAuto {
		t.Errorf("accent = %+v", tu.accent())
	}
}

// TestTheLoopWakesOnlyWhileSomethingMoves: a frame is asked for during a movement and while a run
// is followed, never at rest nor when nothing may move.
func TestTheLoopWakesOnlyWhileSomethingMoves(t *testing.T) {
	tu, _, now := movingTUI(80, 24)
	if tu.frames() != nil {
		t.Error("nothing moves yet")
	}
	tu.begin(time.Second)
	tu.begin(time.Millisecond) // a shorter one does not cut it
	if tu.frames() == nil {
		t.Error("a movement needs frames")
	}
	*now = now.Add(2 * time.Second)
	if tu.frames() != nil {
		t.Error("the movement is over")
	}
	tu.busy = true
	if tu.frames() == nil {
		t.Error("a followed run has no beat of its own")
	}
	tu.Animate = false
	if tu.frames() != nil || tu.begin(time.Second) != (moment{}) || tu.lap(time.Second) != 0 {
		t.Error("nothing moves when it was asked not to")
	}
}

// TestTheLoopDrawsTheFramesOfAMovement: with no key pressed the screen keeps moving until the
// movement ends.
func TestTheLoopDrawsTheFramesOfAMovement(t *testing.T) {
	r := newSlowRunner()
	tu, keys := newLiveTUI(r)
	tu.Depth, tu.SmoothMotion, tu.Animate = termcap.TrueColor, true, true
	done := runLive(context.Background(), tu)
	waitUntil(t, func() bool {
		tu.draw.Lock()
		defer tu.draw.Unlock()
		return !tu.motion.until.IsZero() && tu.timeNow().After(tu.motion.until)
	}, "the opening movement never ended")
	keys.Close()
	waitOn(t, done, "the interface to exit")
}

// TestRowsComeInOneAfterTheOther: a block arrives from the top, through grey, to itself.
func TestRowsComeInOneAfterTheOther(t *testing.T) {
	tu, _, now := movingTUI(80, 24)
	rows := []string{"\x1b[31mone\x1b[0m", "two", "three"}
	m := tu.begin(revealTime)
	if got := tu.comingIn(rows, m, revealTime); strings.Join(got, "") != "" {
		t.Errorf("at first there is nothing: %q", got)
	}
	*now = now.Add(arriveFade + stagger)
	got := tu.comingIn(rows, m, revealTime)
	if got[0] != rows[0] || got[1] != rows[1] || got[2] == rows[2] || stripANSI(got[2]) != "three" {
		t.Errorf("part way: %q", got)
	}
	*now = now.Add(revealTime)
	if got := tu.comingIn(rows, m, revealTime); &got[0] != &rows[0] {
		t.Error("once it is over the rows are the rows")
	}
	if got := stripStyle(rows[0]); got != "one" {
		t.Errorf("stripStyle = %q", got)
	}
}

// TestALightCrossesTheRunningWords: the letters stay the same while the light moves over them.
func TestALightCrossesTheRunningWords(t *testing.T) {
	tu, _, now := movingTUI(80, 24)
	first := tu.shimmer(inkRun, "reading the file")
	*now = now.Add(shimmerLap / 3)
	second := tu.shimmer(inkRun, "reading the file")
	if first == second || stripANSI(second) != "reading the file" {
		t.Errorf("%q then %q", first, second)
	}
	tu.Animate = false
	if got := tu.shimmer(inkRun, "x"); got != tu.paint(inkRun, "x") {
		t.Errorf("at rest: %q", got)
	}
}

// TestTheHeadersRuleTellsTheTurn: quiet at rest, a comet while a turn runs, one wave in the colour
// of how it ended, and quiet again.
func TestTheHeadersRuleTellsTheTurn(t *testing.T) {
	tu, _, now := movingTUI(80, 24)
	rest := tu.headRule(80)
	tu.busy = true
	*now = now.Add(cometLap / 2)
	comet := tu.headRule(80)
	tu.busy = false
	tu.motion.end, tu.motion.endInk = tu.begin(endSweep), inkOK
	*now = now.Add(endSweep / 4)
	wave := tu.headRule(80)
	*now = now.Add(endSweep)
	if rest == comet || comet == wave || rest == wave || tu.headRule(80) != rest {
		t.Error("each moment of the turn must look its own way, and the last like the first")
	}
	for _, l := range []string{rest, comet, wave} {
		if visibleLen(l) != 79 || !strings.Contains(l, "━") {
			t.Errorf("%d columns: %q", visibleLen(l), stripANSI(l))
		}
	}
	tu.SmoothMotion = false
	if got := tu.ruleGlyph(); got != glyphRule {
		t.Errorf("a font that is not trusted gets %q", got)
	}
}

// TestTheInputBoxBreathesWhileItWaits: its border is quiet at rest, moves while a turn runs, and
// turns to the colour that asks for the person while a question is open.
func TestTheInputBoxBreathesWhileItWaits(t *testing.T) {
	tu, _, now := movingTUI(80, 24)
	rest := tu.boxBorder()
	tu.busy = true
	low := tu.boxBorder()
	*now = now.Add(breathLap / 2)
	if high := tu.boxBorder(); low == rest || low == high {
		t.Errorf("rest %+v, low %+v, high %+v", rest, low, high)
	}
	tu.confirm = &confirmState{req: agent.ApprovalRequest{Command: "make deploy"}}
	*now = now.Add(alertLap / 3)
	asks := tu.boxBorder()
	if tu.accent() != inkWarn || asks.r < asks.b {
		t.Errorf("accent %+v, border %+v", tu.accent(), asks)
	}
	if left, right := tu.corners("a", "b", "c", "d"); left != "c" || right != "d" {
		t.Errorf("corners %q %q", left, right)
	}
}

// TestTheGaugeEasesToItsNewValue: the context gauge moves to what it has to show, in the colour of
// how much is left.
func TestTheGaugeEasesToItsNewValue(t *testing.T) {
	tu, _, now := movingTUI(120, 24)
	cells := func(used float64) int {
		s := session.Snapshot{Window: 100, Tokens: int(used * 100), Used: used}
		tu.gaugeBar(s)
		*now = now.Add(gaugeEase)
		full, _, _ := strings.Cut(tu.gaugeBar(s), "\x1b[0m")
		return strings.Count(full, "━")
	}
	if got := tu.gaugeBar(session.Snapshot{}); got != "" {
		t.Errorf("before the first message: %q", got)
	}
	for used, want := range map[float64]int{0.01: 1, 0.5: 5, 0.7: 7, 0.95: 10, 1.4: 10} {
		if got := cells(used); got != want {
			t.Errorf("%v shows %d cells, want %d", used, got, want)
		}
	}
	for used, i := range map[float64]ink{0.2: inkOK, 0.7: inkWarn, 0.9: inkFail} {
		cells(used)
		if got := tu.gaugeBar(session.Snapshot{Window: 100, Used: used}); !strings.HasPrefix(got, "\x1b["+tu.sgr(30, i)) {
			t.Errorf("%v is drawn in %q", used, got)
		}
	}
	// Half way it is between the two.
	cells(0)
	tu.gaugeBar(session.Snapshot{Window: 100, Used: 1})
	*now = now.Add(gaugeEase / 4)
	if at := tu.gaugeNow(); at <= 0 || at >= 1 {
		t.Errorf("part way it shows %v", at)
	}
}

// TestAFrameIsShownWhole: a terminal where things move is asked to show each frame at once.
func TestAFrameIsShownWhole(t *testing.T) {
	tu, out, _ := movingTUI(80, 24)
	tu.drawFrame()
	if s := out.String(); !strings.HasPrefix(s, syncOn) && !strings.Contains(s, syncOn) || !strings.HasSuffix(s, syncOff) {
		t.Errorf("frame: %.40q ... %.20q", s, s[len(s)-20:])
	}
}
