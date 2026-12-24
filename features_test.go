package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestInterpolations(t *testing.T) {
	vars, defs := interpolations("${A} $B ${C:-x} ${D-y} ${E:?need} ${F:+alt} $$G $$ ${H}")
	want := []string{"A", "B", "C", "D", "E", "F", "H"}
	wantDef := []bool{false, false, true, true, false, true, false}
	if strings.Join(vars, ",") != strings.Join(want, ",") {
		t.Fatalf("vars %v, want %v", vars, want)
	}
	for i := range defs {
		if defs[i] != wantDef[i] {
			t.Errorf("%s: hasDefault=%v", vars[i], defs[i])
		}
	}
}

func TestComposeNeeds(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "c.yml")
	os.WriteFile(p, []byte(`# ${COMMENTED} is not a need
services:
  web:
    image: app:${TAG:-latest}
    environment:
      PASS:
      EMPTY_STR: ""
      INTERP: postgres://${DB_HOST}/app
      CONST: prod
  worker:
    environment:
      - LISTED
      - K=$${LITERAL}
`), 0o600)
	needs, err := composeNeeds(p)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]composeNeed{}
	for _, n := range needs {
		got[n.Var] = n
	}
	for _, v := range []string{"PASS", "DB_HOST", "LISTED", "TAG"} {
		if _, ok := got[v]; !ok {
			t.Errorf("%s should be needed: %+v", v, needs)
		}
	}
	for _, v := range []string{"EMPTY_STR", "CONST", "COMMENTED", "LITERAL", "K"} {
		if _, ok := got[v]; ok {
			t.Errorf("%s should not be needed", v)
		}
	}
	if !got["TAG"].HasDefault || got["TAG"].Where != "web: image" {
		t.Errorf("TAG: %+v", got["TAG"])
	}
	if got["DB_HOST"].Where != "web: environment.INTERP" || got["LISTED"].Line != 12 {
		t.Errorf("locations: %+v %+v", got["DB_HOST"], got["LISTED"])
	}
}

func TestAnnotations(t *testing.T) {
	var b bytes.Buffer
	t.Setenv("GITHUB_ACTIONS", "")
	annotate(&b, "error", ".env", "t", "m")
	if b.Len() != 0 {
		t.Fatal("no annotations outside GitHub Actions")
	}
	t.Setenv("GITHUB_ACTIONS", "true")
	annotate(&b, "error", "dir,x/.env", "envman: check", "50% done\nnext")
	if got := b.String(); got != "::error file=dir%2Cx/.env,title=envman%3A check::50%25 done%0Anext\n" {
		t.Errorf("escaping: %q", got)
	}
	b.Reset()
	annotate(&b, "warning", "deploy@h:/srv/.env", "t", "m")
	if strings.Contains(b.String(), "file=") {
		t.Errorf("remote targets aren't repo files: %q", b.String())
	}
	t.Setenv("ENVMAN_NO_ANNOTATIONS", "1")
	b.Reset()
	annotate(&b, "error", "", "t", "m")
	if b.Len() != 0 {
		t.Error("ENVMAN_NO_ANNOTATIONS turns them off")
	}
}

