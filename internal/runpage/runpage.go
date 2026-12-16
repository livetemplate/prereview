// Package runpage serves a run's one address. It shows the run's timeline, and
// forwards to the review that is waiting for the reviewer.
//
// A page a browser loaded for one review must never act on the next one: a tap
// on "Approve and end" would approve something the reviewer has not seen. So a
// review is reached under /s/<its id>/, which the page's socket and form posts
// go to as well, and a request for any id but the current one is refused.
package runpage

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/livetemplate/handcar/gitdiff"
	"github.com/livetemplate/handcar/internal/execrun"
	"github.com/livetemplate/handcar/internal/library"
	"github.com/livetemplate/handcar/internal/proxy"
	rq "github.com/livetemplate/handcar/internal/review"
)

// StateFile holds a run page's address, in the run's folder. It carries the
// page's access token, so it is private.
const StateFile = "page.json"

// State is a run page's address, kept for the run's life.
type State struct {
	Host  string `json:"host"`
	Port  int    `json:"port"`
	Token string `json:"token"`
	PID   int    `json:"pid"`
}

// Load reads the run folder dir's page state.
func Load(dir string) (State, error) {
	var s State
	data, err := os.ReadFile(filepath.Join(dir, StateFile))
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(data, &s)
}

// Save writes the page state.
func Save(dir string, s State) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return library.WriteFileAtomic(filepath.Join(dir, StateFile), data, 0o600)
}

// NewToken is a fresh access token.
func NewToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Server is one run's page.
type Server struct {
	Store execrun.Store
	ID    string
	Token string
	Files http.Handler // the look: /pico.min.css, /handcar.css, /syntax.css, /icon.svg and /fonts/
	// Prefs is the reviewer's preferences file. The page reads its theme on
	// each load, so it looks like their reviews, and its two theme buttons
	// write it. Empty means the default theme and no buttons.
	Prefs string
}

var icons sync.Once

// UseIcons gives the page the review's icons: text holds their templates, by
// the names the review uses. Call it before the first page is served; without
// it the page's buttons show their words alone.
func UseIcons(text string) (err error) {
	icons.Do(func() { _, err = pageTemplate.Parse(text) })
	return err
}

// review is the review that is waiting, if one is.
type review struct {
	id    string // names it in the page's path
	host  string
	token string
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:6])
}

func (s Server) current(r *execrun.Run) (review, bool) {
	if !r.Stage.Review() || r.ReviewLink == "" {
		return review{}, false
	}
	u, err := url.Parse(r.ReviewLink)
	if err != nil {
		return review{}, false
	}
	token := u.Query().Get("token")
	out, err := (execrun.BinReviews{}).Outcome(r.ReviewStore)
	if err != nil || out.State != execrun.ReviewOpen || token == "" {
		return review{}, false
	}
	conn, err := net.DialTimeout("tcp", u.Host, time.Second)
	if err != nil {
		return review{}, false
	}
	conn.Close()
	return review{id: digest(token), host: u.Host, token: token}, true
}

func (s Server) cookie() string { return "handcar-run-" + digest(s.Token) }

func equal(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// sameOrigin reports whether a request that changes something, or opens a
// socket, comes from a page of this server. The pages' "same-origin"
// referrer policy keeps the Origin on a form they post: "no-referrer" made it
// "null", and over plain http to a private-network name no Sec-Fetch-Site is sent.
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	u, err := url.Parse(origin)
	return err == nil && strings.EqualFold(u.Host, r.Host)
}

