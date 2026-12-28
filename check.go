package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Finding struct {
	ID      string `json:"id"`
	Level   string `json:"level"`
	Service string `json:"service,omitempty"`
	Message string `json:"message"`
	Advice  string `json:"advice,omitempty"`
}
type Summary struct {
	Blockers int `json:"blockers"`
	Warnings int `json:"warnings"`
	Passed   int `json:"passed"`
}
type Report struct {
	Project  string    `json:"project,omitempty"`
	Findings []Finding `json:"findings"`
	Summary  Summary   `json:"summary"`
}

func (r *Report) add(id, level, service, message, advice string) {
	r.Findings = append(r.Findings, Finding{id, level, service, message, advice})
	switch level {
	case "blocker":
		r.Summary.Blockers++
	case "warning":
		r.Summary.Warnings++
	case "pass":
		r.Summary.Passed++
	}
}

type Options struct {
	Files, EnvFiles, Profiles []string
	MinFreeGiB                uint64
	Compare                   bool
}

func (o Options) args() []string {
	a := []string{"compose"}
	for _, v := range o.Files {
		a = append(a, "-f", v)
	}
	for _, v := range o.EnvFiles {
		a = append(a, "--env-file", v)
	}
	for _, v := range o.Profiles {
		a = append(a, "--profile", v)
	}
	return append(a, "config", "--format", "json")
}

type Host struct {
	Run    func(context.Context, string, ...string) ([]byte, error)
	Stat   func(string) (os.FileInfo, error)
	Free   func(string) (uint64, error)
	Getenv func(string) string
}

func realHost() Host { return Host{run, os.Stat, freeBytes, os.Getenv} }

const maxCommandOutput = 8 << 20

type boundedOutput struct{ data []byte }

func (b *boundedOutput) Write(p []byte) (int, error) {
	if len(p) > maxCommandOutput-len(b.data) {
		return 0, errors.New("command output exceeds limit")
	}
	b.data = append(b.data, p...)
	return len(p), nil
}
func run(ctx context.Context, command string, args ...string) ([]byte, error) {
	// Compose may include credentials in its resolved model. Never log command output.
	cmd := exec.CommandContext(ctx, command, args...)
	var output boundedOutput
	cmd.Stdout = &output
	cmd.Stderr = io.Discard
	// The Compose plugin is a child of docker and can keep its output open after
	// docker itself is killed. Without this, the time limit is not enforced.
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	return output.data, err
}

// A secret or config granted to a service.
type fileGrant struct {
	Source string `json:"source"`
	Target string `json:"target"`
}

// Only file-based secrets and configs are bind-mounted by Compose.
type fileObject struct {
	File string `json:"file"`
}

type service struct {
	Build struct {
		Context string `json:"context"`
	} `json:"build"`
	Restart string `json:"restart"`
	Deploy  struct {
		RestartPolicy *struct {
			Condition   string  `json:"condition"`
			MaxAttempts *uint64 `json:"max_attempts"`
		} `json:"restart_policy"`
	} `json:"deploy"`
	PreStart []struct {
		PerReplica bool `json:"per_replica"`
	} `json:"pre_start"`
	Image       string             `json:"image"`
	Platform    string             `json:"platform"`
	Privileged  bool               `json:"privileged"`
	CapAdd      []string           `json:"cap_add"`
	SecurityOpt []string           `json:"security_opt"`
	NetworkMode string             `json:"network_mode"`
	PID         string             `json:"pid"`
	IPC         string             `json:"ipc"`
	Environment map[string]*string `json:"environment"`
	Secrets     []fileGrant        `json:"secrets"`
	Configs     []fileGrant        `json:"configs"`
	Ports       []struct {
		Published string `json:"published"`
		HostIP    string `json:"host_ip"`
		Protocol  string `json:"protocol"`
	} `json:"ports"`
	Volumes []struct {
		Type   string `json:"type"`
		Source string `json:"source"`
		Target string `json:"target"`
		Bind   struct {
			CreateHostPath *bool `json:"create_host_path"`
		} `json:"bind"`
	} `json:"volumes"`
}
type model struct {
	Name     string             `json:"name"`
	Services map[string]service `json:"services"`
	Volumes  map[string]struct {
		Name string `json:"name"`
	} `json:"volumes"`
	Secrets map[string]fileObject `json:"secrets"`
	Configs map[string]fileObject `json:"configs"`
}

