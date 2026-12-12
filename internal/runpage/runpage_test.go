package runpage

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/livetemplate/prereview/internal/execrun"
	"github.com/livetemplate/prereview/internal/execrun/execruntest"
)

// stop is a stand-in review: it answers with its name and records what posts.
type stop struct {
	srv   *httptest.Server
	posts []string
}

func newStop(t *testing.T, name string) *stop {
	s := &stop{}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			s.posts = append(s.posts, r.URL.Path+" origin="+r.Header.Get("Origin"))
		}
		w.Header().Set("Referrer-Policy", "no-referrer") // as an older review did
		_, _ = io.WriteString(w, name+" "+r.URL.Path)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

type page struct {
	t     *testing.T
	store execrun.Store
	id    string
	url   string
	c     *http.Client
}

func newPage(t *testing.T) *page {
	store := execrun.Store{Root: t.TempDir()}
	r, err := store.Create(execruntest.GitRepo(t), "fix the login", execrun.Options{})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(Server{Store: store, ID: r.ID, Token: "secret", Files: http.NotFoundHandler()})
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	return &page{t: t, store: store, id: r.ID, url: srv.URL, c: &http.Client{Jar: jar}}
}

// stopsAt puts the run at a review served by s.
func (p *page) stopsAt(stage execrun.Stage, s *stop, token string) {
	r, err := p.store.Load(p.id)
	if err != nil {
		p.t.Fatal(err)
	}
	r.Stage, r.ReviewLink, r.ReviewStore = stage, s.srv.URL+"/?token="+token, p.t.TempDir()
	if err := p.store.Save(r); err != nil {
		p.t.Fatal(err)
	}
}

func (p *page) do(method, path, origin string) (int, string, string) {
	if origin == "" {
		return p.doWith(method, path, nil)
	}
	return p.doWith(method, path, map[string]string{"Origin": origin})
}

