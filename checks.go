package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const timeLimit = 60 * time.Second

// engine describes the Docker Engine that Compose would talk to.
type engine struct {
	local     bool // same machine, possibly inside a Docker Desktop VM
	reachable bool
	desktop   bool
	rootless  bool
	root      string
	compose   int // version of Docker Compose
}

func localDocker(ctx context.Context, h Host) bool {
	var endpoint string
	// An explicit Docker context takes precedence over DOCKER_HOST.
	name, host := h.Getenv("DOCKER_CONTEXT"), h.Getenv("DOCKER_HOST")
	if name == "" && host != "" {
		endpoint = host
	} else {
		args := []string{"context", "inspect"}
		if name != "" {
			args = append(args, name)
		}
		raw, err := h.Run(ctx, "docker", append(args, "--format", "{{.Endpoints.docker.Host}}")...)
		if err != nil {
			return false
		}
		endpoint = string(raw)
	}
	endpoint = strings.ToLower(strings.TrimSpace(endpoint))
	return strings.HasPrefix(endpoint, "unix://") || strings.HasPrefix(endpoint, "npipe://")
}

func inspectEngine(ctx context.Context, h Host, r *Report) (engine, error) {
	e := engine{local: localDocker(ctx, h)}
	raw, err := h.Run(ctx, "docker", "info", "--format", "{{json .}}")
	var info struct {
		OSType, OperatingSystem, DockerRootDir string
		SecurityOptions                        []string
	}
	if err != nil || json.Unmarshal(raw, &info) != nil || info.OSType == "" {
		r.add("DAEMON", "blocker", "", "Docker is not running, or this account cannot reach it.", "Start Docker, then run docker info to see the detailed error.")
		return e, errors.New("docker engine unavailable")
	}
	if info.OSType != "linux" {
		r.add("WINDOWS_ENGINE_UNSUPPORTED", "blocker", "", "Docker is running Windows containers, which BeforeUp does not support.", "Switch Docker Desktop to Linux containers.")
		return e, errors.New("unsupported engine")
	}
	e.reachable, e.root = true, info.DockerRootDir
	e.desktop = strings.Contains(strings.ToLower(info.OperatingSystem), "docker desktop")
	for _, option := range info.SecurityOptions {
		e.rootless = e.rootless || strings.Contains(strings.ToLower(option), "rootless")
	}
	r.add("DAEMON", "pass", "", "Docker is running.", "")
	return e, nil
}

// check looks at the project and the machine, without the running containers.
func check(parent context.Context, o Options, h Host, hostOS string) (Report, error) {
	r := Report{Findings: []Finding{}}
	ctx, cancel := context.WithTimeout(parent, timeLimit)
	defer cancel()
	m, err := resolve(ctx, o, h, &r)
	if err != nil {
		return r, err
	}
	securityWarnings(m, &r)
	if len(m.Services) == 0 {
		return r, nil
	}
	e, err := inspectEngine(ctx, h, &r)
	if err != nil {
		return r, nil
	}
	e.compose = composeVersion(ctx, h)
	resourceChecks(ctx, h, m, &r)
	hostChecks(ctx, o, h, m, e, hostOS, nil, &r)
	timeCheck(ctx, &r)
	return r, nil
}

// timeCheck says so when the time limit cut some checks short.
func timeCheck(ctx context.Context, r *Report) {
	if ctx.Err() != nil {
		r.add("TOO_SLOW", "blocker", "", "Docker was too slow to answer, so this result is incomplete.", "Run BeforeUp again when the machine is less busy.")
	}
}

func thisOS() string { return runtime.GOOS }

// remoteBuildContext follows the prefixes Compose accepts for remote contexts.
func remoteBuildContext(s string) bool {
	return strings.Contains(s, "://") || strings.HasPrefix(s, "git@") || strings.HasPrefix(s, "github.com/")
}

// hostPath reports whether a bind source is a path this process can look up.
// On Windows, /var/run/docker.sock and similar paths belong to the Docker VM.
func hostPath(source, hostOS string) bool {
	if hostOS == "windows" {
		return len(source) > 2 && source[1] == ':' || strings.HasPrefix(source, `\\`)
	}
	return strings.HasPrefix(source, "/")
}

