// Rendering: theme, layout and drawing.

package main

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// --- theme ---

type theme struct {
	accent, red, yellow, blue, green, magenta, cyan, dim, text, selBg, border color.Color
}

func newTheme(dark bool) theme {
	ld := lipgloss.LightDark(dark)
	c := lipgloss.Color
	return theme{
		accent:  ld(c("#5A3FD1"), c("#A78BFA")),
		red:     ld(c("#C8102E"), c("#FF6B81")),
		yellow:  ld(c("#9A6700"), c("#FFD166")),
		blue:    ld(c("#0B5CD5"), c("#74B9FF")),
		green:   ld(c("#1A7F37"), c("#6EE7A8")),
		magenta: ld(c("#8E24AA"), c("#E599F7")),
		cyan:    ld(c("#00787F"), c("#66D9E8")),
		dim:     ld(c("#7A7A85"), c("#7C7C8A")),
		text:    ld(c("#1F1F28"), c("#E6E6EF")),
		selBg:   ld(c("#ECE8FD"), c("#2B2840")),
		border:  ld(c("#C9C9D3"), c("#45455A")),
	}
}

func (t theme) kind(k rowKind) color.Color {
	switch k {
	case kindOK:
		return t.green
	case kindInfo:
		return t.cyan
	case kindExtra:
		return t.blue
	case kindEmpty:
		return t.yellow
	case kindMissing, kindSecret:
		return t.red
	}
	return t.magenta
}

