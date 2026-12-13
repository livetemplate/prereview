// Package envname reads and sets handcar's environment variables under both
// prefixes: HANDCAR_ first, then PREREVIEW_, the name the tool had before.
// Callers pass the name without a prefix, such as "LIBRARY_DIR".
package envname

import "os"

// Prefix is the current prefix; Old is the one read when Prefix is unset.
const (
	Prefix = "HANDCAR_"
	Old    = "PREREVIEW_"
)

// Get returns $HANDCAR_<name>, or $PREREVIEW_<name> when that is empty.
func Get(name string) string {
	if v := os.Getenv(Prefix + name); v != "" {
		return v
	}
	return os.Getenv(Old + name)
}

// Pairs returns NAME=value under both prefixes, for a command handcar starts
// that may read either one.
func Pairs(name, value string) []string {
	return []string{Prefix + name + "=" + value, Old + name + "=" + value}
}
