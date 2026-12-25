// Bubble Tea model: state, loading, input handling.

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// --- Bubble Tea model ---

type remoteMsg struct {
	env *EnvFile
	err error
}

// snapshotMsg carries a finished background load. seq drops stale results.
type snapshotMsg struct {
	seq  int
	snap snapshot
	sigs map[string]string
}

type tickMsg time.Time

var spinFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

type tuiModel struct {
	opts       tuiOptions
	snap       snapshot
	tab        tabID
	cursor     [numTabs]int
	offset     [numTabs]int
	width      int
	height     int
	filter     string
	filtering  bool
	edit       *editState // inline edit in progress (e)
	hideOK     bool
	reveal     bool
	help       bool
	remote     remoteState
	remoteAt   time.Time // when the current remote fetch started
	sigs       map[string]string
	loadedAt   time.Time
	toast      string
	toastUntil time.Time
	th         theme

	loading   bool      // no data yet: show the skeleton
	reloading bool      // refresh in flight: keep old data, show a spinner
	loadSeq   int       // id of the newest load
	loadAt    time.Time // when the newest load started
	revealAt  [numTabs]time.Time
	changed   map[string]time.Time // tab/key -> when it changed (highlight)
	motion    bool                 // animations on (off: --no-motion, ENVMAN_NO_MOTION, TERM=dumb)
	blurred   bool                 // terminal lost focus: pause animations
	animOn    bool                 // an animTick chain is running
	now       func() time.Time
}

func motionAllowed(o tuiOptions) bool {
	return !o.NoMotion && os.Getenv("ENVMAN_NO_MOTION") == "" && os.Getenv("TERM") != "dumb"
}

// newTUIModel starts in the loading state; Init kicks off the first load.
func newTUIModel(o tuiOptions) tuiModel {
	m := tuiModel{
		opts: o, width: 100, height: 30, th: newTheme(true),
		loading: true, loadSeq: 1, motion: motionAllowed(o), now: time.Now,
		changed: map[string]time.Time{},
	}
	m.loadAt = m.now()
	if o.Remote != "" {
		m.remote.pending = true
		m.remoteAt = m.loadAt
	}
	return m
}

// watchedFiles are polled for changes so edits show up without pressing r.
func watchedFiles(o tuiOptions) []string {
	files := []string{o.Example, o.Env, o.Config, o.Compose}
	return append(files, compareFiles(o)...)
}

func fileSignatures(paths []string) map[string]string {
	out := make(map[string]string, len(paths))
	for _, p := range paths {
		if st, err := os.Stat(p); err == nil {
			out[p] = fmt.Sprintf("%d:%d", st.ModTime().UnixNano(), st.Size())
		} else {
			out[p] = "-"
		}
	}
	return out
}

// changedFiles returns watched files whose signature differs from the last load.
func (m *tuiModel) changedFiles() []string {
	var out []string
	for p, s := range fileSignatures(watchedFiles(m.opts)) {
		if m.sigs[p] != s {
			out = append(out, filepath.Base(p))
		}
	}
	sort.Strings(out)
	return out
}

// loadSnapshotFn is swapped in tests to exercise panic recovery.
var loadSnapshotFn = loadSnapshot

// loadCmd reads everything in the background. Signatures are taken first,
// so an edit made during the load is picked up by the next tick.
func loadCmd(seq int, o tuiOptions, rs remoteState) tea.Cmd {
	return func() (msg tea.Msg) {
		sigs := fileSignatures(watchedFiles(o))
		defer func() {
			if r := recover(); r != nil {
				var s snapshot
				for i := range s {
					s[i] = tabData{err: fmt.Sprint(r), errTitle: "envman hit an internal error", errHint: "Please report this with the message above."}
				}
				msg = snapshotMsg{seq, s, sigs}
			}
		}()
		return snapshotMsg{seq, loadSnapshotFn(o, rs), sigs}
	}
}

// startLoad begins a refresh. Old data stays on screen until it lands.
func (m *tuiModel) startLoad() tea.Cmd {
	m.loadSeq++
	m.loadAt = m.now()
	if !m.loading {
		m.reloading = true
	}
	return loadCmd(m.loadSeq, m.opts, m.remote)
}

