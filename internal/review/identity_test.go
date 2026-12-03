package review

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fromAddr is a request from a peer at addr (ip:port).
func fromAddr(addr string) *http.Request {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = addr
	return r
}

// The network kind names a peer from its address. It caches per IP, because
// each connection comes from a new port, for a minute, and never caches a
// failure. A peer it can't name gets 403.
func TestNetworkIdentity(t *testing.T) {
	calls := map[string]int{}
	fail := false
	k := NewNetwork(func(ip string) (string, error) {
		calls[ip]++
		if fail || ip == "100.64.0.9" {
			return "", errors.New("a tagged device has no user")
		}
		return "sara@acme.dev", nil
	})
	clock := time.Unix(1000, 0)
	k.now = func() time.Time { return clock }

	if got := k.Raw(fromAddr("100.64.0.7:50001")); got != "sara@acme.dev" {
		t.Fatalf("a user's device: %q", got)
	}
	if got := k.Raw(fromAddr("100.64.0.7:50002")); got != "sara@acme.dev" || calls["100.64.0.7"] != 1 {
		t.Fatalf("same IP, new port: %q after %d lookups, want one lookup", got, calls["100.64.0.7"])
	}

	clock = clock.Add(networkTTL)
	k.Raw(fromAddr("100.64.0.7:50003"))
	if calls["100.64.0.7"] != 2 {
		t.Fatalf("after the TTL: %d lookups, want a fresh one", calls["100.64.0.7"])
	}

	if got := k.Raw(fromAddr("100.64.0.8:1")); got != "sara@acme.dev" {
		t.Fatalf("another peer: %q", got)
	}
	fail = true
	if got := k.Raw(fromAddr("100.64.0.5:1")); got != "" {
		t.Fatalf("a failed lookup: %q, want no person", got)
	}
	fail = false
	if got := k.Raw(fromAddr("100.64.0.5:2")); got != "sara@acme.dev" || calls["100.64.0.5"] != 2 {
		t.Fatalf("after a failure: %q in %d lookups, want the failure not cached", got, calls["100.64.0.5"])
	}

	p := NewPeople(k, "", nil, nil)
	h := p.Require(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, fromAddr("100.64.0.9:1"))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "tailnet login") {
		t.Fatalf("a tagged device: %d %q, want a 403 naming the tailnet", rec.Code, rec.Body.String())
	}
}

// Build refuses settings no kind can honour, a repo may name only a header a
// known proxy overwrites, and each kind binds where it is safe.
func TestIdentitySetting_Build(t *testing.T) {
	for _, tc := range []struct {
		s        IdentitySetting
		fromRepo bool
		want     string // "" = accepted; else a substring of the error
	}{
		{IdentitySetting{Kind: KindNetwork}, true, ""},
		{IdentitySetting{Kind: KindProxyHeader, Header: "x-forwarded-user"}, true, ""},
		{IdentitySetting{Kind: KindProxyHeader, Header: "X-Custom"}, false, ""},
		{IdentitySetting{Kind: KindProxyHeader, Header: "User-Agent"}, true, "--identity proxy-header:User-Agent"},
		{IdentitySetting{Kind: KindProxyHeader}, true, "needs the header"},
		{IdentitySetting{Kind: KindNetwork, Header: "X-User"}, false, "reads no header"},
		{IdentitySetting{Kind: "tailscale"}, true, "network, proxy-header"},
	} {
		kind, err := tc.s.Build(tc.fromRepo, nil)
		if tc.want == "" && (err != nil || kind.Name() != tc.s.Kind) || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%+v (repo %v): %v, err = %v, want %q", tc.s, tc.fromRepo, kind, err, tc.want)
		}
	}
	if (ProxyHeader{}).Bind() != BindLoopback || NewNetwork(nil).Bind() != BindTailnet {
		t.Fatal("proxy-header must bind loopback and network the tailnet")
	}
	if got := ParseIdentityFlag("proxy-header: X-Forwarded-User"); got != (IdentitySetting{Kind: KindProxyHeader, Header: "X-Forwarded-User"}) {
		t.Fatalf("ParseIdentityFlag = %+v", got)
	}
}

// A page load's parallel requests from one IP share one whois.
func TestNetworkIdentity_OneLookupPerBurst(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	k := NewNetwork(func(string) (string, error) {
		calls.Add(1)
		<-release
		return "sara@acme.dev", nil
	})
	var wg sync.WaitGroup
	got := make([]string, 6)
	for i := range got {
		wg.Add(1)
		go func() { defer wg.Done(); got[i] = k.Raw(fromAddr(fmt.Sprintf("100.64.0.7:%d", 50000+i))) }()
	}
	for k.inflightLen() == 0 {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond) // let the rest queue behind the first
	close(release)
	wg.Wait()
	if n := calls.Load(); n != 1 || slices.ContainsFunc(got, func(s string) bool { return s != "sara@acme.dev" }) {
		t.Fatalf("%d lookups, logins %v; want one lookup naming everyone", n, got)
	}
}

func (k *Network) inflightLen() int { k.mu.Lock(); defer k.mu.Unlock(); return len(k.inflight) }
