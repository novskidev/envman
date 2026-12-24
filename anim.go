package main

// Loading skeleton and decode reveal for the TUI.
//
// Terminal port of the dither skeleton + decode reveal from ascii-reveal
// (https://github.com/quanhoangindex/ascii-reveal, MIT, Quan Hoang):
// shaded ░▒▓█ bars with a denser band sweeping across them, then text that
// condenses through a glyph ramp and scrambles into place on a wave.
// Everything is a pure function of elapsed time, so frames are deterministic.

import (
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
)

const (
	frameEvery    = 50 * time.Millisecond   // animation tick (~20 fps is plenty for glyphs)
	sweepDur      = 1800 * time.Millisecond // one skeleton band pass
	lineDelay     = 90 * time.Millisecond   // per-line band delay -> diagonal sweep
	waveFlip      = 120 * time.Millisecond  // wave glyphs alternate this often
	skeletonDelay = 120 * time.Millisecond  // loads faster than this never flash a skeleton
	revealFor     = 700 * time.Millisecond  // upper bound of a decode reveal
	highlightFor  = 3 * time.Second         // "changed" marker on rows after a reload
	glyphTick     = 60 * time.Millisecond   // scramble glyph change rate
)

const (
	decodeRamp     = " .:-=+*#%@"
	scrambleGlyphs = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789#%&*+=?/"
)

type animMsg time.Time

// stillEvery redraws waits (timer, skeleton appearing) when motion is off.
const stillEvery = 500 * time.Millisecond

func animTick(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(t time.Time) tea.Msg { return animMsg(t) })
}

// hash32 is a small deterministic integer hash (same input, same glyph).
func hash32(a, b, seed int) uint32 {
	x := uint32(a)*374761393 + uint32(b)*668265263 + uint32(seed)*2246822519
	x = (x ^ (x >> 13)) * 1274126177
	return x ^ (x >> 16)
}

func rnd(a, b, seed int) float64 { return float64(hash32(a, b, seed)%10000) / 10000 }

func spinnerFrame(t time.Time) string {
	return spinFrames[int(t.UnixMilli()/90)%len(spinFrames)]
}

// spinner is the busy indicator: animated, or a static "…" with motion off.
func (m tuiModel) spinner() string {
	if !m.motion {
		return "…"
	}
	return spinnerFrame(m.now())
}

// --- skeleton ---

// skelSpan is a run of "ink" cells [from, to) in a skeleton line.
type skelSpan struct{ from, to int }

// skeletonLine draws one shimmering line of width w. Cells inside spans are
// ░ (base) or, inside the sweeping band, ▒▓█ (wave); the rest are spaces.
// With motion off the line is static base glyphs.
func (m tuiModel) skeletonLine(line, w int, spans []skelSpan, elapsed time.Duration) string {
	th := m.th
	base := th.fg(th.border)
	wave := th.fg(th.dim)
	ink := make([]bool, w)
	for _, s := range spans {
		for x := max(s.from, 0); x < min(s.to, w); x++ {
			ink[x] = true
		}
	}
	// band centre moves from -120% to 220% of the width, like the CSS mask
	center, half := -1e9, 0.0
	if m.motion {
		t := elapsed - time.Duration(line)*lineDelay
		for t < 0 {
			t += sweepDur
		}
		p := float64(t%sweepDur) / float64(sweepDur)
		W := float64(max(w, 20))
		center = -1.2*W + p*3.4*W
		half = 0.55 * W / 2
	}
	flip := int(elapsed / waveFlip)
	var b strings.Builder
	var run strings.Builder
	runStyle := -1 // 0 space, 1 base, 2 wave
	flush := func() {
		switch runStyle {
		case 0:
			b.WriteString(run.String())
		case 1:
			b.WriteString(base.Render(run.String()))
		case 2:
			b.WriteString(wave.Render(run.String()))
		}
		run.Reset()
	}
	for x := 0; x < w; x++ {
		style, g := 0, " "
		if ink[x] {
			style, g = 1, "░"
			if d := abs(float64(x)-center) / max(half, 1); d < 1 {
				style = 2
				waveGlyphs := []string{"▒", "▓", "█", "▓"}
				i := int((1-d)*3.2) + int(hash32(x, line, flip)%2)
				g = waveGlyphs[min(i, len(waveGlyphs)-1)]
			}
		}
		if style != runStyle {
			flush()
			runStyle = style
		}
		run.WriteString(g)
	}
	flush()
	return b.String()
}

