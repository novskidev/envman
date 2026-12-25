package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"
)

const version = "0.7.0"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// app holds the output streams, so commands can be run (and tested) in-process.
type app struct {
	stdout, stderr io.Writer
}

func run(args []string, stdout, stderr io.Writer) int {
	return app{stdout, stderr}.run(args)
}

// parse parses flags without exiting the process: -h prints usage and
// returns 0, a bad flag returns 2 (the same codes flag.ContinueOnError used).
func (a app) parse(fs *flag.FlagSet, args []string) (code int, ok bool) {
	fs.SetOutput(a.stderr)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, false
		}
		return 2, false
	}
	return 0, true
}

// interactive reports whether output goes to the real terminal and input
// comes from one. ENVMAN_NO_TUI=1 keeps plain `envman` printing help.
func (a app) interactive() bool {
	return a.stdout == io.Writer(os.Stdout) && os.Getenv("ENVMAN_NO_TUI") == "" &&
		term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd())
}

func (a app) run(args []string) int {
	if len(args) == 0 {
		// a person at a terminal gets the dashboard; scripts, pipes and CI
		// keep getting the help text (and exit code 0)
		if a.interactive() {
			return a.cmdTUI(nil)
		}
		usage(a.stdout)
		return 0
	}
	switch args[0] {
	case "check":
		return a.cmdCheck(args[1:])
	case "compare":
		return a.cmdCompare(args[1:])
	case "scan":
		return a.cmdScan(args[1:])
	case "validate":
		return a.cmdValidate(args[1:])
	case "compose":
		return a.cmdCompose(args[1:])
	case "tui", "ui":
		return a.cmdTUI(args[1:])
	case "version", "--version", "-v":
		fmt.Fprintf(a.stdout, "envman %s\n", version)
		return 0
	case "help", "--help", "-h":
		usage(a.stdout)
		return 0
	default:
		fmt.Fprintf(a.stderr, "envman: unknown command %q\n\n", args[0])
		usage(a.stderr)
		return 2
	}
}

func (a app) cmdCheck(args []string) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	flRemote := fs.String("remote", "", "compare against remote env: user@host:/path/.env (SSH)")
	flCI := fs.Bool("ci", false, "machine-readable output; exit code is the signal")
	flExample := fs.String("example", ".env.example", "reference file")
	flEnv := fs.String("env", ".env", "local env file")
	flAllowExtra := fs.Bool("allow-extra", false, "EXTRA variables don't affect the exit code")
	flJSON := fs.Bool("json", false, "emit machine-readable JSON report")
	flMarkdown := fs.Bool("markdown", false, "emit Markdown report")
	flTimeout := fs.Duration("timeout", 10*time.Second, "SSH timeout")
	flInsecure := fs.Bool("insecure-ssh", false, "skip known_hosts verification (NOT recommended)")
	if code, ok := a.parse(fs, args); !ok {
		return code
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(a.stderr, "envman check: unexpected argument %q\n", fs.Arg(0))
		return 2
	}

	ref, err := LoadEnv(*flExample, *flExample)
	if err != nil {
		fmt.Fprintf(a.stderr, "envman: local: %v\n", err)
		return 2
	}
	var act *EnvFile
	if *flRemote != "" {
		act, err = FetchRemoteEnv(*flRemote, *flTimeout, *flInsecure)
		if err != nil {
			fmt.Fprintf(a.stderr, "envman: remote: %v\n", err)
			return 3
		}
	} else {
		act, err = LoadEnv(*flEnv, *flEnv)
		if err != nil {
			fmt.Fprintf(a.stderr, "envman: local: %v\n", err)
			return 2
		}
	}

	issues := Diff(ref, act)
	critical := issues
	if *flAllowExtra {
		critical = filterOut(issues, StatusExtra)
	}
	switch {
	case *flJSON:
		r := buildReport(ref, act, issues, *flAllowExtra)
		if err := r.WriteJSON(a.stdout); err != nil {
			fmt.Fprintf(a.stderr, "envman: report: %v\n", err)
			return 2
		}
	case *flMarkdown:
		r := buildReport(ref, act, issues, *flAllowExtra)
		r.WriteMarkdown(a.stdout)
	default:
		RenderIssues(a.stdout, ref, act, issues, *flCI)
		for _, iss := range issues {
			level, file := "error", act.Name
			switch iss.Status {
			case StatusExtra:
				level, file = "warning", act.Name
				if *flAllowExtra {
					level = "notice"
				}
			case StatusMissing:
				file = ref.Name
			}
			annotate(a.stdout, level, file, "envman check", fmt.Sprintf("%s %s (in %s vs %s)", iss.Status, iss.Key, act.Name, ref.Name))
		}
	}
	if len(critical) > 0 {
		return 1
	}
	return 0
}