func TestCheckAnnotationsOnGitHub(t *testing.T) {
	goldenProject(t)
	t.Setenv("GITHUB_ACTIONS", "true")
	var out, errb bytes.Buffer
	if code := run([]string{"check", "--ci", "--allow-extra"}, &out, &errb); code != 1 {
		t.Fatalf("exit %d", code)
	}
	s := out.String()
	for _, want := range []string{
		"::error file=.env.example,title=envman check::MISSING LOG_LEVEL",
		"::error file=.env,title=envman check::EMPTY JWT_SECRET",
		"::notice file=.env,title=envman check::EXTRA DEBUG_TOOLBAR",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
	out.Reset()
	run([]string{"check", "--json"}, &out, &errb)
	if strings.Contains(out.String(), "::") {
		t.Error("JSON output must never get annotations")
	}
}

func gitRepo(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Chdir(t.TempDir())
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.email", "t@example.com"}, {"config", "user.name", "t"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
}

func TestScanGitCheck(t *testing.T) {
	gitRepo(t)
	t.Setenv("GITHUB_ACTIONS", "")
	for _, f := range []string{".env", ".env.local", ".env.production", ".env.example", ".env.sample"} {
		os.WriteFile(f, []byte("A=1\n"), 0o600)
	}
	os.WriteFile(".gitignore", []byte(".env.local\n"), 0o600)
	exec.Command("git", "add", ".env", ".env.example", ".gitignore").Run()

	var out, errb bytes.Buffer
	code := run([]string{"scan"}, &out, &errb)
	s := out.String()
	if code != 1 {
		t.Errorf("a committed .env must fail scan, exit %d", code)
	}
	if !strings.Contains(s, "COMMITTED: .env is tracked") || !strings.Contains(s, "git rm --cached .env") {
		t.Errorf("tracked .env not reported:\n%s", s)
	}
	if !strings.Contains(s, "WARNING:   .env.production is not in .gitignore") {
		t.Errorf("unignored .env.production not reported:\n%s", s)
	}
	for _, quiet := range []string{".env.local", ".env.example", ".env.sample"} {
		if strings.Contains(s, quiet+" is") {
			t.Errorf("%s should not be reported:\n%s", quiet, s)
		}
	}
	exec.Command("git", "rm", "-q", "--cached", ".env").Run()
	os.WriteFile(".gitignore", []byte(".env\n.env.*\n!.env.example\n"), 0o600)
	out.Reset()
	if code := run([]string{"scan"}, &out, &errb); code != 0 || strings.Contains(out.String(), "WARNING") {
		t.Errorf("after the fix scan is clean: exit %d\n%s", code, out.String())
	}
}

func TestCompareRemoteAndColumnNames(t *testing.T) {
	pub := sshHome(t)
	port, hostKey := startSSHServerOn(t, "127.0.0.1:0", "deploy", pub, map[string]string{"cat '/srv/app/.env'": "A=1\nB=\n"})
	trustHosts(t, map[string]ssh.PublicKey{"[127.0.0.1]:" + strconv.Itoa(port): hostKey})
	writeSSHConfig(t, "Host prod\n  HostName 127.0.0.1\n  User deploy\n  Port "+strconv.Itoa(port)+"\n")
	t.Chdir(t.TempDir())
	os.MkdirAll("a", 0o700)
	os.MkdirAll("b", 0o700)
	os.WriteFile(".env", []byte("A=1\nB=2\n"), 0o600)
	os.WriteFile("a/.env.x", []byte("A=1\n"), 0o600)
	os.WriteFile("b/.env.x", []byte("A=1\nB=1\n"), 0o600)

	var out, errb bytes.Buffer
	code := run([]string{"compare", ".env", "prod:/srv/app/.env", "a/.env.x", "b/.env.x"}, &out, &errb)
	if code != 1 {
		t.Fatalf("exit %d, stderr %s", code, errb.String())
	}
	header := strings.Split(out.String(), "\n")[0]
	for _, col := range []string{"prod:.env", "a/.env.x", "b/.env.x"} {
		if !strings.Contains(header, col) {
			t.Errorf("column %q missing (remote = host:file, duplicates = full path): %q", col, header)
		}
	}
	if !strings.Contains(out.String(), "EMPTY") {
		t.Errorf("remote B is empty:\n%s", out.String())
	}
	if isRemoteArg(".env") || isRemoteArg(`C:\env`) || !isRemoteArg("prod:/srv/.env") || !isRemoteArg("u@h:app/.env") {
		t.Error("isRemoteArg heuristics")
	}
}

func TestTUIComposeTabUsesCheck(t *testing.T) {
	o := tuiFixture(t)
	os.WriteFile("docker-compose.yml", []byte("services:\n  web:\n    image: app:${TAG}\n    environment:\n"+
		"      PORT:\n      URL: http://${API_HOST}/v1\n      MODE: prod\n"), 0o600)
	os.WriteFile(".env", []byte("PORT=1\nAPI_HOST=api\n"), 0o600)
	d := loadSnapshot(o, remoteState{})[tabCompose]
	status := map[string]string{}
	for _, r := range d.rows {
		status[strings.TrimSpace(r.key)] = r.label
	}
	want := map[string]string{"PORT": "OK", "API_HOST": "UNDOC", "MODE": "INLINE", "TAG": "MISSING", "web": "SERVICE"}
	for k, v := range want {
		if status[k] != v {
			t.Errorf("%s: %q, want %q (all: %v)", k, status[k], v, status)
		}
	}
	if d.problems != 2 {
		t.Errorf("problems = %d, want 2 (API_HOST, TAG)", d.problems)
	}
}