// Runtime compatibility diagnostics are limited to Compose versions reproduced
// against a disposable real Engine. A valid config alone is not a startup proof.
func runtimeComposeWarnings(ctx context.Context, h Host, m model, r *Report) {
	candidates := make([]string, 0)
	for name, svc := range m.Services {
		policy := svc.Deploy.RestartPolicy
		restartRisk := policy != nil && policy.Condition == "" && (svc.Restart == "always" || svc.Restart == "unless-stopped" || strings.HasPrefix(svc.Restart, "on-failure"))
		invalidRetries := policy != nil && policy.MaxAttempts != nil && *policy.MaxAttempts > 0 && policy.Condition != "on-failure"
		hookRisk := false
		for _, hook := range svc.PreStart {
			if hook.PerReplica {
				hookRisk = true
				break
			}
		}
		if restartRisk || invalidRetries || hookRisk {
			candidates = append(candidates, name)
		}
	}
	if len(candidates) == 0 {
		return
	}
	output, err := h.Run(ctx, "docker", "compose", "version", "--short")
	// Other versions have not been validated. Do not claim an incompatibility.
	version := strings.TrimPrefix(strings.TrimSpace(string(output)), "v")
	if err != nil || (version != "5.5.0" && version != "5.5.1" && version != "5.6.0" && version != "5.6.1") {
		return
	}
	sort.Strings(candidates)
	for _, name := range candidates {
		svc := m.Services[name]
		policy := svc.Deploy.RestartPolicy
		if policy != nil && policy.MaxAttempts != nil && *policy.MaxAttempts > 0 && policy.Condition != "on-failure" {
			r.add("RESTART_POLICY_INVALID", "warning", name,
				fmt.Sprintf("Compose %s may reject a retry limit without condition: on-failure.", version),
				"Use condition: on-failure when max_attempts is required, or remove max_attempts.")
		} else if policy != nil && policy.Condition == "" &&
			(svc.Restart == "always" || svc.Restart == "unless-stopped" || strings.HasPrefix(svc.Restart, "on-failure")) {
			r.add("RESTART_POLICY_OVERRIDDEN", "warning", name,
				fmt.Sprintf("Compose %s may discard the service restart policy when deploy.restart_policy has no condition.", version),
				"A delay-only deploy policy can silently set the Engine restart policy to no; set an explicit compatible condition or remove the override, then inspect HostConfig.RestartPolicy.")
		}
		for _, hook := range svc.PreStart {
			if hook.PerReplica {
				r.add("PRE_START_REPLICA_UNSUPPORTED", "warning", name,
					fmt.Sprintf("Compose %s accepts pre_start.per_replica but rejects it when starting the service.", version),
					"Remove per_replica only if a once-per-service hook is sufficient; otherwise use a supported per-replica initialization strategy.")
				break
			}
		}
	}
}

func localDocker(ctx context.Context, h Host) bool {
	return localDockerEndpoint(ctx, h, "unix://")
}

