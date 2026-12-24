package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"
)

func (a app) cmdTUI(args []string) int {
	fs := flag.NewFlagSet("tui", flag.ContinueOnError)
	o := tuiOptions{}
	fs.StringVar(&o.Example, "example", ".env.example", "reference file")
	fs.StringVar(&o.Env, "env", ".env", "local env file")
	fs.StringVar(&o.Config, "config", ".envman.yaml", "rules file")
	fs.StringVar(&o.Compose, "compose", "docker-compose.yml", "compose file")
	fs.StringVar(&o.Remote, "remote", "", "Check tab compares against remote env: user@host:/path/.env (SSH)")
	fs.DurationVar(&o.Timeout, "timeout", 10*time.Second, "SSH timeout")
	fs.BoolVar(&o.Insecure, "insecure-ssh", false, "skip known_hosts verification (NOT recommended)")
	fs.BoolVar(&o.NoMotion, "no-motion", false, "no loading shimmer or reveal animation (also: ENVMAN_NO_MOTION=1)")
	if code, ok := a.parse(fs, args); !ok {
		return code
	}
	o.Compare = fs.Args()
	if len(o.Compare) == 1 {
		fmt.Fprintln(a.stderr, "envman tui: Compare needs at least 2 files (or none, to use .env* in this directory)")
		return 2
	}
	if !term.IsTerminal(os.Stdin.Fd()) || !term.IsTerminal(os.Stdout.Fd()) {
		fmt.Fprintln(a.stderr, "envman tui: needs an interactive terminal (use check/compare/scan/validate in scripts)")
		return 2
	}
	if _, err := tea.NewProgram(newTUIModel(o)).Run(); err != nil {
		fmt.Fprintf(a.stderr, "envman: tui: %v\n", err)
		return 2
	}
	return 0
}
