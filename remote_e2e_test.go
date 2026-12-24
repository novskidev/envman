package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// startSSHServer runs a minimal SSH server on 127.0.0.1 that accepts one
// client key and answers `exec` requests from files (command -> output).
func startSSHServer(t *testing.T, clientKey ssh.PublicKey, files map[string]string) (port int, hostKey ssh.PublicKey) {
	t.Helper()
	_, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			if string(k.Marshal()) == string(clientKey.Marshal()) {
				return nil, nil
			}
			return nil, os.ErrPermission
		},
	}
	cfg.AddHostKey(hostSigner)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serveSSH(c, cfg, files)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, hostSigner.PublicKey()
}

func serveSSH(c net.Conn, cfg *ssh.ServerConfig, files map[string]string) {
	_, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		ch, chReqs, err := nc.Accept()
		if err != nil {
			continue
		}
		go func() {
			defer ch.Close()
			for req := range chReqs {
				if req.Type != "exec" {
					req.Reply(false, nil)
					continue
				}
				var p struct{ Cmd string }
				ssh.Unmarshal(req.Payload, &p)
				req.Reply(true, nil)
				status := uint32(0)
				if out, ok := files[p.Cmd]; ok {
					ch.Write([]byte(out))
				} else {
					ch.Stderr().Write([]byte("cat: no such file\n"))
					status = 1
				}
				ch.SendRequest("exit-status", false, ssh.Marshal(struct{ S uint32 }{status}))
				return
			}
		}()
	}
}

// sshHome makes a fake $HOME with a client key, and returns the client's public key.
func sshHome(t *testing.T) ssh.PublicKey {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SSH_AUTH_SOCK", "")
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(home, ".ssh"), 0o700)
	if err := os.WriteFile(filepath.Join(home, ".ssh", "id_ed25519"), pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	sshPub, _ := ssh.NewPublicKey(pub)
	return sshPub
}

func trustHost(t *testing.T, port int, key ssh.PublicKey) {
	t.Helper()
	home, _ := os.UserHomeDir()
	line := knownhosts.Line([]string{"[127.0.0.1]:" + strconv.Itoa(port)}, key)
	if err := os.WriteFile(filepath.Join(home, ".ssh", "known_hosts"), []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestFetchRemoteEnvOverSSH(t *testing.T) {
	clientPub := sshHome(t)
	port, hostKey := startSSHServer(t, clientPub, map[string]string{
		"cat '/srv/my app/.env'": "PORT=8080 # prod\nDATABASE_URL=postgres://db/app\nEMPTY=\n",
	})
	trustHost(t, port, hostKey)

	target := "deploy@127.0.0.1:" + strconv.Itoa(port) + ":/srv/my app/.env"
	f, err := FetchRemoteEnv(target, 5*time.Second, false)
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if f.Vars["PORT"] != "8080" || f.Vars["DATABASE_URL"] != "postgres://db/app" || len(f.Vars) != 3 {
		t.Errorf("parsed remote env wrong: %v", f.Vars)
	}
	if f.Name != target {
		t.Errorf("name = %q", f.Name)
	}

	// the remote file is missing -> error carries the remote stderr
	_, err = FetchRemoteEnv("deploy@127.0.0.1:"+strconv.Itoa(port)+":/nope/.env", 5*time.Second, false)
	if err == nil || !strings.Contains(err.Error(), "no such file") {
		t.Errorf("missing remote file: want error with stderr, got %v", err)
	}
}

func TestFetchRemoteEnvUnknownHost(t *testing.T) {
	clientPub := sshHome(t)
	port, _ := startSSHServer(t, clientPub, map[string]string{"cat '/x'": "A=1\n"})
	target := "deploy@127.0.0.1:" + strconv.Itoa(port) + ":/x"

	_, err := FetchRemoteEnv(target, 5*time.Second, false)
	if err == nil || !strings.Contains(err.Error(), "ssh-keyscan") {
		t.Fatalf("unknown host must be rejected with a hint, got %v", err)
	}
	f, err := FetchRemoteEnv(target, 5*time.Second, true)
	if err != nil || f.Vars["A"] != "1" {
		t.Fatalf("--insecure-ssh should connect: %v %v", err, f)
	}
}