func (t theme) fg(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

// --- rendering ---

// pad truncates or pads s (which may contain ANSI) to exactly w cells.
func pad(s string, w int, fill lipgloss.Style) string {
	s = ansi.Truncate(s, w, "…")
	if gap := w - ansi.StringWidth(s); gap > 0 {
		s += fill.Render(strings.Repeat(" ", gap))
	}
	return s
}

func shortPath(p string, w int) string {
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(p, home) {
		p = "~" + p[len(home):]
	}
	if ansi.StringWidth(p) <= w {
		return p
	}
	parts := strings.Split(p, string(filepath.Separator))
	for len(parts) > 2 && ansi.StringWidth("…/"+strings.Join(parts[1:], "/")) > w {
		parts = parts[1:]
	}
	return "…/" + strings.Join(parts[1:], "/")
}

func (m tuiModel) badge(t tabID) string {
	d, th := m.snap[t], m.th
	switch {
	case m.loading:
		return th.fg(th.dim).Render(m.spinner())
	case d.err != "":
		return th.fg(th.magenta).Bold(true).Render("!")
	case d.pending:
		return th.fg(th.accent).Render(m.spinner())
	case d.idle:
		return th.fg(th.dim).Render("–")
	case d.problems > 0:
		return th.fg(th.red).Bold(true).Render(fmt.Sprint(d.problems))
	}
	return th.fg(th.green).Render("✓")
}

// tabSpans returns [start, end) columns of each tab label in the tab bar.
func (m tuiModel) tabSpans() [][2]int {
	spans := make([][2]int, numTabs)
	x := 1
	for t := tabID(0); t < numTabs; t++ {
		// rendered as " " + name + " " + badge + "  "; underline name+badge
		w := ansi.StringWidth(tabNames[t]) + 1 + ansi.StringWidth(ansi.Strip(m.badge(t)))
		spans[t] = [2]int{x + 1, x + 1 + w}
		x += w + 3
	}
	return spans
}

func (m tuiModel) renderHeader() string {
	th := m.th
	left := th.fg(th.accent).Bold(true).Render("◆ envman") + th.fg(th.dim).Render(" v"+version)
	var right string
	switch {
	case m.toast != "":
		right = th.fg(th.accent).Bold(true).Render(m.toast)
	case m.loading:
		right = th.fg(th.accent).Render(m.spinner()) + th.fg(th.dim).Render(" loading")
	case m.reloading:
		right = th.fg(th.accent).Render(m.spinner()) + th.fg(th.dim).Render(" reloading")
	case m.opts.Remote != "":
		dot := th.fg(th.green).Render("●")
		switch {
		case m.remote.pending:
			dot = th.fg(th.yellow).Render("●")
		case m.remote.err != nil:
			dot = th.fg(th.red).Render("●")
		}
		right = dot + th.fg(th.dim).Render(" ssh "+m.opts.Remote)
	default:
		right = th.fg(th.green).Render("●") + th.fg(th.dim).Render(" watching · "+m.loadedAt.Format("15:04:05"))
	}
	cwd, _ := os.Getwd()
	room := m.width - ansi.StringWidth(left) - ansi.StringWidth(right) - 6
	mid := ""
	if room > 8 {
		mid = "  " + th.fg(th.dim).Render(shortPath(cwd, room))
	}
	gap := max(m.width-ansi.StringWidth(left+mid)-ansi.StringWidth(right)-1, 1)
	return " " + left + mid + strings.Repeat(" ", gap) + right
}

func (m tuiModel) renderTabs() (string, string) {
	th := m.th
	spans := m.tabSpans()
	var b strings.Builder
	b.WriteString(" ")
	for t := tabID(0); t < numTabs; t++ {
		name := th.fg(th.dim).Render(tabNames[t])
		if t == m.tab {
			name = th.fg(th.text).Bold(true).Render(tabNames[t])
		}
		b.WriteString(" " + name + " " + m.badge(t) + "  ")
	}
	rule := []rune(strings.Repeat("─", max(m.width, 1)))
	var r strings.Builder
	active := spans[m.tab]
	for i := range rule {
		if i >= active[0] && i < active[1] {
			r.WriteString(th.fg(th.accent).Render("━"))
		} else {
			r.WriteString(th.fg(th.border).Render("─"))
		}
	}
	return b.String(), r.String()
}

func (m tuiModel) renderStats() string {
	th := m.th
	d := m.snap[m.tab]
	spin := th.fg(th.accent).Render(m.spinner() + " ")
	if m.loading {
		return " " + spin + th.fg(th.dim).Render("Loading env files…")
	}
	if d.err != "" {
		return " " + th.fg(th.magenta).Bold(true).Render("! couldn't load this tab")
	}
	if d.pending {
		el := m.now().Sub(m.remoteAt).Seconds()
		return " " + spin + th.fg(th.dim).Render(fmt.Sprintf("%s…  %.1fs / %s", d.context, el, m.opts.Timeout))
	}
	dec := m.decoderFor(m.tab, 0)
	var parts []string
	for _, c := range d.chips {
		if c.n == 0 {
			parts = append(parts, th.fg(th.dim).Render(fmt.Sprintf("%s %d %s", kindIcon[c.kind], c.n, c.label)))
			continue
		}
		parts = append(parts, th.fg(th.kind(c.kind)).Render(kindIcon[c.kind])+" "+
			th.fg(th.text).Bold(true).Render(dec.text(fmt.Sprint(c.n)))+" "+th.fg(th.dim).Render(c.label))
	}
	s := " " + strings.Join(parts, "   ")
	extra := d.context
	if m.hideOK {
		extra += " · ok hidden"
	}
	if m.filter != "" {
		extra += fmt.Sprintf(" · filter %q", m.filter)
	}
	if extra != "" {
		s += th.fg(th.dim).Render("   " + extra)
	}
	return s
}

func cellKind(c string) rowKind {
	switch c {
	case "MISSING":
		return kindMissing
	case "EMPTY":
		return kindEmpty
	}
	return kindOK
}

func (m tuiModel) colW(d tabData) []int {
	ws := make([]int, len(d.header))
	for i, h := range d.header {
		ws[i] = max(ansi.StringWidth(h), len("✗ MISSING"))
	}
	return ws
}

func (m tuiModel) renderRow(r row, d tabData, w int, selected bool, line int) string {
	th := m.th
	dec := m.decoderFor(m.tab, line)
	st := func(s lipgloss.Style) lipgloss.Style {
		if selected {
			return s.Background(th.selBg)
		}
		return s
	}
	bar := st(lipgloss.NewStyle()).Render(" ")
	switch {
	case selected:
		bar = st(th.fg(th.accent)).Render("▌")
	case m.isChanged(m.tab, r.key):
		bar = th.fg(th.yellow).Bold(true).Render("•")
	}
	icon := st(th.fg(th.kind(r.kind))).Render(kindIcon[r.kind])
	keyStyle := st(th.fg(th.text))
	if selected || r.kind == kindInfo {
		keyStyle = keyStyle.Bold(true)
	}
	name := dec.text(ansi.Truncate(r.key, d.keyW, "…"))
	sp := st(lipgloss.NewStyle()).Render
	s := bar + sp(" ") + icon + sp(" ") + keyStyle.Render(name) + sp(strings.Repeat(" ", max(d.keyW-ansi.StringWidth(name), 0)))
	if r.cells != nil {
		ws := m.colW(d)
		for i, c := range r.cells {
			k := cellKind(c)
			cell := kindIcon[k] + " " + dec.text(c)
			s += sp("  ") + st(th.fg(th.kind(k))).Render(cell) + sp(strings.Repeat(" ", max(ws[i]-ansi.StringWidth(cell), 0)))
		}
	} else if r.hint != "" {
		s += sp("  ") + st(th.fg(th.dim)).Render(dec.text(r.hint))
	}
	return pad(s, w, st(lipgloss.NewStyle()))
}

// centered renders a small message block in the middle of a w×h area.
func (m tuiModel) centered(lines []string, w, h int) []string {
	out := make([]string, h)
	top := max((h-len(lines))/2-1, 0)
	for i := range out {
		j := i - top
		if j >= 0 && j < len(lines) {
			l := ansi.Truncate(lines[j], w, "…")
			lp := max((w-ansi.StringWidth(l))/2, 0)
			out[i] = strings.Repeat(" ", lp) + l
		}
		out[i] = pad(out[i], w, lipgloss.NewStyle())
	}
	return out
}

// wrap breaks plain text at spaces only (so --flags and paths stay whole);
// words longer than w are hard-broken.
func wrap(s string, w int) []string {
	if w < 4 {
		return []string{s}
	}
	var out []string
	for _, para := range strings.Split(s, "\n") {
		line := ""
		for _, word := range strings.Fields(para) {
			for ansi.StringWidth(word) > w {
				if line != "" {
					out = append(out, line)
					line = ""
				}
				out = append(out, ansi.Truncate(word, w, ""))
				word = ansi.TruncateLeft(word, w, "")
			}
			switch {
			case line == "":
				line = word
			case ansi.StringWidth(line)+1+ansi.StringWidth(word) <= w:
				line += " " + word
			default:
				out = append(out, line)
				line = word
			}
		}
		out = append(out, line)
	}
	return out
}

func (m tuiModel) emptyState(d tabData, w, h int) []string {
	th := m.th
	var lines []string
	switch {
	case d.err != "":
		title, hint := d.errTitle, d.errHint
		if title == "" {
			title = "Something's wrong with an input file"
		}
		if hint == "" {
			hint = "Fix it and save. This tab reloads by itself."
		}
		lines = append(lines, th.fg(th.magenta).Bold(true).Render("!  "+title), "")
		for _, l := range wrap(d.err, min(w-4, 70)) {
			lines = append(lines, th.fg(th.text).Render(l))
		}
		lines = append(lines, "")
		for _, l := range wrap(hint, min(w-4, 70)) {
			lines = append(lines, th.fg(th.dim).Render(l))
		}
	case m.filter != "" || m.hideOK:
		what := "No rows match"
		if m.filter != "" {
			what += fmt.Sprintf(" %q", m.filter)
		}
		lines = append(lines, th.fg(th.text).Bold(true).Render(what), "",
			th.fg(th.dim).Render("esc clears the filter · o shows OK rows"))
	case d.problems == 0 && len(d.chips) > 0:
		lines = append(lines, th.fg(th.green).Bold(true).Render("✓  All good"), "")
		for _, l := range wrap(d.empty, min(w-4, 70)) {
			lines = append(lines, th.fg(th.dim).Render(l))
		}
	default:
		for _, l := range wrap(d.empty, min(w-4, 70)) {
			lines = append(lines, th.fg(th.dim).Render(l))
		}
	}
	return m.centered(lines, w, h)
}

func (m tuiModel) renderList(w, h int) []string {
	th := m.th
	d := m.snap[m.tab]
	if m.showSkeleton() {
		return m.skeletonRows(w, h, m.skelElapsed())
	}
	if m.loading || d.pending {
		return m.centered(nil, w, h) // too early for a skeleton: don't flash one
	}
	rows := m.visibleRows()
	if len(rows) == 0 {
		return m.emptyState(d, w, h)
	}
	off, cur := m.offset[m.tab], m.cursor[m.tab]
	scroll := len(rows) > h
	rw := w
	if scroll {
		rw = w - 1
	}
	// scrollbar thumb
	thumbH := max(h*h/len(rows), 1)
	thumbTop := 0
	if len(rows) > h {
		thumbTop = (h - thumbH) * off / (len(rows) - h)
	}
	out := make([]string, h)
	for i := 0; i < h; i++ {
		idx := off + i
		if idx < len(rows) {
			out[i] = m.renderRow(rows[idx], d, rw, idx == cur, i)
		} else {
			out[i] = strings.Repeat(" ", rw)
		}
		if scroll {
			if i >= thumbTop && i < thumbTop+thumbH {
				out[i] += th.fg(th.accent).Render("┃")
			} else {
				out[i] += th.fg(th.border).Render("│")
			}
		}
	}
	return out
}

func (m tuiModel) renderTableHeader(d tabData, w int) string {
	th := m.th
	s := "    " + fmt.Sprintf("%-*s", d.keyW, "Variable")
	for i, n := range d.header {
		s += "  " + fmt.Sprintf("%-*s", m.colW(d)[i], n)
	}
	return pad(th.fg(th.dim).Bold(true).Render(s), w, lipgloss.NewStyle())
}

// detailLines is the content of the detail panel for the selected row.
func (m tuiModel) detailLines(w int, compact bool) []string {
	th := m.th
	if m.showSkeleton() {
		return m.skeletonDetail(w, m.skelElapsed())
	}
	if m.loading || m.snap[m.tab].pending {
		return nil
	}
	if d := m.snap[m.tab]; d.err != "" {
		return []string{th.fg(th.dim).Render("No details: this tab couldn't load.")}
	}
	r, ok := m.current()
	if !ok {
		return []string{th.fg(th.dim).Render("Nothing selected")}
	}
	name := th.fg(th.text).Bold(true).Render(strings.TrimSpace(r.key))
	status := th.fg(th.kind(r.kind)).Render(kindIcon[r.kind] + " " + r.label)
	lines := []string{name, status, ""}
	if compact {
		lines = []string{name + "   " + status}
	}
	lw := 0
	for _, f := range r.fields {
		lw = max(lw, ansi.StringWidth(filepath.Base(f.label)))
	}
	lw = min(lw, w/2)
	hidden := false
	for _, f := range r.fields {
		var v string
		switch {
		case !f.present:
			v = th.fg(th.red).Italic(true).Render("not set")
		case f.value == "":
			v = th.fg(th.yellow).Italic(true).Render("empty")
		case f.sensitive && !m.reveal:
			v = th.fg(th.dim).Render(mask(f.value))
			hidden = true
		default:
			v = th.fg(th.text).Render(f.value)
		}
		label := ansi.Truncate(filepath.Base(f.label), lw, "…")
		lines = append(lines, th.fg(th.dim).Render(fmt.Sprintf("%-*s", lw, label))+"  "+v)
	}
	if r.advice != "" {
		lines = append(lines, "")
		for i, l := range wrap(r.advice, w-2) {
			p := "  "
			if i == 0 {
				p = th.fg(th.accent).Render("→ ")
			}
			lines = append(lines, p+th.fg(th.text).Render(l))
		}
	}
	if hidden {
		lines = append(lines, "", th.fg(th.dim).Render("secret values hidden · v to reveal"))
	}
	return lines
}

// box draws lines inside a rounded border of exactly w×h cells.
func (m tuiModel) box(title string, lines []string, w, h int) []string {
	th := m.th
	b := th.fg(th.border)
	inner := w - 4
	t := ""
	if title != "" {
		t = " " + th.fg(th.dim).Bold(true).Render(title) + " "
	}
	top := b.Render("╭─") + t + b.Render(strings.Repeat("─", max(w-3-ansi.StringWidth(t), 0))+"╮")
	out := []string{top}
	for i := 0; i < h-2; i++ {
		l := ""
		if i < len(lines) {
			l = lines[i]
		}
		out = append(out, b.Render("│ ")+pad(l, inner, lipgloss.NewStyle())+b.Render(" │"))
	}
	out = append(out, b.Render("╰"+strings.Repeat("─", max(w-2, 0))+"╯"))
	return out
}

func (m tuiModel) renderFooter() string {
	if m.edit != nil {
		return m.renderEditFooter()
	}
	th := m.th
	k := func(key, desc string) string {
		return th.fg(th.accent).Bold(true).Render(key) + " " + th.fg(th.dim).Render(desc)
	}
	if m.filtering {
		n := len(m.visibleRows())
		return " " + th.fg(th.accent).Bold(true).Render("/ ") + th.fg(th.text).Render(m.filter) +
			th.fg(th.accent).Render("▏") + th.fg(th.dim).Render(fmt.Sprintf("   %d match(es) · enter keep · esc clear", n))
	}
	hints := []string{k("←→", "tabs"), k("↑↓", "move"), k("/", "filter"), k("e", "edit"), k("v", "reveal"), k("c", "copy"), k("o", "hide ok"), k("r", "reload"), k("?", "help"), k("q", "quit")}
	d := m.snap[m.tab]
	switch {
	case m.loading:
		hints = []string{k("←→", "tabs"), k("?", "help"), k("q", "quit")}
	case d.err != "" && m.tab == tabCheck && m.opts.Remote != "":
		hints = append([]string{k("r", "retry")}, k("←→", "tabs"), k("?", "help"), k("q", "quit"))
	case m.filter != "":
		hints = append([]string{k("esc", "clear filter")}, hints...)
	}
	// "? help" and "q quit" always fit; other hints drop from the end first
	tail := k("?", "help") + "   " + k("q", "quit")
	var keep []string
	for _, h := range hints {
		if strings.Contains(ansi.Strip(h), "? help") || strings.Contains(ansi.Strip(h), "q quit") {
			continue
		}
		keep = append(keep, h)
	}
	s := " "
	for _, h := range keep {
		if ansi.StringWidth(s+h+"   "+tail)+8 > m.width {
			break
		}
		s += h + "   "
	}
	s += tail
	rows := m.visibleRows()
	if h := m.layout().listH; len(rows) > h {
		pos := th.fg(th.dim).Render(fmt.Sprintf("%d/%d ", m.cursor[m.tab]+1, len(rows)))
		s = pad(s, m.width-ansi.StringWidth(pos), lipgloss.NewStyle()) + pos
	}
	return s
}

func (m tuiModel) renderHelp() string {
	th := m.th
	k := func(key, desc string) string {
		return th.fg(th.accent).Bold(true).Render(fmt.Sprintf("%-16s", key)) + th.fg(th.text).Render(desc)
	}
	ic := func(kind rowKind, desc string) string {
		return "  " + th.fg(th.kind(kind)).Render(kindIcon[kind]) + "  " + th.fg(th.text).Render(desc)
	}
	lines := []string{
		th.fg(th.dim).Bold(true).Render("KEYS"),
		k("← → tab 1-5", "switch tab (or click it)"),
		k("↑ ↓ j k", "move (or mouse wheel / click)"),
		k("pgup pgdn g G", "page, top, bottom"),
		k("/", "filter rows; esc clears"),
		k("o", "hide / show OK rows"),
		k("e  enter", "edit the value (local files; enter saves)"),
		k("v", "reveal / hide values"),
		k("c", "copy variable name (OSC 52)"),
		k("r", "reload now (re-fetches remote)"),
		k("q  ctrl+c", "quit"),
		"",
		th.fg(th.dim).Bold(true).Render("LEGEND"),
		ic(kindMissing, "missing / required") + "   " + th.fg(th.kind(kindEmpty)).Render("○") + "  " + th.fg(th.text).Render("empty"),
		ic(kindExtra, "extra") + "                " + th.fg(th.kind(kindOK)).Render("✓") + "  " + th.fg(th.text).Render("ok"),
		ic(kindError, "wrong type / pattern") + " " + th.fg(th.kind(kindSecret)).Render("!") + "  " + th.fg(th.text).Render("looks like a secret"),
		"",
		th.fg(th.dim).Render("Files are watched: save and the screen updates."),
		th.fg(th.dim).Render("Changed rows get a • for a few seconds."),
		th.fg(th.dim).Render("Less motion: --no-motion or ENVMAN_NO_MOTION=1."),
		th.fg(th.dim).Render("Press any key to close."),
	}
	w := min(58, m.width-2)
	box := m.box("help", lines, w, len(lines)+2)
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, strings.Join(box, "\n"))
}

