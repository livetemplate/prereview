// Package names holds every name the tool had as prereview and has as handcar:
// its environment variables, the review store folder, the repository config
// file and the per-user folders. Each reads the new name first and falls back
// to the old one, so a setup made by prereview keeps working. A leaf package,
// so gitdiff and the library can both import it.
package names

import (
	"os"
	pathpkg "path"
	"path/filepath"
	"strings"
)

// The command, and the name it had before. A binary run as OldCommand works
// as handcar and says the name has changed (main.go).
const (
	Command    = "handcar"
	OldCommand = "prereview"
)

// Old is s with each handcar name in its prereview form: a path, marker or
// region id the tool wrote before the rename.
func Old(s string) string { return strings.ReplaceAll(s, Command, OldCommand) }

// CommandName is a program path's name, without its folder or .exe, for a
// Windows path too.
func CommandName(path string) string {
	return strings.TrimSuffix(pathpkg.Base(strings.ReplaceAll(path, `\`, "/")), ".exe")
}

// Environment variable prefixes: EnvPrefix is read first, then OldEnvPrefix.
// Callers pass names without a prefix, such as "LIBRARY_DIR".
const (
	EnvPrefix    = "HANDCAR_"
	OldEnvPrefix = "PREREVIEW_"
)

// Env returns $HANDCAR_<name>, or $PREREVIEW_<name> when that is empty.
func Env(name string) string {
	if v := os.Getenv(EnvPrefix + name); v != "" {
		return v
	}
	return os.Getenv(OldEnvPrefix + name)
}

// EnvNames returns name under both prefixes, new first.
func EnvNames(name string) []string { return []string{EnvPrefix + name, OldEnvPrefix + name} }

// EnvPairs returns NAME=value under both prefixes, for a command handcar
// starts that may read either one.
func EnvPairs(name, value string) []string {
	var out []string
	for _, k := range EnvNames(name) {
		out = append(out, k+"="+value)
	}
	return out
}

// The review store folder: a new review gets StoreDir; an existing review may
// still be in OldStoreDir.
const (
	StoreDir    = ".handcar"
	OldStoreDir = ".prereview"
)

// IsStoreDir reports whether a path segment is a store folder, under either name.
func IsStoreDir(seg string) bool { return seg == StoreDir || seg == OldStoreDir }

// StoreDirIn returns the store folder's name under root: OldStoreDir when root
// has only that one, so an existing review keeps its comments; StoreDir
// otherwise. It never moves a folder.
func StoreDirIn(root string) string { return pick(root, StoreDir, OldStoreDir) }

// BothStoreDirs reports whether root has both store folders; StoreDir is used.
func BothStoreDirs(root string) bool {
	return isDir(filepath.Join(root, StoreDir)) && isDir(filepath.Join(root, OldStoreDir))
}

// The repository config file. A repository with both uses Config.
const (
	Config    = ".handcar.yml"
	OldConfig = ".prereview.yml"
)

// Configs lists the config names in the order they are tried.
var Configs = []string{Config, OldConfig}

// The per-user folder under the OS config and cache folders.
const (
	UserDirName    = "handcar"
	OldUserDirName = "prereview"
)

// UserDir returns base/handcar, or base/prereview when only that one exists,
// so a library made by prereview stays in use.
func UserDir(base string) string {
	return filepath.Join(base, pick(base, UserDirName, OldUserDirName))
}

func pick(root, name, old string) string {
	if isDir(filepath.Join(root, name)) || !isDir(filepath.Join(root, old)) {
		return name
	}
	return old
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}
