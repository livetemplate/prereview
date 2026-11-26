package review

import (
	"testing"

	"github.com/livetemplate/livetemplate"
)

// goneSession is a browser whose tabs are all closed.
type goneSession struct{ calls int }

func (g *goneSession) TriggerAction(string, map[string]interface{}) error {
	g.calls++
	return livetemplate.ErrSessionDisconnected
}

// Two browsers (two groups: two people, or one person's phone and laptop) both
// get every broadcast; before the session set, only the latest to connect did.
func TestBroadcast_ReachesEveryGroup(t *testing.T) {
	sara := &fakeSession{actions: make(chan string, 1)}
	ravi := &fakeSession{actions: make(chan string, 1)}
	c := &PrereviewController{sessions: map[string]livetemplate.Session{"sara-browser": sara, "ravi-browser": ravi}}

	c.broadcast("CommentsChanged")

	for name, s := range map[string]*fakeSession{"sara": sara, "ravi": ravi} {
		select {
		case got := <-s.actions:
			if got != "CommentsChanged" {
				t.Errorf("%s got %q", name, got)
			}
		default:
			t.Errorf("%s's browser got no broadcast", name)
		}
	}
}

// A closed browser leaves the set on the next broadcast, so the set doesn't grow
// with every browser that ever connected.
func TestBroadcast_DropsClosedBrowser(t *testing.T) {
	open := &fakeSession{actions: make(chan string, 2)}
	gone := &goneSession{}
	c := &PrereviewController{sessions: map[string]livetemplate.Session{"open": open, "gone": gone}}

	c.broadcast("CommentsChanged")
	if _, still := c.sessions["gone"]; still {
		t.Fatal("a disconnected group stayed in the set")
	}
	if _, still := c.sessions["open"]; !still {
		t.Fatal("a connected group was dropped")
	}
	c.broadcast("CommentsChanged")
	if gone.calls != 1 {
		t.Fatalf("the closed browser was sent %d broadcasts, want 1", gone.calls)
	}
}

// A group that reconnects while a broadcast is sending keeps its new handle.
func TestBroadcast_KeepsReconnectedGroup(t *testing.T) {
	stale := &goneSession{}
	fresh := &fakeSession{actions: make(chan string, 1)}
	c := &PrereviewController{sessions: map[string]livetemplate.Session{"g": fresh}}

	c.dropSession("g", stale)
	if c.sessions["g"] != livetemplate.Session(fresh) {
		t.Fatal("dropSession removed a handle stored after the failed send")
	}
}