// skelElapsed is how long the current wait has lasted (drives the shimmer).
func (m tuiModel) skelElapsed() time.Duration {
	if !m.loading && m.snap[m.tab].pending {
		return m.now().Sub(m.remoteAt)
	}
	return m.now().Sub(m.loadAt)
}

// showSkeleton: data is still coming and the wait is long enough to show it.
func (m tuiModel) showSkeleton() bool {
	now := m.now()
	switch {
	case m.loading:
		return now.Sub(m.loadAt) >= skeletonDelay
	case m.snap[m.tab].pending:
		return now.Sub(m.remoteAt) >= skeletonDelay
	}
	return false
}

func (m tuiModel) render() string {
	if m.width < 30 || m.height < 10 {
		msg := []string{"Window too small", fmt.Sprintf("need 30×10, have %d×%d", m.width, m.height), "q quits"}
		out := make([]string, 0, m.height)
		for i := 0; i < m.height; i++ {
			l := ""
			if i < len(msg) {
				l = ansi.Truncate(msg[i], m.width, "…")
			}
			out = append(out, l)
		}
		return strings.Join(out, "\n")
	}
	if m.help {
		return m.renderHelp()
	}
	l := m.layout()
	d := m.snap[m.tab]
	tabs, rule := m.renderTabs()
	out := []string{
		pad(m.renderHeader(), m.width, lipgloss.NewStyle()),
		pad(tabs, m.width, lipgloss.NewStyle()),
		rule,
		pad(m.renderStats(), m.width, lipgloss.NewStyle()),
	}
	var left []string
	left = append(left, strings.Repeat(" ", l.listW))
	if len(d.header) > 0 {
		left = append(left, m.renderTableHeader(d, l.listW))
	} else if m.showSkeleton() && m.tab == tabCompare {
		left = append(left, m.skeletonLine(0, l.listW, []skelSpan{{4, 12}, {30, 36}, {44, 52}, {60, 68}}, m.skelElapsed()))
	}
	left = append(left, m.renderList(l.listW, l.listH)...)

	if l.wide {
		panel := m.box("details", m.detailLines(l.panelW-4, false), l.panelW, len(left))
		for i := range left {
			left[i] += " " + panel[i]
		}
	}
	out = append(out, left...)
	if l.bottomH > 0 {
		out = append(out, m.box("details", m.detailLines(m.width-4, true), m.width, l.bottomH)...)
	}
	out = append(out, pad(m.renderFooter(), m.width, lipgloss.NewStyle()))
	return strings.Join(out, "\n")
}

func (m tuiModel) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.ReportFocus = true
	return v
}
