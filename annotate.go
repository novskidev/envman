package main

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// GitHub Actions annotations: when envman runs inside GitHub Actions, text
// output also gets ::error / ::warning lines, which GitHub shows on the
// workflow summary and on the PR. JSON and Markdown output never get them.
// Turn them off with ENVMAN_NO_ANNOTATIONS=1.

func annotationsOn() bool {
	return os.Getenv("GITHUB_ACTIONS") == "true" && os.Getenv("ENVMAN_NO_ANNOTATIONS") == ""
}

// annotate writes one workflow command. level is error, warning or notice.
func annotate(w io.Writer, level, file, title, msg string) {
	if !annotationsOn() {
		return
	}
	var props []string
	if file != "" && !strings.Contains(file, "@") { // remote targets aren't repo files
		props = append(props, "file="+escapeProp(file))
	}
	props = append(props, "title="+escapeProp(title))
	fmt.Fprintf(w, "::%s %s::%s\n", level, strings.Join(props, ","), escapeData(msg))
}

func escapeData(s string) string {
	return strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A").Replace(s)
}

func escapeProp(s string) string {
	return strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A", ":", "%3A", ",", "%2C").Replace(s)
}