func localDockerEndpoint(ctx context.Context, h Host, prefix string) bool {
	// An explicit Docker context takes precedence over DOCKER_HOST.
	if name := h.Getenv("DOCKER_CONTEXT"); name != "" {
		v, err := h.Run(ctx, "docker", "context", "inspect", name, "--format", "{{.Endpoints.docker.Host}}")
		return err == nil && strings.HasPrefix(strings.ToLower(strings.TrimSpace(string(v))), prefix)
	}
	if value := h.Getenv("DOCKER_HOST"); value != "" {
		return strings.HasPrefix(strings.ToLower(strings.TrimSpace(value)), prefix)
	}
	v, err := h.Run(ctx, "docker", "context", "inspect", "--format", "{{.Endpoints.docker.Host}}")
	return err == nil && strings.HasPrefix(strings.ToLower(strings.TrimSpace(string(v))), prefix)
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

// remoteBuildContext follows the prefixes Compose accepts for remote contexts.
func remoteBuildContext(s string) bool {
	return strings.Contains(s, "://") || strings.HasPrefix(s, "git@") || strings.HasPrefix(s, "github.com/")
}
func inspect(parent context.Context, o Options, h Host) (Report, error) {
	return inspectForOS(parent, o, h, runtime.GOOS)
}

func inspectForOS(parent context.Context, o Options, h Host, hostOS string) (Report, error) {
	r := Report{Findings: []Finding{}}
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	defer cancel()
	raw, e := h.Run(ctx, "docker", o.args()...)
	if e != nil {
		switch {
		case errors.Is(e, exec.ErrNotFound):
			r.add("COMPOSE", "blocker", "", "The docker command was not found.", "Install the Docker CLI with Compose v2, or check your PATH.")
		case ctx.Err() != nil:
			r.add("COMPOSE", "blocker", "", "Docker Compose did not answer in time.", "Run docker compose config locally to see what is slow.")
		default:
			r.add("COMPOSE", "blocker", "", "Docker Compose could not resolve the configuration.", "Run docker compose config locally to see the detailed error.")
		}
		return r, errors.New("compose validation failed")
	}
	if len(raw) > 8<<20 {
		r.add("COMPOSE", "blocker", "", "Resolved configuration exceeds the 8 MiB safety limit.", "Simplify the Compose model.")
		return r, errors.New("compose model too large")
	}
	// config escapes every literal dollar sign as "$$" so that its output can be
	// used as a Compose file again. Undo it to get the values containers receive.
	raw = bytes.ReplaceAll(raw, []byte("$$"), []byte("$"))
	var m model
	if json.Unmarshal(raw, &m) != nil || m.Name == "" {
		r.add("COMPOSE", "blocker", "", "Compose returned no usable services.", "Inspect docker compose config.")
		return r, errors.New("invalid compose output")
	}
	r.Project = m.Name
	r.add("COMPOSE", "pass", "", "Docker Compose configuration is valid.", "")
	securityWarnings(m, &r)
	if len(m.Services) == 0 {
		r.add("NO_ACTIVE_SERVICES", "warning", "", "Compose selected no active services.", "Enable the relevant profile or check the selected Compose files. There is nothing to start in this configuration.")
		return r, nil
	}
	if hostOS == "windows" {
		inspectWindowsDesktop(ctx, o, h, m, &r)
		return r, nil
	}
	runtimeComposeWarnings(ctx, h, m, &r)
	if !localDocker(ctx, h) {
		r.add("CONTEXT", "warning", "", "Docker endpoint is remote or its location could not be confirmed.", "Local socket, filesystem and disk checks were skipped. Run BeforeUp on the Docker host.")
		return r, nil
	}
	root, daemonErr := h.Run(ctx, "docker", "info", "--format", "{{.DockerRootDir}}")
	if daemonErr != nil {
		r.add("DAEMON", "blocker", "", "Docker Engine cannot be reached from this account.", "Check docker info and your Docker socket permissions.")
	} else {
		r.add("DAEMON", "pass", "", "Docker Engine is reachable.", "")
	}
	// Docker Desktop on Linux targets a VM even though its context has a Unix socket.
	// Reading sockets and paths on the Linux workstation would be misleading.
	if daemonErr == nil {
		osName, osErr := h.Run(ctx, "docker", "info", "--format", "{{.OperatingSystem}}")
		if osErr == nil && strings.Contains(strings.ToLower(string(osName)), "docker desktop") {
			r.add("DESKTOP_VM", "warning", "", "Docker Desktop uses a VM; workstation host checks would not describe its Docker Engine.", "Docker Compose is resolved; host sockets, mounts and disk checks were skipped. Run on a native Docker Engine host for these checks.")
			if o.Compare {
				comparison(ctx, h, m, &r)
			}
			return r, nil
		}
	}
	rootless := false
	if daemonErr == nil {
		opts, err := h.Run(ctx, "docker", "info", "--format", "{{json .SecurityOptions}}")
		var names []string
		if err == nil && json.Unmarshal(opts, &names) == nil {
			for _, name := range names {
				if strings.Contains(strings.ToLower(name), "rootless") {
					rootless = true
					break
				}
			}
		}
	}
	rootlessBind := false
	tcpRaw, tcpErr := h.Run(ctx, "ss", "-H", "-ltn")
	udpRaw, udpErr := h.Run(ctx, "ss", "-H", "-lun")
	tcp, udp := parseSockets(tcpRaw), parseSockets(udpRaw)
	if tcpErr != nil || udpErr != nil {
		r.add("SOCKETS", "warning", "", "Could not read the host's listening sockets.", "Install iproute2 (ss) or check ports manually.")
	}
	services := make([]string, 0, len(m.Services))
	for name := range m.Services {
		services = append(services, name)
	}
	sort.Strings(services)
	seen := map[string]bool{}
	type claim struct {
		service string
		host    string
		port    int
		proto   string
	}
	var claims []claim
	ownerLookupUnknown := false
	rootlessPortChecked := false
	rootlessPortThreshold := -1
	for _, name := range services {
		svc := m.Services[name]
		for _, p := range svc.Ports {
			if randomPort(p.Published) {
				continue
			}
			n, e := strconv.Atoi(p.Published)
			if e != nil || n < 1 || n > 65535 {
				r.add("PORT_RANGE", "warning", name, portRangeMessage, portRangeAdvice)
				continue
			}
			protocol := strings.ToLower(p.Protocol)
			if protocol == "" {
				protocol = "tcp"
			}
			for _, c := range claims {
				if c.port == n && c.proto == protocol && c.service != name && overlapping(c.host, p.HostIP) {
					if uncertainPortOverlap(c.host, p.HostIP) {
						r.add("PORT_DUAL_STACK_UNCERTAIN", "warning", name, fmt.Sprintf("Two services publish %s port %d with potentially overlapping IPv4/IPv6 bindings.", protocol, n), "Check IPv6-only socket mode and Docker userland-proxy behavior before deploying.")
					} else {
						r.add("PORT_COLLISION", "blocker", name, fmt.Sprintf("Two services publish overlapping %s port %d bindings (%s and %s).", protocol, n, c.service, name), "Change one published host port before starting the stack.")
					}
				}
			}
			if rootless && n < 1024 {
				// Resolve the host-wide policy only when necessary, once per run.
				if !rootlessPortChecked {
					rootlessPortChecked = true
					output, err := h.Run(ctx, "sysctl", "-n", "net.ipv4.ip_unprivileged_port_start")
					if err == nil {
						if value, parseErr := strconv.Atoi(strings.TrimSpace(string(output))); parseErr == nil && value >= 0 && value <= 65535 {
							rootlessPortThreshold = value
						}
					}
				}
				// RootlessKit capabilities can still permit privileged ports.
				if rootlessPortThreshold < 0 || n < rootlessPortThreshold {
					r.add("ROOTLESS_LOW_PORT", "warning", name, fmt.Sprintf("Rootless Docker may not be permitted to publish host port %d.", n), "Prefer an unprivileged port, or check net.ipv4.ip_unprivileged_port_start and RootlessKit CAP_NET_BIND_SERVICE. The binding is not proven impossible.")
				}
			}
			claims = append(claims, claim{name, p.HostIP, n, protocol})
			key := fmt.Sprintf("%s:%d/%s", p.HostIP, n, protocol)
			if seen[key] {
				continue
			}
			seen[key] = true
			var items []socket
			var err error
			switch protocol {
			case "tcp":
				items, err = tcp, tcpErr
			case "udp":
				items, err = udp, udpErr
			default:
				continue
			}
			attributed := false
			if daemonErr == nil {
				owners, ownerErr := portOwners(ctx, h, n, protocol, p.HostIP)
				if ownerErr != nil {
					ownerLookupUnknown = true
				}
				if ownerErr == nil && len(owners) > 0 {
					own := true
					for _, owner := range owners {
						if owner.Project != m.Name || owner.Service != name || !owner.Exact {
							own = false
							break
						}
					}
					if own {
						r.add("PORT_OWNED_BY_SERVICE", "pass", name, fmt.Sprintf("Host %s port %d is already published by this running service.", protocol, n), "This is expected for a currently running stack.")
					} else if len(owners) == 1 && owners[0].Project == m.Name && owners[0].Service == name {
						r.add("PORT_BINDING_CHANGED", "warning", name, fmt.Sprintf("The running service publishes %s port %d on a different host address.", protocol, n), "The proposed binding differs from the running container; check local and remote access before deploying.")
					} else {
						other := owners[0]
						for _, candidate := range owners {
							if candidate.Project != m.Name || candidate.Service != name {
								other = candidate
								break
							}
						}
						publisher := fmt.Sprintf("Docker project %s, service %s", other.Project, other.Service)
						if other.Project == "" {
							publisher = "a container not managed by Compose"
						}
						r.add("PORT_USED_BY_OTHER", "warning", name, fmt.Sprintf("Host %s port %d is published by %s.", protocol, n, publisher), "Check which container owns the binding before deploying; another running project may be affected.")
					}
					attributed = true
				}
			}
			if !attributed && err == nil && occupied(n, p.HostIP, items) {
				r.add("PORT_IN_USE", "warning", name, fmt.Sprintf("Host %s port %d already has a listener.", protocol, n), "Check the listener with ss. The owner could not be confirmed as this Compose service.")
			}
		}
		// Compose resolves local build contexts but does not guarantee that
		// their source directories exist. An image can sometimes be reused,
		// so a missing context is a warning rather than a certain blocker.
		if contextPath := svc.Build.Context; contextPath != "" && !remoteBuildContext(contextPath) {
			if info, err := h.Stat(filepath.Clean(contextPath)); os.IsNotExist(err) {
				r.add("BUILD_CONTEXT_MISSING", "warning", name, "A local build context directory does not exist.", "Check build.context before running docker compose up --build.")
			} else if err != nil {
				r.add("BUILD_CONTEXT_UNKNOWN", "warning", name, "A local build context could not be inspected.", "Check the build.context path and filesystem permissions.")
			} else if info != nil && !info.IsDir() {
				r.add("BUILD_CONTEXT_INVALID", "warning", name, "A local build context is not a directory.", "Use a directory for the local build.context setting.")
			}
		}
		for _, v := range svc.Volumes {
			if v.Type != "bind" || v.Source == "" {
				continue
			}
			source := filepath.Clean(v.Source)
			_, err := h.Stat(source)
			if err == nil {
				if rootless {
					rootlessBind = true
				}
				continue
			}
			if os.IsNotExist(err) {
				level, advice := "warning", "Docker may create an empty directory in its place. Check that this is intended, especially if a file was expected."
				if v.Bind.CreateHostPath != nil && !*v.Bind.CreateHostPath {
					level, advice = "blocker", "Create the required path or change the bind declaration before startup."
				}
				r.add("BIND_MISSING", level, name, "A bind source for this service does not exist.", advice)
			} else {
				r.add("BIND_UNKNOWN", "warning", name, "A bind source for this service could not be inspected.", "Check permissions and host mounts.")
			}
		}
	}
	if ownerLookupUnknown {
		r.add("PORT_OWNERS_UNKNOWN", "warning", "", "Docker could not verify published-port ownership for one or more proposed ports.", "Check docker ps --filter publish=PORT and the Docker socket permissions. No claim of available ports is made.")
	}
	if rootlessBind {
		r.add("ROOTLESS_BIND_UNVERIFIED", "warning", "", "Existing bind sources were found, but their accessibility through rootless UID/GID mappings was not verified.", "Check container user, subordinate UID/GID mappings and the target mount permissions. Host path existence alone cannot prove container write access.")
	}
	if tcpErr == nil && udpErr == nil && !hasID(r, "PORT_DUAL_STACK_UNCERTAIN") && !hasID(r, "PORT_IN_USE") && !hasID(r, "PORT_USED_BY_OTHER") && !hasID(r, "PORT_OWNERS_UNKNOWN") && !hasID(r, "PORT_COLLISION") && !hasID(r, "PORT_BINDING_CHANGED") && !hasID(r, "PORT_RANGE") {
		r.add("PORTS", "pass", "", "No unexplained published-port conflicts detected.", "")
	}
	if o.MinFreeGiB > 0 && daemonErr == nil {
		path := strings.TrimSpace(string(root))
		if path == "" {
			path = "/"
		}
		free, e := h.Free(path)
		if e != nil {
			r.add("DISK_UNKNOWN", "warning", "", "Cannot inspect available space in Docker's data filesystem.", "Check free space on the Docker host.")
		} else if free/1073741824 < o.MinFreeGiB {
			r.add("DISK_LOW", "warning", "", fmt.Sprintf("Docker's filesystem has about %d GiB free; threshold is %d GiB.", free/1073741824, o.MinFreeGiB), "This warns about limited headroom; it does not estimate image download size.")
		} else {
			r.add("DISK", "pass", "", fmt.Sprintf("At least %d GiB free in Docker's data filesystem.", o.MinFreeGiB), "")
		}
	}
	if o.Compare {
		if daemonErr != nil {
			r.add("BASELINE_UNKNOWN", "warning", "", "Running service comparison needs Docker Engine access.", "Fix Docker access and rerun compare.")
		} else {
			comparison(ctx, h, m, &r)
		}
	}
	return r, nil
}
func hasID(r Report, id string) bool {
	for _, f := range r.Findings {
		if f.ID == id {
			return true
		}
	}
	return false
}

const (
	portRangeMessage = "This published port is a range, so it was not checked."
	portRangeAdvice  = "Check that a port in this range is free on the host."
)

// An empty host port or 0 lets Docker choose any free port.
func randomPort(published string) bool { return published == "" || published == "0" }
