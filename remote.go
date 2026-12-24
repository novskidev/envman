package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

// RemoteTarget is a parsed SSH target:
//
//	user@host:/path   host:/path   user@host:2222:/path
//	user@[2001:db8::1]:/path   user@[::1]:2222:/path   myalias:/path
//
// UserSet/PortSet record whether the target named them explicitly; if not,
// ~/.ssh/config may fill them in.
type RemoteTarget struct {
	User    string
	Host    string
	Port    int
	Path    string
	UserSet bool
	PortSet bool
}

// ParseRemoteTarget parses a target; see RemoteTarget for the accepted forms.
func ParseRemoteTarget(s, defaultUser string, defaultPort int) (*RemoteTarget, error) {
	if defaultPort == 0 {
		defaultPort = 22
	}
	t := &RemoteTarget{User: defaultUser, Port: defaultPort}
	rest := s
	// the user part ends at the last "@" before the path starts
	head := s
	if i := strings.Index(s, "/"); i >= 0 {
		head = s[:i]
	}
	if at := strings.LastIndex(head, "@"); at >= 0 {
		t.User, t.UserSet = s[:at], true
		rest = s[at+1:]
	}
	var hostPort string
	if strings.HasPrefix(rest, "[") {
		// bracketed IPv6: [addr]:path or [addr]:port:path
		end := strings.Index(rest, "]")
		if end < 0 || end+1 >= len(rest) || rest[end+1] != ':' {
			return nil, fmt.Errorf("target %q: want user@[ipv6]:/path/to/.env", s)
		}
		t.Host = rest[1:end]
		after := rest[end+2:]
		if i := strings.Index(after, ":"); i > 0 && isDigits(after[:i]) {
			hostPort, after = ":"+after[:i], after[i+1:]
		}
		t.Path = after
		if hostPort != "" {
			if err := t.setPort(s, hostPort[1:]); err != nil {
				return nil, err
			}
		}
	} else {
		// split on the LAST colon: everything before is host[:port], after is path
		colon := strings.LastIndex(rest, ":")
		if colon < 0 {
			return nil, fmt.Errorf("target %q: want user@host:/path/to/.env", s)
		}
		hostPort, t.Path = rest[:colon], rest[colon+1:]
		if hostPort == "" || t.Path == "" {
			return nil, fmt.Errorf("target %q: empty host or path", s)
		}
		t.Host = hostPort
		if hp := strings.Split(hostPort, ":"); len(hp) == 2 {
			t.Host = hp[0]
			if err := t.setPort(s, hp[1]); err != nil {
				return nil, err
			}
		}
	}
	if t.Path == "" {
		return nil, fmt.Errorf("target %q: empty host or path", s)
	}
	if t.User == "" && (t.UserSet || defaultUser != "") || t.Host == "" {
		return nil, fmt.Errorf("target %q: empty user or host", s)
	}
	return t, nil
}

