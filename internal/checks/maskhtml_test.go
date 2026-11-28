package checks

import (
	"os"
	"strings"
	"testing"
)

func sentenceLength(t *testing.T) *Rule {
	t.Helper()
	data, err := builtinFS.ReadFile("builtin/sentence-length.yml")
	if err != nil {
		t.Fatal(err)
	}
	return rule(t, string(data))
}

// TestHTMLLayoutHasNoFalseLongSentences: #298. A Markdown page laid out in
// raw HTML (the livetemplate docs home page) reported 24 sentences over 35
// words; none was prose. Tags, <pre> code and one-line labels and link cards
// no longer count.
func TestHTMLLayoutHasNoFalseLongSentences(t *testing.T) {
	src, err := os.ReadFile("testdata/html-layout.md")
	if err != nil {
		t.Fatal(err)
	}
	res := RunInline(sentenceLength(t), NewDoc("index.md", strings.Split(string(src), "\n")))
	for _, f := range res.Findings {
		t.Errorf("line %d:%d: %s", f.Line, f.FromCol, f.Message)
	}
}

func TestMaskHTML(t *testing.T) {
	yml := "extends: existence\ntokens: [very]\n"
	text := strings.Join([]string{
		`<div class="very" data-x='very'>Real very text.</div>`,
		`<pre class="language-go"><code>very := 1`,
		`very++</code></pre>`,
		`<!-- a very long editor note`,
		`     still very hidden -->`,
		`Prose with x <y and very much more.`,
		`<p>Press <kbd>very</kbd> to go.</p>`,
	}, "\n")
	res := run(t, yml, "doc.md", text)
	var got []int
	for _, f := range res.Findings {
		got = append(got, f.Line)
	}
	// Line 1's text and line 6's prose; not the attributes, the <pre>, the
	// comment or the <kbd>.
	if len(got) != 2 || got[0] != 1 || got[1] != 6 {
		t.Fatalf("findings on lines %v, want [1 6]: %+v", got, res.Findings)
	}
	if f := res.Findings[0]; f.FromCol != 37 {
		t.Errorf("line 1 finding at col %d, want 37 (columns must not move)", f.FromCol)
	}
}

func TestHTMLSentenceBreaks(t *testing.T) {
	long := strings.Repeat("word ", 40) + "end."
	twenty := strings.TrimSpace(strings.Repeat("word ", 20))
	for _, tc := range []struct {
		name, text string
		want       int
	}{
		{"a long sentence in a <p> still counts", "<p>" + long + "</p>", 1},
		{"a label doesn't join the next sentence", `<div class="k">` + twenty + `</div> ` + twenty + ".", 0},
		{"one-line link cards don't join", strings.Join([]string{
			`<a href="/a"><span>` + twenty + `</span></a>`,
			`<a href="/b"><span>` + twenty + `</span></a>`,
		}, "\n"), 0},
		{"an inline link mid-sentence doesn't split it", "Read the <a href=\"/x\">guide</a> " + long, 1},
	} {
		res := RunInline(sentenceLength(t), NewDoc("doc.md", strings.Split(tc.text, "\n")))
		if len(res.Findings) != tc.want {
			t.Errorf("%s: %d findings, want %d: %+v", tc.name, len(res.Findings), tc.want, res.Findings)
		}
	}
}
