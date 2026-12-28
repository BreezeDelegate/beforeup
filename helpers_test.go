package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

const (
	oldHash = "1111111111111111111111111111111111111111111111111111111111111111"
	newHash = "2222222222222222222222222222222222222222222222222222222222222222"
)

var webID = strings.Repeat("a", 64)

// fake is a machine with Docker. The zero value has no container and free ports.
type fake struct {
	config     string            // docker compose config
	hashes     map[string]string // docker compose config --hash
	second     map[string]string // the same, from the resolved configuration
	version    string
	containers []string // docker inspect objects
	images     map[string]string
	diff       string
	context    string
	info       string
	owners     string            // docker ps --filter publish=
	bindings   map[string]string // container ID to port bindings
	tcp        string
	missing    map[string]bool // paths
	fail       map[string]error
	volumes    map[string]string
	names      string
	otherDir   []string // containers found by folder
	free       uint64
}

func hashLines(h map[string]string) []byte {
	var b strings.Builder
	for k, v := range h {
		fmt.Fprintf(&b, "%s %s\n", k, v)
	}
	return []byte(b.String())
}

func (f *fake) host() Host {
	run := func(_ context.Context, command string, args ...string) ([]byte, error) {
		k := command + " " + strings.Join(args, " ")
		for prefix, err := range f.fail {
			if strings.Contains(k, prefix) {
				return nil, err
			}
		}
		last := args[len(args)-1]
		switch {
		case strings.Contains(k, "config --hash"):
			return hashLines(f.hashes), nil
		case strings.Contains(k, "compose version"):
			if f.version == "" {
				return []byte("5.8.1\n"), nil
			}
			return []byte(f.version), nil
		case strings.HasPrefix(k, "docker compose"):
			return []byte(f.config), nil
		case strings.HasPrefix(k, "docker context"):
			if f.context == "" {
				return []byte("unix:///var/run/docker.sock\n"), nil
			}
			return []byte(f.context), nil
		case strings.HasPrefix(k, "docker info"):
			if f.info == "" {
				return []byte(`{"OSType":"linux","OperatingSystem":"Debian","DockerRootDir":"/var/lib/docker"}`), nil
			}
			return []byte(f.info), nil
		case strings.Contains(k, "working_dir="):
			return []byte(ids(f.otherDir)), nil
		case strings.HasPrefix(k, "docker ps -aq"):
			return []byte(ids(f.containers)), nil
		case strings.HasPrefix(k, "docker ps -a --format"):
			return []byte(f.names), nil
		case strings.HasPrefix(k, "docker ps --filter publish="):
			return []byte(f.owners), nil
		case strings.Contains(k, ".HostConfig.PortBindings"):
			return []byte(f.bindings[last]), nil
		case strings.HasPrefix(k, "docker inspect"):
			all := append(append([]string{}, f.containers...), f.otherDir...)
			var found []string
			for _, c := range all {
				if strings.Contains(k, ids([]string{c})[:12]) {
					found = append(found, c)
				}
			}
			return []byte("[" + strings.Join(found, ",") + "]"), nil
		case strings.HasPrefix(k, "docker image inspect"):
			if raw := f.images[last]; raw != "" {
				return []byte("[" + raw + "]"), nil
			}
			return []byte("[]"), errors.New("no such image")
		case strings.HasPrefix(k, "docker network ls"):
			return []byte("demo_default|net1\n"), nil
		case strings.HasPrefix(k, "docker network inspect"):
			return []byte("net1"), nil
		case strings.HasPrefix(k, "docker volume inspect"):
			if raw := f.volumes[last]; raw != "" {
				return []byte(raw), nil
			}
			return nil, errors.New("no such volume")
		case strings.HasPrefix(k, "docker diff"):
			return []byte(f.diff), nil
		case strings.HasPrefix(k, "ss -H -ltn"), strings.HasPrefix(k, "netstat -ano -p TCP"):
			return []byte(f.tcp), nil
		case strings.HasPrefix(k, "ss "), strings.HasPrefix(k, "netstat "):
			return nil, nil
		case strings.HasPrefix(k, "sysctl"):
			return []byte("1024\n"), nil
		}
		return nil, fmt.Errorf("unexpected command %q", k)
	}
	return Host{
		Run:  run,
		Pipe: func(context.Context, []byte, string, ...string) ([]byte, error) { return hashLines(f.second), nil },
		Stat: func(p string) (os.FileInfo, error) {
			if f.missing[strings.ReplaceAll(p, `\`, "/")] {
				return nil, os.ErrNotExist
			}
			return os.Stat(".")
		},
		Free: func(string) (uint64, error) {
			if f.free > 0 {
				return f.free, nil
			}
			return 100 << 30, nil
		},
		Getenv: func(string) string { return "" },
	}
}

func ids(containers []string) string {
	var out strings.Builder
	for _, raw := range containers {
		var c container
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			panic(err)
		}
		out.WriteString(c.ID + "\n")
	}
	return out.String()
}

// web is a running container of service web, made from image demo:1.
func web(change func(*container)) string {
	var c container
	c.ID, c.Image = webID, "sha256:one"
	c.State.Status = "running"
	c.Config.Image = "demo:1"
	c.Config.Cmd = []string{"serve"}
	c.Config.Labels = map[string]string{"com.docker.compose.project": "demo", "com.docker.compose.service": "web", "com.docker.compose.config-hash": oldHash, "com.docker.compose.container-number": "1"}
	c.HostConfig.NetworkMode = "demo_default"
	c.NetworkSettings.Networks = map[string]struct{ NetworkID string }{"demo_default": {"net1"}}
	if change != nil {
		change(&c)
	}
	raw, _ := json.Marshal(c)
	return string(raw)
}

const image1 = `{"Id":"sha256:one","Config":{"Cmd":["serve"],"Env":["PATH=/bin"]}}`

// changed is a project whose web service differs from the running container.
func changed(service string, change func(*container)) *fake {
	return &fake{
		config:     `{"name":"demo","networks":{"default":{"name":"demo_default"}},"volumes":{"new":{"name":"demo_new"},"data":{"name":"demo_data"}},"services":{"web":{"image":"demo:1","networks":{"default":null}` + service + `}}}`,
		hashes:     map[string]string{"web": newHash},
		second:     map[string]string{"web": newHash},
		containers: []string{web(change)},
		images:     map[string]string{"demo:1": image1, "sha256:one": image1},
	}
}

func planOf(t *testing.T, f *fake) Report {
	t.Helper()
	r, err := plan(context.Background(), Options{}, f.host(), "linux")
	if err != nil {
		t.Fatalf("%v: %+v", err, r)
	}
	return r
}

func checkOf(t *testing.T, f *fake, hostOS string) Report {
	t.Helper()
	r, err := check(context.Background(), Options{MinFreeGiB: 2}, f.host(), hostOS)
	if err != nil {
		t.Fatalf("%v: %+v", err, r)
	}
	return r
}

func find(r Report, id string) Finding {
	for _, f := range r.Findings {
		if f.ID == id {
			return f
		}
	}
	return Finding{}
}

func text(r Report) string {
	var b strings.Builder
	renderPlan(&b, r, palette{})
	return b.String()
}

func want(t *testing.T, got string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(got, part) {
			t.Errorf("missing %q in:\n%s", part, got)
		}
	}
}

func action(t *testing.T, r Report, name, expected string) {
	t.Helper()
	for _, s := range r.Services {
		if s.Name == name {
			if s.Action != expected {
				t.Errorf("%s: got %s, want %s\n%s", name, s.Action, expected, text(r))
			}
			return
		}
	}
	t.Errorf("service %s is not in the plan", name)
}
