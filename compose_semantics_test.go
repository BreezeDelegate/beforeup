package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Each test below reproduces output captured from Docker Compose 5.8.1,
// Docker Engine 29.10.2 or ss, where v0.4.6 reported something wrong.

const generatedVolumeName = "3e4666a95c8e9b601b1000614f0a8ff7144aca019197da5a094c38807c4bec75"

// liveHost serves one running container, deadbeef1234, for the service "web".
func liveHost(plan, image, env, ports, mounts, imageVolumes string) Host {
	h := fakeHost(plan)
	h.Stat = func(string) (os.FileInfo, error) { return nil, nil }
	old := h.Run
	h.Run = func(ctx context.Context, command string, args ...string) ([]byte, error) {
		v := command + " " + strings.Join(args, " ")
		switch {
		case strings.HasPrefix(v, "docker ps --filter label=com.docker.compose.project="):
			return []byte("deadbeef1234|web\n"), nil
		case strings.HasPrefix(v, "docker ps --filter publish="):
			return nil, nil
		case strings.HasPrefix(v, "docker image inspect") && strings.Contains(v, ".Config.Volumes"):
			return []byte(imageVolumes), nil
		case strings.HasPrefix(v, "docker inspect") && strings.Contains(v, ".Config.Env"):
			return []byte(image + "|||" + env), nil
		case strings.HasPrefix(v, "docker inspect") && strings.Contains(v, ".Mounts"):
			return []byte(ports + "|||" + mounts), nil
		case strings.HasPrefix(v, "docker inspect") && strings.Contains(v, "{{.Image}}"),
			strings.HasPrefix(v, "docker image inspect") && strings.Contains(v, "{{.Id}}"):
			return []byte("sha256:" + strings.Repeat("a", 64)), nil
		}
		return old(ctx, command, args...)
	}
	return h
}

