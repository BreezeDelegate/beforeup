package main

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
)

const (
	actionCreate    = "create"
	actionRecreate  = "recreate"
	actionScale     = "scale"
	actionStart     = "start"
	actionRestart   = "restart"
	actionUnchanged = "unchanged"
	actionOrphan    = "orphan"
)

type mount struct {
	Type, Name, Source, Destination string
	RW                              bool
}

// container is the part of "docker inspect" that BeforeUp compares.
type container struct {
	ID, Image string
	State     struct{ Status string }
	Config    struct {
		Image, User, WorkingDir, Hostname string
		Env, Cmd, Entrypoint              []string
		Labels                            map[string]string
	}
	HostConfig struct {
		NetworkMode, PidMode, IpcMode string
		PortBindings                  map[string][]hostBinding
		RestartPolicy                 struct {
			Name              string
			MaximumRetryCount int
		}
		Privileged, ReadonlyRootfs bool
		CapAdd, CapDrop            []string
	}
	Mounts          []mount
	NetworkSettings struct {
		Networks map[string]struct{ NetworkID string }
	}
}

func (c container) label(name string) string { return c.Config.Labels["com.docker.compose."+name] }

type image struct {
	ID     string `json:"Id"`
	Config struct {
		User, WorkingDir     string
		Env, Cmd, Entrypoint []string
		Labels               map[string]string
		Volumes              map[string]struct{}
	}
}

// inspectJSON tolerates missing objects: docker inspect still prints the
// others, and exits with an error.
func inspectJSON[T any](ctx context.Context, h Host, command []string, names []string) ([]T, error) {
	if len(names) == 0 {
		return nil, nil
	}
	raw, err := h.Run(ctx, "docker", append(command, names...)...)
	var out []T
	if json.Unmarshal(raw, &out) != nil {
		return nil, err
	}
	return out, nil
}

func projectContainers(ctx context.Context, h Host, filter string) ([]container, error) {
	raw, err := h.Run(ctx, "docker", "ps", "-aq", "--no-trunc", "--filter", filter, "--filter", "label=com.docker.compose.oneoff=False")
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, id := range strings.Fields(string(raw)) {
		if checkedID(id) {
			ids = append(ids, id)
		}
	}
	return inspectJSON[container](ctx, h, []string{"inspect"}, ids)
}

// together runs n independent steps at the same time, eight at most.
func together(n int, step func(int)) {
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			step(i)
		}()
	}
	wg.Wait()
}

type planner struct {
	ctx        context.Context
	h          Host
	m          model
	hashes     map[string]string
	live       map[string][]container
	byID       map[string]container
	images     map[string]image // by reference and by ID
	networks   map[string]string
	recreated  map[string]bool
	resolved   func() map[string]string // second opinion on hashes, asked once if needed
	unreadable bool
}

