package main

import (
	"bufio"
	"os"
	"strings"
)

// EnvFile is a parsed .env file.
type EnvFile struct {
	Name   string // display name (path or remote target)
	Path   string
	Vars   map[string]string // key -> value ("" means empty)
	Order  []string          // insertion order, for stable output
	Remote bool              // fetched over SSH (Name is the target)
}

// ParseEnv parses .env content. Comments and blank lines are skipped,
// "export " prefixes are stripped, surrounding quotes are removed,
// and duplicate keys keep the last value.
func ParseEnv(content string) *EnvFile {
	f := &EnvFile{Vars: make(map[string]string)}
	sc := bufio.NewScanner(strings.NewReader(content))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		eq := strings.Index(line, "=")
		if eq < 0 {
			continue // malformed line, skip
		}
		key := strings.TrimSpace(line[:eq])
		if key == "" {
			continue
		}
		val, _ := splitValue(line[eq+1:])
		if _, seen := f.Vars[key]; !seen {
			f.Order = append(f.Order, key)
		}
		f.Vars[key] = val
	}
	return f
}

// splitValue separates the raw right-hand side of KEY=... into the value and
// an inline comment. Quoted values end at the closing quote; anything after it
// is treated as comment. In unquoted values a '#' starts a comment only when
// preceded by whitespace, so URLs like http://host/#frag stay intact.
func splitValue(raw string) (val, comment string) {
	raw = strings.TrimSpace(raw)
	if len(raw) >= 2 && (raw[0] == '"' || raw[0] == '\'') {
		if end := strings.IndexByte(raw[1:], raw[0]); end >= 0 {
			val = raw[1 : end+1]
			rest := strings.TrimSpace(raw[end+2:])
			if strings.HasPrefix(rest, "#") {
				comment = strings.TrimSpace(rest[1:])
			}
			return val, comment
		}
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] == '#' && (i == 0 || raw[i-1] == ' ' || raw[i-1] == '\t') {
			return strings.TrimSpace(raw[:i]), strings.TrimSpace(raw[i+1:])
		}
	}
	return raw, ""
}

// LoadEnv reads a .env file from disk.
func LoadEnv(path, name string) (*EnvFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	f := ParseEnv(string(data))
	f.Path = path
	if name == "" {
		name = path
	}
	f.Name = name
	return f, nil
}
