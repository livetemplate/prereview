package review

import (
	"testing"
	"time"
)

// TestScopeScan_PacesListings: an idle review lists its scope less and less
// often, up to ScopeScanMax, and starts over when something moves.
func TestScopeScan_PacesListings(t *testing.T) {
	var s scopeScan
	listings := 0
	refs := []FileRef{{Path: "a.md", AbsPath: "/r/a.md"}}
	list := func() []FileRef { listings++; return refs }

	now := time.Unix(1000, 0)
	tick := func(n int, force bool) {
		for range n {
			now = now.Add(LLMStatusPollInterval)
			s.scope(now, force, list)
		}
	}

	s.scope(now, true, list)
	tick(int(time.Minute/LLMStatusPollInterval), false) // one idle minute: 80 ticks
	if idle := listings - 1; idle < 10 || idle > 16 {
		t.Errorf("an idle minute listed the scope %d times, want about one per %v after the backoff (12-14)", idle, ScopeScanMax)
	}

	// The agent signals: listed on that tick, whatever the pause.
	before := listings
	tick(1, true)
	if listings != before+1 {
		t.Errorf("a signal listed the scope %d times, want 1", listings-before)
	}

	// A reviewed file changed: listed again on the next tick.
	tick(8, false) // back off a little
	before = listings
	s.hurry(now)
	tick(1, false)
	if listings != before+1 {
		t.Errorf("after a change the next tick listed %d times, want 1", listings-before)
	}

	// fresh is true only on the tick of a listing.
	if !s.fresh(now) || s.fresh(now.Add(LLMStatusPollInterval)) {
		t.Errorf("fresh = %v on the listing's tick and %v on the next, want true, false", s.fresh(now), s.fresh(now.Add(LLMStatusPollInterval)))
	}

	// A new file enters the scope: the pause starts over.
	tick(40, false)
	refs = append(refs, FileRef{Path: "b.md", AbsPath: "/r/b.md"})
	before = listings
	tick(8, false) // 6s: finds b.md within ScopeScanMax, then lists again soon
	if listings-before < 2 {
		t.Errorf("after the scope grew, 6s listed %d times, want at least 2", listings-before)
	}
	if got := s.scope(now, false, list); len(got) != 2 {
		t.Errorf("scope = %v, want both files", got)
	}
}

// TestScopeScan_SlowListing: a listing that takes long is followed by a pause
// of scopeScanShare times its duration, however short the backoff says.
func TestScopeScan_SlowListing(t *testing.T) {
	var s scopeScan
	listings := 0
	slow := func() []FileRef { listings++; time.Sleep(40 * time.Millisecond); return nil }
	now := time.Unix(1000, 0)
	s.scope(now, true, slow)
	for range 2 { // 1.5s of ticks: under 50 x 40ms = 2s
		now = now.Add(LLMStatusPollInterval)
		s.scope(now, false, slow)
	}
	if listings != 1 {
		t.Errorf("a 40ms listing ran %d times in 1.5s, want 1", listings)
	}
	now = now.Add(time.Second)
	s.scope(now, false, slow)
	if listings != 2 {
		t.Errorf("after the pause: %d listings, want 2", listings)
	}
}
