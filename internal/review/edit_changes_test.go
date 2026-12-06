package review

import (
	"reflect"
	"strings"
	"testing"

	"github.com/livetemplate/prereview/gitdiff"
)

func TestLineChanges(t *testing.T) {
	diff := func(base, now string) []gitdiff.DiffLine {
		return gitdiff.DiffContentsNoHighlight("a.txt", []byte(base), []byte(now)).Lines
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
		got := lineChanges(diff(tc.base, tc.now), len(tc.want))
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	// A change far from the top of a long file: the diff holds that line and
	// three around it, and the lines it leaves out are unchanged.
	long := strings.Repeat("same\n", 40)
	got := lineChanges(diff(long+"old\n"+long, long+"new\n"+long), 81)
	if len(got) != 81 || got[40] != " chg-mod" || got[0] != "" || got[80] != "" {
		t.Errorf("a change at line 41 of 81: %d classes, line 41 %q", len(got), got[min(40, len(got)-1)])
	}
	// A diff of a longer file than the editor holds gives no bars, not wrong ones.
	if got := lineChanges(diff("a\n", "a\nb\nc\n"), 2); got != nil {
		t.Errorf("a diff of a 3-line file for 2 lines: %v, want nil", got)
	}
}
