// Data layer: what each tab shows, built from the files on disk.

package main

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// tuiOptions are the inputs of the interactive dashboard.
type tuiOptions struct {
	Example  string
	Env      string
	Config   string
	Compose  string
	Remote   string   // optional SSH target for the Check tab
	Compare  []string // files for the Compare tab; empty = discover .env*
	Timeout  time.Duration
	Insecure bool
	NoMotion bool // no skeleton shimmer or decode reveal
}

type tabID int

const (
	tabCheck tabID = iota
	tabCompare
	tabScan
	tabValidate
	tabCompose
	numTabs
)

var tabNames = [numTabs]string{"Check", "Compare", "Scan", "Validate", "Compose"}

type rowKind int

const (
	kindOK rowKind = iota
	kindInfo
	kindExtra
	kindEmpty
	kindMissing
	kindError
	kindSecret
)

var kindIcon = map[rowKind]string{
	kindOK: "✓", kindInfo: "◆", kindExtra: "+", kindEmpty: "○",
	kindMissing: "✗", kindError: "≠", kindSecret: "!",
}

// field is one labelled value in the detail panel. Values marked sensitive
// are redacted until the user reveals them.
type field struct {
	label     string
	value     string
	present   bool
	sensitive bool
}

// row is one selectable line in a tab.
type row struct {
	kind   rowKind
	label  string   // status word, e.g. MISSING (searchable)
	key    string   // variable or service name (copied with c)
	hint   string   // dim trailing text
	cells  []string // Compare only: one status per file
	fields []field  // detail panel
	advice string   // detail panel: what to do about it

	editFile string // local env file `e` writes this variable to ("" = not editable)
	editNote string // why it isn't editable, shown when `e` is pressed
}

// editVar is the variable a row edits (keys are indented in the Compose tab).
func (r row) editVar() string { return strings.TrimSpace(r.key) }

func (r row) searchText() string {
	return strings.ToLower(r.label + " " + r.key + " " + r.hint + " " + strings.Join(r.cells, " "))
}

// chip is one counter in a tab's stats line.
type chip struct {
	kind  rowKind
	n     int
	label string
}

// tabData is what a tab shows.
type tabData struct {
	chips    []chip
	context  string // dim text after the chips
	header   []string
	rows     []row
	keyW     int
	problems int
	err      string
	errTitle string // headline for err; default: input file problem
	errHint  string // what to do about err
	pending  bool
	idle     bool   // nothing to check (no compose file, <2 env files): neutral badge
	empty    string // message when there are no rows at all
}

// fileErr turns a load error into a tab error with a useful next step.
func fileErr(err error) tabData {
	d := tabData{err: err.Error()}
	if os.IsNotExist(err) {
		d.errTitle = "File not found"
		d.errHint = "Run envman tui from your project root, or point --example / --env / --config at the right files."
	}
	return d
}

type snapshot [numTabs]tabData

// remoteState is the last result of fetching the remote env over SSH.
type remoteState struct {
	env     *EnvFile
	err     error
	pending bool
}

// loadSnapshot runs every check against the files on disk. It never prints
// and never fails as a whole: a broken input shows up as that tab's error.
func loadSnapshot(o tuiOptions, rs remoteState) snapshot {
	var s snapshot
	s[tabCheck] = checkTabData(o, rs)
	s[tabCompare] = compareTabData(o)
	s[tabScan] = scanTabData(o)
	s[tabValidate] = validateTabData(o)
	s[tabCompose] = composeTabData(o)
	for i := range s {
		for _, r := range s[i].rows {
			s[i].keyW = max(s[i].keyW, ansi.StringWidth(r.key))
		}
		s[i].keyW = min(s[i].keyW, 36)
	}
	return s
}

func statusKind(st Status) rowKind {
	switch st {
	case StatusMissing:
		return kindMissing
	case StatusEmpty:
		return kindEmpty
	case StatusExtra:
		return kindExtra
	}
	return kindOK
}

func envField(f *EnvFile, key string) field {
	v, ok := f.Vars[key]
	return field{label: f.Name, value: v, present: ok, sensitive: looksSensitive(key, v)}
}

