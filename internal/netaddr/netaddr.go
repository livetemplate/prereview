// Package netaddr decides which address the review server binds and which
// other URLs it advertises, so a review on a remote machine can be opened from
// another device over a private network without being put on a public one.
package netaddr

// The default bind is 127.0.0.1: right on a laptop, useless on a remote machine
// the reviewer opens from a phone. --host 0.0.0.0 fixes that by putting the
// source diff on every interface, a public one included.
//
// A VPN is the better answer: a private network whose addresses only the
// reviewer's own devices reach. prereview does not assume which VPN. On an SSH
// session the session itself names the address of this machine the reviewer's
// device reached, and when that address is a VPN tunnel's the review binds it.
//
// A LAN is private too, but shared: an office or a cafe network reaches the
// same address, over plain HTTP. So a LAN address is never bound by default.
// The warning names it, and --host binds it when the reviewer decides to.
// What tells the two apart is the interface, not the address or a vendor: a
// tunnel is point-to-point, Ethernet and Wi-Fi are broadcast.

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// lookupTimeout bounds each name lookup: they run on the launch path.
const lookupTimeout = 2 * time.Second

// sharedRange is 100.64.0.0/10 (RFC 6598). Carriers use it for NAT and several
// VPNs draw their machines' addresses from it; like the RFC 1918 ranges it is
// not routed on the public internet.
var sharedRange = func() *net.IPNet {
	_, n, _ := net.ParseCIDR("100.64.0.0/10")
	return n
}()

// PrivateIP reports whether ip is in a range the public internet does not
// route: RFC 1918, the shared range, or an IPv6 unique local address.
func PrivateIP(ip net.IP) bool {
	return ip != nil && (ip.IsPrivate() || sharedRange.Contains(ip))
}

// Addr is one address of this machine and the interface that holds it. Tunnel
// is set for a point-to-point interface, which is what a VPN's is.
type Addr struct {
	IP     net.IP
	Iface  string
	Tunnel bool
}

// Reach is how the reviewer's device reached this machine: the private
// address, its name when it has one, and whether that address is a VPN
// tunnel's. The zero Reach is "not over a private network".
type Reach struct {
	IP, Name string
	Tunnel   bool
}

// Sources is where this package reads the machine's state. Tests replace it
// (Stub); nothing else does.
type Sources struct {
	// Env reads an environment variable.
	Env func(string) string
	// Addrs lists the addresses of the interfaces that are up.
	Addrs func() []Addr
	// Reverse is the names DNS gives for an address; Forward the addresses it
	// gives for a name.
	Reverse func(ctx context.Context, ip string) []string
	Forward func(ctx context.Context, name string) []string
	// ClientName is the name a VPN client on this machine reports for ip, ""
	// when there is none.
	ClientName func(ctx context.Context, ip string) string
}

var (
	mu    sync.Mutex
	src   = systemSources()
	names = map[string]string{} // NameOf's results by address, "" included
)

// Stub replaces the sources and forgets what was looked up; the returned func
// puts the system's back. For tests.
func Stub(s Sources) (restore func()) {
	mu.Lock()
	defer mu.Unlock()
	old := src
	src, names = s, map[string]string{}
	return func() {
		mu.Lock()
		defer mu.Unlock()
		src, names = old, map[string]string{}
	}
}

func sources() Sources {
	mu.Lock()
	defer mu.Unlock()
	return src
}

func systemSources() Sources {
	return Sources{
		Env:   os.Getenv,
		Addrs: interfaceAddrs,
		Reverse: func(ctx context.Context, ip string) []string {
			out, _ := net.DefaultResolver.LookupAddr(ctx, ip)
			return out
		},
		Forward: func(ctx context.Context, name string) []string {
			out, _ := net.DefaultResolver.LookupHost(ctx, name)
			return out
		},
		ClientName: vpnClientName,
	}
}

func interfaceAddrs() []Addr {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []Addr
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipnet, ok := a.(*net.IPNet); ok {
				out = append(out, Addr{IP: ipnet.IP, Iface: iface.Name, Tunnel: iface.Flags&net.FlagPointToPoint != 0})
			}
		}
	}
	return out
}

// vpnClientName asks a VPN client that names its machines for the name of ip.
// DNS often has no reverse record for a VPN address, and then the client is the
// only place the name is. One client is known: the tailscale CLI. Any failure
// (no CLI, not logged in, another address) is "".
func vpnClientName(ctx context.Context, ip string) string {
	// exec.CommandContext kills the child at the deadline, so a stuck daemon
	// cannot hang the launch.
	out, err := exec.CommandContext(ctx, "tailscale", "status", "--json").Output()
	if err != nil {
		return ""
	}
	var status struct {
		Self struct {
			DNSName      string   `json:"DNSName"`
			TailscaleIPs []string `json:"TailscaleIPs"`
		} `json:"Self"`
	}
	if err := json.Unmarshal(out, &status); err != nil {
		return ""
	}
	for _, have := range status.Self.TailscaleIPs {
		if have == ip {
			return status.Self.DNSName
		}
	}
	return ""
}

