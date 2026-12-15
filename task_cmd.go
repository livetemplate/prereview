package main

import (
	"os"
	"strings"
	"unicode"

	"github.com/livetemplate/handcar/internal/execrun"
)

// taskFlags are the exec flags a bare task may carry, none of which takes a
// value: a flag with one is exec's own (`handcar exec --repo <dir> "…"`).
var taskFlags = map[string]bool{
	"--agent": true, "-agent": true, "--no-plan": true, "-no-plan": true,
	"--no-open": true, "-no-open": true, "--no-watch": true, "-no-watch": true,
}

// bareTask reports whether args are `handcar "<a sentence>"` (or an issue
// URL), with at most exec's value-free flags: exactly one argument that is
// not a flag, which names nothing on disk and is a sentence or a link. A
// subcommand word, a path, or a review flag keeps today's meaning.
func bareTask(args []string) bool {
	var task string
	for _, a := range args {
		switch {
		case strings.HasPrefix(a, "-"):
			if !taskFlags[a] {
				return false
			}
		case task != "":
			return false
		default:
			task = a
		}
	}
	if task == "" {
		return false
	}
	if _, err := os.Stat(task); err == nil {
		return false // a file or folder to review
	}
	return execrun.IsURL(task) || strings.ContainsFunc(strings.TrimSpace(task), unicode.IsSpace)
}