func (s Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "same-origin")
	reading := r.Method == http.MethodGet || r.Method == http.MethodHead
	upgrade := r.Header.Get("Upgrade") != ""
	if c, err := r.Cookie(s.cookie()); err != nil || !equal(c.Value, s.Token) {
		q := r.URL.Query()
		if !reading || !equal(q.Get("token"), s.Token) {
			http.Error(w, "Forbidden: open the run's address as handcar printed it.", http.StatusForbidden)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: s.cookie(), Value: s.Token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		q.Del("token")
		dest := "/" + strings.TrimLeft(r.URL.EscapedPath(), "/")
		if rest := q.Encode(); rest != "" {
			dest += "?" + rest
		}
		http.Redirect(w, r, dest, http.StatusSeeOther)
		return
	}
	if (!reading || upgrade) && !sameOrigin(r) {
		http.Error(w, "Forbidden: not this page's own origin.", http.StatusForbidden)
		return
	}
	path := r.URL.Path
	stylesheet := (path == "/pico.min.css" || path == "/handcar.css" || path == "/syntax.css" || path == "/icon.svg" || strings.HasPrefix(path, "/fonts/")) && reading
	run, err := s.Store.Load(s.ID)
	if err != nil && !stylesheet {
		http.Error(w, "This run is gone.", http.StatusNotFound)
		return
	}
	var now review
	live := false
	if err == nil {
		now, live = s.current(run)
	}
	// A live review's stylesheets are the review's own: this server may be an
	// older binary than the review, and its copy would not style the review's
	// markup. The timeline page uses this server's.
	if stylesheet && !live {
		s.Files.ServeHTTP(w, r)
		return
	}
	switch {
	case path == answerPath && r.Method == http.MethodPost:
		s.answer(w, r, run, now, live)
	case path == themePath && r.Method == http.MethodPost:
		s.theme(w, r)
	case strings.HasPrefix(path, "/_run/"):
		if !reading {
			http.Error(w, "Not allowed.", http.StatusMethodNotAllowed)
			return
		}
		s.page(w, run, strings.TrimPrefix(path, "/_run/"), now, live, "")
	case path == "/":
		if !reading {
			http.Error(w, "This page is from an earlier step. Reload it.", http.StatusConflict)
			return
		}
		if live {
			http.Redirect(w, r, "/s/"+now.id+"/", http.StatusSeeOther)
			return
		}
		s.page(w, run, "", now, false, "")
	case strings.HasPrefix(path, "/s/"):
		id, rest, _ := strings.Cut(strings.TrimPrefix(path, "/s/"), "/")
		if !live || id != now.id {
			if reading && !upgrade {
				http.Redirect(w, r, "/", http.StatusSeeOther)
				return
			}
			http.Error(w, "This page is from an earlier step. Reload it.", http.StatusConflict)
			return
		}
		s.forward(w, r, now, "/"+rest)
	default:
		// The review page's own files and routes. Nothing here rules on the
		// work except the library's pages, which keep their own key.
		if !live || (!reading && !strings.HasPrefix(path, "/_library-")) {
			http.Error(w, "This page is from an earlier step. Reload it.", http.StatusConflict)
			return
		}
		s.forward(w, r, now, path)
	}
}

// forward passes the request to the review, which knows it by its own token
// and its own origin: this server has checked both.
func (s Server) forward(w http.ResponseWriter, r *http.Request, to review, path string) {
	target := &url.URL{Scheme: "http", Host: to.host}
	rp := &httputil.ReverseProxy{Rewrite: func(p *httputil.ProxyRequest) {
		p.SetURL(target)
		p.Out.URL.Path, p.Out.URL.RawPath = path, ""
		p.Out.Host = target.Host
		if p.Out.Header.Get("Origin") != "" {
			p.Out.Header.Set("Origin", "http://"+target.Host)
		}
		p.Out.AddCookie(&http.Cookie{Name: proxy.ServerCookiePrefix + digest(to.token), Value: to.token})
	}, ModifyResponse: func(res *http.Response) error {
		// This server's referrer policy is the page's only one: a review's
		// own, from an older build, would otherwise come last and win.
		res.Header.Del("Referrer-Policy")
		return nil
	}}
	rp.ServeHTTP(w, r)
}

//go:embed page.html
var pageHTML string

var pageTemplate = template.Must(template.New("run").Parse(pageHTML))

// askStep is one step of a question, with the option the agent recommends
// marked.
type askStep struct {
	rq.QuestionStep
	Options []askOption
}

type askOption struct {
	rq.QuestionOption
	Recommended bool
}

type stepView struct {
	Name, Class, Mark, Note string
}

type view struct {
	// Question is what the run asks on this page, when it waits on an answer
	// here; Problem is what was wrong with the answer just sent.
	Question *rq.QuestionSet
	Problem  string
	// Ask is Question's steps as the card draws them.
	Ask      []askStep
	Theme    rq.ThemeChoice
	CanTheme bool
	Back     string // this page's path, where a theme button returns
	Run      *execrun.Run
	Title    string
	Steps    []stepView
	Last     string
	Waiting  bool
	Open     string
	FileName string
	FileHTML template.HTML // the file, rendered as Markdown
	Note     template.HTML // what the reviewer reads to answer the question
}