func (a app) cmdCompose(args []string) int {
	fs := flag.NewFlagSet("compose", flag.ContinueOnError)
	flFile := fs.String("file", "docker-compose.yml", "compose file to inspect")
	flCheck := fs.Bool("check", false, "check that every variable the compose file needs is set in --env and documented in --example (exit 1 if not)")
	flEnv := fs.String("env", ".env", "env file Docker Compose reads (with --check)")
	flExample := fs.String("example", ".env.example", "reference file (with --check; skipped if missing)")
	flAllowUndoc := fs.Bool("allow-undocumented", false, "with --check: UNDOCUMENTED variables don't affect the exit code")
	if code, ok := a.parse(fs, args); !ok {
		return code
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(a.stderr, "envman compose: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	svcs, err := ComposeEnv(*flFile)
	if err != nil {
		fmt.Fprintf(a.stderr, "envman: %v\n", err)
		return 2
	}
	ComposeReport(a.stdout, *flFile, svcs)
	if !*flCheck {
		return 0
	}
	needs, err := composeNeeds(*flFile)
	if err != nil {
		fmt.Fprintf(a.stderr, "envman: %v\n", err)
		return 2
	}
	env, err := LoadEnv(*flEnv, *flEnv)
	if err != nil && !os.IsNotExist(err) {
		fmt.Fprintf(a.stderr, "envman: %v\n", err)
		return 2
	}
	example, err := LoadEnv(*flExample, *flExample)
	exampleName := *flExample
	if err != nil {
		if !os.IsNotExist(err) {
			fmt.Fprintf(a.stderr, "envman: %v\n", err)
			return 2
		}
		example, exampleName = nil, ""
	}
	issues := checkCompose(needs, env, example)
	renderComposeIssues(a.stdout, issues, *flEnv, exampleName)
	for _, iss := range issues {
		level := "error"
		if iss.Status == "UNDOCUMENTED" {
			level = "warning"
		}
		annotate(a.stdout, level, *flFile, "envman compose", fmt.Sprintf("%s %s (used in %s)", iss.Status, iss.Var, strings.Join(iss.Where, ", ")))
	}
	for _, iss := range issues {
		if iss.Status != "UNDOCUMENTED" || !*flAllowUndoc {
			return 1
		}
	}
	return 0
}

func (a app) cmdCompare(args []string) int {
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	flTimeout := fs.Duration("timeout", 10*time.Second, "SSH timeout for remote files")
	flInsecure := fs.Bool("insecure-ssh", false, "skip known_hosts verification (NOT recommended)")
	if code, ok := a.parse(fs, args); !ok {
		return code
	}
	files := fs.Args()
	if len(files) < 2 {
		fmt.Fprintln(a.stderr, "envman compare: need at least 2 files")
		fmt.Fprintln(a.stderr, "usage: envman compare .env.local .env.staging .env.production")
		return 2
	}
	parsed, remoteErr, err := loadEnvArgs(files, *flTimeout, *flInsecure)
	if err != nil {
		fmt.Fprintf(a.stderr, "envman: %v\n", err)
		if remoteErr {
			return 3
		}
		return 2
	}
	issues := CompareTable(a.stdout, parsed)
	if issues > 0 {
		fmt.Fprintf(a.stderr, "%d problem(s) detected\n", issues)
		return 1
	}
	return 0
}

func (a app) cmdScan(args []string) int {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	flFile := fs.String("file", ".env.example", "env file to scan")
	flNoGit := fs.Bool("no-git", false, "don't check whether real .env files are committed or ignored by git")
	if code, ok := a.parse(fs, args); !ok {
		return code
	}
	f, err := LoadEnv(*flFile, *flFile)
	if err != nil {
		fmt.Fprintf(a.stderr, "envman: %v\n", err)
		return 2
	}
	findings := ScanSecrets(f)
	renderScan(a.stdout, f, findings)
	for _, fd := range findings {
		annotate(a.stdout, "error", f.Name, "envman scan", fmt.Sprintf("%s looks like a real secret (%s); use a placeholder", fd.Key, fd.Probe))
	}
	var git []gitEnvFinding
	if !*flNoGit {
		git = gitEnvCheck()
		renderGitFindings(a.stdout, git)
	}
	if len(findings) > 0 {
		return 1
	}
	for _, g := range git {
		if g.Tracked {
			return 1
		}
	}
	return 0
}

func (a app) cmdValidate(args []string) int {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	flEnv := fs.String("env", ".env", "env file to validate")
	flConfig := fs.String("config", ".envman.yaml", "rules file")
	flExample := fs.String("example", ".env.example", "reference file to mine # required comments")
	if code, ok := a.parse(fs, args); !ok {
		return code
	}
	issues, err := runValidation(*flEnv, *flConfig, *flExample)
	if err != nil {
		fmt.Fprintf(a.stderr, "envman: %v\n", err)
		return 2
	}
	renderValidation(a.stdout, issues)
	for _, iss := range issues {
		annotate(a.stdout, "error", *flEnv, "envman validate", iss.Key+": "+iss.Msg)
	}
	if len(issues) > 0 {
		return 1
	}
	return 0
}

func usage(w io.Writer) {
	fmt.Fprintf(w, `envman %s - environment variable sync checker

Usage:
  envman
      With no command, in a terminal: open the interactive dashboard
      (same as envman tui). Piped or in scripts: print this help.
  envman check [flags]
      Compare reference (.env.example) with actual env (.env).
      Detects: MISSING, EMPTY, EXTRA. Exit 1 on problems.
  envman check --remote user@host:/path/to/.env
      Same check, but the actual env is fetched over SSH (read-only).
  envman compare FILE1 FILE2 [FILE3 ...]
      Presence matrix of variables across env files. A file can also be
      a remote target (user@host:/path/.env or an ~/.ssh/config alias).
  envman scan [--file .env.example]
      Detect values that look like real secrets in an env file
      (e.g. committed in a .env.example by accident), and warn when a
      real .env file is committed to git or missing from .gitignore.
  envman validate [--env .env] [--config .envman.yaml] [--example .env.example]
      Check rules from .envman.yaml + "# required" comments in .env.example.
  envman compose [--file docker-compose.yml]
      List environment variables declared per service in a compose file.
  envman compose --check [--env .env] [--example .env.example]
      Also check that every variable the compose file needs (passthrough
      or ${VAR}) is set in .env and documented in .env.example.
  envman tui [--remote TARGET] [--no-motion] [FILE1 FILE2 ...]
      Interactive dashboard: Check, Compare, Scan, Validate and Compose in
      tabs, refreshed automatically when the files change. Compare uses the
      given files, or every .env* file in the directory.

Flags (check):
  --example PATH       reference file           (default .env.example)
  --env PATH           local env file           (default .env)
  --remote TARGET      compare with remote env over SSH
  --ci                 minimal output, exit code is the signal
  --allow-extra        EXTRA vars don't affect the exit code
  --json               emit machine-readable JSON report
  --markdown           emit Markdown report
  --timeout DURATION   SSH timeout              (default 10s)
  --insecure-ssh       skip known_hosts check (not recommended)

Exit codes:
  0  all OK
  1  problems found (MISSING / EMPTY / EXTRA, unless --allow-extra)
  2  usage or local file error
  3  remote (SSH) error

Examples:
  envman check
  envman check --ci
  envman check --remote deploy@vps.example.com:/srv/app/.env --ci
  envman compare .env.local .env.staging .env.production
  envman tui
`, version)
}
