package main

import (
	"flag"
	"fmt"
	"image/color"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
)

// tuiOptions are the inputs of the interactive dashboard.
type tuiOptions struct {
	Example  string
	Env      string
	Config   string
	Compose  string
	Remote   string   // optional SSH target for the Check tab
	Compare  []string // files for the Compare tab; empty = discover .env*
	Timeout  time.Duration
	Insecure bool
	NoMotion bool // no skeleton shimmer or decode reveal
}

type tabID int

const (
	tabCheck tabID = iota
	tabCompare
	tabScan
	tabValidate
	tabCompose
	numTabs
)

var tabNames = [numTabs]string{"Check", "Compare", "Scan", "Validate", "Compose"}

type rowKind int

const (
	kindOK rowKind = iota
	kindInfo
	kindExtra
	kindEmpty
	kindMissing
	kindError
	kindSecret
)

var kindIcon = map[rowKind]string{
	kindOK: "✓", kindInfo: "◆", kindExtra: "+", kindEmpty: "○",
	kindMissing: "✗", kindError: "≠", kindSecret: "!",
}

// field is one labelled value in the detail panel. Values marked sensitive
// are redacted until the user reveals them.
type field struct {
	label     string
	value     string
	present   bool
	sensitive bool
}

// row is one selectable line in a tab.
type row struct {
	kind   rowKind
	label  string   // status word, e.g. MISSING (searchable)
	key    string   // variable or service name (copied with c)
	hint   string   // dim trailing text
	cells  []string // Compare only: one status per file
	fields []field  // detail panel
	advice string   // detail panel: what to do about it
}

func (r row) searchText() string {
	return strings.ToLower(r.label + " " + r.key + " " + r.hint + " " + strings.Join(r.cells, " "))
}

// chip is one counter in a tab's stats line.
type chip struct {
	kind  rowKind
	n     int
	label string
}

// tabData is what a tab shows.
type tabData struct {
	chips    []chip
	context  string // dim text after the chips
	header   []string
	rows     []row
	keyW     int
	problems int
	err      string
	errTitle string // headline for err; default: input file problem
	errHint  string // what to do about err
	pending  bool
	idle     bool   // nothing to check (no compose file, <2 env files): neutral badge
	empty    string // message when there are no rows at all
}

// fileErr turns a load error into a tab error with a useful next step.
func fileErr(err error) tabData {
	d := tabData{err: err.Error()}
	if os.IsNotExist(err) {
		d.errTitle = "File not found"
		d.errHint = "Run envman tui from your project root, or point --example / --env / --config at the right files."
	}
	return d
}

type snapshot [numTabs]tabData

// remoteState is the last result of fetching the remote env over SSH.
type remoteState struct {
	env     *EnvFile
	err     error
	pending bool
}

// loadSnapshot runs every check against the files on disk. It never prints
// and never fails as a whole: a broken input shows up as that tab's error.
func loadSnapshot(o tuiOptions, rs remoteState) snapshot {
	var s snapshot
	s[tabCheck] = checkTabData(o, rs)
	s[tabCompare] = compareTabData(o)
	s[tabScan] = scanTabData(o)
	s[tabValidate] = validateTabData(o)
	s[tabCompose] = composeTabData(o)
	for i := range s {
		for _, r := range s[i].rows {
			s[i].keyW = max(s[i].keyW, ansi.StringWidth(r.key))
		}
		s[i].keyW = min(s[i].keyW, 36)
	}
	return s
}

func statusKind(st Status) rowKind {
	switch st {
	case StatusMissing:
		return kindMissing
	case StatusEmpty:
		return kindEmpty
	case StatusExtra:
		return kindExtra
	}
	return kindOK
}

func envField(f *EnvFile, key string) field {
	v, ok := f.Vars[key]
	return field{label: f.Name, value: v, present: ok, sensitive: looksSensitive(key, v)}
}

