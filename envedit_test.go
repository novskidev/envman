package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func writeTemp(t *testing.T, body string, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(p, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	return p
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// File modes are only checked on Unix: Windows has no permission bits.

func TestSetEnvValueKeepsLayout(t *testing.T) {
	p := writeTemp(t, "# database\nDATABASE_URL=x\n\n  export PORT=abc   # required\nDUP=1\nDUP=2\nLAST=1", 0o640)
	for k, v := range map[string]string{"PORT": "8080", "DUP": "3", "NEW": "n", "DATABASE_URL": "postgres://db/app"} {
		if err := setEnvValue(p, k, v); err != nil {
			t.Fatal(err)
		}
	}
	want := "# database\nDATABASE_URL=postgres://db/app\n\n  export PORT=8080 # required\nDUP=1\nDUP=3\nLAST=1\nNEW=n\n"
	if got := read(t, p); got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
	if st, _ := os.Stat(p); runtime.GOOS != "windows" && st.Mode().Perm() != 0o640 {
		t.Errorf("mode changed to %v", st.Mode().Perm())
	}
	entries, _ := os.ReadDir(filepath.Dir(p))
	if len(entries) != 1 {
		t.Errorf("temp file left behind: %v", entries)
	}
}

func TestSetEnvValueRoundTrip(t *testing.T) {
	for _, v := range []string{"", "plain", "has space", "a#b", "x # y", " lead", "trail ", `say "hi" now`, "it's #1", `"quoted"`, "http://h/#f", "é日本"} {
		p := writeTemp(t, "K=old # note\n", 0o600)
		if err := setEnvValue(p, "K", v); err != nil {
			t.Fatalf("%q: %v", v, err)
		}
		f, _ := LoadEnv(p, p)
		if f.Vars["K"] != v {
			t.Errorf("%q read back as %q (file %q)", v, f.Vars["K"], read(t, p))
		}
		if !strings.Contains(read(t, p), "# note") {
			t.Errorf("%q: inline comment lost: %q", v, read(t, p))
		}
	}
	p := writeTemp(t, "", 0o600)
	for _, bad := range []string{"a\nb", `a # 'b" c`} {
		if err := setEnvValue(p, "K", bad); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
}

func TestSetEnvValueCRLFAndNewFile(t *testing.T) {
	p := writeTemp(t, "A=1\r\nB=2\r\n", 0o600)
	setEnvValue(p, "B", "3")
	setEnvValue(p, "C", "4")
	if got := read(t, p); got != "A=1\r\nB=3\r\nC=4\r\n" {
		t.Errorf("CRLF not kept: %q", got)
	}
	n := filepath.Join(t.TempDir(), ".env")
	if err := setEnvValue(n, "X", "1"); err != nil || read(t, n) != "X=1\n" {
		t.Errorf("new file: %v %q", err, read(t, n))
	}
	if st, _ := os.Stat(n); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Errorf("new env file should be 0600, got %v", st.Mode().Perm())
	}
}

func typeText(m tuiModel, s string) tuiModel {
	for _, r := range s {
		m = press(m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	return m
}

func TestTUIEditFixesMissingValue(t *testing.T) {
	m := ready(tuiFixture(t), 120, 30) // Check tab, API_KEY missing is selected
	if r, _ := m.current(); r.key != "API_KEY" {
		t.Fatalf("setup: selected %q", r.key)
	}
	m = press(m, key("e"))
	if m.edit == nil || m.edit.file != ".env" {
		t.Fatalf("e should open the editor on .env: %+v", m.edit)
	}
	if !strings.Contains(screen(m), "edit API_KEY in .env") {
		t.Errorf("editor footer missing:\n%s", screen(m))
	}
	m = typeText(m, "k-123")
	if !strings.Contains(screen(m), "•••••") || strings.Contains(screen(m), "k-123") {
		t.Errorf("a secret-sounding key is masked while typing:\n%s", screen(m))
	}
	m = press(m, key("enter"))
	if m.edit != nil {
		t.Fatalf("enter should save: %+v", m.edit)
	}
	if f, _ := LoadEnv(".env", ".env"); f.Vars["API_KEY"] != "k-123" || f.Vars["LOCAL"] != "1" {
		t.Errorf("file after save: %v", f.Vars)
	}
	if !strings.Contains(m.toast, "saved API_KEY in .env") {
		t.Errorf("toast: %q", m.toast)
	}
	m = load(m)
	if m.snap[tabCheck].problems != 1 { // only LOCAL (extra) left
		t.Errorf("check problems after fix = %d", m.snap[tabCheck].problems)
	}
	if !m.isChanged(tabCheck, "API_KEY") {
		t.Error("edited row should get the changed marker")
	}
}

func TestTUIEditValidatesRules(t *testing.T) {
	m := ready(tuiFixture(t), 120, 30)
	m = press(m, key("4")) // Validate: PORT=abc violates type port
	m = press(m, key("e"))
	if m.edit == nil || m.edit.key != "PORT" || string(m.edit.buf) != "abc" {
		t.Fatalf("editor should open prefilled with the current value: %+v", m.edit)
	}
	m = press(m, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	m = typeText(m, "99999")
	m = press(m, key("enter"))
	if m.edit == nil || !strings.Contains(screen(m), "expected port") {
		t.Fatalf("invalid port must be refused and the editor kept open:\n%s", screen(m))
	}
	if f, _ := LoadEnv(".env", ".env"); f.Vars["PORT"] != "abc" {
		t.Error("nothing is written when validation fails")
	}
	m = press(m, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	m = typeText(m, "8080")
	m = load(press(m, key("enter")))
	if m.snap[tabValidate].problems != 0 {
		t.Errorf("validate after fix: %+v", m.snap[tabValidate].rows)
	}
}

func TestTUIEditCancelAndKeys(t *testing.T) {
	m := ready(tuiFixture(t), 120, 30)
	before := read(t, ".env")
	m = press(m, key("e"))
	m = typeText(m, "qv/1")
	if m.tab != tabCheck || m.filtering || m.reveal {
		t.Error("typing in the editor must not trigger shortcuts")
	}
	m = press(m, tea.PasteMsg{Content: "pasted\nline"})
	if !strings.Contains(string(m.edit.buf), "pasted line") {
		t.Errorf("paste inserts, with newlines as spaces: %q", string(m.edit.buf))
	}
	m = press(m, key("esc"))
	if m.edit != nil || read(t, ".env") != before {
		t.Error("esc cancels without writing")
	}
}

func TestTUIEditNotAllowed(t *testing.T) {
	o := tuiFixture(t)
	m := ready(o, 120, 30)
	m = press(m, key("2"), key("e")) // Compare
	if m.edit != nil || !strings.Contains(m.toast, "Check tab") {
		t.Errorf("Compare isn't editable and says why: %q", m.toast)
	}
	o.Remote = "deploy@host:/srv/.env"
	r := load(newTUIModel(o))
	r.motion = false
	r = load(press(r, remoteMsg{env: ParseEnv("DATABASE_URL=x\n")}))
	r = press(r, key("e"))
	if r.edit != nil || !strings.Contains(r.toast, "read-only") {
		t.Errorf("remote env must not be editable: %q", r.toast)
	}
}

func TestTUIEditTargets(t *testing.T) {
	m := ready(tuiFixture(t), 120, 30)
	os.WriteFile(".env.example", []byte("GITHUB_TOKEN=ghp_"+strings.Repeat("a", 36)+"\nPORT=3000\n"), 0o600)
	m = load(press(m, key("r")))
	m = press(m, key("3"), key("e")) // Scan edits the example file
	if m.edit == nil || m.edit.file != ".env.example" {
		t.Fatalf("scan rows edit .env.example: %+v", m.edit)
	}
	m = press(m, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	m = load(press(typeText(m, "your-token-here"), key("enter")))
	if m.snap[tabScan].problems != 0 {
		t.Errorf("placeholder should clear the scan finding: %+v", m.snap[tabScan].rows)
	}
}
