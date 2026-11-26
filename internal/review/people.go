package review

import (
	"errors"
	"mime"
	"net/http"
	"strings"

	"github.com/livetemplate/livetemplate"
)

// People names the person behind each request in a shared session (--shared).
// A proxy the team already runs (Tailscale Serve, oauth2-proxy, Cloudflare
// Access) sets Header on every request it forwards, and overwrites any copy the
// browser sent. prereview only trusts that header because a shared session binds
// to loopback, so every request reaches it through the proxy.
type People struct {
	// Header is the request header that names the person.
	Header string
	// Source says where Header came from, for the startup line: "--user-header"
	// or the team settings file.
	Source string
	// Owner is the host's platform login: whose personal taste profile learns.
	Owner string
	// logins maps a lower-cased header value to a platform login
	// (.prereview-team/people.yml).
	logins map[string]string
}

// NewPeople builds the identity config. logins comes from people.yml and may be
// nil; its keys are matched without regard to case.
func NewPeople(header, source, owner string, logins map[string]string) *People {
	folded := make(map[string]string, len(logins))
	for k, v := range logins {
		folded[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
	}
	return &People{Header: header, Source: source, Owner: owner, logins: folded}
}

// errNoPerson is Identify's error for a request without the identity header.
// People.Require answers such requests with 403 before livetemplate sees them, so
// this only fires if a route skips Require.
var errNoPerson = errors.New("prereview: request has no identity header")

// Login turns a raw header value into the person's id: their platform login when
// people.yml maps it, else the value itself. Tailscale Q-encodes a non-ASCII
// login (RFC 2047), so the value is decoded first. "" means no person.
func (p *People) Login(raw string) string {
	v := strings.TrimSpace(raw)
	if dec, err := new(mime.WordDecoder).DecodeHeader(v); err == nil {
		v = strings.TrimSpace(dec)
	}
	if v == "" {
		return ""
	}
	if login, ok := p.logins[strings.ToLower(v)]; ok && login != "" {
		return login
	}
	return v
}

// person is the login a request carries, or "".
func (p *People) person(r *http.Request) string { return p.Login(r.Header.Get(p.Header)) }

// Identify implements livetemplate.Authenticator: the person becomes the user id
// every action context carries, fan-out included.
func (p *People) Identify(r *http.Request) (string, error) {
	if who := p.person(r); who != "" {
		return who, nil
	}
	return "", errNoPerson
}

// GetSessionGroup keeps one session group per browser, as without --shared: the
// lvt:"persist" fields (drafts, selection, toggled rows) stay per device rather
// than being shared between one person's phone and laptop.
func (p *People) GetSessionGroup(r *http.Request, userID string) (string, error) {
	return (&livetemplate.AnonymousAuthenticator{}).GetSessionGroup(r, userID)
}

// Require refuses any request without the identity header with 403, before it
// reaches next. Behind the proxy every request carries it, so a request without
// it came around the proxy.
func (p *People) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p.person(r) == "" {
			http.Error(w, "Forbidden: this shared review is reached through your team's proxy, which names you with the "+p.Header+" header.", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
