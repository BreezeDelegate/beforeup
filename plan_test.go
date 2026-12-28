package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestSameHashMeansNothingToDo(t *testing.T) {
	f := changed("", nil)
	f.hashes = map[string]string{"web": oldHash}
	r := planOf(t, f)
	action(t, r, "web", actionUnchanged)
	if r.Summary.Warnings+r.Summary.Blockers != 0 {
		t.Fatal(text(r))
	}
}

// Every detail must be readable, without any value or host path.
func TestReasonsNeverContainValues(t *testing.T) {
	f := changed(`,"command":["serve","--token=SECRET1"],"environment":{"TOKEN":"SECRET2","ADDED":"SECRET3"},"labels":{"route":"SECRET4"},"ports":[{"target":80,"published":"8081","protocol":"tcp"}],"volumes":[{"type":"bind","source":"/home/SECRET5","target":"/etc/app","bind":{}},{"type":"volume","source":"new","target":"/data"}],"restart":"always","user":"1000"`, func(c *container) {
		c.Config.Env = []string{"PATH=/bin", "TOKEN=SECRET6", "GONE=SECRET7"}
		c.Config.Labels["route"] = "SECRET8"
		c.HostConfig.PortBindings = map[string][]hostBinding{"80/tcp": {{HostPort: "8080"}}}
		c.Mounts = []mount{{Type: "bind", Source: "/home/SECRET9", Destination: "/etc/app", RW: true}, {Type: "volume", Name: "demo_data", Destination: "/data", RW: true}}
	})
	r := planOf(t, f)
	out := text(r)
	want(t, out, "TOKEN changed", "ADDED added", "GONE removed", "route changed", "8081->80 added", "8080->80 removed",
		"/etc/app uses another folder", "volume demo_data -> demo_new", "no -> always", "none -> 1000", "command      changed",
		"/data will use volume demo_new instead")
	raw, _ := json.Marshal(r)
	if strings.Contains(out+string(raw), "SECRET") {
		t.Fatalf("a value was printed:\n%s", out)
	}
	if strings.Contains(out, "PATH") {
		t.Fatal("a variable of the image was reported")
	}
}

func TestUnknownChangeIsAdmitted(t *testing.T) {
	want(t, text(planOf(t, changed(`,"mem_limit":"64"`, nil))), "perhaps in mem_limit")
	want(t, text(planOf(t, changed("", nil))), "could not tell which one")
}

func TestNewImageBehindTheSameTag(t *testing.T) {
	f := changed("", nil)
	f.hashes = map[string]string{"web": oldHash}
	f.images["demo:1"] = strings.Replace(image1, "one", "two", 1)
	r := planOf(t, f)
	action(t, r, "web", actionRecreate)
	want(t, text(r), "a different demo:1")
	// With a pinned platform, the two IDs cannot be compared this way.
	f.config = strings.Replace(f.config, `"image":"demo:1"`, `"image":"demo:1","platform":"linux/amd64"`, 1)
	action(t, planOf(t, f), "web", actionUnchanged)
}

// Compose 2 leaves env_file out of "config --hash", but "up" uses it.
func TestSecondHashDecidesWhenTheFirstIsWrong(t *testing.T) {
	f := changed(`,"environment":{"K":"1"}`, func(c *container) { c.Config.Env = []string{"K=1"} })
	f.second = map[string]string{"web": oldHash}
	action(t, planOf(t, f), "web", actionUnchanged)

	f = changed(`,"environment":{"K":"2"}`, func(c *container) { c.Config.Env = []string{"K=1"} })
	f.hashes = map[string]string{"web": oldHash}
	r := planOf(t, f)
	action(t, r, "web", actionRecreate)
	want(t, text(r), "K changed")
}

func TestFilesWrittenInTheContainer(t *testing.T) {
	f := changed(`,"mem_limit":"64"`, func(c *container) { c.Mounts = []mount{{Type: "volume", Name: "x", Destination: "/data"}} })
	f.diff = "C /app\nA /app/uploads\nA /app/uploads/a.png\nA /app/uploads/b.png\nA /tmp/x\nA /etc/s6/gitea/lock\nA /run/app.pid\nA /data\nA /app/__pycache__\nA /app/__pycache__/m.pyc\nC /etc/hosts\nD /old\n"
	r := planOf(t, f)
	if got := find(r, "FILES_LOST").Message; got != "2 files written inside the container will be lost: /app/uploads (2)." {
		t.Fatalf("%q\n%s", got, text(r))
	}
	f.diff = "C /etc\nA /tmp/x\n"
	if hasID(planOf(t, f), "FILES_LOST") {
		t.Fatal("temporary files are not a loss")
	}
}

func TestDependents(t *testing.T) {
	db := func() string {
		return web(func(c *container) {
			c.ID = strings.Repeat("b", 64)
			c.Config.Labels["com.docker.compose.service"] = "db"
		})
	}
	for version, expected := range map[string]string{"2.20.3": actionRecreate, "2.29.3": actionRecreate, "2.29.4": actionRestart, "v2.34.0": actionRestart, "2.35.0": actionUnchanged, "5.8.1": actionUnchanged, "dev": actionUnchanged} {
		f := changed("", nil)
		f.version = version
		f.config = `{"name":"demo","services":{"db":{"image":"demo:1","mem_limit":"1"},"web":{"image":"demo:1","depends_on":{"db":{"condition":"service_started"}}}}}`
		f.containers = append(f.containers, db())
		f.hashes = map[string]string{"web": oldHash, "db": newHash}
		f.second = f.hashes
		r := planOf(t, f)
		action(t, r, "db", actionRecreate)
		action(t, r, "web", expected)
	}
}

