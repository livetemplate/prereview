package review

import (
	"sync"
	"time"

	"github.com/livetemplate/prereview/internal/checks"
)

// Checks while the reviewer types (#304 M3).
//
// A check can start a process (a command rule, Vale), so Checks do not run on
// each batch of edit ops. They run once the reviewer has stopped typing for
// EditChecksQuiet. Until then the results on screen are the last run's: a
// finding on a line that did not change stays on that line, by the line's id,
// and a finding on a line that changed is hidden, because it is a result of
// text that is gone.

// EditChecksQuiet is how long after the last edit op Checks run. A timing knob
// like EditSettle: PREREVIEW_EDIT_CHECKS_QUIET overrides it (ApplyAgentTimingEnv).
var EditChecksQuiet = 300 * time.Millisecond

// editChecksQuiet holds one timer per file that has an edit Checks have not
// seen yet.
type editChecksQuiet struct {
	mu     sync.Mutex
	timers map[string]*time.Timer
}

// deferChecks starts, or restarts, the quiet period for path. When it ends,
// every tab applies Checks to the text then on screen.
func (c *PrereviewController) deferChecks(path string) {
	q := &c.checksQuiet
	q.mu.Lock()
	defer q.mu.Unlock()
	if t := q.timers[path]; t != nil {
		t.Stop()
	}
	if q.timers == nil {
		q.timers = map[string]*time.Timer{}
	}
	var t *time.Timer
	t = time.AfterFunc(EditChecksQuiet, func() {
		q.mu.Lock()
		current := q.timers[path] == t
		if current {
			delete(q.timers, path)
		}
		q.mu.Unlock()
		if current { // a newer edit restarted the wait: its timer does the run
			c.broadcast("ChecksUpdated")
		}
	})
	q.timers[path] = t
}

// checksDeferred reports whether path has an edit Checks have not seen yet.
func (c *PrereviewController) checksDeferred(path string) bool {
	q := &c.checksQuiet
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.timers[path] != nil
}

// carryFindings returns fc as it stands after an edit that turned the lines pre
// into post, with no new run. A finding whose lines all kept their id and their
// text moves with them. Any other finding goes: the next run decides it.
func carryFindings(fc *FileChecks, pre, post []BufferLine) *FileChecks {
	if fc == nil {
		return nil
	}
	was := make(map[string]string, len(pre))
	for _, l := range pre {
		was[l.ID] = l.Text
	}
	// now maps a line number before the edit to its number after it, for the
	// lines that are unchanged.
	at := make(map[string]int, len(post))
	for i, l := range post {
		if text, ok := was[l.ID]; ok && text == l.Text {
			at[l.ID] = i + 1
		}
	}
	now := func(line int) int {
		if line < 1 || line > len(pre) {
			return 0
		}
		return at[pre[line-1].ID]
	}
	out := *fc
	out.Results = make([]checks.Result, len(fc.Results))
	for i, r := range fc.Results {
		out.Results[i] = r
		if len(r.Findings) == 0 {
			continue
		}
		kept := make([]checks.Finding, 0, len(r.Findings))
		for _, f := range r.Findings {
			first := now(f.Line)
			ok := first > 0
			// The lines of a finding stay together, in order.
			for ln := f.Line + 1; ok && ln <= f.EndLine; ln++ {
				ok = now(ln) == first+ln-f.Line
			}
			if !ok {
				continue
			}
			f.Line, f.EndLine = first, first+f.EndLine-f.Line
			kept = append(kept, f)
		}
		out.Results[i].Findings = kept
	}
	return &out
}
