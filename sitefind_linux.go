package main

import (
	"bufio"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// listeners reads the listening TCP sockets from /proc/net/tcp{,6} and maps
// each to its process through /proc/<pid>/fd. Only this user's processes are
// readable, which are the ones a review cares about.
func listeners() []listener {
	inodes := map[string]listener{}
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		file, err := os.Open(f)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(file)
		sc.Scan() // header
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			if len(fields) < 10 || fields[3] != "0A" { // 0A: LISTEN
				continue
			}
			ip, port, ok := parseProcAddr(fields[1])
			if ok {
				inodes[fields[9]] = listener{ip: ip, port: port}
			}
		}
		file.Close()
	}
	if len(inodes) == 0 {
		return nil
	}
	var out []listener
	procs, _ := filepath.Glob("/proc/[0-9]*/fd/*")
	for _, fd := range procs {
		link, err := os.Readlink(fd)
		if err != nil || !strings.HasPrefix(link, "socket:[") {
			continue
		}
		l, ok := inodes[strings.TrimSuffix(strings.TrimPrefix(link, "socket:["), "]")]
		if !ok {
			continue
		}
		pid, err := strconv.Atoi(strings.Split(fd, "/")[2])
		if err != nil {
			continue
		}
		l.pid = pid
		out = append(out, l)
	}
	return out
}

// parseProcAddr decodes /proc/net/tcp's "0100007F:1F90" (little-endian words).
func parseProcAddr(s string) (net.IP, int, bool) {
	hostHex, portHex, ok := strings.Cut(s, ":")
	if !ok {
		return nil, 0, false
	}
	port, err := strconv.ParseUint(portHex, 16, 16)
	if err != nil {
		return nil, 0, false
	}
	b, err := hex.DecodeString(hostHex)
	if err != nil || (len(b) != 4 && len(b) != 16) {
		return nil, 0, false
	}
	ip := make(net.IP, len(b))
	for i := 0; i < len(b); i += 4 { // each 32-bit word is little-endian
		ip[i], ip[i+1], ip[i+2], ip[i+3] = b[i+3], b[i+2], b[i+1], b[i]
	}
	return ip, int(port), true
}

// processCwd is pid's working directory.
func processCwd(pid int) (string, error) {
	return os.Readlink(filepath.Join("/proc", strconv.Itoa(pid), "cwd"))
}