// hostChecks inspects ports, folders and disk. selected limits it to services
// that will be created or recreated; nil means every service.
func hostChecks(ctx context.Context, o Options, h Host, m model, e engine, hostOS string, selected map[string]bool, r *Report) {
	if !e.local {
		r.add("CONTEXT", "warning", "", "Docker runs on another machine, so its ports, folders and disk were not checked.", "Run BeforeUp on that machine for a full check.")
		portCollisions(m, selected, r)
		return
	}
	ports := selectedPorts(m, selected)
	portCollisions(m, selected, r)
	switch {
	case len(ports) == 0:
	case e.desktop && hostOS != "windows":
		r.add("DESKTOP_VM", "warning", "", "Busy ports are not checked with Docker Desktop on this system.", "")
	default:
		portChecks(ctx, h, m, e, hostOS, ports, r)
	}
	folderChecks(h, m, e, hostOS, selected, r)
	if o.MinFreeGiB > 0 && !e.desktop && hostOS == "linux" {
		diskCheck(o, h, e, r)
	}
}

type plannedPort struct {
	service, ip, protocol string
	port                  int
}

func selectedPorts(m model, selected map[string]bool) []plannedPort {
	var ports []plannedPort
	for _, name := range m.serviceNames() {
		if selected != nil && !selected[name] {
			continue
		}
		for _, p := range m.Services[name].Ports {
			if n, err := strconv.Atoi(p.Published); err == nil && n > 0 && n < 65536 {
				ports = append(ports, plannedPort{name, p.HostIP, p.protocol(), n})
			}
		}
	}
	return ports
}

func portCollisions(m model, selected map[string]bool, r *Report) {
	for _, name := range m.serviceNames() {
		if selected != nil && !selected[name] {
			continue
		}
		for _, p := range m.Services[name].Ports {
			if strings.Contains(p.Published, "-") {
				r.add("PORT_RANGE", "warning", name, portRangeMessage, portRangeAdvice)
			}
		}
	}
	all := selectedPorts(m, nil)
	for i, b := range all {
		for _, a := range all[:i] {
			if a.service == b.service || a.port != b.port || a.protocol != b.protocol || !overlapping(a.ip, b.ip) {
				continue
			}
			if uncertainPortOverlap(a.ip, b.ip) {
				r.add("PORT_DUAL_STACK_UNCERTAIN", "warning", b.service, fmt.Sprintf("%s and %s both publish %s port %d, one on IPv4 and one on IPv6. This may conflict.", a.service, b.service, b.protocol, b.port), "It depends on the IPv6 settings of this machine.")
			} else {
				r.add("PORT_COLLISION", "blocker", b.service, fmt.Sprintf("%s and %s both publish %s port %d.", a.service, b.service, b.protocol, b.port), "Give one of them another host port.")
			}
		}
	}
}

