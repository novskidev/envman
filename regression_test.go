package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseEnvInlineComments(t *testing.T) {
	f := ParseEnv("PORT=3000 # required\n" +
		"URL=http://host/#frag\n" +
		"Q=\"a # b\" # note\n" +
		"S='x'#tail\n" +
		"T=val\t# tab comment\n" +
		"HASH=abc#def\n")
	want := map[string]string{
		"PORT": "3000",
		"URL":  "http://host/#frag",
		"Q":    "a # b",
		"S":    "x",
		"T":    "val",
		"HASH": "abc#def",
	}
	for k, v := range want {
		if got := f.Vars[k]; got != v {
			t.Errorf("%s: want %q, got %q", k, v, got)
		}
	}
}

func TestKeyLooksSecret(t *testing.T) {
	for _, k := range []string{"GITHUB_TOKEN", "ACCESS_TOKEN", "TOKEN", "API_KEY", "PRIVATE_KEY", "DB_PASSWORD", "JWT_SECRET", "SECRET_KEY_BASE", "MYSQL_PWD"} {
		if !keyLooksSecret(k) {
			t.Errorf("%s should look secret", k)
		}
	}
	for _, k := range []string{"MAX_TOKENS_PER_REQUEST", "TOKEN_BUCKET_SIZE", "KEYBOARD_LAYOUT", "MONKEY_COUNT", "AWS_ACCESS_KEY_ID", "PORT", "API_URL"} {
		if keyLooksSecret(k) {
			t.Errorf("%s should not look secret", k)
		}
	}
}

func TestScanPlaceholderValues(t *testing.T) {
	f := ParseEnv("API_KEY=your-key-here\n" +
		"SECRET_KEY=<secret>\n" +
		"DB_PASSWORD=${DB_PASS}\n" +
		"JWT_SECRET=changeme\n" +
		"GITHUB_TOKEN=xxxxxxxx\n" +
		"AUTH_TOKEN=REPLACE_ME\n")
	if got := ScanSecrets(f); len(got) != 0 {
		t.Errorf("placeholder values flagged: %+v", got)
	}

	f = ParseEnv("GITHUB_TOKEN=abcd1234realvalue\nAPI_KEY=k9f2m1q8z\n")
	got := ScanSecrets(f)
	if len(got) != 2 {
		t.Fatalf("real-looking values under secret names: want 2 findings, got %+v", got)
	}
}

func TestScanRedactsShortValues(t *testing.T) {
	f := ParseEnv("DB_PASSWORD=supersecret\nPIN_SECRET=1234\n")
	findings := ScanSecrets(f)
	var buf bytes.Buffer
	renderScan(&buf, f, findings)
	for _, leak := range []string{"supersecret", "1234"} {
		if strings.Contains(buf.String(), leak) {
			t.Errorf("value %q printed in full: %s", leak, buf.String())
		}
	}
}

func TestRequiredFromCommentsEdgeCases(t *testing.T) {
	content := "# not required\nA=1\n" +
		"REQUIRED_FEATURES=a\n" +
		"MSG=field required\n" +
		"# Required\n# database url\nB=1\n" +
		"# required\n\nC=1\n" +
		"D=1 # REQUIRED\n" +
		"# optional, required only in prod\nE=1\n"
	req := requiredFromComments(content)
	want := map[string]bool{"B": true, "D": true}
	for _, k := range []string{"A", "REQUIRED_FEATURES", "MSG", "B", "C", "D", "E"} {
		if req[k] != want[k] {
			t.Errorf("%s: required=%v, want %v", k, req[k], want[k])
		}
	}
}

func TestValidateSortedOutput(t *testing.T) {
	cfg := &Config{Rules: map[string]Rule{
		"Z": {Required: true}, "A": {Required: true}, "M": {Required: true},
	}}
	issues := cfg.Validate(ParseEnv(""))
	var keys []string
	for _, i := range issues {
		keys = append(keys, i.Key)
	}
	if strings.Join(keys, ",") != "A,M,Z" {
		t.Errorf("issues not sorted: %v", keys)
	}
}

// captureStdout runs fn with os.Stdout redirected and returns what it printed.
func captureStdout(t *testing.T, fn func() int) (string, int) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stdout
	os.Stdout = w
	code := fn()
	w.Close()
	os.Stdout = orig
	out, _ := io.ReadAll(r)
	return string(out), code
}

func TestCmdValidateNoDuplicates(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cfg := write(".envman.yaml", "rules:\n  PORT:\n    type: port\n  DATABASE_URL:\n    required: true\n")
	env := write(".env", "PORT=abc\n")
	ex := write(".env.example", "PORT=3000 # required\n# required\nAPI_KEY=x\n")

	out, code := captureStdout(t, func() int {
		return run([]string{"validate", "--env", env, "--config", cfg, "--example", ex}, os.Stdout, os.Stderr)
	})
	if code != 1 {
		t.Errorf("exit = %d, want 1", code)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	want := []string{
		"REQUIRED: API_KEY: missing required variable",
		"REQUIRED: DATABASE_URL: missing required variable",
		`TYPE:     PORT: expected port 1-65535, got "abc"`,
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("output:\n%s\nwant:\n%s", out, strings.Join(want, "\n"))
	}
}

func TestReportJSONStatusNames(t *testing.T) {
	ref := ParseEnv("A=1\nB=2\n")
	act := ParseEnv("A=1\nC=3\n")
	r := buildReport(ref, act, Diff(ref, act), false)
	var buf bytes.Buffer
	if err := r.WriteJSON(&buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `"status": "MISSING"`) || !strings.Contains(buf.String(), `"status": "EXTRA"`) {
		t.Errorf("status should be a name: %s", buf.String())
	}
	var back Report
	if err := json.Unmarshal(buf.Bytes(), &back); err != nil {
		t.Fatal(err)
	}
	if len(back.Issues) != 2 || back.Issues[0].Status != StatusMissing {
		t.Errorf("round trip lost status: %+v", back.Issues)
	}
}

func TestReportAllowExtra(t *testing.T) {
	ref := ParseEnv("A=1\n")
	act := ParseEnv("A=1\nC=3\n")
	r := buildReport(ref, act, Diff(ref, act), true)
	if r.Extra != 1 || len(r.Issues) != 1 {
		t.Errorf("EXTRA should still be counted and listed: %+v", r)
	}
	if r.ExitCode != 0 {
		t.Errorf("exit = %d, want 0 with allow-extra", r.ExitCode)
	}
	if r2 := buildReport(ref, act, Diff(ref, act), false); r2.ExitCode != 1 {
		t.Errorf("exit = %d, want 1 without allow-extra", r2.ExitCode)
	}
	if clean := buildReport(ref, ref, nil, false); clean.Issues == nil {
		t.Error("issues should encode as [] not null")
	}
}
