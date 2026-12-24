package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// tuiFixture writes a small project into a temp dir and chdirs into it.
func tuiFixture(t *testing.T) tuiOptions {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		".env.example":       "# required\nDATABASE_URL=postgres://x\nPORT=3000\nAPI_KEY=your-key\n",
		".env":               "DATABASE_URL=postgres://app:hunter22@db/app\nPORT=abc\nLOCAL=1\n",
		".env.production":    "DATABASE_URL=x\n",
		".envman.yaml":       "rules:\n  PORT: {type: port}\n",
		"docker-compose.yml": "services:\n  web:\n    environment:\n      PORT:\n      SECRET_TOKEN:\n      MODE: prod\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	return tuiOptions{Example: ".env.example", Env: ".env", Config: ".envman.yaml", Compose: "docker-compose.yml", Timeout: time.Second}
}

func press(m tuiModel, keys ...tea.Msg) tuiModel {
	for _, k := range keys {
		next, _ := m.Update(k)
		m = next.(tuiModel)
	}
	return m
}

func key(s string) tea.KeyPressMsg {
	switch s {
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	}
	r := []rune(s)[0]
	return tea.KeyPressMsg{Code: r, Text: s}
}

func sized(m tuiModel, w, h int) tuiModel {
	return press(m, tea.WindowSizeMsg{Width: w, Height: h})
}

// load runs the pending background load synchronously.
func load(m tuiModel) tuiModel {
	return press(m, loadCmd(m.loadSeq, m.opts, m.remote)())
}

// ready is a loaded model with motion off, so text renders as-is.
func ready(o tuiOptions, w, h int) tuiModel {
	m := newTUIModel(o)
	m.motion = false
	return load(sized(m, w, h))
}

func screen(m tuiModel) string { return ansi.Strip(m.render()) }

// assertFits checks the frame is exactly the window size, so nothing wraps.
func assertFits(t *testing.T, m tuiModel) {
	t.Helper()
	lines := strings.Split(m.render(), "\n")
	if len(lines) != m.height {
		t.Errorf("%dx%d: frame has %d lines", m.width, m.height, len(lines))
	}
	for i, l := range lines {
		if w := ansi.StringWidth(l); w > m.width {
			t.Errorf("%dx%d: line %d is %d wide: %q", m.width, m.height, i, w, ansi.Strip(l))
		}
	}
}

func TestDiscoverEnvFiles(t *testing.T) {
	tuiFixture(t)
	got := strings.Join(discoverEnvFiles("."), ",")
	if got != ".env,.env.example,.env.production" {
		t.Errorf("discovered %q (.envman.yaml must be excluded)", got)
	}
}

func TestLoadSnapshot(t *testing.T) {
	o := tuiFixture(t)
	s := loadSnapshot(o, remoteState{})

	if s[tabCheck].problems != 2 {
		t.Errorf("check problems = %d, want 2 (API_KEY missing, LOCAL extra)", s[tabCheck].problems)
	}
	if s[tabValidate].problems != 1 || s[tabValidate].rows[0].key != "PORT" {
		t.Errorf("validate: %+v", s[tabValidate])
	}
	if got := s[tabValidate].rows[0].fields[1].value; got != "type port" {
		t.Errorf("validate detail should show the rule, got %q", got)
	}
	if s[tabScan].problems != 0 {
		t.Errorf("scan flagged placeholders: %+v", s[tabScan].rows)
	}
	if len(s[tabCompare].header) != 3 || len(s[tabCompare].rows) != 4 {
		t.Errorf("compare: %+v", s[tabCompare])
	}
	comp := s[tabCompose]
	if comp.problems != 1 {
		t.Errorf("compose: want only SECRET_TOKEN passthrough missing, got %d: %+v", comp.problems, comp.rows)
	}
	for _, r := range comp.rows {
		if strings.Contains(r.hint, "prod") || strings.Contains(r.key, "prod") {
			t.Errorf("compose inline values must not be listed: %+v", r)
		}
	}
	for _, r := range s[tabCheck].rows {
		if r.kind != kindOK && r.advice == "" {
			t.Errorf("problem row %s has no advice", r.key)
		}
	}
}