// looksSensitive decides whether a value is masked in the detail panel:
// secret-sounding key names, secret-shaped values, and URLs with a password.
func looksSensitive(key, val string) bool {
	if valueLooksPlaceholder(val) {
		return false
	}
	if keyLooksSecret(key) {
		return true
	}
	for _, p := range secretPatterns {
		if p.re.MatchString(val) {
			return true
		}
	}
	if u, err := url.Parse(val); err == nil && u.User != nil {
		if _, hasPass := u.User.Password(); hasPass {
			return true
		}
	}
	return false
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// mask hides a value completely but keeps its length visible.
func mask(val string) string {
	n := len([]rune(val))
	unit := "chars"
	if n == 1 {
		unit = "char"
	}
	return strings.Repeat("•", min(n, 12)) + fmt.Sprintf("  %d %s", n, unit)
}

func checkTabData(o tuiOptions, rs remoteState) tabData {
	ref, err := LoadEnv(o.Example, o.Example)
	if err != nil {
		return fileErr(err)
	}
	var act *EnvFile
	if o.Remote != "" {
		switch {
		case rs.pending:
			return tabData{pending: true, context: "Fetching " + o.Remote + " over SSH"}
		case rs.err != nil:
			return tabData{err: rs.err.Error(), errTitle: "Couldn't read the remote env",
				errHint: "Check SSH access (key or ssh-agent, known_hosts, path), then press r to retry."}
		case rs.env == nil:
			return tabData{idle: true, context: "remote not fetched yet", empty: "Press r to fetch " + o.Remote}
		}
		act = rs.env
	} else if act, err = LoadEnv(o.Env, o.Env); err != nil {
		return fileErr(err)
	}
	issues := Diff(ref, act)
	rep := buildReport(ref, act, issues, false)
	d := tabData{
		problems: len(issues),
		context:  ref.Name + " → " + act.Name,
		chips: []chip{
			{kindMissing, rep.Missing, "missing"}, {kindEmpty, rep.Empty, "empty"},
			{kindExtra, rep.Extra, "extra"}, {kindOK, rep.OK, "ok"},
		},
		empty: "Both files are empty",
	}
	for _, iss := range issues {
		r := row{kind: statusKind(iss.Status), label: iss.Status.String(), key: iss.Key,
			fields: []field{envField(ref, iss.Key), envField(act, iss.Key)}}
		switch iss.Status {
		case StatusMissing:
			r.hint = "not in " + act.Name
			r.advice = "Add " + iss.Key + "=… to " + act.Name + ". The app expects it because " + ref.Name + " declares it."
		case StatusEmpty:
			r.hint = "empty in " + act.Name
			r.advice = "Give " + iss.Key + " a value in " + act.Name + ", or remove it from " + ref.Name + " if it's optional."
		case StatusExtra:
			r.hint = "not in " + ref.Name
			r.advice = "Document it in " + ref.Name + " if the app needs it. Otherwise it's leftover and can go. Use --allow-extra to ignore."
		}
		d.rows = append(d.rows, r)
	}
	var ok []string
	for _, k := range ref.Order {
		if v, exists := act.Vars[k]; exists && strings.TrimSpace(v) != "" {
			ok = append(ok, k)
		}
	}
	sort.Strings(ok)
	for _, k := range ok {
		d.rows = append(d.rows, row{kind: kindOK, label: "OK", key: k,
			fields: []field{envField(ref, k), envField(act, k)}, advice: "In sync."})
	}
	return d
}

// discoverEnvFiles lists .env and .env.* files in dir (not .envman.yaml).
func discoverEnvFiles(dir string) []string {
	matches, _ := filepath.Glob(filepath.Join(dir, ".env*"))
	var out []string
	for _, m := range matches {
		base := filepath.Base(m)
		if base != ".env" && !strings.HasPrefix(base, ".env.") {
			continue
		}
		if st, err := os.Stat(m); err != nil || st.IsDir() {
			continue
		}
		out = append(out, m)
	}
	sort.Strings(out)
	return out
}

func compareFiles(o tuiOptions) []string {
	if len(o.Compare) > 0 {
		return o.Compare
	}
	return discoverEnvFiles(".")
}

func compareTabData(o tuiOptions) tabData {
	paths := compareFiles(o)
	if len(paths) < 2 {
		return tabData{
			idle:    true,
			context: fmt.Sprintf("%d env file(s) found", len(paths)),
			empty:   "Compare needs at least 2 env files.\nRun: envman tui .env.staging .env.production",
		}
	}
	files := make([]*EnvFile, 0, len(paths))
	for _, p := range paths {
		f, err := LoadEnv(p, p)
		if err != nil {
			return fileErr(err)
		}
		files = append(files, f)
	}
	m := compareMatrix(files)
	d := tabData{problems: m.Problems, header: m.Names, empty: "No variables in any file"}
	missing, empty := 0, 0
	for j, k := range m.Keys {
		r := row{kind: kindOK, label: "OK", key: k, cells: m.Cells[j]}
		var lacking []string
		for i, c := range m.Cells[j] {
			r.fields = append(r.fields, envField(files[i], k))
			switch c {
			case "MISSING":
				missing++
				r.kind, r.label = kindMissing, "MISSING"
				lacking = append(lacking, m.Names[i])
			case "EMPTY":
				empty++
				if r.kind != kindMissing {
					r.kind, r.label = kindEmpty, "EMPTY"
				}
				lacking = append(lacking, m.Names[i]+" (empty)")
			}
		}
		r.advice = "Set in every file."
		if len(lacking) > 0 {
			r.advice = "Not set in: " + strings.Join(lacking, ", ")
		}
		d.rows = append(d.rows, r)
	}
	d.chips = []chip{{kindMissing, missing, "missing"}, {kindEmpty, empty, "empty"}, {kindOK, len(m.Keys) - countKind(d.rows, kindMissing, kindEmpty), "in sync"}}
	d.context = fmt.Sprintf("%d files · %d variables", len(files), len(m.Keys))
	return d
}

func countKind(rows []row, kinds ...rowKind) int {
	n := 0
	for _, r := range rows {
		for _, k := range kinds {
			if r.kind == k {
				n++
				break
			}
		}
	}
	return n
}

func scanTabData(o tuiOptions) tabData {
	f, err := LoadEnv(o.Example, o.Example)
	if err != nil {
		return fileErr(err)
	}
	findings := ScanSecrets(f)
	d := tabData{
		problems: len(findings),
		chips:    []chip{{kindSecret, len(findings), plural(len(findings), "possible secret", "possible secrets")}},
		context:  "in " + f.Name,
		empty:    "No secret-looking values in " + f.Name,
	}
	for _, fd := range findings {
		d.rows = append(d.rows, row{
			kind: kindSecret, label: "SECRET", key: fd.Key, hint: fd.Probe,
			fields: []field{{label: f.Name, value: f.Vars[fd.Key], present: true, sensitive: true}, {label: "detector", value: fd.Probe, present: true}},
			advice: "This file is usually committed. Replace the value with a placeholder (e.g. " + fd.Key + "=your-value-here). If it was ever committed, rotate the secret too.",
		})
	}
	return d
}

func validateTabData(o tuiOptions) tabData {
	cfg, err := loadRules(o.Config, o.Example)
	if err != nil {
		return tabData{err: err.Error(), errTitle: "Can't read the rules file", errHint: "Fix " + o.Config + " and save. This tab reloads by itself."}
	}
	env, err := LoadEnv(o.Env, o.Env)
	if err != nil {
		return fileErr(err)
	}
	issues := cfg.Validate(env)
	req, typ := 0, 0
	d := tabData{
		problems: len(issues),
		context:  fmt.Sprintf("%d rule(s) from %s + # required in %s", len(cfg.Rules), o.Config, o.Example),
		empty:    "All rules satisfied",
	}
	for _, iss := range issues {
		k := kindError
		if iss.Field == "required" {
			k = kindMissing
			req++
		} else {
			typ++
		}
		d.rows = append(d.rows, row{
			kind: k, label: strings.ToUpper(iss.Field), key: iss.Key, hint: iss.Msg,
			fields: []field{envField(env, iss.Key), {label: "rule", value: cfg.Rules[iss.Key].describe(), present: true}},
			advice: iss.Msg + ".",
		})
	}
	d.chips = []chip{{kindMissing, req, "required"}, {kindError, typ, "type / pattern"}}
	return d
}

// composeTabData lists env vars per service. Passthrough entries (KEY
// without a value) take their value from the host env, so they are flagged
// when the local env file doesn't set them. Inline values are never shown.
func composeTabData(o tuiOptions) tabData {
	svcs, err := ComposeEnv(o.Compose)
	if err != nil {
		if os.IsNotExist(err) {
			return tabData{idle: true, context: "no compose file", empty: "No " + o.Compose + " here.\nUse --compose to point at another file."}
		}
		return tabData{err: err.Error()}
	}
	local, _ := LoadEnv(o.Env, o.Env)
	d := tabData{empty: "No service declares environment variables"}
	inline, ok := 0, 0
	for _, svc := range svcs {
		d.rows = append(d.rows, row{kind: kindInfo, label: "SERVICE", key: svc.Name,
			hint:   fmt.Sprintf("%d env var(s)", len(svc.Environment)),
			fields: []field{{label: "service", value: svc.Name, present: true}, {label: "file", value: o.Compose, present: true}},
			advice: "Variables declared under services." + svc.Name + ".environment."})
		for _, e := range svc.Environment {
			key := keyOfEnvEntry(e)
			r := row{key: "  " + key}
			switch {
			case strings.Contains(e, "="):
				inline++
				r.kind, r.label, r.hint = kindOK, "INLINE", "inline in "+o.Compose
				r.fields = []field{{label: "service", value: svc.Name, present: true}, {label: o.Compose, value: e[len(key)+1:], present: true, sensitive: true}}
				r.advice = "Value is set inline in " + o.Compose + "."
			case local != nil && strings.TrimSpace(local.Vars[key]) != "":
				ok++
				r.kind, r.label, r.hint = kindOK, "OK", "from "+o.Env
				r.fields = []field{{label: "service", value: svc.Name, present: true}, envField(local, key)}
				r.advice = "Passed through from the host env. " + o.Env + " sets it."
			default:
				d.problems++
				r.kind, r.label, r.hint = kindMissing, "MISSING", "passthrough, not set in "+o.Env
				f := field{label: o.Env, sensitive: true}
				if local != nil {
					f = envField(local, key)
				}
				r.fields = []field{{label: "service", value: svc.Name, present: true}, f}
				r.advice = "Compose passes " + key + " through from the host env, but " + o.Env + " doesn't set it, so the container gets an empty value."
			}
			d.rows = append(d.rows, r)
		}
	}
	d.chips = []chip{{kindMissing, d.problems, "passthrough missing"}, {kindOK, ok, "from env"}, {kindInfo, inline, "inline"}}
	d.context = fmt.Sprintf("%s · %d service(s)", o.Compose, len(svcs))
	return d
}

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
	th := m.th
	k := func(key, desc string) string {
		return th.fg(th.accent).Bold(true).Render(key) + " " + th.fg(th.dim).Render(desc)
	}
	if m.filtering {
		n := len(m.visibleRows())
		return " " + th.fg(th.accent).Bold(true).Render("/ ") + th.fg(th.text).Render(m.filter) +
			th.fg(th.accent).Render("▏") + th.fg(th.dim).Render(fmt.Sprintf("   %d match(es) · enter keep · esc clear", n))
	}
	hints := []string{k("←→", "tabs"), k("↑↓", "move"), k("/", "filter"), k("v", "reveal"), k("c", "copy"), k("o", "hide ok"), k("r", "reload"), k("?", "help"), k("q", "quit")}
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

func cmdTUI(args []string) int {
	fs := flag.NewFlagSet("tui", flag.ExitOnError)
	o := tuiOptions{}
	fs.StringVar(&o.Example, "example", ".env.example", "reference file")
	fs.StringVar(&o.Env, "env", ".env", "local env file")
	fs.StringVar(&o.Config, "config", ".envman.yaml", "rules file")
	fs.StringVar(&o.Compose, "compose", "docker-compose.yml", "compose file")
	fs.StringVar(&o.Remote, "remote", "", "Check tab compares against remote env: user@host:/path/.env (SSH)")
	fs.DurationVar(&o.Timeout, "timeout", 10*time.Second, "SSH timeout")
	fs.BoolVar(&o.Insecure, "insecure-ssh", false, "skip known_hosts verification (NOT recommended)")
	fs.BoolVar(&o.NoMotion, "no-motion", false, "no loading shimmer or reveal animation (also: ENVMAN_NO_MOTION=1)")
	fs.Parse(args)
	o.Compare = fs.Args()
	if len(o.Compare) == 1 {
		fmt.Fprintln(os.Stderr, "envman tui: Compare needs at least 2 files (or none, to use .env* in this directory)")
		return 2
	}
	if !term.IsTerminal(os.Stdin.Fd()) || !term.IsTerminal(os.Stdout.Fd()) {
		fmt.Fprintln(os.Stderr, "envman tui: needs an interactive terminal (use check/compare/scan/validate in scripts)")
		return 2
	}
	if _, err := tea.NewProgram(newTUIModel(o)).Run(); err != nil {
		fmt.Fprintf(os.Stderr, "envman: tui: %v\n", err)
		return 2
	}
	return 0
}
