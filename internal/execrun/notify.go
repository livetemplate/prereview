package execrun

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/livetemplate/prereview/internal/netaddr"
)

// Notifier tells the reviewer a run needs them, wherever they are. A webhook
// is the first; a team with another channel writes one of these.
type Notifier interface {
	Notify(ctx context.Context, n Notice) error
}

// Notice is what a notification carries, and the JSON a webhook is sent. It
// never holds code, a comment's text or a check's output: the webhook is
// another party's server.
type Notice struct {
	Run     string `json:"run"`
	Stage   Stage  `json:"stage"`
	Summary string `json:"summary"`
	// URL is where to go: the review, or the pull request. A review's link
	// holds its access token, so it is set only when the review's address is
	// private (see PrivateLink).
	URL string `json:"url,omitempty"`
	// Text is the notice as one line, for a chat webhook that shows a "text" field.
	Text string `json:"text"`
}

// Webhook posts each notice as JSON to URL. ntfy and Slack's incoming webhooks
// both take it.
type Webhook struct {
	URL    string
	Client *http.Client // http.DefaultClient when nil; each post has its own time limit
}

func (w Webhook) Notify(ctx context.Context, n Notice) error {
	body, err := json.Marshal(n)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	client := w.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("the webhook answered %s", resp.Status)
	}
	return nil
}

// PrivateLink reports whether link is at an address only the reviewer's own
// machines can reach: this machine, or its private network. A link there is safe to
// send through a webhook, because its token is no use to anyone who cannot
// reach the address.
func PrivateLink(link string) bool {
	u, err := url.Parse(link)
	return err == nil && netaddr.PrivateHost(u.Hostname())
}

// LocalLink reports whether link is at this machine's own address, so only a
// browser on this machine can open it.
func LocalLink(link string) bool {
	u, err := url.Parse(link)
	if err != nil {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// notifyReview tells the reviewer a review is waiting for them. The review's
// link holds its access token, so it goes out only when it is private;
// otherwise the notice says how to get it.
func (d Deps) notifyReview(ctx context.Context, r *Run, rv Review) {
	link, hint := rv.Link(), ""
	if !PrivateLink(link) {
		link, hint = "", " (`"+Command+" links` prints the link)"
	}
	summary := reviewSummary[r.Stage]
	if r.PlanFirst && r.Stage == StageGoalReview {
		summary = "The goal and plan are ready for your review."
	}
	d.notify(ctx, r, summary, link, hint)
}

// NotifyStop tells the reviewer the run stopped and waits for them. It does
// not say why: a reason can hold a command's output, and the webhook is
// another party's server.
func (d Deps) NotifyStop(ctx context.Context, r *Run) {
	d.notify(ctx, r, "The run stopped and needs you.", "", " (`"+Command+" exec list` shows it; the terminal says why)")
}

// notify tells the reviewer the run needs them, when the run has a notifier.
// A notice that cannot be sent is said and does not stop the run: the same
// stop is printed at the terminal.
func (d Deps) notify(ctx context.Context, r *Run, summary, link, hint string) {
	if d.Notifier == nil {
		return
	}
	n := Notice{Run: r.ID, Stage: r.Stage, Summary: summary, URL: link, Text: "prereview " + r.ID + ": " + summary + hint}
	if link != "" {
		n.Text += " " + link
	}
	if err := d.Notifier.Notify(ctx, n); err != nil {
		fmt.Fprintf(d.Out, "NOTE   the notification was not sent: %v\n", err)
	}
}
