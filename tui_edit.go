// Inline editing: press e on a row to set that variable's value in a local
// env file. Nothing is written until enter; esc cancels. Values are checked
// against .envman.yaml first, and the file keeps its comments and layout.

package main

import (
	"fmt"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// editState is an edit in progress.
type editState struct {
	key    string
	file   string
	buf    []rune
	pos    int    // cursor position in buf
	orig   string // value when editing started
	masked bool   // show bullets instead of the value (secrets)
	err    string // why the last save was refused
}

// startEdit opens the editor for the selected row.
func (m *tuiModel) startEdit() {
	r, ok := m.current()
	switch {
	case !ok || m.loading || m.snap[m.tab].pending:
		return
	case r.editFile == "":
		note := r.editNote
		if note == "" {
			note = "Nothing to edit on this row."
		}
		m.flash(note)
		return
	}
	key := r.editVar()
	cur := ""
	if f, err := LoadEnv(r.editFile, r.editFile); err == nil {
		cur = f.Vars[key]
	}
	m.edit = &editState{
		key: key, file: r.editFile, buf: []rune(cur), pos: len([]rune(cur)), orig: cur,
		masked: !m.reveal && (keyLooksSecret(key) || looksSensitive(key, cur)),
	}
}

// handleEditKey drives the editor. It returns a command after a save.
func (m *tuiModel) handleEditKey(k tea.KeyPressMsg) tea.Cmd {
	e := m.edit
	switch k.String() {
	case "esc":
		m.edit = nil
		m.flash("edit cancelled, nothing saved")
		return nil
	case "enter":
		return m.saveEdit()
	case "left", "ctrl+b":
		e.pos = max(e.pos-1, 0)
	case "right", "ctrl+f":
		e.pos = min(e.pos+1, len(e.buf))
	case "home", "ctrl+a":
		e.pos = 0
	case "end", "ctrl+e":
		e.pos = len(e.buf)
	case "backspace":
		if e.pos > 0 {
			e.buf = append(e.buf[:e.pos-1], e.buf[e.pos:]...)
			e.pos--
		}
	case "delete", "ctrl+d":
		if e.pos < len(e.buf) {
			e.buf = append(e.buf[:e.pos], e.buf[e.pos+1:]...)
		}
	case "ctrl+u":
		e.buf, e.pos = nil, 0
	case "ctrl+r":
		e.masked = !e.masked
	default:
		if k.Text != "" {
			e.insert(k.Text)
		}
	}
	e.err = ""
	return nil
}

func (e *editState) insert(s string) {
	s = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(s)
	r := []rune(s)
	e.buf = append(e.buf[:e.pos], append(r, e.buf[e.pos:]...)...)
	e.pos += len(r)
}

// saveEdit validates and writes the value, then reloads.
func (m *tuiModel) saveEdit() tea.Cmd {
	e := m.edit
	val := string(e.buf)
	if msg := m.ruleProblem(e.file, e.key, val); msg != "" {
		e.err = msg
		return nil
	}
	if val == e.orig {
		if _, ok := m.fileHasKey(e.file, e.key); ok {
			m.edit = nil
			m.flash("no change")
			return nil
		}
	}
	if err := setEnvValue(e.file, e.key, val); err != nil {
		e.err = err.Error()
		return nil
	}
	m.edit = nil
	m.flash("✓ saved " + e.key + " in " + filepath.Base(e.file))
	for t := range m.snap {
		m.changed[fmt.Sprintf("%d/%s", t, e.key)] = m.now()
	}
	return m.startLoad()
}

func (m *tuiModel) fileHasKey(path, key string) (string, bool) {
	f, err := LoadEnv(path, path)
	if err != nil {
		return "", false
	}
	v, ok := f.Vars[key]
	return v, ok
}

// ruleProblem applies the .envman.yaml / # required rule for key, if the
// file being edited is the one those rules check (--env).
func (m *tuiModel) ruleProblem(file, key, val string) string {
	if !samePath(file, m.opts.Env) {
		return ""
	}
	cfg, err := loadRules(m.opts.Config, m.opts.Example)
	if err != nil {
		return ""
	}
	rule, ok := cfg.Rules[key]
	if !ok {
		return ""
	}
	one := &Config{Rules: map[string]Rule{key: rule}}
	f := &EnvFile{Vars: map[string]string{key: val}, Order: []string{key}}
	if issues := one.Validate(f); len(issues) > 0 {
		return issues[0].Msg
	}
	return ""
}

func samePath(a, b string) bool {
	if a == b {
		return true
	}
	aa, err1 := filepath.Abs(a)
	bb, err2 := filepath.Abs(b)
	return err1 == nil && err2 == nil && aa == bb
}

// renderEditFooter is the footer line while editing.
func (m tuiModel) renderEditFooter() string {
	th, e := m.th, m.edit
	shown := e.buf
	if e.masked {
		shown = []rune(strings.Repeat("•", len(e.buf)))
	}
	val := string(shown[:e.pos]) + th.fg(th.accent).Render("▏") + string(shown[e.pos:])
	s := " " + th.fg(th.accent).Bold(true).Render("edit ") + th.fg(th.text).Bold(true).Render(e.key) +
		th.fg(th.dim).Render(" in "+filepath.Base(e.file)+" = ") + th.fg(th.text).Render(val)
	if e.err != "" {
		s += "   " + th.fg(th.red).Render("✗ "+e.err)
	} else {
		hint := "   enter save · esc cancel · ctrl+u clear"
		if e.masked || keyLooksSecret(e.key) {
			hint += " · ctrl+r show"
		}
		s += th.fg(th.dim).Render(hint)
	}
	return s
}