func TestLoadSnapshotErrorsStayInTab(t *testing.T) {
	o := tuiFixture(t)
	o.Example = "missing.example"
	o.Compose = "nope.yml"
	s := loadSnapshot(o, remoteState{})
	if s[tabCheck].err == "" || s[tabScan].err == "" {
		t.Error("missing example file should be a per-tab error")
	}
	if s[tabCompose].err != "" || !strings.Contains(s[tabCompose].empty, "No nope.yml") {
		t.Errorf("missing compose file is not an error: %+v", s[tabCompose])
	}
	if s[tabCompare].err != "" || len(s[tabCompare].rows) == 0 {
		t.Error("other tabs must still load")
	}
	m := ready(o, 100, 30)
	if !strings.Contains(screen(m), "File not found") {
		t.Errorf("error state not shown:\n%s", screen(m))
	}
}

func TestLooksSensitive(t *testing.T) {
	cases := map[[2]string]bool{
		{"PORT", "3000"}:                           false,
		{"DATABASE_URL", "postgres://db/app"}:      false,
		{"DATABASE_URL", "postgres://u:pw@db/a"}:   true,
		{"API_KEY", "abc123def456"}:                true,
		{"API_KEY", "your-key-here"}:               false,
		{"NOTE", "ghp_" + strings.Repeat("a", 36)}: true,
	}
	for in, want := range cases {
		if got := looksSensitive(in[0], in[1]); got != want {
			t.Errorf("looksSensitive(%q, %q) = %v, want %v", in[0], in[1], got, want)
		}
	}
	if mask("hunter22") != "••••••••  8 chars" || mask("x") != "•  1 char" {
		t.Errorf("mask: %q %q", mask("hunter22"), mask("x"))
	}
}

func TestTUIDetailMasksSecrets(t *testing.T) {
	m := ready(tuiFixture(t), 120, 30)
	// select DATABASE_URL (OK row, has a password in the URL)
	m = press(m, key("/"), key("d"), key("a"), key("t"), key("enter"))
	out := screen(m)
	if strings.Contains(out, "hunter22") || !strings.Contains(out, "chars") {
		t.Errorf("password in URL must be masked:\n%s", out)
	}
	if !strings.Contains(out, "postgres://x") {
		t.Errorf("non-secret example value should be shown:\n%s", out)
	}
	m = press(m, key("v"))
	if !strings.Contains(screen(m), "hunter22") {
		t.Error("v should reveal values")
	}
	if !strings.Contains(screen(m), "careful when screen sharing") {
		t.Error("revealing should warn in the header")
	}
}

func TestTUIRemoteStates(t *testing.T) {
	o := tuiFixture(t)
	o.Remote = "deploy@host:/srv/.env"
	m := load(newTUIModel(o))
	m.motion = false
	if !m.snap[tabCheck].pending || !strings.Contains(screen(m), "Fetching") {
		t.Errorf("remote should start pending:\n%s", screen(m))
	}
	m = load(press(m, remoteMsg{env: ParseEnv("DATABASE_URL=x\nPORT=1\nAPI_KEY=k\n")}))
	if m.snap[tabCheck].problems != 0 || m.snap[tabCheck].pending {
		t.Errorf("remote env in sync, want 0 problems: %+v", m.snap[tabCheck])
	}
	if !strings.Contains(screen(m), "fetched") {
		t.Error("successful fetch should flash a toast")
	}
	m = load(press(m, remoteMsg{err: os.ErrDeadlineExceeded}))
	if !strings.Contains(screen(m), "Couldn't read the remote env") || !strings.Contains(screen(m), "r retry") {
		t.Errorf("remote error not shown:\n%s", screen(m))
	}
}