func compareReport(t *testing.T, h Host) Report {
	t.Helper()
	r, err := inspectLinux(context.Background(), Options{Compare: true}, h)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// docker compose config prints every literal dollar sign as "$$".
func TestDollarSignsAreNotReportedAsChanges(t *testing.T) {
	plan := `{"name":"demo","services":{"web":{"environment":{"PW":"pa$$word"},"volumes":[{"type":"bind","source":"/srv/dol$$lar","target":"/e","bind":{}}]}}}`
	h := liveHost(plan, `"x"`, `["PW=pa$word"]`, `{}`, `[{"Type":"bind","Source":"/srv/dol$lar","Destination":"/e"}]`, `null`)
	h.Stat = func(path string) (os.FileInfo, error) {
		if strings.Contains(path, "$$") {
			return nil, os.ErrNotExist
		}
		return nil, nil
	}
	r := compareReport(t, h)
	if hasID(r, "ENV_CHANGED") || hasID(r, "MOUNT_SOURCE_CHANGED") || hasID(r, "BIND_MISSING") || !hasID(r, "RUNNING_MATCH") {
		t.Fatalf("escaped dollar signs produced false changes: %+v", r)
	}
	h = liveHost(plan, `"x"`, `["PW=other$word"]`, `{}`, `[]`, `null`)
	if !hasID(compareReport(t, h), "ENV_CHANGED") {
		t.Fatal("a real change in a value with a dollar sign was lost")
	}
}

// Compose already removes inactive services from its output, including when
// COMPOSE_PROFILES is set in the project's .env file, which BeforeUp cannot see.
func TestProfileEnabledInDotEnvIsChecked(t *testing.T) {
	raw := `{"name":"x","services":{"debug":{"profiles":["dbg"],"cap_add":["NET_ADMIN"],"volumes":[{"type":"bind","source":"/missing","target":"/n","bind":{"create_host_path":false}}]}}}`
	r, err := inspectLinux(context.Background(), Options{}, fakeHost(raw))
	if err != nil {
		t.Fatal(err)
	}
	if !hasID(r, "BIND_MISSING") || !hasID(r, "SECURITY_CAPABILITIES") {
		t.Fatalf("service selected by Compose was skipped: %+v", r)
	}
}

func TestSecretAndConfigFilesAreNotRemovedMounts(t *testing.T) {
	plan := `{"name":"demo","secrets":{"s1":{"file":"/p/sec.txt"},"ext":{"external":true}},"configs":{"c1":{"file":"/p/conf.txt"}},"services":{"web":{"secrets":[{"source":"s1","target":"/run/secrets/s1"},{"source":"ext"}],"configs":[{"source":"c1"}]}}}`
	mounts := `[{"Type":"bind","Source":"/p/conf.txt","Destination":"/c1"},{"Type":"bind","Source":"/p/sec.txt","Destination":"/run/secrets/s1"}]`
	r := compareReport(t, liveHost(plan, `"x"`, `[]`, `{}`, mounts, `null`))
	if hasID(r, "MOUNT_REMOVED") || !hasID(r, "RUNNING_MATCH") {
		t.Fatalf("unchanged secret or config reported as a removed mount: %+v", r)
	}
	moved := strings.Replace(mounts, "/p/sec.txt", "/old/sec.txt", 1)
	if !hasID(compareReport(t, liveHost(plan, `"x"`, `[]`, `{}`, moved, `null`)), "MOUNT_SOURCE_CHANGED") {
		t.Fatal("a changed secret file must still be reported")
	}
	removed := `{"name":"demo","services":{"web":{}}}`
	if !hasID(compareReport(t, liveHost(removed, `"x"`, `[]`, `{}`, mounts, `null`)), "MOUNT_REMOVED") {
		t.Fatal("a removed secret must still be reported")
	}
}

func TestImageDeclaredVolumeIsNotARemovedMount(t *testing.T) {
	plan := `{"name":"demo","services":{"web":{"image":"redis:7-alpine"}}}`
	mount := func(name string) string {
		return fmt.Sprintf(`[{"Type":"volume","Name":"%s","Source":"/v","Destination":"/data"}]`, name)
	}
	r := compareReport(t, liveHost(plan, `"redis:7-alpine"`, `[]`, `{}`, mount(generatedVolumeName), `{"/data":{}}`))
	if hasID(r, "MOUNT_REMOVED") || !hasID(r, "RUNNING_MATCH") {
		t.Fatalf("anonymous volume created by the image was reported as removed: %+v", r)
	}
	// A named volume on the same path is the user's data: it must be reported.
	if !hasID(compareReport(t, liveHost(plan, `"redis:7-alpine"`, `[]`, `{}`, mount("demo_data"), `{"/data":{}}`)), "MOUNT_REMOVED") {
		t.Fatal("removed named volume was hidden")
	}
	// An anonymous volume the image does not declare came from the Compose file.
	if !hasID(compareReport(t, liveHost(plan, `"redis:7-alpine"`, `[]`, `{}`, mount(generatedVolumeName), `null`)), "MOUNT_REMOVED") {
		t.Fatal("removed anonymous volume was hidden")
	}
}

// "docker ps --filter publish=53" only matches TCP.
func TestUDPPortOwnerIsFound(t *testing.T) {
	h := fakeHost(`{"name":"demo","services":{"dns":{"ports":[{"published":"5353","host_ip":"0.0.0.0","protocol":"udp"}]}}}`)
	old := h.Run
	h.Run = func(ctx context.Context, command string, args ...string) ([]byte, error) {
		v := command + " " + strings.Join(args, " ")
		switch {
		case strings.HasPrefix(v, "docker ps --filter publish=5353/udp "):
			return []byte("deadbeef1234|demo|dns\n"), nil
		case strings.HasPrefix(v, "docker ps --filter publish="):
			return nil, nil
		case strings.HasPrefix(v, "docker inspect"):
			return []byte(`{"53/udp":[{"HostIp":"0.0.0.0","HostPort":"5353"}]}|||[]`), nil
		}
		return old(ctx, command, args...)
	}
	r, err := inspectLinux(context.Background(), Options{}, h)
	if err != nil {
		t.Fatal(err)
	}
	if hasID(r, "PORT_IN_USE") || !hasID(r, "PORT_OWNED_BY_SERVICE") {
		t.Fatalf("own UDP port reported as busy: %+v", r)
	}
}

func TestPortOwnerMessageNamesTheOtherContainer(t *testing.T) {
	plan := `{"name":"demo","services":{"web":{"ports":[{"published":"8088","host_ip":"0.0.0.0","protocol":"tcp"}]}}}`
	for _, tc := range []struct{ listing, want string }{
		{"aaaaaaaaaaaa|demo|web\nbbbbbbbbbbbb|other|proxy\n", "project other, service proxy"},
		{"bbbbbbbbbbbb||\n", "not managed by Compose"},
	} {
		h := fakeHost(plan)
		old := h.Run
		h.Run = func(ctx context.Context, command string, args ...string) ([]byte, error) {
			v := command + " " + strings.Join(args, " ")
			switch {
			case strings.HasPrefix(v, "docker ps --filter publish="):
				return []byte(tc.listing), nil
			case strings.HasPrefix(v, "docker inspect"):
				return []byte(`{"80/tcp":[{"HostIp":"127.0.0.1","HostPort":"8088"}]}|||[]`), nil
			}
			return old(ctx, command, args...)
		}
		r, err := inspectLinux(context.Background(), Options{}, h)
		if err != nil {
			t.Fatal(err)
		}
		f, ok := find(r, "PORT_USED_BY_OTHER")
		if !ok || !strings.Contains(f.Message, tc.want) {
			t.Fatalf("want %q in: %+v", tc.want, r)
		}
	}
}

func TestPortRangeDoesNotClaimClearPorts(t *testing.T) {
	r, err := inspectLinux(context.Background(), Options{}, fakeHost(`{"name":"x","services":{"a":{"ports":[{"published":"18400-18410","protocol":"tcp"}]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !hasID(r, "PORT_RANGE") || hasID(r, "PORTS") {
		t.Fatalf("an unchecked range must not give a passing port check: %+v", r)
	}
}

func TestPortZeroMeansAnyFreePort(t *testing.T) {
	plan := `{"name":"demo","services":{"web":{"ports":[{"published":"0","host_ip":"127.0.0.1","protocol":"tcp"}]}}}`
	r := compareReport(t, liveHost(plan, `"x"`, `[]`, `{"80/tcp":[{"HostIp":"127.0.0.1","HostPort":"0"}]}`, `[]`, `null`))
	if hasID(r, "PORT_RANGE") || hasID(r, "PORT_ADDED") || !hasID(r, "RUNNING_MATCH") {
		t.Fatalf("port 0 should be ignored: %+v", r)
	}
	// Docker stores an omitted host port as an empty string.
	r = compareReport(t, liveHost(plan, `"x"`, `[]`, `{"80/tcp":[{"HostIp":"127.0.0.1","HostPort":""}]}`, `[]`, `null`))
	if hasID(r, "PORT_ADDED") || hasID(r, "PORT_REMOVED") {
		t.Fatalf("both forms request a random port: %+v", r)
	}
}

func TestIPv6LoopbackListenerDoesNotBlockIPv4Wildcard(t *testing.T) {
	list := parseSockets([]byte("LISTEN 0 128 [::1]:18354 [::]:*\nUNCONN 0 0 127.0.0.53%lo:53 0.0.0.0:*\nUNCONN 0 0 [fe80::1]%eth0:546 [::]:*\n"))
	if occupied(18354, "0.0.0.0", list) {
		t.Error("an IPv6 loopback listener cannot block an IPv4-only binding")
	}
	// Without a host IP, Docker also binds the IPv6 wildcard.
	if !occupied(18354, "", list) || !occupied(18354, "::", list) {
		t.Error("IPv6 conflict lost")
	}
	if !occupied(53, "127.0.0.53", list) || !occupied(546, "fe80::1", list) {
		t.Error("listener with an interface suffix was missed")
	}
}

func TestRemoteBuildContextWithoutScheme(t *testing.T) {
	r, err := inspectLinux(context.Background(), Options{}, fakeHost(`{"name":"b","services":{"api":{"build":{"context":"github.com/docker/awesome-compose.git"}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if hasID(r, "BUILD_CONTEXT_MISSING") {
		t.Fatalf("remote Git context checked as a local folder: %+v", r)
	}
}

// "docker compose run" containers carry the same service label.
func TestOneOffContainersAreExcluded(t *testing.T) {
	h := liveHost(`{"name":"demo","services":{"web":{}}}`, `"x"`, `[]`, `{}`, `[]`, `null`)
	old := h.Run
	h.Run = func(ctx context.Context, command string, args ...string) ([]byte, error) {
		v := command + " " + strings.Join(args, " ")
		if strings.HasPrefix(v, "docker ps --filter label=com.docker.compose.project=") && !strings.Contains(v, "label=com.docker.compose.oneoff=False") {
			return []byte("feedbeef1234|web\ndeadbeef1234|web\n"), nil
		}
		return old(ctx, command, args...)
	}
	if r := compareReport(t, h); hasID(r, "REPLICAS_UNSUPPORTED") || !hasID(r, "RUNNING_MATCH") {
		t.Fatalf("one-off container counted as a replica: %+v", r)
	}
}

func TestComposeFailureCausesAreDistinguished(t *testing.T) {
	h := fakeHost(goodModel)
	h.Run = func(context.Context, string, ...string) ([]byte, error) {
		return nil, &exec.Error{Name: "docker", Err: exec.ErrNotFound}
	}
	r, err := inspectLinux(context.Background(), Options{}, h)
	if f, _ := find(r, "COMPOSE"); err == nil || !strings.Contains(f.Message, "not found") {
		t.Fatalf("missing Docker CLI not explained: %+v", r)
	}
	h.Run = func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("killed") }
	ctx, cancel := context.WithTimeout(context.Background(), 0)
	defer cancel()
	r, err = inspectLinux(ctx, Options{}, h)
	if f, _ := find(r, "COMPOSE"); err == nil || !strings.Contains(f.Message, "in time") {
		t.Fatalf("timeout not explained: %+v", r)
	}
}

// The Compose plugin runs as a child of docker and keeps its output open.
func TestCommandTimeoutAppliesToChildProcesses(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	begin := time.Now()
	if _, err := run(ctx, "sh", "-c", "sleep 5 & wait"); err == nil {
		t.Fatal("expected a timeout")
	}
	if spent := time.Since(begin); spent > 3*time.Second {
		t.Fatalf("the time limit was ignored: %s", spent)
	}
}

func TestHelpAndVersionFlags(t *testing.T) {
	var out, errw bytes.Buffer
	if code := start([]string{"--version"}, &out, &errw); code != 0 || strings.TrimSpace(out.String()) != version {
		t.Errorf("--version: code %d, output %q", code, out.String())
	}
	if code := start([]string{"compare", "--help"}, &out, &errw); code != 0 {
		t.Errorf("compare --help: code %d", code)
	}
	if !strings.Contains(errw.String(), "beforeup compare") {
		t.Errorf("help names the wrong command: %s", errw.String())
	}
}
