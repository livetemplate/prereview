package main

import "testing"

func TestParseProcAddr(t *testing.T) {
	for _, tc := range []struct {
		in, ip string
		port   int
	}{
		{"0100007F:1F94", "127.0.0.1", 8084},
		{"00000000:0050", "0.0.0.0", 80},
		{"00000000000000000000000001000000:2382", "::1", 9090},
	} {
		ip, port, ok := parseProcAddr(tc.in)
		if !ok || ip.String() != tc.ip || port != tc.port {
			t.Errorf("parseProcAddr(%q) = %v %d %v, want %s %d", tc.in, ip, port, ok, tc.ip, tc.port)
		}
	}
}