func portChecks(ctx context.Context, h Host, m model, e engine, hostOS string, ports []plannedPort, r *Report) {
	tcp, udp, err := listeners(ctx, h, hostOS)
	if err != nil {
		advice := ""
		if hostOS == "linux" && ctx.Err() == nil {
			advice = "Install the iproute2 package, which provides ss."
		}
		r.add("SOCKETS", "warning", "", "The ports in use on this machine could not be read.", advice)
	}
	before := len(r.Findings)
	threshold := -1
	if e.rootless {
		if raw, err := h.Run(ctx, "sysctl", "-n", "net.ipv4.ip_unprivileged_port_start"); err == nil {
			if n, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
				threshold = n
			}
		}
	}
	for _, p := range ports {
		if e.rootless && p.port < 1024 && (threshold < 0 || p.port < threshold) {
			r.add("ROOTLESS_LOW_PORT", "warning", p.service, fmt.Sprintf("Rootless Docker may not be allowed to use port %d.", p.port), "Use a port above 1023, or change net.ipv4.ip_unprivileged_port_start.")
		}
		label := fmt.Sprintf("Port %d", p.port)
		if p.protocol != "tcp" {
			label = fmt.Sprintf("Port %d/%s", p.port, p.protocol)
		}
		owners, ownerErr := portOwners(ctx, h, p.port, p.protocol, p.ip)
		if ownerErr != nil {
			r.add("PORT_OWNERS_UNKNOWN", "warning", p.service, "Docker could not say which container uses "+strings.ToLower(label[:1])+label[1:]+".", "")
			continue
		}
		if len(owners) > 0 {
			reportOwners(m, p, label, owners, r)
			continue
		}
		items := tcp
		if p.protocol == "udp" {
			items = udp
		}
		busy, certain := false, false
		for _, s := range items {
			if s.port == p.port && overlapping(p.ip, s.ip) {
				busy = true
				// Windows can accept a second listener on a different address.
				certain = certain || !uncertainPortOverlap(p.ip, s.ip) && (hostOS != "windows" || normalizeHostIP(p.ip) == normalizeHostIP(s.ip))
			}
		}
		if busy {
			level, advice := "warning", "This may stop the container from starting. Find the program with ss -ltnp."
			if certain {
				level, advice = "blocker", "Stop that program or choose another port. Find it with ss -ltnp."
			}
			if hostOS == "windows" {
				advice = strings.Replace(advice, "ss -ltnp", "netstat -ano", 1)
			} else if p.protocol == "udp" {
				advice = strings.Replace(advice, "-ltnp", "-lunp", 1)
			}
			r.add("PORT_IN_USE", level, p.service, label+" is already used by a program on this machine.", advice)
		}
	}
	if err == nil && len(r.Findings) == before {
		r.add("PORTS", "pass", "", "The published ports are free.", "")
	}
}

func reportOwners(m model, p plannedPort, label string, owners []owner, r *Report) {
	for _, other := range owners {
		if other.Project == m.Name && other.Service == p.service {
			continue // this service already holds the port and will be replaced
		}
		if other.Project == m.Name {
			current, exists := m.Services[other.Service]
			if !exists {
				r.add("PORT_HELD_BY_ORPHAN", "blocker", p.service, fmt.Sprintf("%s is still held by %s, which is no longer in the file.", label, other.Service), "Run docker compose up -d --remove-orphans to remove the old container first.")
				return
			}
			for _, q := range current.Ports {
				if q.Published == strconv.Itoa(p.port) && q.protocol() == p.protocol {
					return // already reported as a collision
				}
			}
			r.add("PORT_MOVED", "warning", p.service, fmt.Sprintf("%s is still held by %s until that service is recreated.", label, other.Service), "If docker compose up fails, run docker compose up -d "+other.Service+" first.")
			return
		}
		publisher := fmt.Sprintf("%s (project %s)", other.Service, other.Project)
		if other.Project == "" {
			publisher = "a container that is not managed by Compose"
		}
		level := "blocker"
		if other.Uncertain {
			level = "warning"
		}
		r.add("PORT_USED_BY_OTHER", level, p.service, fmt.Sprintf("%s is already used by %s.", label, publisher), "Stop that container or choose another port.")
		return
	}
}

func folderChecks(h Host, m model, e engine, hostOS string, selected map[string]bool, r *Report) {
	rootlessBind := false
	for _, name := range m.serviceNames() {
		if selected != nil && !selected[name] {
			continue
		}
		svc := m.Services[name]
		if svc.Build != nil && svc.Build.Context != "" && !remoteBuildContext(svc.Build.Context) {
			if info, err := h.Stat(filepath.Clean(svc.Build.Context)); os.IsNotExist(err) {
				r.add("BUILD_CONTEXT_MISSING", "warning", name, "The build folder does not exist.", "Check build.context. The build will fail if the image is not already there.")
			} else if err != nil {
				r.add("BUILD_CONTEXT_UNKNOWN", "warning", name, "The build folder could not be read.", "Check its permissions.")
			} else if info != nil && !info.IsDir() {
				r.add("BUILD_CONTEXT_INVALID", "warning", name, "build.context is a file, not a folder.", "Point it to the folder that contains the Dockerfile.")
			}
		}
		for _, v := range svc.Volumes {
			if v.Type != "bind" || !hostPath(v.Source, hostOS) {
				continue
			}
			_, err := h.Stat(filepath.Clean(v.Source))
			switch {
			case err == nil:
				rootlessBind = rootlessBind || e.rootless
			case os.IsNotExist(err) && !e.desktop && v.refusesMissing(e.compose):
				r.add("BIND_MISSING", "blocker", name, "The file or folder mounted on "+v.Target+" does not exist.", "Create it, or fix the path.")
			case os.IsNotExist(err):
				r.add("BIND_MISSING", "warning", name, "The file or folder mounted on "+v.Target+" does not exist.", "Docker will create an empty folder there. If you expected a file or existing data, fix the path first.")
			default:
				r.add("BIND_UNKNOWN", "warning", name, "The file or folder mounted on "+v.Target+" could not be read.", "Check its permissions.")
			}
		}
	}
	if rootlessBind {
		r.add("ROOTLESS_BIND_UNVERIFIED", "warning", "", "Mounted folders exist, but rootless Docker may not have access to them.", "Check the owner of these folders and the user inside the container.")
	}
}