// Reached is the private address of this machine that the reviewer's device
// reached it on.
//
// The address comes from the SSH session: SSH_CONNECTION's third field is the
// server's side of the connection, so it is an address the device has already
// reached, on whatever network that was. It counts only when it is private and
// still on an interface. A session that came in over IPv6 gives the IPv4
// address of the same interface, which is the one prereview binds and prints.
func Reached() Reach {
	s := sources()
	fields := strings.Fields(s.Env("SSH_CONNECTION"))
	if len(fields) < 3 {
		return Reach{}
	}
	server := net.ParseIP(fields[2])
	if !PrivateIP(server) {
		return Reach{}
	}
	addrs := s.Addrs()
	var on *Addr
	for i, a := range addrs {
		if a.IP.Equal(server) {
			on = &addrs[i]
			break
		}
	}
	if on == nil {
		return Reach{} // an old session's address: no longer this machine's
	}
	ip := ""
	if v4 := server.To4(); v4 != nil {
		ip = v4.String()
	} else {
		for _, a := range addrs {
			if v4 := a.IP.To4(); v4 != nil && a.Iface == on.Iface && PrivateIP(v4) {
				ip = v4.String()
				break
			}
		}
	}
	if ip == "" {
		return Reach{}
	}
	return Reach{IP: ip, Name: NameOf(ip), Tunnel: on.Tunnel}
}

// containerBridges are interface-name prefixes of networks that live inside
// this machine: private addresses no other device can reach.
var containerBridges = []string{"docker", "br-", "veth", "virbr", "cni", "podman", "lxc"}

// Private lists this machine's private IPv4 addresses that another device
// might reach: those of interfaces that are up, without loopback and container
// bridges.
func Private() []string {
	var out []string
next:
	for _, a := range sources().Addrs() {
		v4 := a.IP.To4()
		if v4 == nil || !PrivateIP(v4) {
			continue
		}
		for _, p := range containerBridges {
			if strings.HasPrefix(a.Iface, p) {
				continue next
			}
		}
		out = append(out, v4.String())
	}
	return out
}

// NameOf is the name this machine goes by at ip, "" when it has none. A name
// counts only when looking it up gives ip back, so a stale reverse record or a
// bare hostname that resolves elsewhere is never advertised. The result is
// kept for the life of the process.
func NameOf(ip string) string {
	mu.Lock()
	name, ok := names[ip]
	s := src
	mu.Unlock()
	if ok {
		return name
	}
	// The VPN client's answer comes from this machine, a reverse record from
	// whoever runs the resolver, so the client's name is tried first.
	var candidates []string
	ctx, cancel := context.WithTimeout(context.Background(), lookupTimeout)
	if n := s.ClientName(ctx, ip); n != "" {
		candidates = append(candidates, n)
	}
	cancel()
	ctx, cancel = context.WithTimeout(context.Background(), lookupTimeout)
	candidates = append(candidates, s.Reverse(ctx, ip)...)
	cancel()
	ctx, cancel = context.WithTimeout(context.Background(), lookupTimeout)
	defer cancel()
	for _, c := range candidates {
		c = cleanHost(c)
		if c == "" || net.ParseIP(c) != nil {
			continue
		}
		for _, back := range s.Forward(ctx, c) {
			if back == ip {
				name = c
				break
			}
		}
		if name != "" {
			break
		}
	}
	mu.Lock()
	names[ip] = name
	mu.Unlock()
	return name
}

func cleanHost(h string) string { return strings.TrimSuffix(strings.ToLower(h), ".") }

// OwnName reports whether host is the name this machine goes by at ip. It is
// the test for a Host header that is a name: under DNS rebinding an attacker's
// name resolves here too, so resolving the header proves nothing, and only the
// name prereview found for its own address is trusted.
func OwnName(host, ip string) bool {
	host = cleanHost(host)
	return host != "" && net.ParseIP(ip) != nil && host == NameOf(ip)
}

// PrivateHost reports whether host (a hostname or an IP literal, no port)
// names an address that only the reviewer's own machines are expected to
// reach: localhost, a loopback address, an address in the shared range, one of
// this machine's VPN tunnel addresses, or this machine's own name at such an
// address. A link to such a host is no use to anyone who cannot reach it, so
// it may leave the machine (a webhook).
//
// It is the same line the automatic bind draws, and narrower than PrivateIP on
// purpose: a LAN address is as often an office or a cafe network, where other
// people reach it too. Nothing in an address says that it is not published
// through a port forward, so this errs on the side of keeping the link.
func PrivateHost(host string) bool {
	host = cleanHost(host)
	if host == "localhost" {
		return true
	}
	ownOnly := func(ip net.IP, tunnel bool) bool {
		return ip.IsLoopback() || sharedRange.Contains(ip) || (tunnel && PrivateIP(ip))
	}
	literal := net.ParseIP(host)
	if literal != nil && ownOnly(literal, false) {
		return true
	}
	for _, a := range sources().Addrs() {
		if !ownOnly(a.IP, a.Tunnel) {
			continue
		}
		if literal != nil && a.IP.Equal(literal) {
			return true
		}
		if literal == nil && a.IP.To4() != nil && OwnName(host, a.IP.String()) {
			return true
		}
	}
	return false
}