// stageNotes say what the run does in a step that holds more than one stage:
// on a pull request it waits on the bots and people, then fixes what they
// said, and "working" reads as stuck opening it.
var stageNotes = map[execrun.Stage]string{
	execrun.StageWatch: "waiting for comments",
	execrun.StageFix:   "fixing comments",
}

var runFiles = map[string]string{"goal": "goal.md", "plan": "plan.md", "decisions": "decisions.md", "questions": "questions.md"}

func (s Server) page(w http.ResponseWriter, run *execrun.Run, name string, now review, live bool, problem string) {
	v := view{Run: run, Title: s.title(run), Waiting: live, Problem: problem}
	if !live && name == "" {
		if q, ok := s.Store.PendingQuestion(run.ID); ok {
			v.Question = &q
			for _, st := range q.Steps {
				as := askStep{QuestionStep: st}
				for i, o := range st.Options {
					as.Options = append(as.Options, askOption{o, st.Recommended != nil && *st.Recommended == i})
				}
				v.Ask = append(v.Ask, as)
			}
			v.Note = gitdiff.RenderMarkdownDoc([]byte(run.PausedNote))
		}
	}
	if live {
		v.Open = "/s/" + now.id + "/"
	}
	if file, ok := runFiles[name]; ok {
		data, err := os.ReadFile(filepath.Join(s.Store.Dir(run.ID), file))
		if errors.Is(err, os.ErrNotExist) {
			data = []byte("Not written yet.")
		}
		v.FileName, v.FileHTML = file, gitdiff.RenderMarkdownDoc(data)
	}
	timeline := s.Store.Timeline(run.ID)
	for _, e := range timeline {
		if e.Note != "" {
			v.Last = e.Note
		}
	}
	started := stepTimes(timeline)
	at := execrun.StepOf(run)
	note := stageNotes[run.Stage]
	if run.Stage == execrun.StageCheck && slices.ContainsFunc(run.Repos(), func(st *execrun.RepoState) bool { return st.CodeApproved != "" }) {
		// The checks run again on what the reviewer approved, before the
		// commit: the run is past the code review, not back before it.
		at = execrun.StepOf(&execrun.Run{Stage: execrun.StageCommit})
		note = "running the checks"
	}
	if approvedStep(run) && at < len(execrun.Steps)-1 {
		// The reviewer approved; the run is on to what that allowed (the push,
		// the pull request) before it saves the next stage.
		at++
	}
	for i, step := range execrun.Steps {
		sv := stepView{Name: step.Name, Class: "todo", Mark: "○"}
		switch {
		case i < at || run.Stage == execrun.StageDone:
			sv.Class, sv.Mark = "ok", "✓"
		case i == at:
			sv.Class, sv.Mark, sv.Note = "now", "●", "working"
			switch {
			case run.Stage == execrun.StageAbandoned:
				sv.Note = "abandoned"
			case run.Stage == execrun.StageDetached:
				sv.Note = "detached: going on by hand"
			case run.Stage == execrun.StagePaused:
				sv.Note = "paused"
			case live:
				sv.Note = "waiting for you"
			case note != "":
				sv.Note = note
			}
		}
		if t := started[i]; !t.IsZero() && sv.Note == "" && sv.Class == "ok" {
			sv.Note = clock(t, time.Now())
		}
		v.Steps = append(v.Steps, sv)
	}
	v.Theme, v.CanTheme, v.Back = rq.ThemeChoiceAt(s.Prefs), s.Prefs != "", "/_run/"+name
	// Rendered whole first: a page that fails partway says so, not a blank 200.
	var page bytes.Buffer
	if err := pageTemplate.Execute(&page, v); err != nil {
		http.Error(w, "The run's page could not be shown: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if problem != "" {
		w.WriteHeader(http.StatusBadRequest)
	}
	_, _ = page.WriteTo(w)
}

// themePath takes a tap on one of the page's two theme buttons.
const themePath = "/_run/theme"

// theme moves the reviewer's saved scheme or mode one step on, as the same
// button does in a review, and returns to the page the button was on.
func (s Server) theme(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil || s.Prefs == "" {
		http.Error(w, "The theme could not be changed.", http.StatusBadRequest)
		return
	}
	if err := rq.CycleSavedTheme(s.Prefs, r.PostForm.Get("cycle")); err != nil {
		http.Error(w, "The theme could not be changed: "+err.Error(), http.StatusBadRequest)
		return
	}
	back := r.PostForm.Get("back")
	if name, ok := strings.CutPrefix(back, "/_run/"); !ok || (name != "" && runFiles[name] == "") {
		back = "/_run/"
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// answerPath takes the answer to the question the run asks on its page.
const answerPath = "/_run/answer"

// answer records the reviewer's answer, sent from the question's form: an
// option for each step (field "s:<step>") or text typed instead ("t:<step>").
// The form names its question, and an answer to any other is refused, as a
// page from an earlier step is.
func (s Server) answer(w http.ResponseWriter, r *http.Request, run *execrun.Run, now review, live bool) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "The answer could not be read.", http.StatusBadRequest)
		return
	}
	var err error
	if r.PostForm.Get("review") != "" {
		// Not an answer: the question opens in a review of the code.
		err = s.Store.ReviewQuestion(run.ID, r.PostForm.Get("id"))
	} else {
		err = s.Store.AnswerQuestion(run.ID, r.PostForm.Get("id"), func(step string) execrun.StepPick {
			return execrun.StepPick{Picked: r.PostForm["s:"+step], Typed: r.PostForm.Get("t:" + step)}
		})
	}
	switch {
	case errors.Is(err, execrun.ErrStaleQuestion):
		http.Error(w, "This question was answered or replaced. Reload the page.", http.StatusConflict)
	case err != nil:
		s.page(w, run, "", now, live, err.Error())
	default:
		http.Redirect(w, r, "/_run/", http.StatusSeeOther)
	}
}

