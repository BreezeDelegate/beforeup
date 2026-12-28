package main

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Keys that never change a container, or that explain() compares itself.
var explained = map[string]bool{
	"annotations": false, "build": true, "cap_add": true, "cap_drop": true, "command": true, "configs": true,
	"depends_on": true, "deploy": false, "develop": true, "entrypoint": true, "environment": true, "env_file": true,
	"hostname": true, "image": true, "labels": true, "network_mode": true, "networks": true, "ports": true,
	"privileged": true, "profiles": true, "pull_policy": true, "read_only": true, "restart": true, "scale": true,
	"secrets": true, "user": true, "volumes": true, "working_dir": true,
}

// unexplained is used when Compose sees a difference that BeforeUp does not.
func unexplained(s service) Change {
	var others []string
	for _, key := range s.declared {
		if !explained[key] {
			others = append(others, key)
		}
	}
	if len(others) == 0 {
		return Change{"other", "a setting changed or was removed, BeforeUp could not tell which one"}
	}
	return Change{"other", "a setting changed, perhaps in " + strings.Join(others, ", ")}
}

func anonymousVolume(m mount) bool {
	return m.Type == "volume" && len(m.Name) == 64 && checkedID(m.Name)
}

// plannedMounts lists the mounts that hold data or files, by container path.
func (p *planner) plannedMounts(name string) map[string]mount {
	s := p.m.Services[name]
	out := map[string]mount{}
	for _, v := range s.Volumes {
		switch v.Type {
		case "bind":
			out[v.Target] = mount{Type: "bind", Source: v.Source, Destination: v.Target, RW: !v.ReadOnly}
		case "volume":
			volume := v.Source
			if known, ok := p.m.Volumes[v.Source]; ok && known.Name != "" {
				volume = known.Name
			}
			out[v.Target] = mount{Type: "volume", Name: volume, Destination: v.Target, RW: !v.ReadOnly}
		}
	}
	add := func(grants []fileGrant, objects map[string]fileObject, dir string) {
		for _, grant := range grants {
			file := objects[grant.Source].File
			if file == "" {
				continue
			}
			target := grant.Target
			if target == "" {
				target = grant.Source
			}
			if !strings.HasPrefix(target, "/") {
				target = dir + target
			}
			out[target] = mount{Type: "bind", Source: file, Destination: target}
		}
	}
	add(s.Secrets, p.m.Secrets, "/run/secrets/")
	add(s.Configs, p.m.Configs, "/")
	return out
}

func sameMount(old, want mount) bool {
	if old.Type != want.Type {
		return false
	}
	if old.Type == "volume" {
		return want.Name == old.Name || want.Name == "" && anonymousVolume(old)
	}
	return samePath(old.Source, want.Source)
}

