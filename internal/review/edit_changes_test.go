package review

import (
	"reflect"
	"testing"

	"github.com/livetemplate/prereview/gitdiff"
)

func TestLineChanges(t *testing.T) {
	diff := func(base, now string) []gitdiff.DiffLine {
		return gitdiff.DiffContentsNoHighlight("a.txt", []byte(base), []byte(now)).Lines
	}
	classes := func(cs []lineChange) []string {
		out := make([]string, len(cs))
		for i, c := range cs {
			out[i] = c.classes()
		}
		return out
	}
	for _, tc := range []struct {
		name, base, now string
		want            []string
	}{
		{"nothing changed", "a\nb\n", "a\nb\n", []string{"", ""}},
		{"a new line", "a\nb\n", "a\nnew\nb\n", []string{"", " chg-add", ""}},
		{"a changed line", "a\nb\nc\n", "a\nB\nc\n", []string{"", " chg-mod", ""}},
		{"one line became two", "a\nb\nc\n", "a\nB\nB2\nc\n", []string{"", " chg-mod", " chg-add", ""}},
		{"a line deleted in the middle", "a\nb\nc\n", "a\nc\n", []string{"", " chg-del-above"}},
		{"the last line deleted", "a\nb\nc\n", "a\nb\n", []string{"", " chg-del-below"}},
		{"two lines became one", "a\nb\nc\nd\n", "a\nX\nd\n", []string{"", " chg-mod", " chg-del-above"}},
	} {
		got := classes(lineChanges(diff(tc.base, tc.now), len(tc.want)))
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	// A diff that is not of this file (another length) gives no bars, not wrong ones.
	if got := lineChanges(diff("a\n", "a\nb\n"), 5); got != nil {
		t.Errorf("a diff of a 2-line file for 5 lines: %v, want nil", got)
	}
}
