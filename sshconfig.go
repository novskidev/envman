package main

// A small reader for OpenSSH client config (~/.ssh/config), so that
// `envman check --remote myvps:/srv/app/.env` works the same way `ssh myvps`
// does. It supports the options that decide where and how to connect:
// Host (with *, ?, ! patterns), HostName, User, Port, IdentityFile,
// ProxyJump and Include. Match blocks are skipped, and options envman doesn't
// use are ignored. Host-key checking stays on regardless of
// StrictHostKeyChecking; use --insecure-ssh to turn it off explicitly.

import (
	"bufio"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// sshHostConfig is what ~/.ssh/config says about one host alias.
type sshHostConfig struct {
	HostName      string
	User          string
	Port          string
	IdentityFiles []string
	ProxyJump     string
}

// maxIncludeDepth stops Include loops (OpenSSH uses 16 as well).
const maxIncludeDepth = 16

// loadSSHConfig reads ~/.ssh/config for host. A missing file is not an error.
func loadSSHConfig(host string) sshHostConfig {
	var c sshHostConfig
	home, err := os.UserHomeDir()
	if err != nil {
		return c
	}
	p := filepath.Join(home, ".ssh", "config")
	if f, err := os.Open(p); err == nil {
		defer f.Close()
		readSSHConfig(f, host, filepath.Join(home, ".ssh"), &c, 0)
	}
	return c
}

// readSSHConfig applies the blocks of r that match host to c. As in OpenSSH,
// the first value found for an option wins; IdentityFile accumulates.
func readSSHConfig(r io.Reader, host, sshDir string, c *sshHostConfig, depth int) {
	active := true // options before the first Host line apply to every host
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		key, args := splitConfigLine(sc.Text())
		if key == "" {
			continue
		}
		switch key {
		case "host":
			active = hostMatches(host, args)
			continue
		case "match":
			active = false // Match criteria aren't evaluated; skip the block
			continue
		case "include":
			if !active || depth >= maxIncludeDepth {
				continue
			}
			for _, pat := range args {
				pat = expandHome(pat)
				if !filepath.IsAbs(pat) {
					pat = filepath.Join(sshDir, pat)
				}
				matches, _ := filepath.Glob(pat)
				for _, m := range matches {
					if f, err := os.Open(m); err == nil {
						readSSHConfig(f, host, sshDir, c, depth+1)
						f.Close()
					}
				}
			}
			continue
		}
		if !active || len(args) == 0 {
			continue
		}
		v := args[0]
		switch key {
		case "hostname":
			setOnce(&c.HostName, v)
		case "user":
			setOnce(&c.User, v)
		case "port":
			setOnce(&c.Port, v)
		case "proxyjump":
			setOnce(&c.ProxyJump, v)
		case "identityfile":
			c.IdentityFiles = append(c.IdentityFiles, v)
		}
	}
}

func setOnce(dst *string, v string) {
	if *dst == "" {
		*dst = v
	}
}

// splitConfigLine returns the lower-cased keyword and its arguments.
// Accepts "Key value", "Key=value" and double-quoted arguments.
func splitConfigLine(line string) (string, []string) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", nil
	}
	i := strings.IndexAny(line, " \t=")
	if i < 0 {
		return strings.ToLower(line), nil
	}
	key := strings.ToLower(line[:i])
	rest := strings.TrimLeft(line[i:], " \t")
	rest = strings.TrimLeft(strings.TrimPrefix(rest, "="), " \t")
	var args []string
	for rest != "" {
		if rest[0] == '"' {
			end := strings.IndexByte(rest[1:], '"')
			if end < 0 {
				args = append(args, rest[1:])
				break
			}
			args = append(args, rest[1:end+1])
			rest = strings.TrimLeft(rest[end+2:], " \t")
			continue
		}
		j := strings.IndexAny(rest, " \t")
		if j < 0 {
			args = append(args, rest)
			break
		}
		args = append(args, rest[:j])
		rest = strings.TrimLeft(rest[j:], " \t")
	}
	return key, args
}

// hostMatches implements Host pattern lists: any positive match and no
// negated (!pattern) match.
func hostMatches(host string, patterns []string) bool {
	matched := false
	for _, p := range patterns {
		neg := strings.HasPrefix(p, "!")
		p = strings.TrimPrefix(p, "!")
		ok, err := path.Match(strings.ToLower(p), strings.ToLower(host))
		if err != nil || !ok {
			continue
		}
		if neg {
			return false
		}
		matched = true
	}
	return matched
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	return p
}

// expandTokens replaces the OpenSSH tokens envman supports: %% %d %h %u %r.
func expandTokens(s, host, remoteUser string) string {
	if !strings.Contains(s, "%") {
		return expandHome(s)
	}
	home, _ := os.UserHomeDir()
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '%' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case '%':
			b.WriteByte('%')
		case 'd':
			b.WriteString(home)
		case 'h':
			b.WriteString(host)
		case 'u':
			b.WriteString(currentUser())
		case 'r':
			b.WriteString(remoteUser)
		default:
			b.WriteByte('%')
			b.WriteByte(s[i])
		}
	}
	return expandHome(b.String())
}
