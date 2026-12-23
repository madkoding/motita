package tui

import (
	"fmt"
	"strings"

	"github.com/madkoding/motita/internal/termcap"
)

// THE COLOURS. The interface is drawn in inks named after what they mean: the mode in use, the
// model's thinking, the commands, how something ended. A terminal of 256 colours or more gets each
// one as its own hue; one of sixteen gets the nearest colour of the palette, which is the look the
// interface had before; without colour nothing is painted.
//
// The hues are of middle lightness on purpose, so they read on a dark background and on a light
// one: the interface cannot know which it is on. For the same reason ordinary text is left in the
// terminal's own colour, and nothing is given a background of ours but the highlighted row.

// ink is one colour: its hue, and what stands in for it in the 16-colour palette.
type ink struct {
	std     int
	r, g, b uint8
}

var (
	inkTask  = ink{colAccent, 0xe5, 0x8a, 0x3c}  // Task mode: orange
	inkPlan  = ink{13, 0x9b, 0x7f, 0xf0}         // Plan mode: violet
	inkAuto  = ink{12, 0x2a, 0xa8, 0xa4}         // Auto mode: teal
	inkThink = ink{13, 0xc9, 0x76, 0xc4}         // what the model is thinking: orchid
	inkRun   = ink{12, 0x4f, 0x97, 0xe8}         // the commands: blue
	inkOK    = ink{colSuccess, 0x44, 0xad, 0x6a} // it worked
	inkWarn  = ink{colWarning, 0xd0, 0x9a, 0x1f} // it needs the person
	inkFail  = ink{colError, 0xe0, 0x5a, 0x63}   // it failed
	inkMuted = ink{colMuted, 0x8b, 0x91, 0x9f}   // secondary text
	inkFaint = ink{colMuted, 0x5a, 0x61, 0x70}   // rules, borders and what is fading in
	inkGlow  = ink{15, 0xff, 0xde, 0xa0}         // the brightest point of a light passing over an ink
)

// mix is the colour at k of the way from a to b, k from 0 to 1.
func mix(a, b ink, k float64) ink {
	switch {
	case k <= 0:
		return a
	case k >= 1:
		return b
	}
	at := func(x, y uint8) uint8 { return uint8(float64(x) + (float64(y)-float64(x))*k + 0.5) }
	std := a.std
	if k >= 0.5 {
		std = b.std
	}
	return ink{std, at(a.r, b.r), at(a.g, b.g), at(a.b, b.b)}
}

// rich reports whether the terminal can draw the hues themselves.
func (t *TUI) rich() bool { return !t.NoColor && t.Depth >= termcap.ANSI256 }

// sgr is the colour's code as a foreground (base 30) or a background (base 40).
func (t *TUI) sgr(base int, i ink) string {
	switch {
	case t.Depth >= termcap.TrueColor:
		return fmt.Sprintf("%d;2;%d;%d;%d", base+8, i.r, i.g, i.b)
	case t.Depth == termcap.ANSI256:
		return fmt.Sprintf("%d;5;%d", base+8, i.cube())
	default:
		return fmt.Sprint(paletteCode(base, i.std))
	}
}

// cube is the nearest colour of the 256-colour palette: its 6x6x6 cube, or its ramp of greys when
// the colour is close to one, where the ramp is finer.
func (i ink) cube() int {
	lo, hi := min(i.r, i.g, i.b), max(i.r, i.g, i.b)
	if hi-lo < 24 {
		grey := (int(lo) + int(hi)) / 2
		return 232 + min(max((grey-8+5)/10, 0), 23)
	}
	// The cube's six levels are 0, 95, 135, 175, 215 and 255.
	level := func(v uint8) int {
		if v < 48 {
			return 0
		}
		return min(max((int(v)-55+20)/40, 1), 5)
	}
	return 16 + 36*level(i.r) + 6*level(i.g) + level(i.b)
}

// paint draws s in the ink.
func (t *TUI) paint(i ink, s string) string {
	if t.NoColor || s == "" {
		return s
	}
	return "\x1b[" + t.sgr(30, i) + "m" + s + "\x1b[0m"
}

