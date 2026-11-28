package main

import (
	"net"
	"os/exec"
	"strconv"
	"strings"
)

// listeners asks lsof for the listening TCP sockets and their processes, for
// the pids keep accepts.
func listeners(keep func(pid int) bool) []listener {
	out, err := exec.Command("lsof", "-nP", "-iTCP", "-sTCP:LISTEN", "-Fpn").Output()
	if err != nil {
		return nil
	}
	var res []listener
	pid := 0
	for _, line := range strings.Split(string(out), "\n") {
		switch {
		case strings.HasPrefix(line, "p"):
			pid, _ = strconv.Atoi(line[1:])
		case strings.HasPrefix(line, "n"):
			host, port, err := net.SplitHostPort(line[1:])
			if err != nil {
				continue
			}
			p, err := strconv.Atoi(port)
			if err != nil {
				continue
			}
			ip := net.ParseIP(strings.Trim(host, "[]"))
			if host == "*" {
				ip = net.IPv4zero
			}
			if ip != nil && keep(pid) {
				res = append(res, listener{pid: pid, ip: ip, port: p})
			}
		}
	}
	return res
}

// processCwd is pid's working directory, from lsof.
func processCwd(pid int) (string, error) {
	out, err := exec.Command("lsof", "-a", "-p", strconv.Itoa(pid), "-d", "cwd", "-Fn").Output()
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "n") {
			return line[1:], nil
		}
	}
	return "", errNoCwd
}