// problemKeys are the tab/variable pairs that currently need attention.
func problemKeys(s snapshot) map[string]bool {
	out := map[string]bool{}
	for t, d := range s {
		for _, r := range d.rows {
			if r.kind != kindOK && r.kind != kindInfo {
				out[fmt.Sprintf("%d/%s", t, strings.TrimSpace(r.key))] = true
			}
		}
	}
	return out
}

// diffVars counts variables resolved (or newly flagged) in at least one
// tab. A variable counts once even if several tabs changed for it.
func diffVars(was, is map[string]bool) (fixed, added int) {
	f, a := map[string]bool{}, map[string]bool{}
	for k := range was {
		if !is[k] {
			f[k[strings.Index(k, "/")+1:]] = true
		}
	}
	for k := range is {
		if !was[k] {
			a[k[strings.Index(k, "/")+1:]] = true
		}
	}
	return len(f), len(a)
}

func rowSig(r row) string {
	return fmt.Sprintf("%d|%s|%s|%s", r.kind, r.label, r.hint, strings.Join(r.cells, ","))
}

// applySnapshot swaps in fresh data, marks rows that changed, and returns
// a short "2 fixed · 1 new" summary (empty on the first load).
func (m *tuiModel) applySnapshot(msg snapshotMsg) string {
	old, first := m.snap, m.loading
	now := m.now()
	m.snap, m.sigs, m.loadedAt = msg.snap, msg.sigs, now
	m.loading, m.reloading = false, false
	for t := range m.snap {
		wasPending := old[t].pending
		switch {
		case first && !m.snap[t].pending:
			m.revealAt[t] = now
		case wasPending && !m.snap[t].pending:
			m.revealAt[t] = now
		}
	}
	m.clamp()
	if first {
		return ""
	}
	for t := range m.snap {
		prev := map[string]string{}
		for _, r := range old[t].rows {
			prev[r.key] = rowSig(r)
		}
		if len(prev) == 0 {
			continue
		}
		for _, r := range m.snap[t].rows {
			if sig, ok := prev[r.key]; !ok || sig != rowSig(r) {
				m.changed[fmt.Sprintf("%d/%s", t, r.key)] = now
			}
		}
	}
	fixed, added := diffVars(problemKeys(old), problemKeys(m.snap))
	var parts []string
	if fixed > 0 {
		parts = append(parts, fmt.Sprintf("✓ %d fixed", fixed))
	}
	if added > 0 {
		parts = append(parts, fmt.Sprintf("✗ %d new", added))
	}
	return strings.Join(parts, " · ")
}

func (m tuiModel) isChanged(t tabID, key string) bool {
	at, ok := m.changed[fmt.Sprintf("%d/%s", t, key)]
	return ok && m.now().Sub(at) < highlightFor
}

func (m *tuiModel) flash(s string) {
	m.toast, m.toastUntil = s, m.now().Add(2500*time.Millisecond)
}

func (m tuiModel) fetchRemote() tea.Cmd {
	o := m.opts
	return func() tea.Msg {
		f, err := FetchRemoteEnv(o.Remote, o.Timeout, o.Insecure)
		return remoteMsg{f, err}
	}
}

func tick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m tuiModel) Init() tea.Cmd {
	cmds := []tea.Cmd{tick(), tea.RequestBackgroundColor, loadCmd(m.loadSeq, m.opts, m.remote)}
	if m.opts.Remote != "" {
		cmds = append(cmds, m.fetchRemote())
	}
	cmds = append(cmds, animTick(m.frameEvery()))
	return tea.Batch(cmds...)
}

// waiting: something is in flight, so progress (timer, skeleton) must update
// even with motion off.
func (m tuiModel) waiting() bool {
	return m.loading || m.reloading || m.snap[m.tab].pending
}

func (m tuiModel) frameEvery() time.Duration {
	if m.motion {
		return frameEvery
	}
	return stillEvery
}