// plan predicts what docker compose up -d would do.
func plan(parent context.Context, o Options, h Host, hostOS string) (Report, error) {
	r := Report{Findings: []Finding{}}
	ctx, cancel := context.WithTimeout(parent, timeLimit)
	defer cancel()
	// These do not depend on each other, and each docker command is slow to start.
	var m model
	var e engine
	var hashes map[string]string
	var errs [2]error
	var parts [2]Report
	version := 0
	together(4, func(i int) {
		switch i {
		case 0:
			m, errs[0] = resolve(ctx, o, h, &parts[0])
		case 1:
			e, errs[1] = inspectEngine(ctx, h, &parts[1])
		case 2:
			hashes = serviceHashes(ctx, o, h)
		case 3:
			version = composeVersion(ctx, h)
		}
	})
	r.Project = parts[0].Project
	for i := range parts {
		r.merge(parts[i])
		if errs[i] != nil {
			return r, errs[i]
		}
	}
	containers, err := projectContainers(ctx, h, "label=com.docker.compose.project="+m.Name)
	if err != nil {
		r.add("BASELINE_UNKNOWN", "blocker", "", "The containers of this project could not be read.", "Run docker compose ps to see the detailed error.")
		return r, err
	}
	p := planner{ctx: ctx, h: h, m: m, hashes: hashes, live: map[string][]container{}, byID: map[string]container{}, recreated: map[string]bool{}}
	p.resolved = sync.OnceValue(func() map[string]string { return resolvedHashes(ctx, m, h) })
	for _, c := range containers {
		p.byID[c.ID] = c
		if name := c.label("service"); name != "" && c.label("config-hash") != "" {
			p.live[name] = append(p.live[name], c)
		}
	}
	together(2, func(i int) { []func(){p.readImages, p.readNetworks}[i]() })

	plans := map[string]*ServicePlan{}
	for _, name := range p.order() {
		s := p.service(name)
		plans[name] = &s
		p.recreated[name] = s.Action == actionRecreate
	}
	p.dependents(plans, version)
	selected := map[string]bool{}
	for _, name := range m.serviceNames() {
		s := plans[name]
		if s.Action == actionCreate || s.Action == actionRecreate || s.Action == actionScale {
			selected[name] = true
		}
		r.Services = append(r.Services, *s)
	}
	for _, name := range sortedKeys(p.live) {
		if _, exists := m.Services[name]; !exists {
			r.Services = append(r.Services, ServicePlan{Name: safeLabel(name), Action: actionOrphan, Notes: []string{"Not in the file any more. It is left as it is, unless you use --remove-orphans."}})
		}
	}
	r.Summary.Actions = map[string]int{}
	for _, s := range r.Services {
		r.Summary.Actions[s.Action]++
	}
	for _, name := range m.serviceNames() {
		if m.Services[name].declares("env_file") {
			r.add("ENV_FILE_UNRESOLVED", "warning", name, "This version of Docker Compose does not say what is in env_file, so changes in that file are not detected.", "Update Docker Compose.")
		}
	}
	if p.unreadable {
		r.add("BASELINE_UNKNOWN", "warning", "", "Some containers or images could not be read, so the plan may be incomplete.", "")
	}
	for _, name := range m.serviceNames() {
		if s := plans[name]; s.Action == actionRecreate || s.Action == actionScale {
			p.lostFiles(name, s.Action, &r)
		}
		if s := plans[name]; s.Action == actionRecreate || s.Action == actionCreate {
			p.newVolumes(name, &r)
		}
	}
	if len(containers) == 0 {
		otherProject(ctx, o, h, m, &r)
	}
	resourceChecks(ctx, h, m, &r)
	e.compose = version
	if len(selected) > 0 {
		hostChecks(ctx, o, h, m, e, hostOS, selected, &r)
	}
	timeCheck(ctx, &r)
	return r, nil
}

// dependents adds what happens to services that depend on a recreated one.
// Compose changed this twice: before 2.29.4 they were recreated as well, then
// restarted, and since 2.35 they are left alone unless restart is true.
func (p *planner) dependents(plans map[string]*ServicePlan, version int) {
	for _, name := range p.order() {
		s := plans[name]
		if s.Action != actionUnchanged && s.Action != actionStart || len(p.live[name]) == 0 {
			continue
		}
		for _, dep := range sortedKeys(p.m.Services[name].DependsOn) {
			d := plans[dep]
			if d == nil || d.Action != actionRecreate {
				continue
			}
			if version < 22904 {
				s.Action, s.Changes = actionRecreate, []Change{{"depends_on", "recreated together with " + dep}}
				p.recreated[name] = true
			} else if (version < 23500 || p.m.Services[name].DependsOn[dep].Restart) && s.Action == actionUnchanged {
				s.Action, s.Changes = actionRestart, []Change{{"depends_on", "restarts together with " + dep}}
			}
			break
		}
	}
}

