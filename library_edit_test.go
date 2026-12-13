package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/livetemplate/prereview/internal/review"
)

// The Edit route starts a server that can write a file. It refuses a request
// from another site, and a row the Library does not list, before it starts one.
func TestLibraryEdit_RefusesUnknownRow(t *testing.T) {
	h := guardLibraryRoute(libraryEditHandler(&review.PrereviewController{LibraryDir: t.TempDir()}))
	for _, tc := range []struct {
		name, query, site string
		want              int
	}{
		{"cross-site", "kind=bench&id=notes", "cross-site", 403},
		{"unknown row", "kind=bench&id=notes", "same-origin", 404},
		{"a path, not a row", "kind=path&id=/etc/hosts", "same-origin", 404},
		{"no row", "", "same-origin", 404},
	} {
		r := httptest.NewRequest("GET", "http://127.0.0.1:4000/_library-edit?"+tc.query, nil)
		r.Header.Set("Sec-Fetch-Site", tc.site)
		w := httptest.NewRecorder()
		h(w, r)
		if w.Code != tc.want {
			t.Errorf("%s: status %d, want %d", tc.name, w.Code, tc.want)
		}
	}
}

// Over plain http to a private-network name a browser sends no Sec-Fetch-Site, and this
// server's own Referrer-Policy removes the Referer. The Library's links carry a
// key instead, and the routes take it from a host that is this machine.
func TestLibraryRoutes_LinkKeyOverPlainHTTP(t *testing.T) {
	onPrivateNetwork(t)
	review.SetLibraryLinkKey("s3cret")
	t.Cleanup(func() { review.SetLibraryLinkKey("") })
	h := guardLibraryRoute(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	for _, tc := range []struct {
		name, url, site string
		want            int
	}{
		{"the page's link, no Fetch Metadata", "http://devbox.vpn.example:4000/_library-review?k=s3cret", "", 204},
		{"no key", "http://devbox.vpn.example:4000/_library-review", "", 403},
		{"a wrong key", "http://devbox.vpn.example:4000/_library-review?k=guess", "", 403},
		{"the key on a host that is not this machine", "http://evil.example:4000/_library-review?k=s3cret", "", 403},
		{"cross-site with a wrong key", "http://127.0.0.1:4000/_library-review?k=guess", "cross-site", 403},
		{"same-origin needs no key", "http://127.0.0.1:4000/_library-review", "same-origin", 204},
	} {
		r := arrivedOn(httptest.NewRequest("GET", tc.url, nil))
		if tc.site != "" {
			r.Header.Set("Sec-Fetch-Site", tc.site)
		}
		w := httptest.NewRecorder()
		h(w, r)
		if w.Code != tc.want {
			t.Errorf("%s: status %d, want %d", tc.name, w.Code, tc.want)
		}
	}
	// With no key set, an empty k admits nothing.
	review.SetLibraryLinkKey("")
	r := arrivedOn(httptest.NewRequest("GET", "http://devbox.vpn.example:4000/_library-review?k=", nil))
	w := httptest.NewRecorder()
	h(w, r)
	if w.Code != 403 {
		t.Errorf("no key set: status %d, want 403", w.Code)
	}
}
