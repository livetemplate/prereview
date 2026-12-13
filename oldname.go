package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/livetemplate/handcar/internal/names"
	"github.com/livetemplate/handcar/internal/update"
)

// runAsOldName handles a binary started as `prereview`, the tool's old name.
// It works as handcar either way. It says once per run, on stderr, that the
// command is now handcar, because stdout carries the READY and STORE lines and
// --json that agents parse.
//
// When the binary file itself is named prereview (an install that updated
// itself from an older release), it also puts a `handcar` beside itself, a
// hard link or else a copy, so the new name works with no step from the user.
func runAsOldName(arg0 string, stderr io.Writer) {
	if commandName(arg0) != names.OldCommand {
		return
	}
	exe, _ := update.ResolveExecutablePath()
	if pm, ok := update.DetectPackageManager(exe); ok {
		// The package manager owns the folder: it installs handcar itself.
		fmt.Fprintf(stderr, "%s is now called %s. Install it with %s (`%s`); this name keeps working for now.\n", names.OldCommand, names.Command, pm.Name, pm.Install)
		return
	}
	fmt.Fprintf(stderr, "%s is now called %s: run `%s` instead. This name keeps working for now.\n", names.OldCommand, names.Command, names.Command)
	if exe == "" || commandName(exe) != names.OldCommand {
		return
	}
	if made, err := addNewName(exe); err != nil {
		fmt.Fprintf(stderr, "%s: could not add %s beside %s (%v); reinstall to get it.\n", names.Command, names.Command, exe, err)
	} else if made != "" {
		fmt.Fprintf(stderr, "%s: added %s\n", names.Command, made)
	}
}

// commandName is a program path's name without folder or .exe.
func commandName(path string) string {
	return strings.TrimSuffix(filepath.Base(path), ".exe")
}

// addNewName makes the handcar binary beside exe, the prereview one, and
// returns its path; "" when one is already there.
func addNewName(exe string) (string, error) {
	dst := filepath.Join(filepath.Dir(exe), names.Command+strings.TrimPrefix(filepath.Base(exe), names.OldCommand))
	if _, err := os.Lstat(dst); err == nil {
		return "", nil
	}
	if err := os.Link(exe, dst); err == nil {
		return dst, nil
	}
	return dst, copyExecutable(exe, dst)
}

func copyExecutable(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), "."+names.Command+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o755); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}

// reviewVerb drops a leading `review` from args: `handcar review [target]` is
// the same as `handcar [target]`. To review a folder named review, pass
// ./review.
func reviewVerb(args []string) []string {
	if len(args) > 1 && args[1] == "review" {
		return append(args[:1:1], args[2:]...)
	}
	return args
}
