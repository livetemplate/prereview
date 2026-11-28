package main

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
)

func TestDescribeSitesShortensLongLists(t *testing.T) {
	var us []*url.URL
	for p := 8000; p < 8012; p++ {
		us = append(us, &url.URL{Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", p), Path: "/"})
	}
	got := describeSites(us)
	if !strings.HasSuffix(got, "and 7 more") || strings.Count(got, "http://") != 5 {
		t.Errorf("describeSites = %q, want five sites and \"and 7 more\"", got)
	}
}
