package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
)

type hostBinding struct {
	HostIP   string `json:"HostIp"`
	HostPort string `json:"HostPort"`
}

func checkedID(s string) bool {
	if len(s) < 12 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if r >= '0' && r <= '9' || r >= 'a' && r <= 'f' {
			continue
		}
		return false
	}
	return true
}
func safeLabel(label string) string {
	if len(label) == 0 || len(label) > 80 {
		return "unidentified"
	}
	for _, r := range label {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.' {
			continue
		}
		return "unidentified"
	}
	return label
}
func matchingPort(ports map[string][]hostBinding, number int, proto, ip string, exact bool) bool {
	for descriptor, bindings := range ports {
		name := strings.SplitN(descriptor, "/", 2)
		if len(name) != 2 || name[1] != proto {
			continue
		}
		for _, b := range bindings {
			n, e := strconv.Atoi(b.HostPort)
			if e != nil || n != number {
				continue
			}
			if exact {
				if normalizeHostIP(ip) == normalizeHostIP(b.HostIP) {
					return true
				}
			} else if overlapping(ip, b.HostIP) {
				return true
			}
		}
	}
	return false
}
func normalizeHostIP(s string) string {
	if s == "" || s == "0.0.0.0" {
		return "0.0.0.0"
	}
	if s == "::" {
		return "::"
	}
	return s
}

type owner struct {
	Project, Service string
	Exact, Uncertain bool
}

// portOwners lists the running containers that publish a host port.
func portOwners(ctx context.Context, h Host, port int, protocol, ip string) ([]owner, error) {
	// Docker assumes TCP when the filter has no protocol.
	raw, err := h.Run(ctx, "docker", "ps", "--filter", fmt.Sprintf("publish=%d/%s", port, protocol), "--format", `{{.ID}}|{{.Label "com.docker.compose.project"}}|{{.Label "com.docker.compose.service"}}`)
	if err != nil {
		return nil, err
	}
	var owners []owner
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		p := strings.Split(strings.TrimSpace(line), "|")
		if len(p) != 3 || !checkedID(p[0]) {
			return nil, errors.New("invalid container listing")
		}
		raw, err := h.Run(ctx, "docker", "inspect", "--format", "{{json .HostConfig.PortBindings}}", p[0])
		if err != nil {
			return nil, err
		}
		var ports map[string][]hostBinding
		if json.Unmarshal(raw, &ports) != nil {
			return nil, errors.New("invalid port bindings")
		}
		if !matchingPort(ports, port, protocol, ip, false) {
			continue
		}
		o := owner{Service: safeLabel(p[2]), Exact: matchingPort(ports, port, protocol, ip, true), Uncertain: true}
		if p[1] != "" {
			o.Project = safeLabel(p[1])
		}
		for descriptor, bindings := range ports {
			if !strings.HasSuffix(descriptor, "/"+protocol) {
				continue
			}
			for _, b := range bindings {
				if b.HostPort == strconv.Itoa(port) && overlapping(ip, b.HostIP) && !uncertainPortOverlap(ip, b.HostIP) {
					o.Uncertain = false
				}
			}
		}
		owners = append(owners, o)
	}
	return owners, nil
}

type socket struct {
	ip   string
	port int
}

func parseSockets(raw []byte) []socket {
	var out []socket
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		addr := f[3]
		p := strings.LastIndexByte(addr, ':')
		if p < 0 {
			continue
		}
		n, e := strconv.Atoi(addr[p+1:])
		if e != nil || n < 1 || n > 65535 {
			continue
		}
		// ss appends the interface to some addresses, as in 127.0.0.53%lo.
		ip, _, _ := strings.Cut(addr[:p], "%")
		out = append(out, socket{strings.Trim(ip, "[]"), n})
	}
	return out
}
func overlapping(a, b string) bool {
	any := func(s string) bool { return s == "" || s == "*" || s == "0.0.0.0" || s == "::" }
	// 0.0.0.0 covers IPv4 only, so a single IPv6 address never overlaps it.
	if a == "0.0.0.0" && !any(b) && portFamily(b) == 6 || b == "0.0.0.0" && !any(a) && portFamily(a) == 6 {
		return false
	}
	if any(a) || any(b) {
		return true
	}
	ipA, ipB := net.ParseIP(a), net.ParseIP(b)
	if ipA != nil && ipB != nil {
		return ipA.Equal(ipB)
	}
	return a == b
}

// Docker IPv4/IPv6 wildcard bindings may overlap depending on host
// dual-stack policy and userland-proxy configuration. Never call that
// combination a confirmed blocker without that environment evidence.
func portFamily(ip string) int {
	ip = strings.Trim(ip, "[]")
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return 0
	}
	if parsed.To4() != nil {
		return 4
	}
	return 6
}
func uncertainPortOverlap(a, b string) bool {
	if !overlapping(a, b) || a == b {
		return false
	}
	fa, fb := portFamily(a), portFamily(b)
	// An unspecified host IP publishes on the default IPv4 wildcard; it
	// definitely conflicts with explicit IPv4 host bindings.
	if (a == "" || a == "*") && fb == 4 {
		return false
	}
	if (b == "" || b == "*") && fa == 4 {
		return false
	}
	return fa == 0 || fb == 0 || fa != fb
}
func occupied(port int, ip string, items []socket) bool {
	for _, s := range items {
		if s.port == port && overlapping(ip, s.ip) {
			return true
		}
	}
	return false
}

// parseNetstat reads "netstat -ano -p TCP" on Windows. State names are
// translated, but a listener always has port 0 as its remote end.
func parseNetstat(raw []byte) []socket {
	var out []socket
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || f[0] != "TCP" && f[0] != "UDP" {
			continue
		}
		if f[0] == "TCP" && f[2] != "0.0.0.0:0" && f[2] != "[::]:0" {
			continue
		}
		out = append(out, parseSockets([]byte("x x x "+f[1]+" x"))...)
	}
	return out
}

// listeners returns the TCP and UDP ports in use on this machine.
func listeners(ctx context.Context, h Host, hostOS string) (tcp, udp []socket, err error) {
	if hostOS == "windows" {
		for _, p := range []string{"TCP", "TCPv6", "UDP", "UDPv6"} {
			raw, err := h.Run(ctx, "netstat", "-ano", "-p", p)
			if err != nil {
				return nil, nil, err
			}
			if strings.HasPrefix(p, "TCP") {
				tcp = append(tcp, parseNetstat(raw)...)
			} else {
				udp = append(udp, parseNetstat(raw)...)
			}
		}
		return tcp, udp, nil
	}
	tcpRaw, err := h.Run(ctx, "ss", "-H", "-ltn")
	if err != nil {
		return nil, nil, err
	}
	udpRaw, err := h.Run(ctx, "ss", "-H", "-lun")
	if err != nil {
		return nil, nil, err
	}
	return parseSockets(tcpRaw), parseSockets(udpRaw), nil
}

const (
	portRangeMessage = "This published port is a range, so it was not checked."
	portRangeAdvice  = "Check that a port in this range is free on the host."
)

// An empty host port or 0 lets Docker choose any free port.
func randomPort(published string) bool { return published == "" || published == "0" }