// approvedStep reports whether run r stands at a review the reviewer has
// approved: its step is done, and the run works on the next. A pause or a
// goal change stands inside another step, and is left to it.
func approvedStep(r *execrun.Run) bool {
	switch r.Stage {
	case execrun.StageGoalReview, execrun.StagePlanReview, execrun.StageCodeReview, execrun.StagePushReview:
	default:
		return false
	}
	out, err := (execrun.BinReviews{}).Outcome(r.ReviewStore)
	return err == nil && out.State == execrun.ReviewApproved
}

// stepTimes is when each step last started, read from the timeline in order.
// A move back to an earlier step clears the times after it, as those steps
// run again, so the times read in order down the page. The checks that follow
// an approved code review are the commit's, as the page shows them.
func stepTimes(timeline []execrun.Entry) []time.Time {
	times := make([]time.Time, len(execrun.Steps))
	commit := execrun.StepOf(&execrun.Run{Stage: execrun.StageCommit})
	var prev execrun.Stage
	for _, e := range timeline {
		i := stepIndex(e.Stage)
		if i < 0 {
			continue
		}
		if e.Stage == execrun.StageCheck && prev == execrun.StageCodeReview {
			i = commit
		}
		clear(times[i+1:])
		times[i] = e.At
		prev = e.Stage
	}
	return times
}

// stepIndex is the index in execrun.Steps of the step that holds stage, or -1
// for a stage that belongs to no one step, such as a pause.
func stepIndex(stage execrun.Stage) int {
	for i, step := range execrun.Steps {
		if slices.Contains(step.Stages, stage) {
			return i
		}
	}
	return -1
}

// clock is t as the page shows it: the time, with the date when it is not
// today.
func clock(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	if t.YearDay() == now.YearDay() && t.Year() == now.Year() {
		return t.Format("15:04")
	}
	return t.Format("Jan 2 15:04")
}

// title is the task in a line: the issue's heading, else the prompt.
func (s Server) title(run *execrun.Run) string {
	data, err := os.ReadFile(filepath.Join(s.Store.Dir(run.ID), "input.md"))
	if err != nil {
		return run.Input
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(data)), "\n")
	return strings.TrimPrefix(line, "# ")
}