// animating reports whether frames need to be redrawn on their own.
// Decoration (reveal, highlight fade) only runs with motion on.
func (m tuiModel) animating() bool {
	if m.blurred {
		return false
	}
	if m.waiting() {
		return true
	}
	if !m.motion {
		return false
	}
	if m.revealing(m.tab) {
		return true
	}
	for _, at := range m.changed {
		if m.now().Sub(at) < highlightFor {
			return true
		}
	}
	return false
}

// kick starts the animation tick chain if something needs it.
func (m *tuiModel) kick() tea.Cmd {
	if !m.animOn && m.animating() {
		m.animOn = true
		return animTick(m.frameEvery())
	}
	return nil
}

func (m *tuiModel) visibleRows() []row {
	rows := m.snap[m.tab].rows
	if m.filter == "" && !m.hideOK {
		return rows
	}
	q := strings.ToLower(m.filter)
	var out []row
	for _, r := range rows {
		if m.hideOK && r.kind == kindOK {
			continue
		}
		if q != "" && !strings.Contains(r.searchText(), q) {
			continue
		}
		out = append(out, r)
	}
	return out
}

func (m *tuiModel) current() (row, bool) {
	rows := m.visibleRows()
	c := m.cursor[m.tab]
	if c < 0 || c >= len(rows) {
		return row{}, false
	}
	return rows[c], true
}

// layout describes where things go for the current window size.
type layout struct {
	wide    bool // detail panel on the right
	panelW  int
	listW   int // includes the scrollbar column
	bodyTop int // first line under the stats line
	listTop int
	listH   int
	bottomH int // narrow: detail panel height under the list
}

const headerLines = 4 // title, tabs, tab rule, stats

func (m *tuiModel) layout() layout {
	l := layout{bodyTop: headerLines, listW: m.width}
	panelW := min(56, m.width*2/5)
	if m.width >= 100 && m.tableWidth() <= m.width-panelW-1 {
		l.wide = true
		l.panelW = panelW
		l.listW = m.width - l.panelW - 1
	} else if m.height >= 22 {
		l.bottomH = min(max(m.height/3, 8), 14)
	}
	l.listTop = l.bodyTop + 1 // blank spacer
	if len(m.snap[m.tab].header) > 0 || m.showSkeleton() && m.tab == tabCompare {
		l.listTop++
	}
	l.listH = max(m.height-l.listTop-1-l.bottomH, 1) // footer
	return l
}

// tableWidth is the width the current tab's rows need (Compare can be wide).
func (m *tuiModel) tableWidth() int {
	d := m.snap[m.tab]
	w := 4 + d.keyW + 1
	for _, cw := range m.colW(d) {
		w += 2 + cw
	}
	return w
}

func (m *tuiModel) clamp() {
	n := len(m.visibleRows())
	t := m.tab
	h := m.layout().listH
	m.cursor[t] = min(max(m.cursor[t], 0), max(n-1, 0))
	if m.cursor[t] < m.offset[t] {
		m.offset[t] = m.cursor[t]
	}
	if m.cursor[t] >= m.offset[t]+h {
		m.offset[t] = m.cursor[t] - h + 1
	}
	m.offset[t] = min(max(m.offset[t], 0), max(n-h, 0))
}

func (m tuiModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmd := m.update(msg)
	return m, tea.Batch(cmd, m.kick())
}

func (m *tuiModel) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.clamp()
	case tea.BackgroundColorMsg:
		m.th = newTheme(msg.IsDark())
	case tea.FocusMsg:
		m.blurred = false
	case tea.BlurMsg:
		m.blurred = true
	case snapshotMsg:
		if msg.seq != m.loadSeq {
			return nil // a newer load is in flight
		}
		if summary := m.applySnapshot(msg); summary != "" && strings.HasPrefix(m.toast, "↻") {
			m.toast += " · " + summary
		}
	case remoteMsg:
		m.remote = remoteState{env: msg.env, err: msg.err}
		if msg.err == nil {
			m.flash("✓ fetched " + m.opts.Remote)
		}
		return m.startLoad()
	case animMsg:
		m.animOn = false // kick() re-arms it if still needed
	case tickMsg:
		var cmd tea.Cmd
		if changed := m.changedFiles(); len(changed) > 0 && !m.loading && !m.reloading {
			m.flash("↻ " + strings.Join(changed, ", ") + " changed")
			cmd = m.startLoad()
		}
		if !m.toastUntil.IsZero() && m.now().After(m.toastUntil) {
			m.toast = ""
		}
		return tea.Batch(cmd, tick())
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			m.cursor[m.tab] -= 3
		case tea.MouseWheelDown:
			m.cursor[m.tab] += 3
		}
		m.clamp()
	case tea.MouseClickMsg:
		m.click(msg.X, msg.Y)
	case tea.PasteMsg:
		if m.edit != nil {
			m.edit.insert(msg.Content)
			m.edit.err = ""
		} else if m.filtering {
			m.filter += msg.Content
		}
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}
	return nil
}

