package main

// compose --check: which variables does docker-compose.yml need from the
// environment, and are they set in .env and documented in .env.example?
//
// A compose file needs a variable when it
//   - passes it through from the host: `environment: [KEY]` or `KEY:` with no value
//   - interpolates it anywhere: ${KEY}, $KEY, ${KEY:?error}
// ${KEY:-default} and ${KEY-default} have a fallback, so they are optional:
// never missing, and they don't have to be documented. $$ is a literal dollar.
// Docker Compose reads .env in the project directory for both, which is
// why .env is what gets checked.

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// composeNeed is one place where the compose file needs a variable.
type composeNeed struct {
	Var        string
	Where      string // "web: environment.PORT", "web: image" ...
	Line       int
	HasDefault bool
}

var reInterp = regexp.MustCompile(`\$\$|\$\{([A-Za-z_][A-Za-z0-9_]*)(:?[-?+][^}]*)?\}|\$([A-Za-z_][A-Za-z0-9_]*)`)

// interpolations returns the variables a compose value interpolates.
func interpolations(s string) (vars []string, hasDefault []bool) {
	for _, m := range reInterp.FindAllStringSubmatch(s, -1) {
		switch {
		case m[0] == "$$":
			continue
		case m[1] != "":
			mod := strings.TrimPrefix(m[2], ":")
			vars = append(vars, m[1])
			hasDefault = append(hasDefault, strings.HasPrefix(mod, "-") || strings.HasPrefix(mod, "+"))
		default:
			vars = append(vars, m[3])
			hasDefault = append(hasDefault, false)
		}
	}
	return vars, hasDefault
}

// composeNeeds lists every variable the compose file at path needs.
func composeNeeds(path string) ([]composeNeed, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	var out []composeNeed
	var walk func(n *yaml.Node, trail []string)
	walk = func(n *yaml.Node, trail []string) {
		switch n.Kind {
		case yaml.DocumentNode, yaml.SequenceNode:
			for _, c := range n.Content {
				walk(c, trail)
			}
		case yaml.MappingNode:
			for i := 0; i+1 < len(n.Content); i += 2 {
				k, v := n.Content[i], n.Content[i+1]
				t := append(append([]string{}, trail...), k.Value)
				if isEnvSection(trail) && v.Kind == yaml.ScalarNode && v.Value == "" && v.Tag != "!!str" {
					out = append(out, composeNeed{Var: k.Value, Where: where(t), Line: k.Line})
				}
				walk(v, t)
			}
		case yaml.ScalarNode:
			if isEnvSection(trail) && !strings.Contains(n.Value, "=") && n.Value != "" {
				// list form `- KEY`: passthrough
				out = append(out, composeNeed{Var: n.Value, Where: where(append(trail, n.Value)), Line: n.Line})
				return
			}
			vars, defs := interpolations(n.Value)
			for i, v := range vars {
				out = append(out, composeNeed{Var: v, Where: where(trail), Line: n.Line, HasDefault: defs[i]})
			}
		}
	}
	walk(&doc, nil)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Var != out[j].Var {
			return out[i].Var < out[j].Var
		}
		return out[i].Line < out[j].Line
	})
	return out, nil
}

// isEnvSection reports whether trail is services.<name>.environment.
func isEnvSection(trail []string) bool {
	return len(trail) == 3 && trail[0] == "services" && trail[2] == "environment"
}

// where renders a YAML trail like "web: environment.PORT".
func where(trail []string) string {
	if len(trail) >= 2 && trail[0] == "services" {
		return trail[1] + ": " + strings.Join(trail[2:], ".")
	}
	return strings.Join(trail, ".")
}

// composeIssue is one variable the compose file needs that isn't in order.
type composeIssue struct {
	Var    string
	Status string // MISSING | EMPTY | UNDOCUMENTED
	Where  []string
	Line   int
}

// checkCompose compares the needs against env (may be nil: nothing set) and
// example (may be nil: skip the documentation check).
func checkCompose(needs []composeNeed, env, example *EnvFile) []composeIssue {
	type agg struct {
		where      []string
		line       int
		hasDefault bool // every use has a fallback
	}
	byVar := map[string]*agg{}
	var order []string
	for _, n := range needs {
		a, ok := byVar[n.Var]
		if !ok {
			a = &agg{line: n.Line, hasDefault: true}
			byVar[n.Var] = a
			order = append(order, n.Var)
		}
		a.where = append(a.where, n.Where)
		a.hasDefault = a.hasDefault && n.HasDefault
	}
	var out []composeIssue
	for _, v := range order {
		a := byVar[v]
		var val string
		var set bool
		if env != nil {
			val, set = env.Vars[v]
		}
		switch {
		case !set && !a.hasDefault:
			out = append(out, composeIssue{v, "MISSING", a.where, a.line})
		case set && strings.TrimSpace(val) == "" && !a.hasDefault:
			out = append(out, composeIssue{v, "EMPTY", a.where, a.line})
		}
		if example != nil && !a.hasDefault { // a variable with a fallback is optional
			if _, documented := example.Vars[v]; !documented {
				out = append(out, composeIssue{v, "UNDOCUMENTED", a.where, a.line})
			}
		}
	}
	rank := map[string]int{"MISSING": 0, "EMPTY": 1, "UNDOCUMENTED": 2}
	sort.SliceStable(out, func(i, j int) bool { return rank[out[i].Status] < rank[out[j].Status] })
	return out
}

func renderComposeIssues(w io.Writer, issues []composeIssue, envName, exampleName string) {
	fmt.Fprintln(w)
	if len(issues) == 0 {
		fmt.Fprintf(w, "OK: every variable the compose file needs is set in %s", envName)
		if exampleName != "" {
			fmt.Fprintf(w, " and documented in %s", exampleName)
		}
		fmt.Fprintln(w)
		return
	}
	for _, iss := range issues {
		var why string
		switch iss.Status {
		case "MISSING":
			why = "not set in " + envName
		case "EMPTY":
			why = "empty in " + envName
		default:
			why = "not in " + exampleName
		}
		fmt.Fprintf(w, "%-13s %s  (%s; used in %s)\n", iss.Status+":", iss.Var, why, strings.Join(iss.Where, ", "))
	}
}