// parents lists the services whose container this one is attached to.
func (p *planner) parents(name string) []string {
	s := p.m.Services[name]
	var out []string
	for _, mode := range []string{s.NetworkMode, s.PID, s.IPC} {
		if parent, ok := strings.CutPrefix(mode, "service:"); ok {
			out = append(out, parent)
		}
	}
	for _, v := range s.VolumesFrom {
		if !strings.HasPrefix(v, "container:") {
			parent, _, _ := strings.Cut(v, ":")
			out = append(out, parent)
		}
	}
	return out
}

// order puts services after the ones they are attached to or depend on.
func (p *planner) order() []string {
	var out []string
	seen := map[string]bool{}
	var visit func(string)
	visit = func(name string) {
		if _, exists := p.m.Services[name]; !exists || seen[name] {
			return
		}
		seen[name] = true
		for _, dep := range append(p.parents(name), sortedKeys(p.m.Services[name].DependsOn)...) {
			visit(dep)
		}
		out = append(out, name)
	}
	for _, name := range p.m.serviceNames() {
		visit(name)
	}
	return out
}

func (p *planner) readImages() {
	refs := map[string]bool{}
	for name, s := range p.m.Services {
		if len(s.Provider) == 0 {
			refs[p.m.image(name)] = true
		}
	}
	for _, c := range p.byID {
		refs[c.Image] = true
	}
	p.images = map[string]image{}
	// One request per image: the output does not say which name it answers.
	names := sortedKeys(refs)
	found := make([]*image, len(names))
	together(len(names), func(i int) {
		if one, _ := inspectJSON[image](p.ctx, p.h, []string{"image", "inspect"}, names[i:i+1]); len(one) == 1 {
			found[i] = &one[0]
		}
	})
	for i, one := range found {
		if one != nil {
			p.images[names[i]] = *one
		}
	}
}

func (p *planner) readNetworks() {
	raw, err := p.h.Run(p.ctx, "docker", "network", "ls", "--no-trunc", "--format", "{{.Name}}|{{.ID}}")
	if err != nil {
		p.unreadable = true
		return
	}
	p.networks = map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		if name, id, ok := strings.Cut(strings.TrimSpace(line), "|"); ok {
			p.networks[name] = id
		}
	}
}

func (p *planner) service(name string) ServicePlan {
	s := p.m.Services[name]
	out := ServicePlan{Name: name, Action: actionUnchanged}
	if len(s.Provider) > 0 {
		out.Notes = append(out.Notes, "Handled by an external provider, not checked.")
		return out
	}
	containers, want := p.live[name], s.replicas()
	_, haveImage := p.images[p.m.image(name)]
	switch {
	case s.Build != nil && s.PullPolicy == "build":
		out.Notes = append(out.Notes, "The image is rebuilt each time (pull_policy: build), so the container may be recreated.")
	case s.Build != nil && !haveImage:
		out.Notes = append(out.Notes, "The image will be built first.")
	case s.PullPolicy == "always":
		out.Notes = append(out.Notes, "Compose looks for a newer image each time (pull_policy: always), so the container may be recreated.")
	case !haveImage && want > 0:
		out.Notes = append(out.Notes, "The image will be downloaded first.")
	}
	if len(containers) == 0 {
		if want > 0 {
			out.Action = actionCreate
			if want > 1 {
				out.Changes = append(out.Changes, Change{"replicas", fmt.Sprintf("%d containers", want)})
			}
		}
		return out
	}
	if want == 0 {
		out.Action = actionScale
		out.Changes = []Change{{"replicas", fmt.Sprintf("%d -> 0", len(containers))}}
		return out
	}
	// Every replica comes from the same definition; an outdated one is enough.
	for _, c := range containers {
		if changes, recreate := p.compare(name, c); recreate {
			out.Action, out.Changes = actionRecreate, changes
			break
		}
	}
	if len(containers) != want {
		out.Changes = append(out.Changes, Change{"replicas", fmt.Sprintf("%d -> %d", len(containers), want)})
		if out.Action == actionUnchanged {
			out.Action = actionScale
		}
	}
	if out.Action == actionUnchanged {
		for _, c := range containers {
			if c.State.Status != "running" && c.State.Status != "restarting" {
				out.Action = actionStart
				out.Changes = []Change{{"state", "currently " + safeLabel(c.State.Status)}}
			}
		}
	}
	return out
}