// IsRemoteBox reports whether prereview runs on a machine the user is connected
// to over the network, not sitting at. An SSH session is the signal: sshd sets
// these for the session's processes.
//
// It gates the automatic bind. Without SSH the default stays 127.0.0.1, so
// nothing about working on a laptop changes, whatever networks it is on.
func IsRemoteBox() bool {
	env := sources().Env
	for _, v := range []string{"SSH_CONNECTION", "SSH_CLIENT", "SSH_TTY"} {
		if env(v) != "" {
			return true
		}
	}
	return false
}

// ResolveBindHost decides which host the server binds, and returns a warning
// for stderr when the reviewer needs to act ("" otherwise).
//
//	explicitHost                 → host, ""       (--host is the operator's call, 0.0.0.0 included)
//	!remote                      → 127.0.0.1, ""  (a laptop: unchanged)
//	remote, over a VPN tunnel    → reach.IP, ""   (the address the session came in on)
//	remote, over a LAN           → 127.0.0.1, warning naming that address
//	remote, over a public address → 127.0.0.1, warning naming the private addresses
//
// reach is Reached() and others is Private(). Only a VPN tunnel's address is
// bound without being asked for: a LAN address answers everyone on that
// network, so the reviewer chooses it with --host. Where nothing is bound,
// loopback is the only safe default and the warning says another device
// cannot open it, and what to pass.
func ResolveBindHost(explicitHost bool, host string, remote bool, reach Reach, others []string) (bindHost string, warn string) {
	if explicitHost {
		return host, ""
	}
	if !remote {
		return "127.0.0.1", ""
	}
	if reach.IP != "" && reach.Tunnel {
		return reach.IP, ""
	}
	const bound = "so the review is bound to 127.0.0.1, which another device cannot open. "
	if reach.IP != "" {
		return "127.0.0.1", fmt.Sprintf("this SSH session came in over %s, a LAN address that everyone on that network can reach, %sPass --host %s to bind it anyway, or forward the port over SSH", reach.IP, bound, reach.IP)
	}
	warn = "this SSH session did not come in over a private network, " + bound
	switch len(others) {
	case 0:
		warn += "Pass --host <private address> to bind one your device can reach"
	case 1:
		warn += fmt.Sprintf("This machine has the private address %s: pass --host %s if your device can reach it", others[0], others[0])
	default:
		warn += fmt.Sprintf("This machine has the private addresses %s: pass --host with the one your device can reach", strings.Join(others, ", "))
	}
	return "127.0.0.1", warn
}

// AltURLs returns the other URLs to advertise beside the READY line, never the
// bind URL itself. ip and name are Reached()'s. The name comes first: on a
// phone, tapping a hostname beats typing an address. The order is stable and
// nothing is listed twice.
//
// A server bound to this machine only is reached by neither, so it gets none.
func AltURLs(bindHost, ip, name string, port int) []string {
	if b := net.ParseIP(bindHost); bindHost == "localhost" || (b != nil && b.IsLoopback()) {
		return nil
	}
	seen := map[string]bool{bindHost: true}
	var out []string
	add := func(h string) {
		if h == "" || seen[h] {
			return
		}
		seen[h] = true
		out = append(out, fmt.Sprintf("http://%s:%d", h, port))
	}
	add(name)
	add(ip)
	return out
}

// AllowedOrigins is the WebSocket origin allow-list for a server reached
// through publicURL, a proxy's address (#65); nil without one, which keeps
// livetemplate's same-origin check. livetemplate's list REPLACES that check, so
// it must also hold every URL prereview prints (the bind URL and AltURLs) or
// those pages load and never go live; on a loopback bind, localhost and
// 127.0.0.1 are both listed since either may be typed. It's built from AltURLs,
// so a new ALT line can't be left out.
func AllowedOrigins(publicURL, bindHost, ip, name string, port int) []string {
	u, err := url.Parse(publicURL)
	if publicURL == "" || err != nil || u.Scheme == "" || u.Host == "" {
		return nil
	}
	out := []string{u.Scheme + "://" + u.Host}
	add := func(o string) {
		for _, have := range out {
			if have == o {
				return
			}
		}
		out = append(out, o)
	}
	add(fmt.Sprintf("http://%s:%d", bindHost, port))
	for _, alt := range AltURLs(bindHost, ip, name, port) {
		add(alt)
	}
	if ip := net.ParseIP(bindHost); bindHost == "localhost" || (ip != nil && ip.IsLoopback()) {
		add(fmt.Sprintf("http://localhost:%d", port))
		add(fmt.Sprintf("http://127.0.0.1:%d", port))
	}
	return out
}
