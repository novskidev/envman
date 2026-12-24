package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func parseCfg(t *testing.T, cfg, host string) sshHostConfig {
	t.Helper()
	var c sshHostConfig
	readSSHConfig(strings.NewReader(cfg), host, t.TempDir(), &c, 0)
	return c
}

func TestSSHConfigParse(t *testing.T) {
	cfg := `
# global defaults come first
IdentityFile ~/.ssh/global_key

Host prod prod-*
    HostName 10.0.0.5
    User deploy
    Port 2222
    IdentityFile ~/.ssh/prod_key
    ProxyJump bastion

Host *.internal !secret.internal
  User=ops

Host "quoted"
  HostName quoted.example.com

Match host prod
  User wrong

Host *
  User fallback
  Port 22
`
	c := parseCfg(t, cfg, "prod")
	if c.HostName != "10.0.0.5" || c.User != "deploy" || c.Port != "2222" || c.ProxyJump != "bastion" {
		t.Errorf("prod: %+v", c)
	}
	if len(c.IdentityFiles) != 2 || c.IdentityFiles[0] != "~/.ssh/global_key" || c.IdentityFiles[1] != "~/.ssh/prod_key" {
		t.Errorf("IdentityFile accumulates in order: %v", c.IdentityFiles)
	}
	if c := parseCfg(t, cfg, "prod-eu"); c.HostName != "10.0.0.5" {
		t.Errorf("wildcard prod-*: %+v", c)
	}
	if c := parseCfg(t, cfg, "db.internal"); c.User != "ops" {
		t.Errorf("Key=value form and patterns: %+v", c)
	}
	if c := parseCfg(t, cfg, "secret.internal"); c.User != "fallback" {
		t.Errorf("negated pattern must exclude the host: %+v", c)
	}
	if c := parseCfg(t, cfg, "quoted"); c.HostName != "quoted.example.com" {
		t.Errorf("quoted pattern: %+v", c)
	}
	if c := parseCfg(t, cfg, "PROD"); c.User != "deploy" {
		t.Errorf("host match is case-insensitive: %+v", c)
	}
	if c := parseCfg(t, cfg, "other"); c.User != "fallback" || c.HostName != "" {
		t.Errorf("first value wins, Match block skipped: %+v", c)
	}
}