// Docker Desktop records Windows folders in several forms: C:\x,
// /run/desktop/mnt/host/c/x or /host_mnt/c/x.
func samePath(a, b string) bool {
	clean := func(s string) string {
		s = strings.ReplaceAll(s, `\`, "/")
		windows := false
		for _, prefix := range []string{"/run/desktop/mnt/host", "/host_mnt"} {
			if rest, ok := strings.CutPrefix(s, prefix); ok {
				s = rest
			}
		}
		if len(s) > 2 && s[1] == ':' {
			s, windows = "/"+s[:1]+s[2:], true
		}
		if windows || len(s) > 2 && s[0] == '/' && s[2] == '/' {
			s = strings.ToLower(s)
		}
		return strings.TrimSuffix(s, "/")
	}
	return a == b || clean(a) == clean(b)
}

// describe turns two sets into one readable change per category.
func setChange(field string, before, after map[string]string) []Change {
	var added, removed, changed []string
	for _, key := range sortedKeys(after) {
		if old, ok := before[key]; !ok {
			added = append(added, key)
		} else if old != after[key] {
			changed = append(changed, key)
		}
	}
	for _, key := range sortedKeys(before) {
		if _, ok := after[key]; !ok {
			removed = append(removed, key)
		}
	}
	var out []Change
	for _, group := range []struct {
		names []string
		verb  string
	}{{changed, "changed"}, {added, "added"}, {removed, "removed"}} {
		if n := len(group.names); n > 0 {
			names := group.names
			extra := ""
			if n > 6 {
				names, extra = names[:6], fmt.Sprintf(" and %d more", n-6)
			}
			out = append(out, Change{field, strings.Join(names, ", ") + extra + " " + group.verb})
		}
	}
	return out
}

func asSet(values []string) map[string]string {
	out := map[string]string{}
	for _, v := range values {
		out[v] = ""
	}
	return out
}

func environment(entries []string) map[string]string {
	out := map[string]string{}
	for _, entry := range entries {
		key, value, _ := strings.Cut(entry, "=")
		out[key] = value
	}
	return out
}

func capabilities(values []string) map[string]string {
	out := map[string]string{}
	for _, v := range values {
		out[strings.TrimPrefix(strings.ToUpper(v), "CAP_")] = ""
	}
	return out
}

func portLabel(ip, published, protocol string, target int) string {
	if randomPort(published) {
		published = "any"
	}
	if ip == "" || ip == "0.0.0.0" {
		ip = ""
	} else if strings.Contains(ip, ":") {
		ip = "[" + ip + "]:"
	} else {
		ip += ":"
	}
	out := fmt.Sprintf("%s%s->%d", ip, published, target)
	if protocol != "tcp" {
		out += "/" + protocol
	}
	return out
}

// explain compares the declared settings with an existing container. It never
// returns values of environment variables, labels or commands, nor host paths.
func (p *planner) explain(name string, c container) []Change {
	s := p.m.Services[name]
	old := p.images[c.Image] // the image the container was made from
	next, haveNext := p.images[p.m.image(name)]
	var out []Change
	add := func(field, before, after string) {
		if before == "" {
			before = "none"
		}
		if after == "" {
			after = "none"
		}
		if before != after {
			out = append(out, Change{field, before + " -> " + after})
		}
	}

	if c.Config.Image != p.m.image(name) {
		add("image", c.Config.Image, p.m.image(name))
	}

	out = append(out, p.environmentChanges(name, c)...)

	labels := map[string]string{}
	for key, value := range c.Config.Labels {
		if inherited, ok := old.Config.Labels[key]; ok && inherited == value && s.Labels[key] == "" {
			continue
		}
		if !strings.HasPrefix(key, "com.docker.compose.") && !strings.HasPrefix(key, "desktop.docker.io/") {
			labels[key] = value
		}
	}
	out = append(out, setChange("labels", labels, s.Labels)...)

	before, after := map[string]string{}, map[string]string{}
	for descriptor, bindings := range c.HostConfig.PortBindings {
		target, protocol, _ := strings.Cut(descriptor, "/")
		n, _ := strconv.Atoi(target)
		for _, b := range bindings {
			before[portLabel(b.HostIP, b.HostPort, protocol, n)] = ""
		}
	}
	for _, port := range s.Ports {
		after[portLabel(port.HostIP, port.Published, port.protocol(), port.Target)] = ""
	}
	out = append(out, setChange("ports", before, after)...)

	// Without an override, the container uses what the image declares.
	entrypoint, command := s.Entrypoint, s.Command
	if haveNext {
		if s.declares("entrypoint") {
			if command == nil {
				command = []string{}
			}
		} else {
			entrypoint = next.Config.Entrypoint
			if command == nil {
				command = next.Config.Cmd
			}
		}
	}
	if (haveNext || s.declares("command")) && !slices.Equal(command, c.Config.Cmd) {
		out = append(out, Change{"command", "changed"})
	}
	if (haveNext || s.declares("entrypoint")) && !slices.Equal(entrypoint, c.Config.Entrypoint) {
		out = append(out, Change{"entrypoint", "changed"})
	}

	user, dir := s.User, s.WorkingDir
	if user == "" {
		user = next.Config.User
	}
	if dir == "" {
		dir = next.Config.WorkingDir
	}
	if haveNext || s.User != "" {
		add("user", c.Config.User, user)
	}
	if (haveNext && dir != "") || s.WorkingDir != "" {
		add("working_dir", strings.TrimSuffix(c.Config.WorkingDir, "/"), strings.TrimSuffix(dir, "/"))
	}
	if s.Hostname != "" {
		add("hostname", c.Config.Hostname, s.Hostname)
	}
	yes := func(v bool) string {
		if v {
			return "on"
		}
		return "off"
	}
	add("privileged", yes(c.HostConfig.Privileged), yes(s.Privileged))
	add("read_only", yes(c.HostConfig.ReadonlyRootfs), yes(s.ReadOnly))
	out = append(out, setChange("cap_add", capabilities(c.HostConfig.CapAdd), capabilities(s.CapAdd))...)
	out = append(out, setChange("cap_drop", capabilities(c.HostConfig.CapDrop), capabilities(s.CapDrop))...)

	if len(s.Deploy.RestartPolicy) == 0 {
		policy := func(v string) string {
			if v == "" {
				return "no"
			}
			return v
		}
		now := policy(c.HostConfig.RestartPolicy.Name)
		if n := c.HostConfig.RestartPolicy.MaximumRetryCount; n > 0 {
			now += ":" + strconv.Itoa(n)
		}
		add("restart", now, policy(strings.TrimSuffix(s.Restart, ":0")))
	}

	out = append(out, p.networkChanges(s, c)...)
	return append(out, p.mountChanges(name, c, old)...)
}

func (s service) declares(key string) bool { return slices.Contains(s.declared, key) }

func (p *planner) networkChanges(s service, c container) []Change {
	mode := c.HostConfig.NetworkMode
	if s.NetworkMode != "" {
		if parent, ok := strings.CutPrefix(s.NetworkMode, "service:"); ok {
			if id, attached := strings.CutPrefix(mode, "container:"); attached && p.byID[id].label("service") == parent {
				return nil
			}
			return []Change{{"network_mode", "now shares the network of " + parent}}
		}
		if s.NetworkMode != mode {
			return []Change{{"network_mode", "changed"}}
		}
		return nil
	}
	before, after := map[string]string{}, map[string]string{}
	for network := range c.NetworkSettings.Networks {
		before[network] = ""
	}
	for key := range s.Networks {
		network := key
		if known, ok := p.m.Networks[key]; ok && known.Name != "" {
			network = known.Name
		}
		after[network] = ""
	}
	return setChange("networks", before, after)
}

func (p *planner) mountChanges(name string, c container, old image) []Change {
	var out []Change
	planned := p.plannedMounts(name)
	current := map[string]mount{}
	for _, m := range c.Mounts {
		if m.Type == "bind" || m.Type == "volume" {
			current[m.Destination] = m
		}
	}
	granted := map[string]bool{}
	s := p.m.Services[name]
	for target := range planned {
		granted[target] = true
	}
	for _, v := range s.Volumes {
		delete(granted, v.Target)
	}
	for _, target := range sortedKeys(planned) {
		want := planned[target]
		have, ok := current[target]
		switch {
		case !ok:
			out = append(out, Change{"volumes", target + " added"})
		case !sameMount(have, want):
			detail := target + " uses another folder"
			if want.Type == "volume" && have.Type == "volume" && want.Name != "" && !anonymousVolume(have) {
				detail = fmt.Sprintf("%s: volume %s -> %s", target, have.Name, want.Name)
			} else if want.Type != have.Type {
				detail = fmt.Sprintf("%s: %s -> %s", target, have.Type, want.Type)
			}
			out = append(out, Change{"volumes", detail})
		case have.RW != want.RW && !granted[target]:
			mode := "read-only"
			if want.RW {
				mode = "writable"
			}
			out = append(out, Change{"volumes", target + " becomes " + mode})
		}
	}
	for _, target := range sortedKeys(current) {
		if _, ok := planned[target]; ok || inherited(current[target], old) || len(s.VolumesFrom) > 0 {
			continue
		}
		out = append(out, Change{"volumes", target + " removed"})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Detail < out[j].Detail })
	return out
}

// inherited reports a volume that Docker created because the image declares it.
func inherited(m mount, from image) bool {
	_, declared := from.Config.Volumes[m.Destination]
	return declared && anonymousVolume(m)
}

func (p *planner) environmentChanges(name string, c container) []Change {
	s, old := p.m.Services[name], p.images[c.Image]
	planned := map[string]string{}
	current := environment(c.Config.Env)
	for key, value := range s.Environment {
		if value != nil {
			planned[key] = *value
		} else {
			delete(current, key)
		}
	}
	for key, value := range environment(old.Config.Env) {
		if _, declared := planned[key]; !declared && current[key] == value {
			delete(current, key)
		}
	}
	if s.declares("env_file") {
		// Compose left the file unresolved: its variables would look removed.
		for key := range current {
			if _, declared := planned[key]; !declared {
				delete(current, key)
			}
		}
	}
	return setChange("environment", current, planned)
}