func (p *page) doWith(method, path string, headers map[string]string) (int, string, string) {
	req, _ := http.NewRequest(method, p.url+path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := p.c.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Request.URL.Path, string(body)
}

// One address serves one stop after another, and a page from an earlier stop
// can no longer act: its posts are refused, never forwarded to the new one.
func TestRunPage_AddressSurvivesStops(t *testing.T) {
	p := newPage(t)
	if code, _, body := p.do("GET", "/?token=secret", ""); code != 200 || !strings.Contains(body, "Plan and goal") {
		t.Fatalf("no review yet: %d %s", code, body)
	}
	one, two := newStop(t, "one"), newStop(t, "two")
	p.stopsAt(execrun.StageGoalReview, one, "t1")
	_, oldPath, body := p.do("GET", "/", "")
	if !strings.HasPrefix(oldPath, "/s/") || body != "one /" {
		t.Fatalf("first stop: %s %q", oldPath, body)
	}
	if code, _, _ := p.do("POST", oldPath, p.url); code != 200 || len(one.posts) != 1 || !strings.Contains(one.posts[0], "origin="+one.srv.URL) {
		t.Fatalf("a post on the current page: %d %v", code, one.posts)
	}
	// The run page's referrer policy is the page's only one, whatever the
	// review sends: a form keeps its Origin only under "same-origin".
	res, err := p.c.Get(p.url + oldPath)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if got := res.Header.Values("Referrer-Policy"); len(got) != 1 || got[0] != "same-origin" {
		t.Errorf("the review page's referrer policy: %v", got)
	}
	p.stopsAt(execrun.StageCodeReview, two, "t2")
	if code, _, _ := p.do("POST", oldPath, p.url); code != http.StatusConflict || len(two.posts) != 0 || len(one.posts) != 1 {
		t.Fatalf("a post from the earlier page: %d, forwarded %v", code, two.posts)
	}
	if code, _, _ := p.do("POST", "/", p.url); code != http.StatusConflict || len(two.posts) != 0 {
		t.Fatalf("a post to the bare address: %d %v", code, two.posts)
	}
	if _, path, body := p.do("GET", oldPath, ""); path == oldPath || body != "two /" {
		t.Fatalf("reloading the old page: %s %q", path, body)
	}
}

func TestRunPage_NeedsTheToken(t *testing.T) {
	p := newPage(t)
	one := newStop(t, "one")
	p.stopsAt(execrun.StageGoalReview, one, "t1")
	for _, path := range []string{"/", "/_run/goal", "/?token=wrong"} {
		if code, _, _ := p.do("GET", path, ""); code != http.StatusForbidden {
			t.Errorf("%s without the token: %d", path, code)
		}
	}
	_, path, _ := p.do("GET", "/?token=secret", "")
	for _, origin := range []string{"", "http://evil.example", "null"} {
		if code, _, _ := p.do("POST", path, origin); code != http.StatusForbidden || len(one.posts) != 0 {
			t.Errorf("a post from origin %q: %d %v", origin, code, one.posts)
		}
	}
	// "null" is refused even beside Sec-Fetch-Site, which plain http to a
	// tailnet name never carries: the pages' "same-origin" referrer policy
	// keeps the real Origin on their own form posts.
	if code, _, _ := p.doWith("POST", path, map[string]string{"Origin": "null", "Sec-Fetch-Site": "same-origin"}); code != http.StatusForbidden || len(one.posts) != 0 {
		t.Errorf("a null-origin post: %d %v", code, one.posts)
	}
	if code, _, _ := p.doWith("GET", "/_run/", nil); code != 200 {
		t.Fatalf("the timeline: %d", code)
	}
	u, _ := url.Parse(p.url)
	if got := p.c.Jar.Cookies(u); len(got) != 1 {
		t.Errorf("cookies = %v", got)
	}
	if _, err := os.Stat(p.store.Dir(p.id)); err != nil {
		t.Fatal(err)
	}
}

// A run with no host says it waits for someone to merge; a run that ended
// with no pull request does not claim one is open.
func TestRunPage_NoHost(t *testing.T) {
	p := newPage(t)
	r, err := p.store.Load(p.id)
	if err != nil {
		t.Fatal(err)
	}
	r.Stage, r.BaseBranch = execrun.StageWatch, "main"
	if err := p.store.Save(r); err != nil {
		t.Fatal(err)
	}
	if _, _, body := p.do("GET", "/?token=secret", ""); !strings.Contains(body, "No host") || !strings.Contains(body, "on main") {
		t.Errorf("watching with no host:\n%s", body)
	}
	r.Stage = execrun.StageDone
	if err := p.store.Save(r); err != nil {
		t.Fatal(err)
	}
	if _, _, body := p.do("GET", "/", ""); !strings.Contains(body, "The change is sent.") || strings.Contains(body, "pull request is open") {
		t.Errorf("done with no pull request:\n%s", body)
	}
}

// Once the reviewer approves a review, its step is done and the next one is
// working, though the run saves the next stage only after the push and the
// pull request. A review still open is the step waiting for the reviewer.
func TestRunPage_ApprovedReviewMovesOn(t *testing.T) {
	p := newPage(t)
	r, err := p.store.Load(p.id)
	if err != nil {
		t.Fatal(err)
	}
	r.Stage, r.ReviewStore = execrun.StagePushReview, t.TempDir()
	if err := p.store.Save(r); err != nil {
		t.Fatal(err)
	}
	now := func() string {
		_, _, body := p.do("GET", "/_run/", "")
		_, rest, _ := strings.Cut(body, `<li class="now">`)
		name, _, _ := strings.Cut(strings.TrimPrefix(rest, `<span class="m">●</span><div class="h"><b>`), "<")
		return name
	}
	p.do("GET", "/?token=secret", "")
	if got := now(); got != "Last review" {
		t.Errorf("before the approval the current step is %q", got)
	}
	events := `{"event":"ready","seq":0}` + "\n" + `{"event":"end","seq":1,"approved":true}` + "\n"
	if err := os.WriteFile(filepath.Join(r.ReviewStore, "events.jsonl"), []byte(events), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := now(); got != "Pull request" {
		t.Errorf("after the approval the current step is %q", got)
	}
}

// The stylesheets of a live review come from the review, which may be a newer
// binary than this server; the timeline page uses this server's own.
func TestRunPage_StylesheetsFollowTheReview(t *testing.T) {
	p := newPage(t)
	own := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "own "+r.URL.Path) })
	srv := httptest.NewServer(Server{Store: p.store, ID: p.id, Token: "secret", Files: own})
	t.Cleanup(srv.Close)
	p.url = srv.URL
	p.do("GET", "/?token=secret", "")
	if _, _, body := p.do("GET", "/prereview.css", ""); body != "own /prereview.css" {
		t.Errorf("with no review: %q", body)
	}
	p.stopsAt(execrun.StageCodeReview, newStop(t, "review"), "t1")
	for _, css := range []string{"/prereview.css", "/pico.min.css"} {
		if _, _, body := p.do("GET", css, ""); body != "review "+css {
			t.Errorf("with a live review, %s = %q", css, body)
		}
	}
}
