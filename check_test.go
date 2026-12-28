package main

import (
	"bytes"
	"context"
	"os/exec"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func one(service string) *fake {
	return &fake{config: `{"name":"demo","services":{"web":{"image":"demo:1"` + service + `}}}`}
}

func published(port, ip, protocol string) string {
	return `,"ports":[{"target":80,"published":"` + port + `","host_ip":"` + ip + `","protocol":"` + protocol + `"}]`
}

func TestPortsInUse(t *testing.T) {
	for _, c := range []struct{ name, ip, socket, os, level string }{
		{"same address", "127.0.0.1", "LISTEN 0 128 127.0.0.1:8080 0.0.0.0:*", "linux", "blocker"},
		{"all addresses", "", "LISTEN 0 128 0.0.0.0:8080 0.0.0.0:*", "linux", "blocker"},
		{"IPv6 loopback only", "0.0.0.0", "LISTEN 0 128 [::1]:8080 [::]:*", "linux", ""},
		{"maybe dual stack", "0.0.0.0", "LISTEN 0 128 [::]:8080 [::]:*", "linux", "warning"},
		{"other port", "", "LISTEN 0 128 0.0.0.0:9090 0.0.0.0:*", "linux", ""},
		{"Windows, same address", "", "  TCP    0.0.0.0:8080    0.0.0.0:0    ABH\u00d6REN    12", "windows", "blocker"},
		{"Windows, connection", "", "  TCP    10.0.0.2:8080    1.2.3.4:443    ESTABLISHED    12", "windows", ""},
		{"Windows, loopback only", "", "  TCP    127.0.0.1:8080    0.0.0.0:0    LISTENING    12", "windows", "warning"},
	} {
		f := one(published("8080", c.ip, "tcp"))
		f.tcp = c.socket + "\n"
		if c.os == "windows" {
			f.info = `{"OSType":"linux","OperatingSystem":"Docker Desktop"}`
		}
		r := checkOf(t, f, c.os)
		if got := find(r, "PORT_IN_USE").Level; got != c.level {
			t.Errorf("%s: got %q, want %q: %+v", c.name, got, c.level, r.Findings)
		}
	}
}

func TestPortsThatCannotBeChecked(t *testing.T) {
	r := checkOf(t, one(published("8000-8010", "", "tcp")), "linux")
	if !hasID(r, "PORT_RANGE") || hasID(r, "PORTS") {
		t.Fatalf("%+v", r)
	}
	if r := checkOf(t, one(published("0", "", "tcp")), "linux"); r.Summary.Warnings+r.Summary.Blockers != 0 {
		t.Fatalf("%+v", r)
	}
	f := one(published("8080", "", "tcp"))
	f.fail = map[string]error{"ss -H": exec.ErrNotFound}
	if r := checkOf(t, f, "linux"); !hasID(r, "SOCKETS") || hasID(r, "PORTS") {
		t.Fatalf("%+v", r)
	}
	f.fail = map[string]error{"publish=": exec.ErrNotFound}
	if r := checkOf(t, f, "linux"); !hasID(r, "PORT_OWNERS_UNKNOWN") || hasID(r, "PORTS") {
		t.Fatalf("%+v", r)
	}
}

func TestTwoServicesOnOnePort(t *testing.T) {
	f := &fake{config: `{"name":"demo","services":{"a":{"ports":[{"published":"53","protocol":"udp"}]},"b":{"ports":[{"published":"53","protocol":"udp"}]},"c":{"ports":[{"published":"53","protocol":"tcp"}]}}}`}
	r := checkOf(t, f, "linux")
	if got := find(r, "PORT_COLLISION"); got.Service != "b" || r.Summary.Blockers != 1 {
		t.Fatalf("%+v", r)
	}
}

func TestMissingFolders(t *testing.T) {
	bind := func(extra string) *fake {
		f := one(`,"build":{"context":"/ctx"},"volumes":[{"type":"bind","source":"/SECRET","target":"/data","bind":{` + extra + `}}]`)
		f.missing = map[string]bool{"/SECRET": true, "/ctx": true}
		return f
	}
	r := checkOf(t, bind(""), "linux")
	if find(r, "BIND_MISSING").Level != "warning" || !hasID(r, "BUILD_CONTEXT_MISSING") {
		t.Fatalf("%+v", r)
	}
	if got := find(checkOf(t, bind(`"create_host_path":false`), "linux"), "BIND_MISSING"); got.Level != "blocker" || strings.Contains(got.Message, "SECRET") {
		t.Fatalf("%+v", got)
	}
	// Compose 2 leaves the option out when it is false; Docker Desktop ignores it.
	f := bind("")
	f.version = "2.40.3"
	if find(checkOf(t, f, "linux"), "BIND_MISSING").Level != "blocker" {
		t.Fatal("Compose 2 would refuse this folder")
	}
	f.info = `{"OSType":"linux","OperatingSystem":"Docker Desktop"}`
	if find(checkOf(t, f, "linux"), "BIND_MISSING").Level != "warning" {
		t.Fatal("Docker Desktop creates this folder")
	}
	// /var/run/docker.sock exists in the Docker VM, not on Windows.
	f = one(`,"volumes":[{"type":"bind","source":"/var/run/docker.sock","target":"/s"}]`)
	f.missing = map[string]bool{"/var/run/docker.sock": true}
	if hasID(checkOf(t, f, "windows"), "BIND_MISSING") {
		t.Fatal("a path of the Docker VM was looked up on Windows")
	}
}

func TestRemoteBuildContext(t *testing.T) {
	for s, remote := range map[string]bool{"https://x/y.git": true, "git@x:y": true, "github.com/x/y": true, "/srv/github.com/x": false, `C:\app`: false} {
		if remoteBuildContext(s) != remote {
			t.Error(s)
		}
	}
}

func TestExternalResourcesAndNames(t *testing.T) {
	f := &fake{config: `{"name":"demo","networks":{"n":{"name":"proxy","external":true}},"volumes":{"v":{"name":"shared","external":true}},"services":{"web":{"container_name":"db"}}}`,
		names: "db|other|db\n", fail: map[string]error{"network inspect": exec.ErrNotFound}}
	r := checkOf(t, f, "linux")
	for _, id := range []string{"EXTERNAL_NETWORK_MISSING", "EXTERNAL_VOLUME_MISSING", "CONTAINER_NAME_TAKEN"} {
		if find(r, id).Level != "blocker" {
			t.Errorf("%s missing: %+v", id, r)
		}
	}
}

func TestEngines(t *testing.T) {
	f := one(published("8080", "", "tcp"))
	f.context = "ssh://me@server"
	if r := checkOf(t, f, "linux"); !hasID(r, "CONTEXT") || hasID(r, "PORTS") {
		t.Fatalf("remote: %+v", r)
	}
	f = one("")
	f.info = `{"OSType":"windows"}`
	if r := checkOf(t, f, "windows"); !hasID(r, "WINDOWS_ENGINE_UNSUPPORTED") {
		t.Fatalf("%+v", r)
	}
	f = one(published("80", "", "tcp"))
	f.info = `{"OSType":"linux","SecurityOptions":["name=rootless"]}`
	if r := checkOf(t, f, "linux"); !hasID(r, "ROOTLESS_LOW_PORT") {
		t.Fatalf("%+v", r)
	}
	f = one("")
	f.free = 1 << 30
	if r := checkOf(t, f, "linux"); !hasID(r, "DISK_LOW") {
		t.Fatalf("%+v", r)
	}
	// An explicit context wins over DOCKER_HOST.
	h := (&fake{}).host()
	h.Getenv = func(k string) string {
		return map[string]string{"DOCKER_HOST": "tcp://1.2.3.4:2375", "DOCKER_CONTEXT": "local"}[k]
	}
	if !localDocker(context.Background(), h) {
		t.Fatal("DOCKER_CONTEXT was ignored")
	}
}

func TestUnsetVariablesAreNamed(t *testing.T) {
	f := one("")
	h := f.host()
	h.Notes = func(ctx context.Context, c string, a ...string) ([]byte, []byte, error) {
		out, err := h.Run(ctx, c, a...)
		return out, []byte(`time="x" level=warning msg="The \"DB_PASS\" variable is not set. Defaulting to a blank string."`), err
	}
	r, err := check(context.Background(), Options{}, h, "linux")
	if err != nil {
		t.Fatal(err)
	}
	want(t, find(r, "VARIABLE_UNSET").Message, "DB_PASS")
}

func TestDollarSignsAreUnescaped(t *testing.T) {
	r := Report{}
	m, err := resolve(context.Background(), Options{}, one(`,"environment":{"A":"p$$a"}`).host(), &r)
	if err != nil || *m.Services["web"].Environment["A"] != "p$a" || !bytes.Contains(m.resolved, []byte("p$$a")) {
		t.Fatalf("%v %+v", err, m)
	}
}

func TestSplitWords(t *testing.T) {
	for line, words := range map[string][]string{
		`sleep 900`:            {"sleep", "900"},
		`sh -c "echo \"a b\""`: {"sh", "-c", `echo "a b"`},
		`a '' 'b\c' d\ e`:      {"a", "", `b\c`, "d e"},
		``:                     {},
	} {
		if got := splitWords(line); !reflect.DeepEqual(got, words) {
			t.Errorf("%q: %q", line, got)
		}
	}
}

func TestOptionsAreForwarded(t *testing.T) {
	got := Options{Files: []string{"a", "b"}, EnvFiles: []string{"e"}, Profiles: []string{"p"}, ProjectName: "n"}.compose("config")
	if s := strings.Join(got, " "); s != "compose -p n -f a -f b --env-file e --profile p config" {
		t.Fatal(s)
	}
}

func TestCommandLine(t *testing.T) {
	for _, c := range []struct {
		args string
		code int
		text string
	}{
		{"help", 0, "Usage:"}, {"check --help", 0, "Usage:"}, {"-h", 0, "Usage:"}, {"version", 0, version}, {"--version", 0, version}, {"-v", 0, version},
		{"nope", 2, "Unknown command"}, {"--nope", 2, "beforeup help"}, {"check extra", 2, "Unexpected"}, {"--format xml", 2, "text or json"},
	} {
		var out bytes.Buffer
		if code := start(strings.Fields(c.args), &out, &out); code != c.code || !strings.Contains(out.String(), c.text) {
			t.Errorf("%s: %d %s", c.args, code, out.String())
		}
	}
	r := Report{}
	r.add("X", "warning", "", "", "")
	if exitCode(r, nil, false) != 0 || exitCode(r, nil, true) != 1 {
		t.Error("only --strict turns warnings into a failure")
	}
}

func TestOutputLimit(t *testing.T) {
	b := boundedOutput{data: make([]byte, maxCommandOutput-1)}
	if _, err := b.Write([]byte("ab")); err == nil {
		t.Fatal("no limit")
	}
}

// The Compose plugin can outlive docker and keep its output open.
func TestTimeLimitAppliesToChildren(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sh")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	begin := time.Now()
	run(ctx, "sh", "-c", "sleep 20 & wait")
	if time.Since(begin) > 5*time.Second {
		t.Fatal("the time limit was ignored")
	}
}
