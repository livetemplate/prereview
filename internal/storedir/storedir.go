// Package storedir names the review store's folder: .handcar, or .prereview,
// the name the tool used before. A leaf package, so gitdiff and the library
// can both import it.
package storedir

import (
	"os"
	"path/filepath"
)

const (
	// Name is the store folder a new review gets.
	Name = ".handcar"
	// Old is the store folder an existing review may still be in.
	Old = ".prereview"
)

// The repository config file, and the name it had before. A repository with
// both uses Config.
const (
	Config    = ".handcar.yml"
	OldConfig = ".prereview.yml"
)

// Configs lists the config names in the order they are tried.
var Configs = []string{Config, OldConfig}

// Is reports whether a path segment is a store folder, under either name.
func Is(seg string) bool { return seg == Name || seg == Old }

// In returns the store folder's name under root: Old when root has a .prereview
// folder and no .handcar folder, so an existing review keeps its comments;
// Name otherwise. It never moves a folder.
func In(root string) string {
	if exists(filepath.Join(root, Name)) || !exists(filepath.Join(root, Old)) {
		return Name
	}
	return Old
}

// Both reports whether root has both folders; the .handcar one is used.
func Both(root string) bool {
	return exists(filepath.Join(root, Name)) && exists(filepath.Join(root, Old))
}

func exists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}
