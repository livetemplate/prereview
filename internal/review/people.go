package review

import (
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/livetemplate/livetemplate"
)

// People names the person behind each request in a shared session (--shared).
// A proxy the team already runs (Tailscale Serve, oauth2-proxy, Cloudflare
// Access) sets Header on every request it forwards, and overwrites any copy the
// browser sent. prereview only trusts that header because a shared session binds
// to loopback, so every request reaches it through the proxy.
type People struct {
	// AnonymousAuthenticator supplies GetSessionGroup: one session group per
	// browser, as without --shared, so the lvt:"persist" fields (drafts,
	// selection, toggled rows) stay per device rather than being shared between
	// one person's phone and laptop. People's own Identify takes precedence.
	livetemplate.AnonymousAuthenticator
	// Header is the request header that names the person.
	Header string
	// Owner is the host's platform login: whose personal taste profile learns.
	Owner string
	// logins maps a lower-cased header value to a platform login
	// (.prereview-team/people.yml).
	logins map[string]string
	// mapped holds the lower-cased logins people.yml maps to, and the owner's. An
	// unmapped header value equal to one of them is refused: it would pass as
	// that person.
	mapped map[string]bool
}

// NewPeople builds the identity config. logins comes from people.yml and may be
// nil; its keys are matched without regard to case.
func NewPeople(header, owner string, logins map[string]string) *People {
	p := &People{Header: header, Owner: owner,
		logins: make(map[string]string, len(logins)), mapped: make(map[string]bool, len(logins))}
	for k, v := range logins {
		if login := strings.TrimSpace(v); login != "" {
			p.logins[strings.ToLower(strings.TrimSpace(k))] = login
			p.mapped[strings.ToLower(login)] = true
		}
	}
	// The owner's login is reserved too, once people.yml maps anyone: the host's
	// own proxy identity must then be mapped to it, so a stranger whose proxy
	// name happens to equal it can't pass as the host.
	if owner != "" && len(p.logins) > 0 {
		p.mapped[strings.ToLower(owner)] = true
	}
	return p
}

// errNoPerson is Identify's error for a request without the identity header.
// People.Require answers such requests with 403 before livetemplate sees them, so
// this only fires if a route skips Require.
var errNoPerson = errors.New("prereview: request has no identity header")

// wordDecoder decodes RFC 2047 values; it holds no state, so one is shared.
var wordDecoder mime.WordDecoder

// Login turns a raw header value into the person's id: their platform login when
// people.yml maps it, else the value itself. Tailscale Q-encodes a non-ASCII
// login (RFC 2047), so the value is decoded first. "" means no person, including
// an unmapped value that equals a login people.yml maps to: the proxy's names
// and the platform's logins are different namespaces, and such a value would
// otherwise pass as that teammate.
func (p *People) Login(raw string) string {
	v := strings.TrimSpace(raw)
	if dec, err := wordDecoder.DecodeHeader(v); err == nil {
		v = strings.TrimSpace(dec)
	}
	if v == "" {
		return ""
	}
	if login, ok := p.logins[strings.ToLower(v)]; ok {
		return login
	}
	if p.mapped[strings.ToLower(v)] {
		return ""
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

// PeopleFileName is the store's record of who made each comment: one
// {"id","person"} line per comment, appended when the comment first reaches
// comments.csv. It is a sidecar, not a CSV column, because an older binary
// rewrites comments.csv without the columns it doesn't know.
const PeopleFileName = "people.jsonl"

// PeoplePath is the people file of the store whose CSV is at csvPath.
func PeoplePath(csvPath string) string {
	return filepath.Join(filepath.Dir(csvPath), PeopleFileName)
}

// authorRecord is one line of people.jsonl.
type authorRecord struct {
	ID     string `json:"id"`
	Person string `json:"person"`
}

// commentAuthors reads people.jsonl as comment id → person. The first record of
// an id wins: who made a comment never changes, and restoring a deleted comment
// appends its record again.
func commentAuthors(csvPath string) map[string]string {
	out := map[string]string{}
	readJSONL(PeoplePath(csvPath), func(line []byte) {
		var r authorRecord
		if json.Unmarshal(line, &r) != nil || r.ID == "" || r.Person == "" {
			return
		}
		if _, seen := out[r.ID]; !seen {
			out[r.ID] = r.Person
		}
	})
	return out
}

// recordAuthors appends the author of each comment at the added indexes that
// has one. A failure is logged: the comment is saved, only its author is lost.
func recordAuthors(csvPath string, comments []Comment, added []int) {
	var recs []any
	for _, i := range added {
		if a := comments[i].Author; a != "" {
			recs = append(recs, authorRecord{ID: comments[i].ID, Person: a})
		}
	}
	if err := AppendJSONL(PeoplePath(csvPath), recs...); err != nil {
		slog.Warn("record comment authors", "file", PeopleFileName, "err", err)
	}
}