// compare follows the rules Compose applies to an existing container.
func (p *planner) compare(name string, c container) ([]Change, bool) {
	s := p.m.Services[name]
	var forced []Change
	parents := p.parents(name)
	for _, parent := range parents {
		if p.recreated[parent] {
			forced = append(forced, Change{"depends_on", "attached to " + parent + ", which is recreated"})
			break
		}
	}
	local, found := p.images[p.m.image(name)]
	if found && s.Platform == "" && c.Config.Image == p.m.image(name) && local.ID != c.Image {
		forced = append(forced, Change{"image", "a different " + p.m.image(name) + " is now on this machine"})
	}
	if p.networks != nil {
		for _, key := range sortedKeys(s.Networks) {
			network := p.m.Networks[key].Name
			attached, ok := c.NetworkSettings.Networks[network]
			if id := p.networks[network]; ok && attached.NetworkID != "" && id != attached.NetworkID {
				forced = append(forced, Change{"networks", "network " + network + " was removed or recreated"})
			}
		}
	}
	hash, known := p.hashes[name]
	if s.declares("env_file") {
		known = false
	}
	if known && len(parents) == 0 && p.upToDate(name, hash, c) {
		return forced, len(forced) > 0
	}
	changes := p.explain(name, c)
	if len(changes) == 0 && len(forced) == 0 {
		if !known || len(parents) > 0 {
			return nil, false
		}
		changes = []Change{unexplained(s)}
	}
	return append(forced, changes...), true
}

func (p *planner) upToDate(name, hash string, c container) bool {
	label := c.label("config-hash")
	sameVariables := len(p.environmentChanges(name, c)) == 0
	if hash == label && sameVariables {
		return true
	}
	if second, ok := p.resolved()[name]; ok {
		return second == label
	}
	return hash == label
}

// lostFiles looks for files written inside a container that is going to be
// replaced. They are not in a volume, so nothing carries them over.
func (p *planner) lostFiles(name, action string, r *Report) {
	containers := p.live[name]
	if action == actionScale {
		want := p.m.Services[name].replicas()
		if len(containers) <= want {
			return
		}
		// Compose removes the highest numbers first.
		containers = slices.Clone(containers)
		sort.Slice(containers, func(i, j int) bool { return number(containers[i]) < number(containers[j]) })
		containers = containers[want:]
	}
	folders, total := map[string]int{}, 0
	for _, c := range containers {
		raw, err := p.h.Run(p.ctx, "docker", "diff", c.ID)
		if err != nil {
			r.add("FILES_UNKNOWN", "warning", name, "BeforeUp could not check whether files were written inside the container.", "")
			return
		}
		for folder, n := range writtenFiles(raw, c.Mounts) {
			folders[folder] += n
			total += n
		}
	}
	if total == 0 {
		return
	}
	names := sortedKeys(folders)
	sort.SliceStable(names, func(i, j int) bool { return folders[names[i]] > folders[names[j]] })
	list := make([]string, 0, 4)
	for i, folder := range names {
		if i == 3 {
			list = append(list, "...")
			break
		}
		list = append(list, fmt.Sprintf("%s (%d)", folder, folders[folder]))
	}
	files := "files"
	if total == 1 {
		files = "file"
	}
	r.add("FILES_LOST", "warning", name, fmt.Sprintf("%d %s written inside the container will be lost: %s.", total, files, strings.Join(list, ", ")), "To keep them, copy them out with docker cp, then mount a volume there.")
}

