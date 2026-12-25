package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// setEnvValue sets key=value in the env file at path and keeps everything
// else as it was: comments, blank lines, order, `export`, inline comments,
// and CRLF line endings. If the key appears more than once, the last line is
// changed (that's the one ParseEnv uses). A missing key is appended, and a
// missing file is created with mode 0600. The file is replaced atomically.
func setEnvValue(path, key, value string) error {
	encoded, err := encodeEnvValue(value)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	mode := os.FileMode(0o600)
	switch {
	case err == nil:
		if st, serr := os.Stat(path); serr == nil {
			mode = st.Mode().Perm()
		}
	case errors.Is(err, os.ErrNotExist):
		data = nil
	default:
		return err
	}

	content := string(data)
	eol := "\n"
	if strings.Contains(content, "\r\n") {
		eol = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	target := -1
	for i, l := range lines {
		if keyOfLine(l) == key {
			target = i
		}
	}
	if target >= 0 {
		lines[target] = rewriteEnvLine(lines[target], key, encoded)
	} else {
		if n := len(lines); n > 0 && lines[n-1] == "" {
			lines = lines[:n-1] // drop the empty piece after the final newline
		}
		lines = append(lines, key+"="+encoded, "")
	}
	out := strings.Join(lines, "\n")
	if eol != "\n" {
		out = strings.ReplaceAll(out, "\n", eol)
	}
	return writeFileAtomic(path, []byte(out), mode)
}

// rewriteEnvLine replaces the value on one KEY=... line, keeping leading
// whitespace, `export` and an inline comment.
func rewriteEnvLine(line, key, encoded string) string {
	indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
	rest := strings.TrimLeft(line, " \t")
	prefix := ""
	if strings.HasPrefix(rest, "export ") {
		prefix = "export "
	}
	eq := strings.Index(rest, "=")
	_, comment := splitValue(rest[eq+1:])
	out := indent + prefix + key + "=" + encoded
	if comment != "" {
		out += " # " + comment
	}
	return out
}

// encodeEnvValue writes a value so ParseEnv reads back exactly the same
// string. Plain values stay bare; values with spaces, '#' or quotes at the
// edges get quoted with a quote character they don't contain.
func encodeEnvValue(v string) (string, error) {
	if strings.ContainsAny(v, "\r\n") {
		return "", fmt.Errorf("value can't contain a line break")
	}
	needsQuote := v != strings.TrimSpace(v) || strings.Contains(v, "#") ||
		strings.HasPrefix(v, `"`) || strings.HasPrefix(v, "'")
	if !needsQuote {
		return v, nil
	}
	switch {
	case !strings.Contains(v, `"`):
		return `"` + v + `"`, nil
	case !strings.Contains(v, "'"):
		return "'" + v + "'", nil
	}
	return "", fmt.Errorf("value can't contain both ' and \" together with spaces or #")
}

// writeFileAtomic writes to a temp file next to path, then renames it over
// path, so a crash never leaves a half-written .env behind.
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".envman-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // no-op after a successful rename
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(mode); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