func (t *RemoteTarget) setPort(target, p string) error {
	n, err := strconv.Atoi(p)
	if err != nil || n <= 0 || n >= 65536 {
		return fmt.Errorf("target %q: bad port %q", target, p)
	}
	t.Port, t.PortSet = n, true
	return nil
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// sshHop is one resolved connection: where to dial and as whom.
type sshHop struct {
	alias      string // what the user typed (for messages and known_hosts hints)
	addr       string // host:port to dial
	user       string
	identities []string
}

// resolveHop applies ~/.ssh/config to a host alias. Explicit user/port in
// the target win over the config, the config wins over the defaults.
func resolveHop(alias, user string, userSet bool, port int, portSet bool) (sshHop, string) {
	c := loadSSHConfig(alias)
	if !userSet && c.User != "" {
		user = c.User
	}
	if user == "" {
		user = currentUser()
	}
	if !portSet && c.Port != "" {
		if n, err := strconv.Atoi(c.Port); err == nil && n > 0 && n < 65536 {
			port = n
		}
	}
	host := alias
	if c.HostName != "" {
		host = expandTokens(c.HostName, alias, user)
	}
	h := sshHop{alias: alias, addr: net.JoinHostPort(host, strconv.Itoa(port)), user: user}
	for _, id := range c.IdentityFiles {
		h.identities = append(h.identities, expandTokens(id, host, user))
	}
	return h, c.ProxyJump
}

// parseJump parses one ProxyJump entry: [user@]host[:port].
func parseJump(s string) (alias, user string, port int, portSet bool, err error) {
	port = 22
	if at := strings.LastIndex(s, "@"); at >= 0 {
		user, s = s[:at], s[at+1:]
	}
	if strings.HasPrefix(s, "[") {
		end := strings.Index(s, "]")
		if end < 0 {
			return "", "", 0, false, fmt.Errorf("ProxyJump %q: bad IPv6 host", s)
		}
		alias, s = s[1:end], strings.TrimPrefix(s[end+1:], ":")
	} else if i := strings.LastIndex(s, ":"); i >= 0 {
		alias, s = s[:i], s[i+1:]
	} else {
		alias, s = s, ""
	}
	if s != "" {
		n, perr := strconv.Atoi(s)
		if perr != nil || n <= 0 || n >= 65536 {
			return "", "", 0, false, fmt.Errorf("ProxyJump: bad port %q", s)
		}
		port, portSet = n, true
	}
	if alias == "" {
		return "", "", 0, false, fmt.Errorf("ProxyJump: empty host")
	}
	return alias, user, port, portSet, nil
}

// sshRoute resolves the target and its ProxyJump chain into hops, first hop
// first. As in OpenSSH, a jump host's own ProxyJump is ignored (only the
// destination's chain counts), which also rules out loops.
func sshRoute(t *RemoteTarget) ([]sshHop, error) {
	dest, jump := resolveHop(t.Host, t.User, t.UserSet, t.Port, t.PortSet)
	var hops []sshHop
	if jump != "" && !strings.EqualFold(jump, "none") {
		for _, j := range strings.Split(jump, ",") {
			alias, user, port, portSet, err := parseJump(strings.TrimSpace(j))
			if err != nil {
				return nil, err
			}
			h, _ := resolveHop(alias, user, user != "", port, portSet)
			hops = append(hops, h)
		}
	}
	return append(hops, dest), nil
}

// isRemoteArg tells a remote target from a local path in commands that
// accept both (compare): existing local files always win, and a remote needs
// "@" or an absolute/home path after the colon (C:\\x is not remote).
func isRemoteArg(arg string) bool {
	if _, err := os.Stat(arg); err == nil {
		return false
	}
	t, err := ParseRemoteTarget(arg, "", 22)
	if err != nil {
		return false
	}
	return t.UserSet || strings.HasPrefix(t.Path, "/") || strings.HasPrefix(t.Path, "~")
}

// loadEnvArgs loads local files and fetches remote targets (in parallel).
// remote reports whether the error came from SSH.
func loadEnvArgs(args []string, timeout time.Duration, insecure bool) (files []*EnvFile, remote bool, err error) {
	files = make([]*EnvFile, len(args))
	errs := make([]error, len(args))
	isRemote := make([]bool, len(args))
	done := make(chan int)
	pending := 0
	for i, arg := range args {
		if isRemoteArg(arg) {
			isRemote[i] = true
			pending++
			go func() {
				files[i], errs[i] = FetchRemoteEnv(arg, timeout, insecure)
				done <- i
			}()
			continue
		}
		files[i], errs[i] = LoadEnv(arg, arg)
	}
	for ; pending > 0; pending-- {
		<-done
	}
	for i, e := range errs {
		if e != nil {
			if isRemote[i] {
				return nil, true, fmt.Errorf("remote %s: %w", args[i], e)
			}
			return nil, false, e
		}
	}
	return files, false, nil
}

func currentUser() string {
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return os.Getenv("USER")
}

// FetchRemoteEnv reads an env file over SSH and parses it.
// Read-only: only runs `cat` on the remote path.
func FetchRemoteEnv(target string, timeout time.Duration, insecure bool) (*EnvFile, error) {
	t, err := ParseRemoteTarget(target, "", 22)
	if err != nil {
		return nil, err
	}
	client, err := sshClient(t, timeout, insecure)
	if err != nil {
		return nil, err
	}
	defer client.Close()

	sess, err := client.NewSession()
	if err != nil {
		return nil, err
	}
	defer sess.Close()

	cmd := "cat " + shellQuote(t.Path)
	var out []byte
	var runErr error
	done := make(chan struct{})
	go func() {
		out, runErr = sess.CombinedOutput(cmd)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
		sess.Close()
		return nil, fmt.Errorf("command timed out after %v", timeout)
	}
	if runErr != nil {
		return nil, fmt.Errorf("remote: %v: %s", runErr, strings.TrimSpace(string(out)))
	}
	f := ParseEnv(string(out))
	f.Name = target
	f.Path = target
	f.Remote = true
	return f, nil
}

// sshClient connects to the target, through its ProxyJump hosts if any,
// using keys from ~/.ssh (IdentityFile first) and ssh-agent.
func sshClient(t *RemoteTarget, timeout time.Duration, insecure bool) (*ssh.Client, error) {
	hops, err := sshRoute(t)
	if err != nil {
		return nil, err
	}
	var agentSigners func() ([]ssh.Signer, error)
	if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" {
		if conn, err := net.Dial("unix", sock); err == nil {
			defer conn.Close() // needed until every hop has authenticated
			agentSigners = agent.NewClient(conn).Signers
		}
	}
	var client *ssh.Client
	for i, h := range hops {
		keys, locked := loadKeySigners(h.identities)
		var auths []ssh.AuthMethod
		if len(keys) > 0 {
			auths = append(auths, ssh.PublicKeys(keys...))
		}
		if agentSigners != nil {
			auths = append(auths, ssh.PublicKeysCallback(agentSigners))
		}
		if len(auths) == 0 {
			if client != nil {
				client.Close()
			}
			msg := "no SSH auth method available (looked in ~/.ssh/id_* and ssh-agent)"
			if len(locked) > 0 {
				msg += "; " + strings.Join(locked, ", ") + " need a passphrase: load them with ssh-add"
			}
			return nil, errors.New(msg)
		}
		cb, err := hostKeyCallback(h.alias, insecure)
		if err != nil {
			return nil, err
		}
		cfg := &ssh.ClientConfig{User: h.user, Auth: auths, HostKeyCallback: cb, Timeout: timeout}
		next, err := dialHop(client, h.addr, cfg, timeout)
		if err != nil {
			if client != nil {
				client.Close()
			}
			where := h.addr
			if i < len(hops)-1 {
				where = "jump host " + h.addr
			}
			if strings.Contains(err.Error(), "unable to authenticate") {
				hint := "check the user name and that your key is in the server's authorized_keys"
				if len(locked) > 0 {
					hint = strings.Join(locked, ", ") + " need a passphrase: load them with ssh-add"
				}
				return nil, fmt.Errorf("ssh dial %s: %w (%s)", where, err, hint)
			}
			return nil, fmt.Errorf("ssh dial %s: %w", where, err)
		}
		client = next
	}
	return client, nil
}

