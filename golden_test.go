package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Golden tests pin the exact stdout, stderr and exit code of every CLI
// command, so scripts and CI gates built on envman don't break silently.
// After an intentional output change: go test -run TestGolden -update

var update = flag.Bool("update", false, "rewrite testdata/golden files")

// TestMain makes test output independent of where tests run: inside GitHub
// Actions envman adds annotations, which tests that want them enable themselves.
func TestMain(m *testing.M) {
	os.Unsetenv("GITHUB_ACTIONS")
	os.Unsetenv("ENVMAN_NO_ANNOTATIONS")
	os.Exit(m.Run())
}

// goldenProject writes a realistic sample project into a temp dir and chdirs
// into it. Secret-shaped values are built by concatenation so this file
// itself doesn't look like it holds credentials.
func goldenProject(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		".env.example": "# required\nDATABASE_URL=postgres://localhost:5432/app\nPORT=3000            # required\n" +
			"REDIS_URL=redis://localhost:6379\nJWT_SECRET=change-me\nSTRIPE_KEY=your-stripe-key\nLOG_LEVEL=info\n",
		".env":            "DATABASE_URL=postgres://app:pw@db:5432/app\nPORT=abc\nREDIS_URL=redis://cache:6379\nJWT_SECRET=\nDEBUG_TOOLBAR=1\n",
		".env.staging":    "DATABASE_URL=postgres://staging/app\nPORT=3000\nJWT_SECRET=\nREDIS_URL=redis://staging\n",
		".env.production": "DATABASE_URL=postgres://prod/app\nPORT=80\nJWT_SECRET=prod-secret\n",
		".env.ok":         "DATABASE_URL=postgres://db/app\nPORT=3000\nREDIS_URL=redis://cache\nJWT_SECRET=s\nSTRIPE_KEY=k\nLOG_LEVEL=info\n",
		".envman.yaml": "rules:\n  DATABASE_URL:\n    required: true\n    type: url\n  PORT:\n    type: port\n" +
			"  LOG_LEVEL:\n    pattern: \"^(debug|info|warn|error)$\"\n  STRIPE_KEY:\n    required: true\n",
		"bad.yaml":        "rules: [not, a, map\n",
		".env.compose-ok": "DATABASE_URL=x\nPORT=1\nSENTRY_DSN=s\nREDIS_URL=r\nTAG=1\n",
		"docker-compose.yml": "services:\n  web:\n    environment:\n      DATABASE_URL: ${DATABASE_URL}\n      PORT:\n      SENTRY_DSN:\n" +
			"      LOG_LEVEL: ${LOG_LEVEL:-info}\n  worker:\n    environment:\n      - QUEUE=default\n      - REDIS_URL\n  cache:\n    image: redis:${TAG}\n    ports: [\"$${NOT_A_VAR}:6379\"]\n",
		"leak.env": "AWS_ACCESS_KEY_ID=AKIA" + "IOSFODNN7EXAMPLE\nGITHUB_TOKEN=ghp_" + "1234567890abcdefghijklmnopqrstuvwxyz\n" +
			"DB_PASSWORD=hunter2" + "hunter2\nAPI_KEY=your-api-key-here\nMAX_TOKENS=4096\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	// SSH must not touch the real ~/.ssh, and must fail the same way everywhere
	setHome(t, t.TempDir())
	t.Setenv("SSH_AUTH_SOCK", "")
	t.Setenv("GITHUB_ACTIONS", "")
}

var goldenCases = []struct{ name, args string }{
	{"help", ""},
	{"help-flag", "--help"},
	{"version", "version"},
	{"unknown-command", "bogus"},

	{"check", "check"},
	{"check-ci", "check --ci"},
	{"check-allow-extra", "check --ci --allow-extra --env .env.staging"},
	{"check-clean", "check --env .env.ok"},
	{"check-json", "check --json"},
	{"check-json-allow-extra", "check --json --allow-extra"},
	{"check-markdown", "check --markdown"},
	{"check-missing-example", "check --example nope"},
	{"check-missing-env", "check --env nope"},
	{"check-extra-arg", "check stray"},
	{"check-bad-flag", "check --bogus"},
	{"check-help", "check -h"},
	{"check-remote-bad-target", "check --remote nonsense"},
	{"check-remote-no-auth", "check --remote deploy@127.0.0.1:1:/srv/.env --timeout 2s"},

	{"compare", "compare .env .env.staging .env.production"},
	{"compare-clean", "compare .env.ok .env.ok"},
	{"compare-one-file", "compare .env"},
	{"compare-missing-file", "compare .env nope"},

	{"scan-clean", "scan"},
	{"scan-leak", "scan --file leak.env"},
	{"scan-missing", "scan --file nope"},

	{"validate", "validate"},
	{"validate-clean", "validate --env .env.ok"},
	{"validate-bad-config", "validate --config bad.yaml"},
	{"validate-no-config", "validate --config nope.yaml --env .env.ok"},
	{"validate-missing-env", "validate --env nope"},

	{"compose", "compose"},
	{"compose-missing", "compose --file nope.yml"},
	{"compose-check", "compose --check"},
	{"compose-check-clean", "compose --check --env .env.compose-ok --example .env.compose-ok"},
	{"compose-check-no-example", "compose --check --example nope"},
	{"compose-check-allow-undoc", "compose --check --env .env.compose-ok --allow-undocumented"},

	{"scan-no-git", "scan --no-git"},
	{"compare-remote-no-auth", "compare .env deploy@127.0.0.1:1:/srv/.env --timeout 2s"},

	{"tui-not-a-terminal", "tui"},
	{"tui-one-file", "tui .env"},
}

