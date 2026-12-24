package main

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// Fuzz targets: none of these may panic on arbitrary input, and each keeps
// a basic invariant. Run one with: go test -fuzz=FuzzParseEnv -fuzztime=30s

func FuzzParseEnv(f *testing.F) {
	for _, s := range []string{"A=1\n", "export B='x' # c\n", "C=\"a#b\"#z\n", "=\n#\n", "D=http://h/#f\n"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		e := ParseEnv(s)
		if len(e.Order) != len(e.Vars) {
			t.Fatalf("Order (%d) and Vars (%d) disagree", len(e.Order), len(e.Vars))
		}
		for _, k := range e.Order {
			if k == "" {
				t.Fatal("empty key")
			}
		}
		_ = requiredFromComments(s)
		_ = ScanSecrets(e)
	})
}

func FuzzSplitValue(f *testing.F) {
	for _, s := range []string{`"a" # b`, `'x'#y`, `v # c`, `"unterminated`, `#`, `a#b`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		v, c := splitValue(s)
		if len(v) > len(s) || len(c) > len(s) {
			t.Fatalf("output longer than input: %q -> %q, %q", s, v, c)
		}
	})
}

func FuzzParseRemoteTarget(f *testing.F) {
	for _, s := range []string{"u@h:/p", "h:22:/p", "@:", "u@h:99999:/p", "::::"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		r, err := ParseRemoteTarget(s, "me", 22)
		if err == nil && (r.Host == "" || r.Path == "" || r.User == "" || r.Port < 1 || r.Port > 65535) {
			t.Fatalf("accepted invalid target %q -> %+v", s, r)
		}
	})
}

func FuzzDecoder(f *testing.F) {
	f.Add("DATABASE_URL", int64(50), 3)
	f.Add("8080 é 日本", int64(200), 0)
	f.Fuzz(func(t *testing.T, s string, ms int64, line int) {
		if !utf8.ValidString(s) || line < 0 || line > 1000 {
			return
		}
		d := &decoder{active: true, local: time.Duration(ms%2000) * time.Millisecond, line: line}
		out := d.text(s)
		if utf8.RuneCountInString(out) != utf8.RuneCountInString(s) {
			t.Fatalf("decode changed the length: %q -> %q", s, out)
		}
	})
}

func FuzzWrap(f *testing.F) {
	f.Add("Run envman tui from your project root, or point --example at it.", 20)
	f.Add("x", 4)
	f.Fuzz(func(t *testing.T, s string, w int) {
		if w < 4 || w > 300 || !utf8.ValidString(s) || strings.ContainsAny(s, "\x1b\t\r") {
			return
		}
		for _, l := range wrap(s, w) {
			if ansi.StringWidth(l) > w {
				t.Fatalf("line wider than %d: %q", w, l)
			}
		}
	})
}