// dialHop opens an SSH connection to addr, directly or tunnelled through via.
// The tunnelled client closes its jump connection when it is closed.
func dialHop(via *ssh.Client, addr string, cfg *ssh.ClientConfig, timeout time.Duration) (*ssh.Client, error) {
	if via == nil {
		return ssh.Dial("tcp", addr, cfg)
	}
	conn, err := via.Dial("tcp", addr)
	if err != nil {
		return nil, err
	}
	conn.SetDeadline(time.Now().Add(timeout))
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		conn.Close()
		return nil, err
	}
	conn.SetDeadline(time.Time{})
	client := ssh.NewClient(c, chans, reqs)
	go func() {
		client.Wait()
		via.Close()
	}()
	return client, nil
}

// hostKeyCallback verifies against ~/.ssh/known_hosts by default.
// --insecure-ssh opts out explicitly.
func hostKeyCallback(_ string, insecure bool) (ssh.HostKeyCallback, error) {
	if insecure {
		return ssh.InsecureIgnoreHostKey(), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	khPath := filepath.Join(home, ".ssh", "known_hosts")
	if _, err := os.Stat(khPath); os.IsNotExist(err) {
		if err := os.MkdirAll(filepath.Dir(khPath), 0o700); err != nil {
			return nil, err
		}
		f, err := os.Create(khPath)
		if err != nil {
			return nil, err
		}
		f.Close()
	}
	cb, err := knownhosts.New(khPath)
	if err != nil {
		return nil, err
	}
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		err := cb(hostname, remote, key)
		var ke *knownhosts.KeyError
		switch {
		case err == nil:
			return nil
		case errors.As(err, &ke) && len(ke.Want) > 0:
			// a known host presented a different key: never suggest trusting it
			return fmt.Errorf("WARNING: host key for %s has CHANGED. This can mean someone is intercepting the "+
				"connection, or the server was reinstalled. Verify the new key with the server's owner; if it is "+
				"legitimate, remove the old one with: ssh-keygen -R %s", hostname, knownHostsName(hostname))
		default:
			h, p, _ := net.SplitHostPort(hostname)
			scan := "ssh-keyscan -H " + h
			if p != "" && p != "22" {
				scan = "ssh-keyscan -p " + p + " -H " + h
			}
			return fmt.Errorf("%v (fix: verify the fingerprint, then: %s >> ~/.ssh/known_hosts)", err, scan)
		}
	}, nil
}

// knownHostsName is how known_hosts names host:port ("[h]:p" unless port 22).
func knownHostsName(hostport string) string {
	h, p, err := net.SplitHostPort(hostport)
	if err != nil || p == "22" {
		return h
	}
	return "[" + h + "]:" + p
}

// loadKeySigners reads IdentityFile keys from ~/.ssh/config first, then the
// default keys. Passphrase-protected keys can't be used directly (use
// ssh-agent); their names are returned so errors can say so.
func loadKeySigners(identities []string) (signers []ssh.Signer, locked []string) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, nil
	}
	paths := append([]string{}, identities...)
	for _, name := range []string{"id_ed25519", "id_rsa", "id_ecdsa", "id_dsa"} {
		paths = append(paths, filepath.Join(home, ".ssh", name))
	}
	seen := map[string]bool{}
	for _, p := range paths {
		if seen[p] {
			continue
		}
		seen[p] = true
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		s, err := ssh.ParsePrivateKey(data)
		var pm *ssh.PassphraseMissingError
		switch {
		case errors.As(err, &pm):
			locked = append(locked, filepath.ToSlash(strings.Replace(p, home, "~", 1)))
		case err == nil:
			signers = append(signers, s)
		}
	}
	return signers, locked
}

// shellQuote single-quotes a string for remote shell use.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}