// looksSensitive decides whether a value is masked in the detail panel:
// secret-sounding key names, secret-shaped values, and URLs with a password.
func looksSensitive(key, val string) bool {
	if valueLooksPlaceholder(val) {
		return false
	}
	if keyLooksSecret(key) {
		return true
	}
	for _, p := range secretPatterns {
		if p.re.MatchString(val) {
			return true
		}
	}
	if u, err := url.Parse(val); err == nil && u.User != nil {
		if _, hasPass := u.User.Password(); hasPass {
			return true
		}
	}
	return false
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// mask hides a value completely but keeps its length visible.
func mask(val string) string {
	n := len([]rune(val))
	unit := "chars"
	if n == 1 {
		unit = "char"
	}
	return strings.Repeat("•", min(n, 12)) + fmt.Sprintf("  %d %s", n, unit)
}

func checkTabData(o tuiOptions, rs remoteState) tabData {
	ref, err := LoadEnv(o.Example, o.Example)
	if err != nil {
		return fileErr(err)
	}
	var act *EnvFile
	if o.Remote != "" {
		switch {
		case rs.pending:
			return tabData{pending: true, context: "Fetching " + o.Remote + " over SSH"}
		case rs.err != nil:
			return tabData{err: rs.err.Error(), errTitle: "Couldn't read the remote env",
				errHint: "Check SSH access (key or ssh-agent, known_hosts, path), then press r to retry."}
		case rs.env == nil:
			return tabData{idle: true, context: "remote not fetched yet", empty: "Press r to fetch " + o.Remote}
		}
		act = rs.env
	} else if act, err = LoadEnv(o.Env, o.Env); err != nil {
		return fileErr(err)
	}
	issues := Diff(ref, act)
	rep := buildReport(ref, act, issues, false)
	d := tabData{
		problems: len(issues),
		context:  ref.Name + " → " + act.Name,
		chips: []chip{
			{kindMissing, rep.Missing, "missing"}, {kindEmpty, rep.Empty, "empty"},
			{kindExtra, rep.Extra, "extra"}, {kindOK, rep.OK, "ok"},
		},
		empty: "Both files are empty",
	}
	editFile, editNote := o.Env, ""
	if o.Remote != "" || act.Remote {
		editFile, editNote = "", "The remote env is read-only: envman never writes to servers."
	}
	for _, iss := range issues {
		r := row{kind: statusKind(iss.Status), label: iss.Status.String(), key: iss.Key,
			fields: []field{envField(ref, iss.Key), envField(act, iss.Key)}, editFile: editFile, editNote: editNote}
		switch iss.Status {
		case StatusMissing:
			r.hint = "not in " + act.Name
			r.advice = "Add " + iss.Key + "=… to " + act.Name + ". The app expects it because " + ref.Name + " declares it."
		case StatusEmpty:
			r.hint = "empty in " + act.Name
			r.advice = "Give " + iss.Key + " a value in " + act.Name + ", or remove it from " + ref.Name + " if it's optional."
		case StatusExtra:
			r.hint = "not in " + ref.Name
			r.advice = "Document it in " + ref.Name + " if the app needs it. Otherwise it's leftover and can go. Use --allow-extra to ignore."
		}
		d.rows = append(d.rows, r)
	}
	var ok []string
	for _, k := range ref.Order {
		if v, exists := act.Vars[k]; exists && strings.TrimSpace(v) != "" {
			ok = append(ok, k)
		}
	}
	sort.Strings(ok)
	for _, k := range ok {
		d.rows = append(d.rows, row{kind: kindOK, label: "OK", key: k,
			fields: []field{envField(ref, k), envField(act, k)}, advice: "In sync.", editFile: editFile, editNote: editNote})
	}
	return d
}

// discoverEnvFiles lists .env and .env.* files in dir (not .envman.yaml).
func discoverEnvFiles(dir string) []string {
	matches, _ := filepath.Glob(filepath.Join(dir, ".env*"))
	var out []string
	for _, m := range matches {
		base := filepath.Base(m)
		if base != ".env" && !strings.HasPrefix(base, ".env.") {
			continue
		}
		if st, err := os.Stat(m); err != nil || st.IsDir() {
			continue
		}
		out = append(out, m)
	}
	sort.Strings(out)
	return out
}

func compareFiles(o tuiOptions) []string {
	if len(o.Compare) > 0 {
		return o.Compare
	}
	return discoverEnvFiles(".")
}

func compareTabData(o tuiOptions) tabData {
	paths := compareFiles(o)
	if len(paths) < 2 {
		return tabData{
			idle:    true,
			context: fmt.Sprintf("%d env file(s) found", len(paths)),
			empty:   "Compare needs at least 2 env files.\nRun: envman tui .env.staging .env.production",
		}
	}
	files, remote, err := loadEnvArgs(paths, o.Timeout, o.Insecure)
	if err != nil {
		if remote {
			return tabData{err: err.Error(), errTitle: "Couldn't read a remote env file", errHint: "Check SSH access, then press r to retry."}
		}
		return fileErr(err)
	}
	m := compareMatrix(files)
	d := tabData{problems: m.Problems, header: m.Names, empty: "No variables in any file"}
	missing, empty := 0, 0
	for j, k := range m.Keys {
		r := row{kind: kindOK, label: "OK", key: k, cells: m.Cells[j],
			editNote: "Compare shows several files, so there's no single one to edit. Fix it from the Check tab, or run envman tui --env <file>."}
		var lacking []string
		for i, c := range m.Cells[j] {
			r.fields = append(r.fields, envField(files[i], k))
			switch c {
			case "MISSING":
				missing++
				r.kind, r.label = kindMissing, "MISSING"
				lacking = append(lacking, m.Names[i])
			case "EMPTY":
				empty++
				if r.kind != kindMissing {
					r.kind, r.label = kindEmpty, "EMPTY"
				}
				lacking = append(lacking, m.Names[i]+" (empty)")
			}
		}
		r.advice = "Set in every file."
		if len(lacking) > 0 {
			r.advice = "Not set in: " + strings.Join(lacking, ", ")
		}
		d.rows = append(d.rows, r)
	}
	d.chips = []chip{{kindMissing, missing, "missing"}, {kindEmpty, empty, "empty"}, {kindOK, len(m.Keys) - countKind(d.rows, kindMissing, kindEmpty), "in sync"}}
	d.context = fmt.Sprintf("%d files · %d variables", len(files), len(m.Keys))
	return d
}

func countKind(rows []row, kinds ...rowKind) int {
	n := 0
	for _, r := range rows {
		for _, k := range kinds {
			if r.kind == k {
				n++
				break
			}
		}
	}
	return n
}

func scanTabData(o tuiOptions) tabData {
	f, err := LoadEnv(o.Example, o.Example)
	if err != nil {
		return fileErr(err)
	}
	findings := ScanSecrets(f)
	d := tabData{
		problems: len(findings),
		chips:    []chip{{kindSecret, len(findings), plural(len(findings), "possible secret", "possible secrets")}},
		context:  "in " + f.Name,
		empty:    "No secret-looking values in " + f.Name,
	}
	for _, fd := range findings {
		d.rows = append(d.rows, row{
			kind: kindSecret, label: "SECRET", key: fd.Key, hint: fd.Probe, editFile: o.Example,
			fields: []field{{label: f.Name, value: f.Vars[fd.Key], present: true, sensitive: true}, {label: "detector", value: fd.Probe, present: true}},
			advice: "This file is usually committed. Replace the value with a placeholder (e.g. " + fd.Key + "=your-value-here). If it was ever committed, rotate the secret too.",
		})
	}
	return d
}

func validateTabData(o tuiOptions) tabData {
	cfg, err := loadRules(o.Config, o.Example)
	if err != nil {
		return tabData{err: err.Error(), errTitle: "Can't read the rules file", errHint: "Fix " + o.Config + " and save. This tab reloads by itself."}
	}
	env, err := LoadEnv(o.Env, o.Env)
	if err != nil {
		return fileErr(err)
	}
	issues := cfg.Validate(env)
	req, typ := 0, 0
	d := tabData{
		problems: len(issues),
		context:  fmt.Sprintf("%d rule(s) from %s + # required in %s", len(cfg.Rules), o.Config, o.Example),
		empty:    "All rules satisfied",
	}
	for _, iss := range issues {
		k := kindError
		if iss.Field == "required" {
			k = kindMissing
			req++
		} else {
			typ++
		}
		d.rows = append(d.rows, row{
			kind: k, label: strings.ToUpper(iss.Field), key: iss.Key, hint: iss.Msg, editFile: o.Env,
			fields: []field{envField(env, iss.Key), {label: "rule", value: cfg.Rules[iss.Key].describe(), present: true}},
			advice: iss.Msg + ".",
		})
	}
	d.chips = []chip{{kindMissing, req, "required"}, {kindError, typ, "type / pattern"}}
	return d
}

// composeTabData lists env vars per service, with the result of the same
// check as `envman compose --check`: every variable the compose file needs
// from the environment (passthrough or ${VAR}) must be set in .env and
// documented in .env.example. Inline values are masked like secrets.
func composeTabData(o tuiOptions) tabData {
	svcs, err := ComposeEnv(o.Compose)
	if err != nil {
		if os.IsNotExist(err) {
			return tabData{idle: true, context: "no compose file", empty: "No " + o.Compose + " here.\nUse --compose to point at another file."}
		}
		return tabData{err: err.Error()}
	}
	needs, err := composeNeeds(o.Compose)
	if err != nil {
		return tabData{err: err.Error()}
	}
	local, _ := LoadEnv(o.Env, o.Env)
	example, _ := LoadEnv(o.Example, o.Example)
	issues := checkCompose(needs, local, example)
	worst := map[string]string{} // var -> first (worst) issue status
	for _, iss := range issues {
		if _, ok := worst[iss.Var]; !ok {
			worst[iss.Var] = iss.Status
		}
	}
	d := tabData{problems: len(worst), empty: "No service declares environment variables"}
	counts := map[string]int{}
	varRow := func(v, indent, how string, extra []field) row {
		r := row{key: indent + v, fields: extra, editFile: o.Env}
		envF := field{label: o.Env, sensitive: true}
		if local != nil {
			envF = envField(local, v)
		}
		r.fields = append(r.fields, envF)
		if example != nil {
			r.fields = append(r.fields, envField(example, v))
		}
		switch worst[v] {
		case "MISSING":
			r.kind, r.label, r.hint = kindMissing, "MISSING", how+", not set in "+o.Env
			r.advice = "Compose needs " + v + " from the environment, but " + o.Env + " doesn't set it, so the container gets an empty value. Set it in " + o.Env + "."
		case "EMPTY":
			r.kind, r.label, r.hint = kindEmpty, "EMPTY", how+", empty in "+o.Env
			r.advice = "Give " + v + " a value in " + o.Env + ", or add a default: ${" + v + ":-value}."
		case "UNDOCUMENTED":
			r.kind, r.label, r.hint = kindExtra, "UNDOC", how+", not in "+o.Example
			r.editFile = o.Example
			r.advice = "Add " + v + "=… to " + o.Example + " so the next person knows the compose file needs it."
		default:
			r.kind, r.label, r.hint = kindOK, "OK", how+", from "+o.Env
			r.advice = "Set in " + o.Env + " and documented."
		}
		counts[r.label]++
		return r
	}
	inServices := map[string]bool{}
	for _, svc := range svcs {
		d.rows = append(d.rows, row{kind: kindInfo, label: "SERVICE", key: svc.Name,
			hint:   fmt.Sprintf("%d env var(s)", len(svc.Environment)),
			fields: []field{{label: "service", value: svc.Name, present: true}, {label: "file", value: o.Compose, present: true}},
			advice: "Variables declared under services." + svc.Name + ".environment."})
		for _, e := range svc.Environment {
			key := keyOfEnvEntry(e)
			svcF := field{label: "service", value: svc.Name, present: true}
			if !strings.Contains(e, "=") {
				d.rows = append(d.rows, varRow(key, "  ", "passthrough", []field{svcF}))
				continue
			}
			val := e[len(key)+1:]
			vars, _ := interpolations(val)
			valF := field{label: o.Compose, value: val, present: true, sensitive: true}
			if len(vars) == 0 {
				counts["INLINE"]++
				d.rows = append(d.rows, row{kind: kindInfo, label: "INLINE", key: "  " + key, hint: "inline in " + o.Compose,
					fields: []field{svcF, valF}, advice: "Value is set inline in " + o.Compose + "."})
				continue
			}
			for _, v := range vars {
				inServices[v] = true
				d.rows = append(d.rows, varRow(v, "  ", "${"+v+"} in "+key, []field{svcF, valF}))
			}
		}
		for _, e := range svc.Environment {
			if !strings.Contains(e, "=") {
				inServices[keyOfEnvEntry(e)] = true
			}
		}
	}
	// interpolations outside environment sections (image tags, ports …)
	var other []composeNeed
	seen := map[string]bool{}
	for _, n := range needs {
		if !inServices[n.Var] && !seen[n.Var] {
			seen[n.Var] = true
			other = append(other, n)
		}
	}
	if len(other) > 0 {
		d.rows = append(d.rows, row{kind: kindInfo, label: "FILE", key: "elsewhere", hint: "outside environment:",
			fields: []field{{label: "file", value: o.Compose, present: true}}, advice: "Variables interpolated outside environment sections, e.g. in image or ports."})
		for _, n := range other {
			d.rows = append(d.rows, varRow(n.Var, "  ", "${"+n.Var+"} in "+n.Where, nil))
		}
	}
	d.chips = []chip{{kindMissing, counts["MISSING"] + counts["EMPTY"], "not set"}, {kindExtra, counts["UNDOC"], "undocumented"},
		{kindOK, counts["OK"], "ok"}, {kindInfo, counts["INLINE"], "inline"}}
	d.context = fmt.Sprintf("%s · %d service(s)", o.Compose, len(svcs))
	return d
}