func TestScaleStartAndOrphan(t *testing.T) {
	f := changed("", nil)
	f.config = strings.Replace(f.config, `"image":"demo:1"`, `"image":"demo:1","scale":2`, 1)
	f.hashes = map[string]string{"web": oldHash}
	r := planOf(t, f)
	action(t, r, "web", actionScale)
	want(t, text(r), "1 -> 2")

	f = changed("", func(c *container) { c.State.Status = "exited" })
	f.hashes = map[string]string{"web": oldHash}
	action(t, planOf(t, f), "web", actionStart)

	f.config = `{"name":"demo","services":{"api":{"image":"demo:1"}}}`
	r = planOf(t, f)
	action(t, r, "web", actionOrphan)
	action(t, r, "api", actionCreate)
}

func TestPlanStopsWhenAPortIsTaken(t *testing.T) {
	f := &fake{config: `{"name":"demo","services":{"web":{"image":"demo:1","ports":[{"target":80,"published":"8080","protocol":"tcp"}]}}}`,
		owners: "deadbeef1234|blog|nginx\n", bindings: map[string]string{"deadbeef1234": `{"80/tcp":[{"HostIp":"","HostPort":"8080"}]}`}}
	r := planOf(t, f)
	if got := find(r, "PORT_USED_BY_OTHER"); got.Level != "blocker" || got.Message != "Port 8080 is already used by nginx (project blog)." {
		t.Fatalf("%+v", got)
	}
	if exitCode(r, nil, false) != 1 {
		t.Fatal("a blocker must stop a script")
	}
	// The running container of the same service is replaced, so its port is free.
	f = changed(`,"mem_limit":"1","ports":[{"target":80,"published":"8080","protocol":"tcp"}]`, nil)
	f.owners = "deadbeef1234|demo|web\n"
	f.bindings = map[string]string{"deadbeef1234": `{"80/tcp":[{"HostIp":"0.0.0.0","HostPort":"8080"}]}`}
	if r := planOf(t, f); r.Summary.Blockers != 0 {
		t.Fatal(text(r))
	}
}

func TestRenamedProjectIsNoticed(t *testing.T) {
	f := &fake{config: `{"name":"renamed","services":{"web":{"image":"demo:1"}}}`, otherDir: []string{web(nil)}}
	want(t, find(planOf(t, f), "OTHER_PROJECT_NAME").Message, "project name demo", "empty volumes")
}

func TestVolumeThatComposeWouldErase(t *testing.T) {
	f := changed("", nil)
	f.config = strings.Replace(f.config, `"name":"demo_data"`, `"name":"demo_data","driver_opts":{"type":"nfs"}`, 1)
	f.volumes = map[string]string{"demo_data": `{"Driver":"local","Labels":{"com.docker.compose.config-hash":"x"}}`}
	want(t, find(planOf(t, f), "VOLUME_REDEFINED").Advice, "erases all its data")
}

func TestImageVolumeIsNotAnnouncedAsRemoved(t *testing.T) {
	f := changed(`,"mem_limit":"1"`, func(c *container) {
		c.Mounts = []mount{{Type: "volume", Name: oldHash, Destination: "/data", RW: true}}
	})
	f.images["sha256:one"] = `{"Id":"sha256:one","Config":{"Cmd":["serve"],"Volumes":{"/data":{}}}}`
	if r := planOf(t, f); hasID(r, "MOUNT_REMOVED") {
		t.Fatal(text(r))
	}
	f.images["sha256:one"] = image1
	if !hasID(planOf(t, f), "MOUNT_REMOVED") {
		t.Fatal("a volume written in the file disappeared without a word")
	}
}

func TestUnresolvedEnvFile(t *testing.T) {
	f := changed(`,"env_file":[{"path":"/x"}]`, func(c *container) { c.Config.Env = []string{"K=1"} })
	r := planOf(t, f)
	action(t, r, "web", actionUnchanged)
	if !hasID(r, "ENV_FILE_UNRESOLVED") {
		t.Fatal("the limit must be stated")
	}
}

func TestPlanFailures(t *testing.T) {
	for _, c := range []struct{ command, id string }{{"config --format", "COMPOSE"}, {"docker info", "DAEMON"}, {"docker ps -aq", "BASELINE_UNKNOWN"}} {
		f := changed("", nil)
		f.fail = map[string]error{c.command: errors.New("SECRET")}
		r, err := plan(context.Background(), Options{}, f.host(), "linux")
		if err == nil || !hasID(r, c.id) || exitCode(r, err, false) != 2 {
			t.Fatalf("%s: %v %+v", c.command, err, r)
		}
		if strings.Contains(find(r, c.id).Message, "SECRET") {
			t.Fatal("raw error printed")
		}
	}
}

func TestSamePathAcrossDockerDesktopForms(t *testing.T) {
	for _, form := range []string{`c:\Users\me\app`, "/run/desktop/mnt/host/c/Users/me/app", "/host_mnt/c/Users/me/app/"} {
		if !samePath(form, `C:\Users\me\app`) {
			t.Error(form)
		}
	}
	if samePath("/srv/A", "/srv/a") {
		t.Error("Linux paths are case-sensitive")
	}
}

func TestIncompletePlanIsNeverReportedAsSafe(t *testing.T) {
	f := changed("", nil)
	h := f.host()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.Run = func(c context.Context, command string, args ...string) ([]byte, error) {
		if args[0] == "diff" {
			cancel()
		}
		return f.host().Run(c, command, args...)
	}
	r, err := plan(ctx, Options{}, h, "linux")
	if exitCode(r, err, false) == 0 || !hasID(r, "TOO_SLOW") {
		t.Fatalf("%+v", r)
	}
}
