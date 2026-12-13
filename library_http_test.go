package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/livetemplate/prereview/internal/netaddr"
)

// The library review route starts a process, so a cross-site page (an <img>, a
// link on another origin) must not be able to trigger it, nor a page on a domain
// that DNS-rebinds to this machine (its requests carry that domain as the Host).
func TestLibraryReview_SameOriginOnly(t *testing.T) {
	for _, c := range []struct {
		site, referer string
		ok            bool
	}{
		{"same-origin", "", true},
		{"none", "", true}, // typed or bookmarked
		{"cross-site", "", false},
		{"same-site", "", false},
		{"", "http://127.0.0.1:4000/", true}, // no Fetch Metadata: a same-host Referer
		{"", "http://evil.example/", false},
		{"", "", false},
	} {
		r := httptest.NewRequest("GET", "http://127.0.0.1:4000/_library-review", nil)
		if c.site != "" {
			r.Header.Set("Sec-Fetch-Site", c.site)
		}
		if c.referer != "" {
			r.Header.Set("Referer", c.referer)
		}
		if got := sameOriginNavigation(r); got != c.ok {
			t.Errorf("Sec-Fetch-Site %q, Referer %q: allowed = %v, want %v", c.site, c.referer, got, c.ok)
		}
		w := httptest.NewRecorder()
		if !c.ok {
			guardLibraryRoute(libraryReviewHandler(t.TempDir()))(w, r)
			if w.Code != 403 {
				t.Errorf("Sec-Fetch-Site %q: status %d, want 403", c.site, w.Code)
			}
		}
	}
}

// onPrivateNetwork makes this machine one that is reached at 10.8.0.1, where
// it goes by devbox.vpn.example. evil.example resolves there too.
func onPrivateNetwork(t *testing.T) {
	t.Helper()
	t.Cleanup(netaddr.Stub(netaddr.Sources{
		Env:   func(string) string { return "" },
		Addrs: func() []netaddr.Addr { return []netaddr.Addr{{IP: net.ParseIP("10.8.0.1"), Iface: "wg0"}} },
		Reverse: func(_ context.Context, ip string) []string {
			if ip == "10.8.0.1" {
				return []string{"devbox.vpn.example."}
			}
			return nil
		},
		Forward: func(_ context.Context, name string) []string {
			if name == "devbox.vpn.example" || name == "evil.example" {
				return []string{"10.8.0.1"}
			}
			return nil
		},
		ClientName: func(context.Context, string) string { return "" },
	}))
}

// arrivedOn marks r as received on this machine's private address.
func arrivedOn(r *http.Request) *http.Request {
	addr := &net.TCPAddr{IP: net.ParseIP("10.8.0.1"), Port: 4000}
	return r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, net.Addr(addr)))
}

func TestTrustedHost(t *testing.T) {
	onPrivateNetwork(t)
	for host, want := range map[string]bool{
		"127.0.0.1:4000":           true,
		"localhost:4000":           true,
		"[::1]:4000":               true,
		"10.8.0.1:4000":            true, // the address we were reached on
		"devbox.vpn.example:4000":  true, // and this machine's name there
		"devbox.vpn.example.:4000": true,
		"evil.example:4000":        false, // rebinding: resolves here, isn't us
		"10.0.0.5:4000":            false, // an IP that isn't the one we were reached on
	} {
		r := arrivedOn(httptest.NewRequest("GET", "http://"+host+"/_library-review", nil))
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		if got := trustedHost(r); got != want {
			t.Errorf("Host %s: trusted = %v, want %v", host, got, want)
		}
		if got := sameOriginNavigation(r); got != want {
			t.Errorf("Host %s: same-origin navigation allowed = %v, want %v", host, got, want)
		}
	}
}
