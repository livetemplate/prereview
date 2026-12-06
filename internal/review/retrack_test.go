package review

import "testing"

func TestMoveColumn(t *testing.T) {
	cases := []struct {
		name      string
		old, text string
		col       int
		end       bool
		want      int
	}{
		{"typed before", "run the tool", "now run the tool", 4, false, 8},
		{"typed after", "run the tool", "run the tool now", 4, false, 4},
		{"deleted before", "please run the tool", "run the tool", 11, false, 4},
		{"start inside the changed run", "run the old tool", "run a tool", 6, false, 4},
		{"end inside the changed run", "run the old tool", "run a tool", 6, true, 5},
		{"unchanged", "same", "same", 2, false, 2},
		{"emoji is one column", "a😀b phrase", "x a😀b phrase", 4, false, 6},
	}
	for _, tc := range cases {
		if got := moveColumn(tc.old, tc.text, tc.col, tc.end); got != tc.want {
			t.Errorf("%s: moveColumn(%q, %q, %d) = %d, want %d", tc.name, tc.old, tc.text, tc.col, got, tc.want)
		}
	}
}

func TestRetrackComments(t *testing.T) {
	pre := []BufferLine{{ID: "a", Text: "one"}, {ID: "b", Text: "two words here"}, {ID: "c", Text: "three"}, {ID: "d", Text: "four"}}
	// Two lines added at the top, "b" edited before its phrase, "c" removed.
	post := []BufferLine{{ID: "n1", Text: "new"}, {ID: "n2", Text: "new"}, {ID: "a", Text: "one"}, {ID: "b", Text: "now two words here"}, {ID: "d", Text: "four"}}
	comments := []Comment{
		{ID: "line", File: "f.md", FromLine: 1, ToLine: 1},
		{ID: "text", File: "f.md", Kind: commentKindText, FromLine: 2, ToLine: 2, FromCol: 4, ToCol: 9}, // "words"
		{ID: "range", File: "f.md", FromLine: 2, ToLine: 4},
		{ID: "gone", File: "f.md", FromLine: 3, ToLine: 3},
		{ID: "other file", File: "g.md", FromLine: 1, ToLine: 1},
		{ID: "old side", File: "f.md", Side: "old", FromLine: 1, ToLine: 1},
		{ID: "resolved", File: "f.md", Resolved: true, FromLine: 1, ToLine: 1},
	}
	placed := retrackComments(comments, "f.md", pre, post)
	if len(placed) != 3 {
		t.Fatalf("placed %v, want the first three comments", placed)
	}
	want := map[string][4]int{
		"line":       {3, 3, 0, 0},
		"text":       {4, 4, 8, 13},
		"range":      {4, 5, 0, 0}, // "c" is gone; the range keeps the lines that are left
		"gone":       {3, 3, 0, 0}, // untouched: the content pass marks it outdated
		"other file": {1, 1, 0, 0},
		"old side":   {1, 1, 0, 0},
		"resolved":   {1, 1, 0, 0},
	}
	for _, c := range comments {
		if got := [4]int{c.FromLine, c.ToLine, c.FromCol, c.ToCol}; got != want[c.ID] {
			t.Errorf("%s: lines/cols %v, want %v", c.ID, got, want[c.ID])
		}
	}
	if got := string([]rune(post[3].Text)[comments[1].FromCol:comments[1].ToCol]); got != "words" {
		t.Errorf("the text comment now covers %q, want %q", got, "words")
	}
}
