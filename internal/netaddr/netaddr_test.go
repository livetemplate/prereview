package netaddr

import (
	"context"
	"net"
	"reflect"
	"strings"
	"testing"
)

// machine stubs the package's sources: the SSH session's variable, the
// interfaces' addresses, and the names DNS and a VPN client know.
type machine struct {
	ssh     string            // SSH_CONNECTION
	addrs   map[string]string // address → interface; vpn* and wg* are tunnels
	reverse map[string]string // address → name DNS gives back
	forward map[string]string // name → address
	client  map[string]string // address → name a VPN client reports
}

func (m machine) stub(t *testing.T) {
	t.Helper()
	t.Cleanup(Stub(Sources{
		Env: func(k string) string {
			if k == "SSH_CONNECTION" {
				return m.ssh
			}
			return ""
		},
		Addrs: func() []Addr {
			var out []Addr
			for ip, iface := range m.addrs {
				tunnel := strings.HasPrefix(iface, "vpn") || strings.HasPrefix(iface, "wg")
				out = append(out, Addr{IP: net.ParseIP(ip), Iface: iface, Tunnel: tunnel})
			}
			return out
		},
		Reverse: func(_ context.Context, ip string) []string {
			if n := m.reverse[ip]; n != "" {
				return []string{n}
			}
			return nil
		},
		Forward: func(_ context.Context, name string) []string {
			if ip := m.forward[name]; ip != "" {
				return []string{ip}
			}
			return nil
		},
		ClientName: func(_ context.Context, ip string) string { return m.client[ip] },
	}))
}