func number(c container) int {
	n, _ := strconv.Atoi(c.label("container-number"))
	return n
}

var disposable = []string{"/tmp", "/run", "/var/run", "/var/cache", "/var/log", "/var/tmp", "/var/lib/apt", "/var/lib/nginx", "/etc/s6", "/dev", "/proc", "/sys", "/root/.cache", "/root/.npm"}

func inside(file, folder string) bool {
	return file == folder || strings.HasPrefix(file, strings.TrimSuffix(folder, "/")+"/")
}

// writtenFiles counts new files by folder. docker diff also lists folders;
// those with something new inside are not counted themselves.
func writtenFiles(raw []byte, mounts []mount) map[string]int {
	var added []string
	for _, line := range strings.Split(string(raw), "\n") {
		if file, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), "A "); ok {
			added = append(added, file)
		}
	}
	sort.Strings(added)
	parents := map[string]bool{}
	for _, file := range added {
		parents[path.Dir(file)] = true
	}
	out := map[string]int{}
next:
	for _, file := range added {
		if parents[file] || strings.HasSuffix(file, ".pid") || strings.HasSuffix(file, ".pyc") || strings.HasSuffix(file, ".sock") || strings.HasSuffix(file, "/__pycache__") {
			continue
		}
		for _, folder := range disposable {
			if inside(file, folder) {
				continue next
			}
		}
		for _, m := range mounts {
			// Docker creates the mount point itself in the container.
			if inside(file, m.Destination) || inside(m.Destination, file) {
				continue next
			}
		}
		folder := path.Dir(file)
		if parts := strings.Split(folder, "/"); len(parts) > 4 {
			folder = strings.Join(parts[:4], "/")
		}
		out[folder]++
	}
	return out
}

// newVolumes warns when a service moves away from a volume that holds data.
func (p *planner) newVolumes(name string, r *Report) {
	for _, c := range p.live[name] {
		for _, old := range c.Mounts {
			if old.Type != "volume" && old.Type != "bind" || inherited(old, p.images[c.Image]) {
				continue
			}
			if want, ok := p.plannedMounts(name)[old.Destination]; !ok {
				r.add("MOUNT_REMOVED", "warning", name, old.Destination+" will no longer be mounted. The new container will not see the current files.", "The data stays on the machine. Put the mount back if the service still needs it.")
			} else if !sameMount(old, want) {
				message := old.Destination + " will use another folder. The new container will not see the current files."
				if want.Type == "volume" && want.Name == "" {
					message = old.Destination + " will use a new, empty volume. The new container will not see the current files."
				} else if want.Type == "volume" {
					message = old.Destination + " will use volume " + want.Name + " instead. The new container will not see the current files."
				}
				r.add("MOUNT_SOURCE_CHANGED", "warning", name, message, "The old data stays on the machine. Copy it over if the service needs it.")
			}
		}
		return
	}
}

// otherProject catches a renamed project: same folder, new name, and therefore
// new empty volumes next to the old containers.
func otherProject(ctx context.Context, o Options, h Host, m model, r *Report) {
	folder := "."
	if len(o.Files) > 0 {
		folder = filepath.Dir(o.Files[0])
	}
	folder, err := filepath.Abs(folder)
	if err != nil {
		return
	}
	containers, err := projectContainers(ctx, h, "label=com.docker.compose.project.working_dir="+folder)
	if err != nil {
		return
	}
	for _, c := range containers {
		old := safeLabel(c.label("project"))
		_, sameService := m.Services[c.label("service")]
		if old != m.Name && sameService {
			r.add("OTHER_PROJECT_NAME", "warning", "", fmt.Sprintf("This folder already has containers under the project name %s. As %s, it starts a second copy with new, empty volumes.", old, m.Name), "To update the existing containers, use the old name: docker compose -p "+old+" up -d.")
			return
		}
	}
}
