package main

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
)

// Status is a variable verdict.
type Status int

const (
	StatusOK Status = iota
	StatusMissing
	StatusEmpty
	StatusExtra
)

func (s Status) String() string {
	switch s {
	case StatusOK:
		return "OK"
	case StatusMissing:
		return "MISSING"
	case StatusEmpty:
		return "EMPTY"
	case StatusExtra:
		return "EXTRA"
	}
	return "?"
}

// MarshalJSON encodes a Status as its name ("MISSING"), not its number.
func (s Status) MarshalJSON() ([]byte, error) {
	return json.Marshal(s.String())
}

// UnmarshalJSON accepts the name form written by MarshalJSON.
func (s *Status) UnmarshalJSON(b []byte) error {
	var name string
	if err := json.Unmarshal(b, &name); err != nil {
		return err
	}
	for _, c := range []Status{StatusOK, StatusMissing, StatusEmpty, StatusExtra} {
		if c.String() == name {
			*s = c
			return nil
		}
	}
	return fmt.Errorf("unknown status %q", name)
}

// Issue is one variable's verdict when comparing reference vs actual.
type Issue struct {
	Key    string `json:"key"`
	Status Status `json:"status"`
}

// Diff compares reference (.env.example) against actual (.env).
// Issues are ordered by severity then key.
func Diff(ref, actual *EnvFile) []Issue {
	var issues []Issue
	for _, key := range actual.Order {
		if _, inRef := ref.Vars[key]; !inRef {
			issues = append(issues, Issue{key, StatusExtra})
		}
	}
	for _, key := range ref.Order {
		v, inActual := actual.Vars[key]
		switch {
		case !inActual:
			issues = append(issues, Issue{key, StatusMissing})
		case strings.TrimSpace(v) == "":
			issues = append(issues, Issue{key, StatusEmpty})
		}
	}
	sort.Slice(issues, func(i, j int) bool {
		if issues[i].Status != issues[j].Status {
			return issues[i].Status < issues[j].Status
		}
		return issues[i].Key < issues[j].Key
	})
	return issues
}

// filterOut returns issues without the given status.
func filterOut(issues []Issue, s Status) []Issue {
	out := make([]Issue, 0, len(issues))
	for _, i := range issues {
		if i.Status != s {
			out = append(out, i)
		}
	}
	return out
}

// RenderIssues prints one line per issue plus a summary line.
func RenderIssues(w io.Writer, ref, actual *EnvFile, issues []Issue, ci bool) {
	if !ci {
		fmt.Fprintf(w, "ref:     %s (%d vars)\n", ref.Name, len(ref.Vars))
		fmt.Fprintf(w, "compare: %s (%d vars)\n\n", actual.Name, len(actual.Vars))
	}
	counts := map[Status]int{}
	for _, iss := range issues {
		counts[iss.Status]++
		fmt.Fprintf(w, "%-8s %s\n", iss.Status.String()+":", iss.Key)
	}
	ok := 0
	for _, k := range ref.Order {
		if v, exists := actual.Vars[k]; exists && strings.TrimSpace(v) != "" {
			ok++
		}
	}
	fmt.Fprintf(w, "OK: %d  MISSING: %d  EMPTY: %d  EXTRA: %d\n", ok, counts[StatusMissing], counts[StatusEmpty], counts[StatusExtra])
}

// compareResult is the presence matrix behind CompareTable.
type compareResult struct {
	Names    []string   // base name per file (column headers)
	Keys     []string   // sorted union of keys (rows)
	Cells    [][]string // Cells[key][file]: OK | MISSING | EMPTY
	KeyW     int        // width of the Variable column
	ColW     []int      // width per file column
	Problems int        // MISSING + EMPTY cells
}

// compareMatrix builds the presence matrix across env files.
func compareMatrix(files []*EnvFile) compareResult {
	keys := map[string]bool{}
	for _, f := range files {
		for _, k := range f.Order {
			keys[k] = true
		}
	}
	r := compareResult{KeyW: len("Variable")}
	for k := range keys {
		r.Keys = append(r.Keys, k)
		if len(k) > r.KeyW {
			r.KeyW = len(k)
		}
	}
	sort.Strings(r.Keys)
	r.Names = make([]string, len(files))
	r.ColW = make([]int, len(files))
	seen := map[string]int{}
	for i, f := range files {
		r.Names[i] = columnName(f)
		seen[r.Names[i]]++
	}
	for i, f := range files {
		if seen[r.Names[i]] > 1 {
			r.Names[i] = f.Name // same short name twice: show the full one
		}
		r.ColW[i] = len(r.Names[i])
	}
	r.Cells = make([][]string, len(r.Keys))
	for j, k := range r.Keys {
		r.Cells[j] = make([]string, len(files))
		for i, f := range files {
			cell := "OK"
			if v, ok := f.Vars[k]; !ok {
				cell = "MISSING"
				r.Problems++
			} else if strings.TrimSpace(v) == "" {
				cell = "EMPTY"
				r.Problems++
			}
			r.Cells[j][i] = cell
			if len(cell) > r.ColW[i] {
				r.ColW[i] = len(cell)
			}
		}
	}
	return r
}

// columnName is a short column header: the file name, or host:name for a
// remote target.
func columnName(f *EnvFile) string {
	if f.Remote {
		if t, err := ParseRemoteTarget(f.Name, "", 22); err == nil {
			return t.Host + ":" + filepath.Base(t.Path)
		}
	}
	return filepath.Base(f.Name)
}

// CompareTable prints a presence matrix across env files and returns the
// number of problem cells (MISSING or EMPTY).
func CompareTable(w io.Writer, files []*EnvFile) int {
	r := compareMatrix(files)
	fmt.Fprintf(w, "%-*s", r.KeyW, "Variable")
	for i, n := range r.Names {
		fmt.Fprintf(w, "  %-*s", r.ColW[i], n)
	}
	fmt.Fprintln(w)
	for j, k := range r.Keys {
		fmt.Fprintf(w, "%-*s", r.KeyW, k)
		for i := range files {
			fmt.Fprintf(w, "  %-*s", r.ColW[i], r.Cells[j][i])
		}
		fmt.Fprintln(w)
	}
	return r.Problems
}