// Reached finds the network from the SSH session, whoever runs it.
func TestReached(t *testing.T) {
	for _, tc := range []struct {
		name string
		m    machine
		want Reach
	}{
		{
			name: "a VPN in the shared range, named by its client",
			m: machine{
				ssh:     "100.70.1.9 51000 100.70.1.2 22",
				addrs:   map[string]string{"100.70.1.2": "vpn0", "203.0.113.9": "eth0"},
				client:  map[string]string{"100.70.1.2": "box.vpn.example."},
				forward: map[string]string{"box.vpn.example": "100.70.1.2"},
			},
			want: Reach{IP: "100.70.1.2", Name: "box.vpn.example", Tunnel: true},
		},
		{
			name: "a VPN on an RFC 1918 address, named by reverse DNS",
			m: machine{
				ssh:     "10.8.0.4 51000 10.8.0.1 22",
				addrs:   map[string]string{"10.8.0.1": "wg0"},
				reverse: map[string]string{"10.8.0.1": "Box.Home.Example."},
				forward: map[string]string{"box.home.example": "10.8.0.1"},
			},
			want: Reach{IP: "10.8.0.1", Name: "box.home.example", Tunnel: true},
		},
		{
			name: "a LAN is reported, and is not a tunnel",
			m:    machine{ssh: "192.168.1.7 51000 192.168.1.20 22", addrs: map[string]string{"192.168.1.20": "eth0"}},
			want: Reach{IP: "192.168.1.20"},
		},
		{
			name: "a name that resolves elsewhere is not advertised",
			m: machine{
				ssh:     "10.8.0.4 51000 10.8.0.1 22",
				addrs:   map[string]string{"10.8.0.1": "wg0"},
				reverse: map[string]string{"10.8.0.1": "box"},
				forward: map[string]string{"box": "127.0.1.1"},
			},
			want: Reach{IP: "10.8.0.1", Tunnel: true},
		},
		{
			name: "SSH over a public address: nothing",
			m:    machine{ssh: "198.51.100.4 51000 203.0.113.9 22", addrs: map[string]string{"203.0.113.9": "eth0", "100.70.1.2": "vpn0"}},
		},
		{
			name: "an old session's address this machine no longer has: nothing",
			m:    machine{ssh: "10.8.0.4 51000 10.8.0.1 22", addrs: map[string]string{"10.9.0.1": "wg0"}},
		},
		{
			name: "SSH over IPv6 gives the same interface's IPv4",
			m: machine{
				ssh:   "fd7a::9 51000 fd7a::2 22",
				addrs: map[string]string{"fd7a::2": "vpn0", "100.70.1.2": "vpn0", "192.168.1.20": "eth0"},
			},
			want: Reach{IP: "100.70.1.2", Tunnel: true},
		},
		{name: "no SSH session: nothing", m: machine{addrs: map[string]string{"100.70.1.2": "vpn0"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.m.stub(t)
			if got := Reached(); got != tc.want {
				t.Errorf("Reached() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestPrivate_LeavesOutContainerBridges(t *testing.T) {
	machine{addrs: map[string]string{
		"127.0.0.1": "lo", "203.0.113.9": "eth0", "172.17.0.1": "docker0", "10.8.0.1": "wg0", "fd7a::2": "wg0",
	}}.stub(t)
	if got, want := Private(), []string{"10.8.0.1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Private() = %v, want %v", got, want)
	}
}

// A Host header that is a name is trusted only when it is the name this
// machine found for the address the request arrived on.
func TestOwnName(t *testing.T) {
	machine{
		addrs:   map[string]string{"10.8.0.1": "wg0"},
		reverse: map[string]string{"10.8.0.1": "box.home.example"},
		forward: map[string]string{"box.home.example": "10.8.0.1", "evil.example": "10.8.0.1"},
	}.stub(t)
	for _, tc := range []struct {
		host, ip string
		want     bool
	}{
		{"box.home.example", "10.8.0.1", true},
		{"BOX.home.example.", "10.8.0.1", true},
		{"evil.example", "10.8.0.1", false}, // rebinding: resolves here, isn't us
		{"box.home.example", "10.9.0.1", false},
		{"box.home.example", "", false},
		{"", "10.8.0.1", false},
	} {
		if got := OwnName(tc.host, tc.ip); got != tc.want {
			t.Errorf("OwnName(%q, %q) = %v, want %v", tc.host, tc.ip, got, tc.want)
		}
	}
}

// The VPN client answers from this machine; a reverse record comes from whoever
// runs the resolver. When both give a name, the client's is the one trusted.
func TestOwnName_ClientNameBeatsReverseDNS(t *testing.T) {
	machine{
		addrs:   map[string]string{"100.70.1.2": "vpn0"},
		client:  map[string]string{"100.70.1.2": "box.vpn.example"},
		reverse: map[string]string{"100.70.1.2": "evil.example"},
		forward: map[string]string{"box.vpn.example": "100.70.1.2", "evil.example": "100.70.1.2"},
	}.stub(t)
	if !OwnName("box.vpn.example", "100.70.1.2") {
		t.Error("the VPN client's name is not trusted")
	}
	if OwnName("evil.example", "100.70.1.2") {
		t.Error("a reverse record replaced the VPN client's name")
	}
}

func TestPrivateHost(t *testing.T) {
	machine{
		addrs:   map[string]string{"100.70.1.2": "vpn0", "10.8.0.1": "wg0", "192.168.1.20": "eth0"},
		client:  map[string]string{"100.70.1.2": "box.vpn.example"},
		reverse: map[string]string{"192.168.1.20": "box.lan", "10.8.0.1": "box.wg.example"},
		forward: map[string]string{"box.vpn.example": "100.70.1.2", "box.lan": "192.168.1.20", "box.wg.example": "10.8.0.1"},
	}.stub(t)
	for host, want := range map[string]bool{
		"localhost":       true,
		"127.0.0.1":       true,
		"::1":             true,
		"100.70.1.2":      true,
		"box.vpn.example": true,
		"10.8.0.1":        true, // this machine's own tunnel address
		"box.wg.example":  true,
		"10.8.0.9":        false, // not this machine's: nothing says it is a tunnel
		"192.168.1.20":    false, // a shared network
		"box.lan":         false,
		"100.63.255.255":  false, // just outside the shared range
		"203.0.113.9":     false,
		"other.example":   false,
	} {
		if got := PrivateHost(host); got != want {
			t.Errorf("PrivateHost(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestResolveBindHost(t *testing.T) {
	vpn := Reach{IP: "10.8.0.1", Tunnel: true}
	lan := Reach{IP: "192.168.1.20"}
	tests := []struct {
		name         string
		explicitHost bool
		host         string
		remote       bool
		reach        Reach
		others       []string
		wantHost     string
		wantWarn     []string // each must be in the warning; nil ⇒ no warning
	}{
		{
			name:         "explicit --host wins on a remote box reached over a VPN",
			explicitHost: true, host: "0.0.0.0", remote: true, reach: vpn,
			wantHost: "0.0.0.0",
		},
		{
			name:         "explicit --host binds a LAN address: the reviewer chose it",
			explicitHost: true, host: "192.168.1.20", remote: true, reach: lan,
			wantHost: "192.168.1.20",
		},
		{
			name: "remote over a VPN binds the address the session came in on",
			host: "127.0.0.1", remote: true, reach: vpn, others: []string{"10.8.0.1"},
			wantHost: "10.8.0.1",
		},
		{
			name: "remote over a LAN stays on loopback and names the address",
			host: "127.0.0.1", remote: true, reach: lan, others: []string{"192.168.1.20"},
			wantHost: "127.0.0.1", wantWarn: []string{"127.0.0.1", "LAN", "--host 192.168.1.20", "forward the port over SSH"},
		},
		{
			name: "remote over a public address stays on loopback and names the private address",
			host: "127.0.0.1", remote: true, others: []string{"100.70.1.2"},
			wantHost: "127.0.0.1", wantWarn: []string{"127.0.0.1", "--host 100.70.1.2"},
		},
		{
			name: "remote with several private addresses lists them",
			host: "127.0.0.1", remote: true, others: []string{"100.70.1.2", "192.168.1.20"},
			wantHost: "127.0.0.1", wantWarn: []string{"--host", "100.70.1.2, 192.168.1.20"},
		},
		{
			name: "remote with no private address says what to pass",
			host: "127.0.0.1", remote: true,
			wantHost: "127.0.0.1", wantWarn: []string{"--host <private address>"},
		},
		{
			name:     "local keeps loopback",
			host:     "127.0.0.1",
			wantHost: "127.0.0.1",
		},
		{
			name: "local with a VPN still uses loopback",
			host: "127.0.0.1", reach: vpn, others: []string{"10.8.0.1"},
			wantHost: "127.0.0.1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotHost, gotWarn := ResolveBindHost(tt.explicitHost, tt.host, tt.remote, tt.reach, tt.others)
			if gotHost != tt.wantHost {
				t.Errorf("bindHost = %q, want %q", gotHost, tt.wantHost)
			}
			if tt.wantWarn == nil && gotWarn != "" {
				t.Errorf("warn = %q, want none", gotWarn)
			}
			for _, want := range tt.wantWarn {
				if !strings.Contains(gotWarn, want) {
					t.Errorf("warn = %q, want it to hold %q", gotWarn, want)
				}
			}
			// What prereview prints names no vendor.
			for _, vendor := range []string{"tailnet", "ailscale", "MagicDNS"} {
				if strings.Contains(gotWarn, vendor) {
					t.Errorf("warn names a vendor (%q): %q", vendor, gotWarn)
				}
			}
		})
	}
}

func TestAltURLs(t *testing.T) {
	tests := []struct {
		name     string
		bindHost string
		ip, host string
		port     int
		want     []string
	}{
		{
			name:     "bound to the private address: advertise its name, not the address twice",
			bindHost: "100.1.2.3", ip: "100.1.2.3", host: "box.vpn.example", port: 8080,
			want: []string{"http://box.vpn.example:8080"},
		},
		{
			name:     "bound to this machine only: nothing reaches it from outside",
			bindHost: "127.0.0.1", ip: "100.5.5.5", host: "box.vpn.example", port: 3000,
		},
		{
			name:     "bound to every interface: advertise the name and the address",
			bindHost: "0.0.0.0", ip: "100.5.5.5", host: "box.vpn.example", port: 3000,
			want: []string{"http://box.vpn.example:3000", "http://100.5.5.5:3000"},
		},
		{
			name:     "a private address with no name: nothing to add",
			bindHost: "10.8.0.1", ip: "10.8.0.1", port: 9000,
		},
		{
			name:     "no private address: nothing to add",
			bindHost: "0.0.0.0", port: 9000,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := AltURLs(tt.bindHost, tt.ip, tt.host, tt.port)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("AltURLs = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestAllowedOrigins(t *testing.T) {
	has := func(list []string, s string) bool {
		for _, v := range list {
			if v == s {
				return true
			}
		}
		return false
	}
	t.Run("a proxy in front of a loopback bind", func(t *testing.T) {
		got := AllowedOrigins("https://vm.exe.xyz:4799/some/path", "127.0.0.1", "100.1.2.3", "box.vpn.example", 4799)
		for _, want := range []string{"https://vm.exe.xyz:4799", "http://127.0.0.1:4799", "http://localhost:4799"} {
			if !has(got, want) {
				t.Errorf("origins %v lack %s", got, want)
			}
		}
		if got[0] != "https://vm.exe.xyz:4799" {
			t.Errorf("the public origin must come first: %v", got)
		}
	})
	t.Run("every printed URL is allowed", func(t *testing.T) {
		got := AllowedOrigins("https://vm.exe.xyz:4799", "0.0.0.0", "100.1.2.3", "box.vpn.example", 4799)
		for _, alt := range AltURLs("0.0.0.0", "100.1.2.3", "box.vpn.example", 4799) {
			if !has(got, alt) {
				t.Errorf("origins %v lack the ALT URL %s", got, alt)
			}
		}
	})
	t.Run("a private-network bind lists no loopback", func(t *testing.T) {
		got := AllowedOrigins("https://vm.exe.xyz:4799", "100.1.2.3", "100.1.2.3", "box.vpn.example", 4799)
		if has(got, "http://localhost:4799") || has(got, "http://127.0.0.1:4799") {
			t.Errorf("loopback allowed on a private-network bind: %v", got)
		}
		if !has(got, "http://100.1.2.3:4799") || !has(got, "http://box.vpn.example:4799") {
			t.Errorf("private-network URLs missing: %v", got)
		}
	})
	t.Run("no public URL keeps the same-origin check", func(t *testing.T) {
		if got := AllowedOrigins("", "127.0.0.1", "100.1.2.3", "box.vpn.example", 4799); got != nil {
			t.Errorf("AllowedOrigins without a public URL = %v, want nil", got)
		}
	})
}
