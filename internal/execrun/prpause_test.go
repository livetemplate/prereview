package execrun

import "testing"

func TestPRName(t *testing.T) {
	for url, want := range map[string]string{
		"https://github.com/livetemplate/livetemplate/pull/597": "#597",
		"https://git.example.com/team/app/merge_requests/12":    "#12",
		"https://git.example.com/team/app/review/feature-x":     "https://git.example.com/team/app/review/feature-x",
		"https://git.example.com/":                              "https://git.example.com/",
	} {
		if got := prName(url); got != want {
			t.Errorf("prName(%q) = %q, want %q", url, got, want)
		}
	}
}