// paintStrong draws s in the ink and in bold.
func (t *TUI) paintStrong(i ink, s string) string {
	if t.NoColor || s == "" {
		return s
	}
	return "\x1b[1;" + t.sgr(30, i) + "m" + s + "\x1b[0m"
}

// paintOn draws s in dark letters on the ink: the highlighted row of a list.
func (t *TUI) paintOn(i ink, s string) string {
	return "\x1b[" + t.sgr(30, ink{r: 0x16, g: 0x18, b: 0x1d}) + ";" + t.sgr(40, i) + "m" + s + "\x1b[0m"
}

// paintEach draws s rune by rune, each in the ink at gives for its position. Neighbours of the same
// colour share one escape, so a slow gradient costs a handful of them and not one per letter.
func (t *TUI) paintEach(s string, at func(i int) ink) string {
	if t.NoColor {
		return s
	}
	var out, run strings.Builder
	var last ink
	i := 0
	for _, r := range s {
		if now := at(i); now != last || i == 0 {
			out.WriteString(t.paint(last, run.String()))
			run.Reset()
			last = now
		}
		run.WriteRune(r)
		i++
	}
	return out.String() + t.paint(last, run.String())
}

// screenInk is the colour of a mode.
func screenInk(s Screen) ink {
	switch s {
	case ScreenPlan:
		return inkPlan
	case ScreenAuto:
		return inkAuto
	default:
		return inkTask
	}
}

// accent is the colour of the mode in use, on its way from the previous mode's while the change is
// shown. Everything that leads the eye is drawn in it, so the whole interface says the mode.
//
// While the agent waits for an answer that only the person can give, all of that turns to the
// colour that asks for them.
func (t *TUI) accent() ink {
	if t.answeringConfirm() {
		return inkWarn
	}
	to := screenInk(t.screen)
	k := t.motion.mode.at(t.timeNow(), modeFade)
	if k >= 1 || !t.Animate {
		return to
	}
	// In steps, so the rows already laid out are redone a few times and not on every frame.
	return mix(screenInk(t.motion.modeFrom), to, float64(int(k*6))/6)
}

// named is the ink of a palette colour, for the parts of the interface that ask for one by number.
func (t *TUI) named(c int) ink {
	switch c {
	case colAccent:
		return t.accent()
	case colSuccess:
		return inkOK
	case colWarning:
		return inkWarn
	case colError:
		return inkFail
	default:
		return inkMuted
	}
}

// color returns s coloured by palette number: the accent, a state, or the muted colour. The hue it
// gets is the ink of that name (see named).
//
// colBase is ordinary text. In sixteen colours it is the palette's white, as it always was; with
// hues it is the terminal's own colour, which is right on a light background too.
func (t *TUI) color(fg, bg int, s string) string {
	switch {
	case t.NoColor:
		return s
	case bg == 0 && fg == colBase && t.rich():
		return s
	case bg == 0:
		return t.paint(t.fallback(fg), s)
	case !t.rich():
		front, back := paletteCode(30, t.fallback(fg).std), paletteCode(40, t.fallback(bg).std)
		return fmt.Sprintf("\x1b[%d;%dm%s\x1b[0m", front, back, s)
	case bg == colBase:
		return t.paintStrong(t.named(fg), s) // a title: bold says it without a block of white
	default:
		return t.paintOn(t.named(bg), s)
	}
}

// fallback is named for a terminal with hues, and the palette colour as it is for the others.
func (t *TUI) fallback(c int) ink {
	if t.rich() || c == colAccent {
		return t.named(c)
	}
	return ink{std: c}
}

// paletteCode is the SGR code of a palette colour: base+c for the first eight, and base+60+(c-8) for
// the bright ones (30 -> 90 for a foreground, 40 -> 100 for a background). Adding 8 to the base code
// instead wrote "ESC[38m", which is not a colour but the start of an extended one.
func paletteCode(base, c int) int {
	if c >= 8 {
		return base + 60 + c - 8
	}
	return base + c
}
