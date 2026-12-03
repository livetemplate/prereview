package review

import (
	"errors"
	"github.com/livetemplate/prereview/internal/library"
	"log/slog"
	"mime"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/livetemplate/livetemplate"
)

// People names the person behind each request in a team review: someone the
// trust kind names (W1 D2) and, when the team lists members in people.yml, one
// of them. Without people.yml entries, a team review comes only from --identity,
// so anyone the kind names gets in under their raw identity.
type People struct {
	// AnonymousAuthenticator supplies GetSessionGroup: one session group per
	// browser, as in a team of 1, so the lvt:"persist" fields (drafts,
	// selection, toggled rows) stay per device rather than being shared between
	// one person's phone and laptop. People's own Identify takes precedence.
	livetemplate.AnonymousAuthenticator
	// Kind proves who sent a request.
	Kind IdentityKind
	// Owner is the host's platform login: whose personal taste profile learns.
	Owner string
	// logins maps a lower-cased raw identity to a platform login
	// (.prereview-team/people.yml). Non-empty means members only.
	logins map[string]string
	// mine are the host's own identities (settings.yml, D16), lower-cased: a
	// request named with one is the owner, whatever people.yml says.
	mine map[string]bool
}

// NewPeople builds the identity config. logins comes from people.yml and may be
// nil; mine are the host's own identities, which name the owner. Both match
// without regard to case, and mine count only when there is an owner.
func NewPeople(kind IdentityKind, owner string, logins map[string]string, mine []string) *People {
	p := &People{Kind: kind, Owner: owner, logins: make(map[string]string, len(logins)), mine: map[string]bool{}}
	for k, v := range logins {
		if login := strings.TrimSpace(v); login != "" {
			p.logins[strings.ToLower(strings.TrimSpace(k))] = login
		}
	}
	if owner != "" {
		for _, id := range mine {
			if id = strings.TrimSpace(id); id != "" {
				p.mine[strings.ToLower(id)] = true
			}
		}
	}
	return p
}

// MembersOnly reports whether people.yml lists the team: then only its
// identities get in.
func (p *People) MembersOnly() bool { return len(p.logins) > 0 }

// Describe says how people are named, for "Who you are"; "" in a team of 1.
func (p *People) Describe() string {
	if p == nil {
		return ""
	}
	return p.Kind.Describe()
}

// NamesOwner reports whether anything names the owner: their own identities,
// or a people.yml entry for their login. Without it the host's browser comes in
// as a teammate or gets 403.
func (p *People) NamesOwner() bool {
	if p == nil || p.Owner == "" {
		return false
	}
	if len(p.mine) > 0 {
		return true
	}
	for _, login := range p.logins {
		if strings.EqualFold(login, p.Owner) {
			return true
		}
	}
	return false
}

// OwnerLogin is the host's login, "" in a team of 1 (a nil People).
func (p *People) OwnerLogin() string {
	if p == nil {
		return ""
	}
	return p.Owner
}

// errNoPerson is Identify's error for a request the kind can't name or the team
// doesn't admit. People.Require answers such requests with 403 before
// livetemplate sees them, so this only fires if a route skips Require.
var errNoPerson = errors.New("prereview: request names no member of this team review")

// wordDecoder decodes RFC 2047 values; it holds no state, so one is shared.
var wordDecoder mime.WordDecoder

// Login turns a raw identity into the person's id: the owner's login when it is
// one of the host's identities, their platform login when people.yml maps it, else the identity itself when the team lists no members.
// Tailscale Serve Q-encodes a non-ASCII login (RFC 2047), so the value is
// decoded first. "" means no person: an empty identity, one people.yml doesn't
// list, or, with no list, one equal to the owner's login. The kind's names and
// the platform's logins are different namespaces, so such an identity would
// otherwise pass as the host.
func (p *People) Login(raw string) string {
	v := strings.TrimSpace(raw)
	if dec, err := wordDecoder.DecodeHeader(v); err == nil {
		v = strings.TrimSpace(dec)
	}
	if v == "" {
		return ""
	}
	if p.mine[strings.ToLower(v)] {
		return p.Owner // the host's own settings win over people.yml
	}
	if login, ok := p.logins[strings.ToLower(v)]; ok {
		return login
	}
	if p.MembersOnly() || sameLogin(v, p.Owner) {
		return ""
	}
	return v
}

// person is the login a request carries, or "".
func (p *People) person(r *http.Request) string { return p.Login(p.Kind.Raw(r)) }

// Identify implements livetemplate.Authenticator: the person becomes the user id
// every action context carries, fan-out included.
func (p *People) Identify(r *http.Request) (string, error) {
	if who := p.person(r); who != "" {
		return who, nil
	}
	return "", errNoPerson
}

// Require refuses, with 403 and before next, any request the kind can't name
// or the team doesn't admit.
func (p *People) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := p.Kind.Raw(r)
		if p.Login(raw) != "" {
			next.ServeHTTP(w, r)
			return
		}
		msg := "Forbidden: this team review names people by " + p.Kind.Describe() + ", and couldn't name you."
		if strings.TrimSpace(raw) != "" {
			msg = "Forbidden: " + raw + " isn't a member of this team review. Ask the host to add you to " + PeopleFile + "."
		}
		http.Error(w, msg, http.StatusForbidden)
	})
}

// PeopleFileName is the store's record of who made each comment: one
// {"id","person"} line per comment, appended when the comment first reaches
// comments.csv. It is a sidecar, not a CSV column, because an older binary
// rewrites comments.csv without the columns it doesn't know.
const PeopleFileName = library.PeopleFile

// PeoplePath is the people file of the store whose CSV is at csvPath.
func PeoplePath(csvPath string) string {
	return filepath.Join(filepath.Dir(csvPath), PeopleFileName)
}

// commentAuthors reads people.jsonl as comment id → person.
func commentAuthors(csvPath string) map[string]string {
	authors, _ := library.CommentAuthors(filepath.Dir(csvPath))
	return authors
}

// recordAuthors appends the author of each comment at the added indexes that
// has one. A failure is logged: the comment is saved, only its author is lost.
func recordAuthors(csvPath string, comments []Comment, added []int) {
	var recs []any
	for _, i := range added {
		if a := comments[i].Author; a != "" {
			recs = append(recs, library.PeopleRecord{ID: comments[i].ID, Person: a})
		}
	}
	if err := AppendJSONL(PeoplePath(csvPath), recs...); err != nil {
		slog.Warn("record comment authors", "file", PeopleFileName, "err", err)
	}
}
