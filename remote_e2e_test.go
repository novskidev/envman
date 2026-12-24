package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"io"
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
	return startSSHServerOn(t, "127.0.0.1:0", "", clientKey, files)
}

// startSSHServerOn is startSSHServer on a given listen address. If user is
// set, only that login name is accepted. The server also forwards
// direct-tcpip channels, so it can act as a ProxyJump host.
func startSSHServerOn(t *testing.T, listen, user string, clientKey ssh.PublicKey, files map[string]string) (port int, hostKey ssh.PublicKey) {
	t.Helper()
	_, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{
		PublicKeyCallback: func(md ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			if user != "" && md.User() != user {
				return nil, os.ErrPermission
			}
			if string(k.Marshal()) == string(clientKey.Marshal()) {
				return nil, nil
			}
			return nil, os.ErrPermission
		},
	}
	cfg.AddHostKey(hostSigner)
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		t.Skipf("can't listen on %s: %v", listen, err)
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
		if nc.ChannelType() == "direct-tcpip" {
			go forward(nc)
			continue
		}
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

// forward serves a direct-tcpip channel (what ProxyJump uses).
func forward(nc ssh.NewChannel) {
	var p struct {
		Host     string
		Port     uint32
		OrigHost string
		OrigPort uint32
	}
	if err := ssh.Unmarshal(nc.ExtraData(), &p); err != nil {
		nc.Reject(ssh.ConnectionFailed, "bad payload")
		return
	}
	dst, err := net.Dial("tcp", net.JoinHostPort(p.Host, strconv.Itoa(int(p.Port))))
	if err != nil {
		nc.Reject(ssh.ConnectionFailed, err.Error())
		return
	}
	ch, reqs, err := nc.Accept()
	if err != nil {
		dst.Close()
		return
	}
	go ssh.DiscardRequests(reqs)
	go func() { io.Copy(ch, dst); ch.CloseWrite() }()
	io.Copy(dst, ch)
	dst.Close()
	ch.Close()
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
