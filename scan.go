package main

import (
	"fmt"
	"io"
	"regexp"
	"strings"
)

// Secret heuristics: value patterns that look like real secrets.
// Conservative — flags only high-confidence shapes.
var secretPatterns = []struct {
	name string
	re   *regexp.Regexp
}{
	{"AWS access key", regexp.MustCompile(`AKIA[0-9A-Z]{16}`)},
	{"GitHub PAT", regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{36,}`)},
	{"Slack token", regexp.MustCompile(`xox[baprs]-[A-Za-z0-9-]{10,}`)},
	{"Stripe secret", regexp.MustCompile(`sk_live_[0-9a-zA-Z]{16,}`)},
	{"JWT (HS256)", regexp.MustCompile(`eyJhbGciOi[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`)},
	{"Generic long base64 token", regexp.MustCompile(`[A-Za-z0-9+/]{40,}={0,2}`)},
}

// keyLooksSecret is a name-based heuristic. The key is split into
// underscore-separated words: SECRET/PASSWORD/PASSWD/PWD anywhere, or
// KEY/TOKEN/APIKEY as the last word (API_KEY, GITHUB_TOKEN). Whole words only,
// so MAX_TOKENS_PER_REQUEST, TOKEN_BUCKET_SIZE, KEYBOARD_LAYOUT and
// AWS_ACCESS_KEY_ID are not flagged.
func keyLooksSecret(key string) bool {
	words := strings.FieldsFunc(strings.ToUpper(key), func(r rune) bool {
		return r == '_' || r == '-' || r == '.'
	})
	if len(words) == 0 {
		return false
	}
	for _, w := range words {
		switch w {
		case "SECRET", "PASSWORD", "PASSWD", "PWD":
			return true
		}
	}
	switch words[len(words)-1] {
	case "KEY", "TOKEN", "APIKEY":
		return true
	}
	return false
}

// placeholderWords mark a value as a placeholder, not a real secret.
var placeholderWords = []string{
	"your", "example", "placeholder", "dummy", "sample", "changeme",
	"change_me", "change-me", "replace", "todo", "fixme", "redacted",
}

// valueLooksPlaceholder reports whether a value is obviously not a real
// secret: <angle>, ${REF}, xxx / *** / 000, or contains a placeholder word.
func valueLooksPlaceholder(val string) bool {
	v := strings.ToLower(strings.TrimSpace(val))
	if v == "" {
		return true
	}
	if strings.HasPrefix(v, "<") && strings.HasSuffix(v, ">") {
		return true
	}
	if strings.HasPrefix(v, "${") || strings.HasPrefix(v, "{{") {
		return true
	}
	if strings.Count(v, v[:1]) == len(v) { // xxx, ***, 000
		return true
	}
	for _, w := range placeholderWords {
		if strings.Contains(v, w) {
			return true
		}
	}
	switch v {
	case "secret", "password", "pass", "token", "key", "test", "none", "null", "changeit":
		return true
	}
	return false
}

// redact hides most of a value so findings never print a full secret.
func redact(val string) string {
	switch {
	case len(val) > 12:
		return val[:6] + "…" + val[len(val)-4:]
	case len(val) > 4:
		return val[:2] + "…"
	default:
		return "…"
	}
}

// SecretFinding is one suspected real secret in a file.
type SecretFinding struct {
	Key   string
	Line  string // raw line (value redacted in output)
	Probe string // which heuristic matched
}

// ScanSecrets inspects an env file for values that look like real secrets
// (useful for .env.example, which should only hold placeholders).
func ScanSecrets(f *EnvFile) []SecretFinding {
	var out []SecretFinding
	for _, key := range f.Order {
		val := f.Vars[key]
		if val == "" {
			continue
		}
		redacted := redact(val)
		// high-confidence value shapes first, regardless of key name
		matched := false
		for _, p := range secretPatterns {
			if p.re.MatchString(val) {
				out = append(out, SecretFinding{key, redacted, p.name})
				matched = true
				break
			}
		}
		if !matched && keyLooksSecret(key) && !valueLooksPlaceholder(val) {
			out = append(out, SecretFinding{key, redacted, "key-name heuristic"})
		}
	}
	return out
}

func renderScan(w io.Writer, f *EnvFile, findings []SecretFinding) {
	if len(findings) == 0 {
		fmt.Fprintf(w, "OK: no secret-looking values in %s\n", f.Name)
		return
	}
	fmt.Fprintf(w, "Found %d possible real secret(s) in %s (should be placeholders):\n", len(findings), f.Name)
	for _, fd := range findings {
		fmt.Fprintf(w, "  %s = %s   [%s]\n", fd.Key, fd.Line, fd.Probe)
	}
}