func TestSSHConfigInclude(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "conf.d"), 0o700)
	os.WriteFile(filepath.Join(dir, "conf.d", "work.conf"), []byte("Host work\n  HostName work.example.com\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "loop.conf"), []byte("Include loop.conf\nHost loop\n  User x\n"), 0o600)
	var c sshHostConfig
	readSSHConfig(strings.NewReader("Include conf.d/*.conf\nInclude loop.conf\n"), "work", dir, &c, 0)
	if c.HostName != "work.example.com" {
		t.Errorf("Include with glob relative to ~/.ssh: %+v", c)
	}
	var l sshHostConfig
	readSSHConfig(strings.NewReader("Include loop.conf\n"), "loop", dir, &l, 0) // must terminate
	if l.User != "x" {
		t.Errorf("self-including file still applies: %+v", l)
	}
}

func TestExpandTokens(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	if got := expandTokens("~/.ssh/%h_%r", "db.example.com", "deploy"); got != filepath.Join(home, ".ssh", "db.example.com_deploy") {
		t.Errorf("got %q", got)
	}
	if got := expandTokens("%d/k%%", "h", "u"); got != home+"/k%" {
		t.Errorf("got %q", got)
	}
}

func TestParseRemoteTargetForms(t *testing.T) {
	cases := []struct {
		in               string
		user, host, path string
		port             int
		userSet, portSet bool
	}{
		{"deploy@[2001:db8::1]:/srv/.env", "deploy", "2001:db8::1", "/srv/.env", 22, true, false},
		{"deploy@[::1]:2222:/srv/.env", "deploy", "::1", "/srv/.env", 2222, true, true},
		{"[::1]:app/.env", "", "::1", "app/.env", 22, false, false},
		{"myvps:/srv/app/.env", "", "myvps", "/srv/app/.env", 22, false, false},
		{"u@h:/srv/a@b/.env", "u", "h", "/srv/a@b/.env", 22, true, false},
		{"me@corp@h:/x", "me@corp", "h", "/x", 22, true, false},
	}
	for _, c := range cases {
		r, err := ParseRemoteTarget(c.in, "", 22)
		if err != nil {
			t.Errorf("%s: %v", c.in, err)
			continue
		}
		if r.User != c.user || r.Host != c.host || r.Path != c.path || r.Port != c.port || r.UserSet != c.userSet || r.PortSet != c.portSet {
			t.Errorf("%s: got %+v", c.in, r)
		}
	}
	for _, bad := range []string{"u@[::1/x", "u@[::1]", "u@[::1]:99999:/x", "@h:/x"} {
		if _, err := ParseRemoteTarget(bad, "", 22); err == nil {
			t.Errorf("%s: want error", bad)
		}
	}
}

func TestParseJump(t *testing.T) {
	alias, user, port, set, err := parseJump("ops@[::1]:2200")
	if err != nil || alias != "::1" || user != "ops" || port != 2200 || !set {
		t.Errorf("got %q %q %d %v %v", alias, user, port, set, err)
	}
	if alias, _, port, set, _ := parseJump("bastion"); alias != "bastion" || port != 22 || set {
		t.Errorf("plain alias: %q %d %v", alias, port, set)
	}
}

// writeSSHConfig writes ~/.ssh/config in the fake home from sshHome.
func writeSSHConfig(t *testing.T, body string) {
	t.Helper()
	home, _ := os.UserHomeDir()
	if err := os.WriteFile(filepath.Join(home, ".ssh", "config"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// trustHosts writes known_hosts entries for several [127.0.0.1]:port hosts.
func trustHosts(t *testing.T, hosts map[string]ssh.PublicKey) {
	t.Helper()
	home, _ := os.UserHomeDir()
	var b strings.Builder
	for name, key := range hosts {
		b.WriteString(knownhosts.Line([]string{name}, key) + "\n")
	}
	if err := os.WriteFile(filepath.Join(home, ".ssh", "known_hosts"), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

// moveKey moves the default key to a non-default name, so only IdentityFile finds it.
func moveKey(t *testing.T, name string) string {
	t.Helper()
	home, _ := os.UserHomeDir()
	dst := filepath.Join(home, ".ssh", name)
	if err := os.Rename(filepath.Join(home, ".ssh", "id_ed25519"), dst); err != nil {
		t.Fatal(err)
	}
	return dst
}

func TestFetchRemoteEnvSSHConfigAlias(t *testing.T) {
	pub := sshHome(t)
	port, hostKey := startSSHServerOn(t, "127.0.0.1:0", "deploy", pub, map[string]string{"cat '/srv/.env'": "A=1\n"})
	trustHosts(t, map[string]ssh.PublicKey{"[127.0.0.1]:" + strconv.Itoa(port): hostKey})
	moveKey(t, "work_key")
	writeSSHConfig(t, "Host myvps\n  HostName 127.0.0.1\n  User deploy\n  Port "+strconv.Itoa(port)+"\n  IdentityFile ~/.ssh/work_key\n")

	f, err := FetchRemoteEnv("myvps:/srv/.env", 5*time.Second, false)
	if err != nil {
		t.Fatalf("alias from ~/.ssh/config: %v", err)
	}
	if f.Vars["A"] != "1" || f.Name != "myvps:/srv/.env" {
		t.Errorf("got %+v", f)
	}
	if _, err := FetchRemoteEnv("wrong@myvps:/srv/.env", 5*time.Second, false); err == nil ||
		!strings.Contains(err.Error(), "authorized_keys") {
		t.Errorf("explicit user beats config, and auth failure explains itself: %v", err)
	}
}

func TestFetchRemoteEnvProxyJump(t *testing.T) {
	pub := sshHome(t)
	destPort, destKey := startSSHServerOn(t, "127.0.0.1:0", "app", pub, map[string]string{"cat '/srv/.env'": "VIA=jump\n"})
	jumpPort, jumpKey := startSSHServerOn(t, "127.0.0.1:0", "ops", pub, nil)
	trustHosts(t, map[string]ssh.PublicKey{
		"[127.0.0.1]:" + strconv.Itoa(destPort): destKey,
		"[127.0.0.1]:" + strconv.Itoa(jumpPort): jumpKey,
	})
	writeSSHConfig(t, "Host bastion\n  HostName 127.0.0.1\n  User ops\n  Port "+strconv.Itoa(jumpPort)+"\n"+
		"Host private\n  HostName 127.0.0.1\n  Port "+strconv.Itoa(destPort)+"\n  ProxyJump bastion\n")

	f, err := FetchRemoteEnv("app@private:/srv/.env", 5*time.Second, false)
	if err != nil {
		t.Fatalf("ProxyJump: %v", err)
	}
	if f.Vars["VIA"] != "jump" {
		t.Errorf("got %+v", f.Vars)
	}
}

func TestFetchRemoteEnvIPv6(t *testing.T) {
	pub := sshHome(t)
	port, hostKey := startSSHServerOn(t, "[::1]:0", "", pub, map[string]string{"cat '/x'": "V6=1\n"})
	trustHosts(t, map[string]ssh.PublicKey{"[::1]:" + strconv.Itoa(port): hostKey})
	f, err := FetchRemoteEnv("u@[::1]:"+strconv.Itoa(port)+":/x", 5*time.Second, false)
	if err != nil || f.Vars["V6"] != "1" {
		t.Fatalf("IPv6 target: %v %+v", err, f)
	}
}

func TestHostKeyChangedWarning(t *testing.T) {
	pub := sshHome(t)
	port, _ := startSSHServer(t, pub, map[string]string{"cat '/x'": "A=1\n"})
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	otherSigner, _ := ssh.NewSignerFromKey(other)
	trustHosts(t, map[string]ssh.PublicKey{"[127.0.0.1]:" + strconv.Itoa(port): otherSigner.PublicKey()})

	_, err := FetchRemoteEnv("u@127.0.0.1:"+strconv.Itoa(port)+":/x", 5*time.Second, false)
	if err == nil || !strings.Contains(err.Error(), "CHANGED") || strings.Contains(err.Error(), "ssh-keyscan") {
		t.Fatalf("changed key must warn and must not suggest trusting it: %v", err)
	}
	if !strings.Contains(err.Error(), "ssh-keygen -R [127.0.0.1]:"+strconv.Itoa(port)) {
		t.Errorf("should name the known_hosts entry to remove: %v", err)
	}
}

func TestUnknownHostHintHasPort(t *testing.T) {
	pub := sshHome(t)
	port, _ := startSSHServer(t, pub, nil)
	_, err := FetchRemoteEnv("u@127.0.0.1:"+strconv.Itoa(port)+":/x", 5*time.Second, false)
	if err == nil || !strings.Contains(err.Error(), "ssh-keyscan -p "+strconv.Itoa(port)+" -H 127.0.0.1") {
		t.Fatalf("keyscan hint should carry the port: %v", err)
	}
}

func TestPassphraseKeyHint(t *testing.T) {
	sshHome(t)
	home, _ := os.UserHomeDir()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, _ := ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte("pw"))
	os.WriteFile(filepath.Join(home, ".ssh", "id_ed25519"), pem.EncodeToMemory(block), 0o600)
	_, err := FetchRemoteEnv("u@127.0.0.1:1:/x", time.Second, false)
	if err == nil || !strings.Contains(err.Error(), "ssh-add") || !strings.Contains(err.Error(), "~/.ssh/id_ed25519") {
		t.Fatalf("locked key should point to ssh-add: %v", err)
	}
}
