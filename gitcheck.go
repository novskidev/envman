package main

import (
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// Real env files (.env, .env.local, .env.production …) hold secrets and must
// never be committed. scan checks the files in the current directory against
// git: tracked is an error, not ignored is a warning. Template files
// (.env.example, .env.sample, .env.template, .env.dist) are meant to be
// committed and are skipped. Without git, or outside a repository, nothing
// is checked.

type gitEnvFinding struct {
	File    string
	Tracked bool // false: untracked but not in .gitignore
}

var templateSuffixes = []string{".example", ".sample", ".template", ".dist", ".defaults"}

func isTemplateEnv(name string) bool {
	for _, s := range templateSuffixes {
		if strings.HasSuffix(name, s) {
			return true
		}
	}
	return false
}

// gitRun is swapped in tests.
var gitRun = func(args ...string) error {
	cmd := exec.Command("git", args...)
	return cmd.Run()
}

func gitEnvCheck() []gitEnvFinding {
	if gitRun("rev-parse", "--is-inside-work-tree") != nil {
		return nil // no git, or not a repository
	}
	var out []gitEnvFinding
	for _, f := range discoverEnvFiles(".") {
		name := filepath.Base(f)
		if isTemplateEnv(name) {
			continue
		}
		switch {
		case gitRun("ls-files", "--error-unmatch", "--", name) == nil:
			out = append(out, gitEnvFinding{name, true})
		case gitRun("check-ignore", "-q", "--", name) != nil:
			out = append(out, gitEnvFinding{name, false})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].File < out[j].File })
	return out
}

func renderGitFindings(w io.Writer, findings []gitEnvFinding) {
	for _, f := range findings {
		if f.Tracked {
			fmt.Fprintf(w, "COMMITTED: %s is tracked by git, so its secrets are in the repository history.\n", f.File)
			fmt.Fprintf(w, "           Fix: git rm --cached %s && echo %s >> .gitignore, then rotate its secrets.\n", f.File, f.File)
			annotate(w, "error", f.File, "envman scan", f.File+" is committed to git; remove it and rotate its secrets")
		} else {
			fmt.Fprintf(w, "WARNING:   %s is not in .gitignore, so it could be committed by accident.\n", f.File)
			annotate(w, "warning", f.File, "envman scan", f.File+" is not in .gitignore")
		}
	}
}