func TestTUINavigationAndFilter(t *testing.T) {
	m := ready(tuiFixture(t), 120, 30)
	if !strings.Contains(screen(m), "API_KEY") {
		t.Fatalf("check tab should list API_KEY:\n%s", screen(m))
	}
	m = press(m, key("tab"))
	if m.tab != tabCompare || !strings.Contains(screen(m), "Variable") {
		t.Errorf("tab should move to Compare:\n%s", screen(m))
	}
	m = press(m, key("5"))
	if m.tab != tabCompose || !strings.Contains(screen(m), "SECRET_TOKEN") {
		t.Errorf("5 should jump to Compose:\n%s", screen(m))
	}
	m = press(m, key("1"), key("/"), key("l"), key("o"), key("c"), key("enter"))
	rows := m.visibleRows()
	if len(rows) != 1 || rows[0].key != "LOCAL" {
		t.Errorf("filter 'loc' should leave LOCAL only: %+v", rows)
	}
	if m.tab != tabCheck {
		t.Errorf("tab changed while typing a filter: %v", m.tab)
	}
	m = press(m, key("esc"))
	if m.filter != "" || len(m.visibleRows()) != len(m.snap[tabCheck].rows) {
		t.Error("esc should clear the filter")
	}
	m = press(m, key("o"))
	for _, r := range m.visibleRows() {
		if r.kind == kindOK {
			t.Errorf("o should hide OK rows, still shows %s", r.key)
		}
	}
	_, cmd := m.Update(key("q"))
	if cmd == nil {
		t.Fatal("q should quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Error("q should return tea.Quit")
	}
}

func TestTUICopy(t *testing.T) {
	m := ready(tuiFixture(t), 120, 30)
	next, cmd := m.Update(key("c"))
	m = next.(tuiModel)
	if cmd == nil {
		t.Fatal("c should return a clipboard command")
	}
	if !strings.Contains(screen(m), "copied API_KEY") {
		t.Errorf("copy toast missing:\n%s", screen(m))
	}
}

func TestTUIHelpOverlay(t *testing.T) {
	m := ready(tuiFixture(t), 100, 30)
	m = press(m, key("?"))
	if !strings.Contains(screen(m), "LEGEND") {
		t.Fatalf("? should open help:\n%s", screen(m))
	}
	assertFits(t, m)
	m = press(m, key("j"))
	if m.help || m.cursor[tabCheck] != 0 {
		t.Error("any key should close help without acting")
	}
}

func TestTUIMouse(t *testing.T) {
	m := ready(tuiFixture(t), 120, 30)
	span := m.tabSpans()[tabValidate]
	m = press(m, tea.MouseClickMsg{X: span[0] + 1, Y: 1})
	if m.tab != tabValidate {
		t.Errorf("clicking the Validate tab should select it, tab=%v", m.tab)
	}
	m = press(m, key("1"))
	l := m.layout()
	m = press(m, tea.MouseClickMsg{X: 3, Y: l.listTop + 2})
	if m.cursor[tabCheck] != 2 {
		t.Errorf("click on third row: cursor=%d", m.cursor[tabCheck])
	}
	m = press(m, tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if m.cursor[tabCheck] != 0 {
		t.Errorf("wheel up should move up, cursor=%d", m.cursor[tabCheck])
	}
}

func TestTUILayouts(t *testing.T) {
	o := tuiFixture(t)
	for _, size := range [][2]int{{140, 40}, {100, 30}, {80, 24}, {60, 15}, {30, 10}} {
		m := ready(o, size[0], size[1])
		for tab := tabID(0); tab < numTabs; tab++ {
			m = press(m, key(string(rune('1'+tab))))
			assertFits(t, m)
		}
	}
	wide := ready(o, 140, 40)
	if l := wide.layout(); !l.wide {
		t.Error("140 cols should put details on the right")
	}
	narrow := ready(o, 80, 24)
	if l := narrow.layout(); l.wide || l.bottomH == 0 {
		t.Errorf("80x24 should put details at the bottom: %+v", l)
	}
	if !strings.Contains(screen(narrow), "details") {
		t.Error("bottom detail panel missing at 80x24")
	}
	if tiny := ready(o, 20, 5); !strings.Contains(screen(tiny), "too small") {
		t.Error("tiny window should say so")
	}
}

func TestTUIWideCompareMovesPanel(t *testing.T) {
	o := tuiFixture(t)
	long := strings.Repeat("X", 30)
	os.WriteFile(".env."+long+"1", []byte("A=1\n"), 0o600)
	os.WriteFile(".env."+long+"2", []byte("A=1\n"), 0o600)
	m := ready(o, 110, 40)
	m = press(m, key("2"))
	if m.layout().wide {
		t.Error("Compare table wider than the list area should push details to the bottom")
	}
	assertFits(t, m)
}

func TestTUIScroll(t *testing.T) {
	o := tuiFixture(t)
	var b strings.Builder
	for i := 0; i < 60; i++ {
		b.WriteString("VAR_" + string(rune('A'+i%26)) + string(rune('A'+i/26)) + "=1\n")
	}
	os.WriteFile(".env.example", []byte(b.String()), 0o600)
	m := ready(o, 60, 15)
	for i := 0; i < 100; i++ {
		m = press(m, key("down"))
	}
	if m.cursor[tabCheck] != len(m.snap[tabCheck].rows)-1 {
		t.Errorf("cursor should stop at last row, got %d", m.cursor[tabCheck])
	}
	out := screen(m)
	if !strings.Contains(out, "▌") || !strings.Contains(out, "┃") {
		t.Errorf("selected row and scrollbar thumb must be visible:\n%s", out)
	}
	if !strings.Contains(out, "63/63") {
		t.Errorf("position indicator missing:\n%s", out)
	}
	assertFits(t, m)
}

func TestTUIAutoReload(t *testing.T) {
	m := ready(tuiFixture(t), 100, 30)
	if m.snap[tabValidate].problems != 1 {
		t.Fatalf("setup: want 1 validate problem")
	}
	time.Sleep(10 * time.Millisecond)
	os.WriteFile(".env", []byte("DATABASE_URL=postgres://db\nPORT=8080\nAPI_KEY=k\n"), 0o600)
	next, cmd := m.Update(tickMsg(time.Now()))
	m = load(next.(tuiModel))
	if m.snap[tabValidate].problems != 0 || m.snap[tabCheck].problems != 0 {
		t.Errorf("edit not picked up: validate=%d check=%d", m.snap[tabValidate].problems, m.snap[tabCheck].problems)
	}
	if !strings.Contains(m.toast, ".env changed") || !strings.Contains(m.toast, "✓ 3 fixed") {
		t.Errorf("reload toast should name the file and summarise fixes, got %q", m.toast)
	}
	if cmd == nil {
		t.Error("tick must schedule the next tick")
	}
	m.now = func() time.Time { return time.Now().Add(5 * time.Second) }
	m = press(m, tickMsg(time.Now()))
	if m.toast != "" {
		t.Error("toast should expire")
	}
}

func TestTUILightTheme(t *testing.T) {
	m := ready(tuiFixture(t), 100, 30)
	dark := m.render()
	m.th = newTheme(false)
	light := m.render()
	if dark == light {
		t.Error("light theme should use different colors")
	}
	if ansi.Strip(dark) != ansi.Strip(light) {
		t.Error("theme must not change the text")
	}
}

// clockAt returns a model whose clock is pinned to base+d.
func clockAt(m tuiModel, base time.Time, d time.Duration) tuiModel {
	m.now = func() time.Time { return base.Add(d) }
	return m
}

func TestTUISkeletonDelay(t *testing.T) {
	base := time.Now()
	m := newTUIModel(tuiFixture(t))
	m.now = func() time.Time { return base }
	m.loadAt = base
	m = sized(m, 120, 30)

	early := clockAt(m, base, 50*time.Millisecond)
	if out := screen(early); strings.ContainsAny(out, "░▒▓█") {
		t.Errorf("no skeleton before %v (avoids a flash on fast loads):\n%s", skeletonDelay, out)
	}
	if !strings.Contains(screen(early), "Loading env files") {
		t.Error("status text should say it's loading")
	}
	late := clockAt(m, base, 400*time.Millisecond)
	out := screen(late)
	if strings.Count(out, "░") < 50 {
		t.Errorf("skeleton expected after the delay:\n%s", out)
	}
	assertFits(t, late)
}

func TestTUISkeletonShimmerMoves(t *testing.T) {
	base := time.Now()
	m := newTUIModel(tuiFixture(t))
	m.loadAt = base
	m = sized(m, 120, 30)
	a := screen(clockAt(m, base, 600*time.Millisecond))
	b := screen(clockAt(m, base, 900*time.Millisecond))
	if a == b {
		t.Error("the wave band should move over time")
	}
	if !strings.ContainsAny(a+b, "▒▓█") {
		t.Error("wave glyphs (▒▓█) should appear inside the band")
	}
	still := clockAt(m, base, 600*time.Millisecond)
	still.motion = false
	if strings.ContainsAny(screen(still), "▒▓█") {
		t.Error("--no-motion: skeleton must be static ░ only")
	}
	// frames are a pure function of time
	if screen(clockAt(m, base, 600*time.Millisecond)) != a {
		t.Error("skeleton frames should be deterministic")
	}
}

func TestTUIDecodeReveal(t *testing.T) {
	base := time.Now()
	m := newTUIModel(tuiFixture(t))
	m.now = func() time.Time { return base }
	m = load(sized(m, 120, 30))
	if m.revealAt[tabCheck] != base {
		t.Fatal("first load should start a reveal")
	}
	mid := screen(clockAt(m, base, 120*time.Millisecond))
	if strings.Contains(mid, "DATABASE_URL") {
		t.Errorf("mid-reveal text should still be scrambling:\n%s", mid)
	}
	done := clockAt(m, base, revealFor)
	if !strings.Contains(screen(done), "DATABASE_URL") || !strings.Contains(screen(done), "API_KEY") {
		t.Errorf("after %v every row must be readable:\n%s", revealFor, screen(done))
	}
	assertFits(t, clockAt(m, base, 120*time.Millisecond))

	off := m
	off.motion = false
	if !strings.Contains(screen(off), "DATABASE_URL") {
		t.Error("--no-motion: text is readable immediately")
	}
}

func TestDecoderGlyphs(t *testing.T) {
	d := &decoder{active: true, local: 40 * time.Millisecond}
	out := d.text("PORT 8080")
	if len([]rune(out)) != len([]rune("PORT 8080")) {
		t.Errorf("decoded text must keep its width: %q", out)
	}
	if []rune(out)[4] != ' ' {
		t.Errorf("spaces stay spaces: %q", out)
	}
	d = &decoder{active: true, local: 300 * time.Millisecond}
	if got := d.text("8080"); got != "8080" {
		for _, r := range got {
			if r < '0' || r > '9' {
				t.Errorf("digits scramble through digits only: %q", got)
			}
		}
	}
	if (&decoder{}).text("abc") != "abc" {
		t.Error("inactive decoder is a no-op")
	}
}

func TestTUIChangeHighlight(t *testing.T) {
	m := ready(tuiFixture(t), 120, 30)
	time.Sleep(10 * time.Millisecond)
	os.WriteFile(".env", []byte("DATABASE_URL=postgres://db\nPORT=abc\nLOCAL=1\nAPI_KEY=k\n"), 0o600)
	m = load(press(m, tickMsg(time.Now())))
	if !m.isChanged(tabCheck, "API_KEY") {
		t.Error("API_KEY went MISSING -> OK and should be marked changed")
	}
	if m.isChanged(tabCheck, "LOCAL") {
		t.Error("unchanged rows must not be marked")
	}
	if !strings.Contains(screen(m), "• ") && !strings.Contains(screen(m), "•") {
		t.Errorf("changed marker not rendered:\n%s", screen(m))
	}
	later := m
	later.now = func() time.Time { return time.Now().Add(highlightFor + time.Second) }
	if later.isChanged(tabCheck, "API_KEY") {
		t.Error("highlight should expire")
	}
}

func TestTUIStaleLoadDropped(t *testing.T) {
	m := ready(tuiFixture(t), 100, 30)
	stale := loadCmd(m.loadSeq, m.opts, m.remote)() // computed for the current seq
	m.startLoad()                                   // a newer load supersedes it
	os.WriteFile(".env", []byte(""), 0o600)
	m = press(m, stale)
	if !m.reloading {
		t.Error("a stale snapshot must be ignored while the newer load runs")
	}
	m = load(m)
	if m.reloading {
		t.Error("the newest snapshot should finish the reload")
	}
}

func TestTUIAnimationStopsWhenIdle(t *testing.T) {
	m := ready(tuiFixture(t), 100, 30)
	m.motion = true
	m.revealAt = [numTabs]time.Time{}
	if m.animating() {
		t.Error("nothing to animate: the frame tick must stop (no idle CPU)")
	}
	m.loading = true
	if !m.animating() {
		t.Error("loading should animate")
	}
	m = press(m, tea.BlurMsg{})
	if m.animating() {
		t.Error("unfocused terminal: animations pause")
	}
	m = press(m, tea.FocusMsg{})
	if !m.animating() {
		t.Error("focus resumes animations")
	}
	m.motion = false
	if !m.animating() || m.frameEvery() != stillEvery {
		t.Error("--no-motion still redraws waits (timer, static skeleton), just slowly")
	}
	if m.spinner() != "…" {
		t.Error("--no-motion uses a static busy indicator")
	}
	m.loading = false
	m.changed["0/X"] = m.now()
	if m.animating() {
		t.Error("--no-motion: no frames for decoration like highlights")
	}
	if !motionAllowed(tuiOptions{}) == (os.Getenv("ENVMAN_NO_MOTION") == "" && os.Getenv("TERM") != "dumb") {
		t.Error("motionAllowed should follow env")
	}
	t.Setenv("ENVMAN_NO_MOTION", "1")
	if motionAllowed(tuiOptions{}) {
		t.Error("ENVMAN_NO_MOTION=1 disables motion")
	}
}

func TestTUIFriendlyErrors(t *testing.T) {
	o := tuiFixture(t)
	o.Example = "nope.example"
	m := ready(o, 100, 30)
	out := screen(m)
	if !strings.Contains(out, "File not found") || !strings.Contains(out, "project root") {
		t.Errorf("missing file should explain what to do:\n%s", out)
	}
}

func TestWrapKeepsFlagsWhole(t *testing.T) {
	got := wrap("Run envman tui from your project root, or point --example / --env at the right files.", 40)
	for _, l := range got {
		if ansi.StringWidth(l) > 40 {
			t.Errorf("line too wide: %q", l)
		}
		if strings.HasSuffix(l, "--") || strings.HasPrefix(l, "example") {
			t.Errorf("--example split across lines: %q", got)
		}
	}
	if long := wrap(strings.Repeat("x", 25), 10); len(long) != 3 {
		t.Errorf("overlong word should hard-break: %q", long)
	}
}

func TestLoadCmdRecoversPanic(t *testing.T) {
	o := tuiFixture(t)
	orig := loadSnapshotFn
	t.Cleanup(func() { loadSnapshotFn = orig })
	loadSnapshotFn = func(tuiOptions, remoteState) snapshot { panic("boom") }

	msg, ok := loadCmd(1, o, remoteState{})().(snapshotMsg)
	if !ok {
		t.Fatal("loadCmd should always return a snapshotMsg")
	}
	for i, d := range msg.snap {
		if d.err != "boom" || d.errTitle == "" {
			t.Errorf("tab %d: panic should become a tab error, got %+v", i, d)
		}
	}
	m := newTUIModel(o)
	m.motion = false
	m = press(sized(m, 100, 30), msg)
	if !strings.Contains(screen(m), "internal error") {
		t.Errorf("internal error should be shown, not crash:\n%s", screen(m))
	}
}

func TestTUIFooterAlwaysHasHelpAndQuit(t *testing.T) {
	o := tuiFixture(t)
	for _, w := range []int{30, 60, 80, 120} {
		m := ready(o, w, 24)
		footer := strings.Split(screen(m), "\n")[m.height-1]
		if !strings.Contains(footer, "? help") || !strings.Contains(footer, "q quit") {
			t.Errorf("width %d: footer lost help/quit: %q", w, footer)
		}
	}
	loading := sized(newTUIModel(o), 80, 24)
	if f := strings.Split(screen(loading), "\n")[23]; !strings.Contains(f, "q quit") {
		t.Errorf("loading footer lost quit: %q", f)
	}
}

func TestTUITooSmallFits(t *testing.T) {
	m := ready(tuiFixture(t), 26, 8)
	out := screen(m)
	if !strings.Contains(out, "Window too small") || !strings.Contains(out, "26×8") {
		t.Errorf("too-small message unreadable:\n%s", out)
	}
	assertFits(t, m)
}

func TestTUIIdleBadges(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	os.WriteFile(".env.example", []byte("A=1\n"), 0o600)
	os.WriteFile(".env", []byte("A=1\n"), 0o600)
	m := ready(tuiOptions{Example: ".env.example", Env: ".env", Config: ".envman.yaml", Compose: "docker-compose.yml"}, 100, 30)
	tabs := strings.Split(screen(m), "\n")[1]
	if !strings.Contains(tabs, "Compose –") {
		t.Errorf("no compose file: neutral badge, not ✓: %q", tabs)
	}
	if !strings.Contains(tabs, "Check ✓") || !strings.Contains(tabs, "Compare ✓") {
		t.Errorf("real passes keep ✓ (2 env files in sync): %q", tabs)
	}
	os.Remove(".env")
	m = ready(tuiOptions{Example: ".env.example", Env: ".env", Config: ".envman.yaml", Compose: "docker-compose.yml"}, 100, 30)
	if tabs := strings.Split(screen(m), "\n")[1]; !strings.Contains(tabs, "Compare –") {
		t.Errorf("one env file: Compare has nothing to compare: %q", tabs)
	}
}
