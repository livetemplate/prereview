//go:build !linux && !darwin

package main

// listeners finds nothing on platforms without /proc or lsof; a site must be
// declared in .prereview.yml or passed with --external.
func listeners(func(pid int) bool) []listener { return nil }

func processCwd(int) (string, error) { return "", errNoCwd }