func diskCheck(o Options, h Host, e engine, r *Report) {
	root := e.root
	if root == "" {
		root = "/"
	}
	free, err := h.Free(root)
	switch {
	case err != nil:
		r.add("DISK_UNKNOWN", "warning", "", "The free space on Docker's disk could not be read.", "")
	case free>>30 < o.MinFreeGiB:
		r.add("DISK_LOW", "warning", "", fmt.Sprintf("Docker's disk has about %d GiB free (limit: %d GiB).", free>>30, o.MinFreeGiB), "docker system df shows what takes space.")
	default:
		r.add("DISK", "pass", "", fmt.Sprintf("Docker's disk has at least %d GiB free.", o.MinFreeGiB), "")
	}
}

// resourceChecks covers what makes "up" stop before it starts anything, and
// volumes that Compose would offer to erase.
func resourceChecks(ctx context.Context, h Host, m model, r *Report) {
	for _, key := range sortedKeys(m.Networks) {
		if n := m.Networks[key]; n.External {
			if _, err := h.Run(ctx, "docker", "network", "inspect", "--format", "{{.Id}}", n.Name); err != nil && ctx.Err() == nil {
				r.add("EXTERNAL_NETWORK_MISSING", "blocker", "", "The external network "+n.Name+" does not exist.", "Start the project that owns it, or run docker network create "+n.Name+".")
			}
		}
	}
	for _, key := range sortedKeys(m.Volumes) {
		v := m.Volumes[key]
		raw, err := h.Run(ctx, "docker", "volume", "inspect", "--format", "{{json .}}", v.Name)
		if err != nil {
			if v.External && ctx.Err() == nil {
				r.add("EXTERNAL_VOLUME_MISSING", "blocker", "", "The external volume "+v.Name+" does not exist.", "Check its name with docker volume ls.")
			}
			continue
		}
		var live struct {
			Driver  string
			Options map[string]string
			Labels  map[string]string
		}
		if v.External || json.Unmarshal(raw, &live) != nil || live.Labels["com.docker.compose.config-hash"] == "" {
			continue
		}
		driver := v.Driver
		if driver == "" {
			driver = "local"
		}
		if live.Driver != driver || !equalMaps(live.Options, v.DriverOpts) {
			r.add("VOLUME_REDEFINED", "warning", "", "The settings of volume "+v.Name+" changed. Compose will ask to delete and recreate it.", "Answering yes erases all its data. Back it up first.")
		}
	}
	names := map[string]string{}
	for _, name := range m.serviceNames() {
		if c := m.Services[name].ContainerName; c != "" {
			names[c] = name
		}
	}
	if len(names) == 0 {
		return
	}
	raw, err := h.Run(ctx, "docker", "ps", "-a", "--format", `{{.Names}}|{{.Label "com.docker.compose.project"}}|{{.Label "com.docker.compose.service"}}`)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Split(strings.TrimSpace(line), "|")
		if len(f) != 3 || names[f[0]] == "" || f[1] == m.Name && f[2] == names[f[0]] {
			continue
		}
		r.add("CONTAINER_NAME_TAKEN", "blocker", names[f[0]], "Another container is already named "+safeLabel(f[0])+".", "Remove or rename it, or change container_name.")
	}
}

func equalMaps(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || v != w {
			return false
		}
	}
	return true
}