func TestGolden(t *testing.T) {
	goldenProject(t)
	wd, _ := os.Getwd()
	for _, tc := range goldenCases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errb bytes.Buffer
			code := run(strings.Fields(tc.args), &out, &errb)
			got := fmt.Sprintf("$ envman %s\n--- exit: %d\n--- stdout:\n%s--- stderr:\n%s", tc.args, code, out.String(), errb.String())
			got = strings.ReplaceAll(got, wd, "$PROJECT")
			got = strings.ReplaceAll(got, "envman "+version, "envman $VERSION")
			got = normalizeOSErrors(got)
			path := filepath.Join(goldenDir(t), tc.name+".txt")
			if *update {
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("no golden file (run with -update): %v", err)
			}
			if got != strings.ReplaceAll(string(want), "\r\n", "\n") {
				t.Errorf("output changed for `envman %s`\n--- want:\n%s\n--- got:\n%s", tc.args, want, got)
			}
		})
	}
}

// normalizeOSErrors maps Windows wording of "file not found" to the Unix one,
// so one set of golden files works on every OS.
func normalizeOSErrors(s string) string {
	return strings.NewReplacer(
		"The system cannot find the file specified.", "no such file or directory",
		"The system cannot find the path specified.", "no such file or directory",
	).Replace(s)
}

// setHome points the home directory at dir: HOME on Unix, USERPROFILE on
// Windows (os.UserHomeDir reads that one there).
func setHome(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
}

// goldenDir is testdata/golden in the source tree (tests chdir away from it).
func goldenDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(sourceDir, "testdata", "golden")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

var sourceDir, _ = os.Getwd() // captured before any test calls t.Chdir

// TestGoldenBinary runs the same cases against a built binary, e.g. a
// release download: ENVMAN_BIN=/path/to/envman go test -run TestGoldenBinary
// Commands that changed on purpose since that binary was built are listed in
// ENVMAN_SKIP (comma-separated case names).
func TestGoldenBinary(t *testing.T) {
	bin := os.Getenv("ENVMAN_BIN")
	if bin == "" {
		t.Skip("set ENVMAN_BIN to a built envman binary")
	}
	skip := map[string]bool{}
	for _, s := range strings.Split(os.Getenv("ENVMAN_SKIP"), ",") {
		skip[s] = true
	}
	goldenProject(t)
	wd, _ := os.Getwd()
	for _, tc := range goldenCases {
		if skip[tc.name] || strings.HasPrefix(tc.name, "tui") {
			continue // the TUI checks the real stdin, which differs under exec
		}
		t.Run(tc.name, func(t *testing.T) {
			var out, errb bytes.Buffer
			cmd := exec.Command(bin, strings.Fields(tc.args)...)
			cmd.Stdout, cmd.Stderr = &out, &errb
			code := 0
			if err := cmd.Run(); err != nil {
				ee, ok := err.(*exec.ExitError)
				if !ok {
					t.Fatal(err)
				}
				code = ee.ExitCode()
			}
			got := fmt.Sprintf("$ envman %s\n--- exit: %d\n--- stdout:\n%s--- stderr:\n%s", tc.args, code, out.String(), errb.String())
			got = strings.ReplaceAll(got, wd, "$PROJECT")
			got = regexp.MustCompile(`envman \d+\.\d+\.\d+`).ReplaceAllString(got, "envman $$VERSION")
			want, _ := os.ReadFile(filepath.Join(goldenDir(t), tc.name+".txt"))
			if got != strings.ReplaceAll(string(want), "\r\n", "\n") {
				t.Errorf("binary differs for `envman %s`\n--- want:\n%s\n--- got:\n%s", tc.args, want, got)
			}
		})
	}
}
