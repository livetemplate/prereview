package review

import (
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// An IdentityKind is how a team review proves who sent a request: the contract
// every way of naming a person meets, whatever product the team runs (W1 D2).
// Each kind is safe on exactly one bind, which prereview enforces (D3).
type IdentityKind interface {
	// Name is the kind as settings.yml and --identity spell it.
	Name() string
	// Raw is the identity the request proves, or "" when the kind can't name it.
	Raw(r *http.Request) string
	// Bind is where the kind's identities can be trusted.
	Bind() BindScope
	// Describe says how the kind names people, for the startup line and a 403.
	Describe() string
}

// BindScope is where a team review listens.
type BindScope int

const (
	// BindLoopback: only this machine reaches prereview, through a proxy here.
	BindLoopback BindScope = iota
	// BindTailnet: only the tailnet reaches prereview, on this host's tailnet IP.
	BindTailnet
)

// The trust kinds W1 builds. signed-token is reserved for a later workstream.
const (
	KindNetwork     = "network"
	KindProxyHeader = "proxy-header"
)

// KnownKinds lists the trust kinds, for settings validation and error messages.
var KnownKinds = []string{KindNetwork, KindProxyHeader}

// KnownIdentityHeaders are headers that common identity-aware proxies set and
// overwrite: Tailscale Serve, oauth2-proxy, Cloudflare Access, and the
// Remote-User family (Authelia, Authentik, Caddy, nginx auth_request). Team
// settings may only name one of these; any other header must come from
// --identity, so a cloned repo can't name a header a browser sets freely.
var KnownIdentityHeaders = []string{
	"Tailscale-User-Login",
	"X-Forwarded-User",
	"X-Forwarded-Email",
	"X-Auth-Request-User",
	"X-Auth-Request-Email",
	"Cf-Access-Authenticated-User-Email",
	"Remote-User",
	"X-Remote-User",
}

// IdentitySetting is the `identity` block of the team settings, or the value of
// --identity (`<kind>[:<header>]`).
type IdentitySetting struct {
	Kind   string `yaml:"kind"`
	Header string `yaml:"header"`
}

// ParseIdentityFlag reads --identity's `<kind>[:<header>]`.
func ParseIdentityFlag(v string) IdentitySetting {
	kind, header, _ := strings.Cut(v, ":")
	return IdentitySetting{Kind: strings.TrimSpace(kind), Header: strings.TrimSpace(header)}
}

// Build checks the setting and makes its kind; the one place a kind name turns
// into a kind. fromRepo is true for the team settings: a repo may then name
// only a known header, because a cloned repo could otherwise name one any
// browser sets, such as User-Agent. lookup names a tailnet peer, for network.
func (s IdentitySetting) Build(fromRepo bool, lookup func(ip string) (string, error)) (IdentityKind, error) {
	switch s.Kind {
	case KindNetwork:
		if s.Header != "" {
			return nil, fmt.Errorf("identity kind %s reads no header, so it can't take %q", KindNetwork, s.Header)
		}
		return NewNetwork(lookup), nil
	case KindProxyHeader:
		if s.Header == "" {
			return nil, fmt.Errorf("identity kind %s needs the header your proxy names people with (one of %s)", KindProxyHeader, strings.Join(KnownIdentityHeaders, ", "))
		}
		known := slices.ContainsFunc(KnownIdentityHeaders, func(h string) bool { return strings.EqualFold(h, s.Header) })
		if fromRepo && !known {
			return nil, fmt.Errorf("%s names header %q, which isn't one prereview knows a proxy to overwrite (%s). If your proxy sets and overwrites it, pass --identity %s:%s", TeamSettingsFile, s.Header, strings.Join(KnownIdentityHeaders, ", "), KindProxyHeader, s.Header)
		}
		return ProxyHeader{Header: s.Header}, nil
	}
	return nil, fmt.Errorf("unknown identity kind %q: use one of %s", s.Kind, strings.Join(KnownKinds, ", "))
}

// ProxyHeader is the proxy-header kind: a proxy on this machine names the
// person in Header, which it overwrites on every request. Anyone who reaches
// the port could set the header, so it binds loopback only.
type ProxyHeader struct{ Header string }

func (k ProxyHeader) Name() string               { return KindProxyHeader }
func (k ProxyHeader) Raw(r *http.Request) string { return r.Header.Get(k.Header) }
func (k ProxyHeader) Bind() BindScope            { return BindLoopback }
func (k ProxyHeader) Describe() string {
	return "the " + k.Header + " header your proxy sets"
}

// networkTTL is how long a whois answer is reused, so a device removed from
// the tailnet loses access within a minute rather than at the session's end.
const networkTTL = time.Minute

// Network is the network kind: the tailnet names the peer from its address. It
// reads no header, so a client can't forge one, and it binds the tailnet IP
// only, so every peer has a tailnet address to look up.
type Network struct {
	lookup func(ip string) (string, error) // names the user behind a tailnet IP (netaddr.Whois)

	mu       sync.Mutex
	cache    map[string]networkHit
	inflight map[string]*networkCall
	now      func() time.Time // tests set it
}

type networkHit struct {
	login string
	at    time.Time
}

// networkCall is one lookup in progress, shared by every request from its IP
// that arrives meanwhile: a page load's parallel requests run one whois.
type networkCall struct {
	done  chan struct{}
	login string
	err   error
}

// NewNetwork is the network kind asking lookup.
func NewNetwork(lookup func(ip string) (string, error)) *Network {
	return &Network{lookup: lookup, cache: map[string]networkHit{}, inflight: map[string]*networkCall{}, now: time.Now}
}

func (k *Network) Name() string     { return KindNetwork }
func (k *Network) Bind() BindScope  { return BindTailnet }
func (k *Network) Describe() string { return "your tailnet login" }

// Raw looks up the peer's IP. The answer is cached per IP, not per address:
// every connection, the WebSocket upgrade included, comes from a new port. A
// failure isn't cached, so a tailscaled blip doesn't lock anyone out.
func (k *Network) Raw(r *http.Request) string {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	k.mu.Lock()
	if hit, ok := k.cache[ip]; ok && k.now().Sub(hit.at) < networkTTL {
		k.mu.Unlock()
		return hit.login
	}
	call, waiting := k.inflight[ip]
	if !waiting {
		call = &networkCall{done: make(chan struct{})}
		k.inflight[ip] = call
	}
	k.mu.Unlock()

	if waiting {
		<-call.done
	} else {
		call.login, call.err = k.lookup(ip)
		k.mu.Lock()
		delete(k.inflight, ip)
		if call.err == nil {
			k.cache[ip] = networkHit{login: call.login, at: k.now()}
		}
		k.mu.Unlock()
		close(call.done)
		if call.err != nil {
			slog.Warn("team review: can't name a tailnet peer", "err", call.err)
		}
	}
	if call.err != nil {
		return ""
	}
	return call.login
}
