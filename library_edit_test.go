package main

import (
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