func abs(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

// skeletonRows imitates list rows: icon, name bar, optional hint bar.
func (m tuiModel) skeletonRows(w, h int, elapsed time.Duration) []string {
	out := make([]string, h)
	rows := min(h, 9) // a believable amount, not a wall
	for i := range out {
		if i >= rows {
			out[i] = strings.Repeat(" ", w)
			continue
		}
		seed := int(hash32(i, 7, 1))
		keyW := 8 + seed%14
		spans := []skelSpan{{2, 3}, {4, 4 + keyW}}
		if seed%3 != 0 {
			hint := 6 + int(hash32(i, 9, 2)%16)
			spans = append(spans, skelSpan{30, 30 + hint})
		}
		out[i] = m.skeletonLine(i, w, spans, elapsed)
	}
	return out
}

// skeletonDetail imitates the detail panel: name, status, fields, advice.
func (m tuiModel) skeletonDetail(w int, elapsed time.Duration) []string {
	shapes := [][]skelSpan{
		{{0, 16}},
		{{0, 9}},
		nil,
		{{0, 12}, {14, 26}},
		{{0, 12}, {14, 21}},
		nil,
		{{0, w - 4}},
		{{2, w - 12}},
	}
	out := make([]string, len(shapes))
	for i, s := range shapes {
		out[i] = m.skeletonLine(i+2, w, s, elapsed)
	}
	return out
}

// --- decode reveal ---

// decoder scrambles the characters of one screen line into place. Each
// character k starts after the line's wave offset plus a stagger, condenses
// through decodeRamp for 70% of its time, scrambles, then locks to itself.
type decoder struct {
	active bool
	local  time.Duration // time since the reveal started
	line   int
	k      int // running character index across the line's segments
}

func (m tuiModel) decoderFor(tab tabID, line int) *decoder {
	at := m.revealAt[tab]
	if !m.motion || at.IsZero() {
		return &decoder{}
	}
	local := m.now().Sub(at)
	if local >= revealFor {
		return &decoder{}
	}
	return &decoder{active: true, local: local, line: line}
}

func (d *decoder) text(s string) string {
	if !d.active {
		return s
	}
	const spread = 160 * time.Millisecond
	wave := min(time.Duration(d.line)*28*time.Millisecond, 220*time.Millisecond)
	var b strings.Builder
	for _, r := range s {
		k := d.k
		d.k++
		if r == ' ' {
			b.WriteRune(r)
			continue
		}
		stagger := float64(min(k, 40))/40*0.72 + rnd(k, d.line, 3)*0.28
		s0 := wave + time.Duration(stagger*float64(spread))
		dur := 90*time.Millisecond + time.Duration(rnd(k, d.line, 5)*float64(110*time.Millisecond))
		switch lt := d.local - s0; {
		case lt < 0:
			b.WriteRune(' ')
		case lt < dur:
			q := float64(lt) / float64(dur)
			tick := int(d.local / glyphTick)
			if unicode.IsDigit(r) {
				b.WriteByte('0' + byte(hash32(k, tick, 11)%10))
			} else if q < 0.7 {
				i := 1 + int(q/0.7*float64(len(decodeRamp)-2))
				if hash32(k, tick, 13)%100 < 35 { // ±1 jitter
					i += int(hash32(k, tick, 17)%3) - 1
				}
				b.WriteByte(decodeRamp[min(max(i, 1), len(decodeRamp)-1)])
			} else {
				b.WriteByte(scrambleGlyphs[hash32(k, tick, 19)%uint32(len(scrambleGlyphs))])
			}
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// revealing reports whether any visible tab is mid-reveal.
func (m tuiModel) revealing(t tabID) bool {
	at := m.revealAt[t]
	return m.motion && !at.IsZero() && m.now().Sub(at) < revealFor
}