func (m *tuiModel) click(x, y int) {
	if m.help {
		m.help = false
		return
	}
	if y == 1 {
		for t, span := range m.tabSpans() {
			if x >= span[0] && x < span[1] {
				m.tab = tabID(t)
				m.clamp()
			}
		}
		return
	}
	l := m.layout()
	if y >= l.listTop && y < l.listTop+l.listH && x < l.listW {
		idx := m.offset[m.tab] + y - l.listTop
		if idx < len(m.visibleRows()) {
			m.cursor[m.tab] = idx
		}
	}
}

func (m *tuiModel) handleKey(k tea.KeyPressMsg) tea.Cmd {
	key := k.String()
	if key == "ctrl+c" {
		return tea.Quit
	}
	if m.edit != nil {
		return m.handleEditKey(k)
	}
	if m.help {
		if key == "q" {
			return tea.Quit
		}
		m.help = false
		return nil
	}
	if m.filtering {
		switch key {
		case "esc":
			m.filtering, m.filter = false, ""
		case "enter", "down", "up":
			m.filtering = false
		case "backspace":
			if r := []rune(m.filter); len(r) > 0 {
				m.filter = string(r[:len(r)-1])
			}
		default:
			if k.Text != "" {
				m.filter += k.Text
			}
		}
		m.cursor[m.tab], m.offset[m.tab] = 0, 0
		m.clamp()
		return nil
	}
	page := m.layout().listH
	var cmd tea.Cmd
	switch key {
	case "q":
		return tea.Quit
	case "?":
		m.help = true
	case "tab", "right", "l":
		m.tab = (m.tab + 1) % numTabs
	case "shift+tab", "left", "h":
		m.tab = (m.tab + numTabs - 1) % numTabs
	case "1", "2", "3", "4", "5":
		m.tab = tabID(key[0] - '1')
	case "down", "j":
		m.cursor[m.tab]++
	case "up", "k":
		m.cursor[m.tab]--
	case "pgdown", "ctrl+d", "space":
		m.cursor[m.tab] += page
	case "pgup", "ctrl+u":
		m.cursor[m.tab] -= page
	case "home", "g":
		m.cursor[m.tab] = 0
	case "end", "G":
		m.cursor[m.tab] = len(m.visibleRows()) - 1
	case "/":
		m.filtering = true
	case "e", "enter":
		m.startEdit()
	case "esc":
		m.filter = ""
	case "o":
		m.hideOK = !m.hideOK
		m.flash(map[bool]string{true: "OK rows hidden", false: "OK rows shown"}[m.hideOK])
	case "v":
		m.reveal = !m.reveal
		m.flash(map[bool]string{true: "values revealed, careful when screen sharing", false: "values hidden"}[m.reveal])
	case "c", "y":
		if r, ok := m.current(); ok {
			name := strings.TrimSpace(r.key)
			cmd = tea.SetClipboard(name)
			m.flash("⧉ copied " + name)
		}
	case "r":
		var cmds []tea.Cmd
		if m.opts.Remote != "" && !m.remote.pending {
			m.remote = remoteState{pending: true}
			m.remoteAt = m.now()
			cmds = append(cmds, m.fetchRemote())
		}
		cmds = append(cmds, m.startLoad())
		if m.opts.Remote != "" && m.remote.pending {
			m.flash("↻ retrying " + m.opts.Remote)
		} else {
			m.flash("↻ reloaded")
		}
		cmd = tea.Batch(cmds...)
	}
	m.clamp()
	return cmd
}
