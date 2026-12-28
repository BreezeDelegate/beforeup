package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type Options struct {
	Files, EnvFiles, Profiles []string
	ProjectName               string
	MinFreeGiB                uint64
}

func (o Options) compose(command ...string) []string {
	a := []string{"compose"}
	if o.ProjectName != "" {
		a = append(a, "-p", o.ProjectName)
	}
	for _, v := range o.Files {
		a = append(a, "-f", v)
	}
	for _, v := range o.EnvFiles {
		a = append(a, "--env-file", v)
	}
	for _, v := range o.Profiles {
		a = append(a, "--profile", v)
	}
	return append(a, command...)
}

type portConfig struct {
	Target    int    `json:"target"`
	Published string `json:"published"`
	HostIP    string `json:"host_ip"`
	Protocol  string `json:"protocol"`
}

func (p portConfig) protocol() string {
	if p.Protocol == "" {
		return "tcp"
	}
	return strings.ToLower(p.Protocol)
}

type volumeConfig struct {
	Type     string `json:"type"`
	Source   string `json:"source"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"read_only"`
	Bind     *struct {
		CreateHostPath *bool `json:"create_host_path"`
	} `json:"bind"`
}

// refusesMissing reports whether "up" fails when the source does not exist.
// Compose 5 prints create_host_path when it is false, Compose 2 when it is true.
func (v volumeConfig) refusesMissing(compose int) bool {
	if v.Bind == nil {
		return false
	}
	if v.Bind.CreateHostPath != nil {
		return !*v.Bind.CreateHostPath
	}
	return compose < 50000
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
	Build *struct {
		Context string `json:"context"`
	} `json:"build"`
	Image         string                     `json:"image"`
	Platform      string                     `json:"platform"`
	PullPolicy    string                     `json:"pull_policy"`
	Provider      json.RawMessage            `json:"provider"`
	ContainerName string                     `json:"container_name"`
	Command       words                      `json:"command"`
	Entrypoint    words                      `json:"entrypoint"`
	Environment   map[string]*string         `json:"environment"`
	Labels        map[string]string          `json:"labels"`
	User          string                     `json:"user"`
	WorkingDir    string                     `json:"working_dir"`
	Hostname      string                     `json:"hostname"`
	Restart       string                     `json:"restart"`
	Privileged    bool                       `json:"privileged"`
	ReadOnly      bool                       `json:"read_only"`
	CapAdd        []string                   `json:"cap_add"`
	CapDrop       []string                   `json:"cap_drop"`
	SecurityOpt   []string                   `json:"security_opt"`
	NetworkMode   string                     `json:"network_mode"`
	PID           string                     `json:"pid"`
	IPC           string                     `json:"ipc"`
	Networks      map[string]json.RawMessage `json:"networks"`
	Ports         []portConfig               `json:"ports"`
	Volumes       []volumeConfig             `json:"volumes"`
	VolumesFrom   []string                   `json:"volumes_from"`
	Secrets       []fileGrant                `json:"secrets"`
	Configs       []fileGrant                `json:"configs"`
	Scale         *int                       `json:"scale"`
	DependsOn     map[string]struct {
		Restart bool `json:"restart"`
	} `json:"depends_on"`
	Deploy struct {
		Replicas      *int            `json:"replicas"`
		RestartPolicy json.RawMessage `json:"restart_policy"`
	} `json:"deploy"`

	declared []string // every key present in the resolved service
}

func (s service) replicas() int {
	if s.Scale != nil {
		return *s.Scale
	}
	if s.Deploy.Replicas != nil {
		return *s.Deploy.Replicas
	}
	return 1
}

// words is a command. Some Compose versions (2.24) print it as one string.
type words []string

func (w *words) UnmarshalJSON(raw []byte) error {
	var line string
	if json.Unmarshal(raw, &line) == nil && len(raw) > 0 && raw[0] == '"' {
		*w = splitWords(line)
		return nil
	}
	return json.Unmarshal(raw, (*[]string)(w))
}

// splitWords follows the shell quoting rules Compose applies to a command.
func splitWords(line string) []string {
	out := []string{}
	var word strings.Builder
	var quote rune
	started, escaped := false, false
	for _, c := range line {
		switch {
		case escaped:
			if quote == '"' && c != '"' && c != '\\' {
				word.WriteRune('\\')
			}
			word.WriteRune(c)
			escaped = false
		case c == '\\' && quote != '\'':
			escaped, started = true, true
		case quote != 0:
			if c == quote {
				quote = 0
			} else {
				word.WriteRune(c)
			}
		case c == '"' || c == '\'':
			quote, started = c, true
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			if started {
				out = append(out, word.String())
				word.Reset()
				started = false
			}
		default:
			word.WriteRune(c)
			started = true
		}
	}
	if started {
		out = append(out, word.String())
	}
	return out
}

func (s *service) UnmarshalJSON(raw []byte) error {
	type plain service
	if err := json.Unmarshal(raw, (*plain)(s)); err != nil {
		return err
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil {
		return err
	}
	for key, value := range keys {
		if string(value) != "null" {
			s.declared = append(s.declared, key)
		}
	}
	sort.Strings(s.declared)
	return nil
}

type resource struct {
	Name       string            `json:"name"`
	External   bool              `json:"external"`
	Driver     string            `json:"driver"`
	DriverOpts map[string]string `json:"driver_opts"`
}

type model struct {
	Name     string                `json:"name"`
	Services map[string]service    `json:"services"`
	Volumes  map[string]resource   `json:"volumes"`
	Networks map[string]resource   `json:"networks"`
	Secrets  map[string]fileObject `json:"secrets"`
	Configs  map[string]fileObject `json:"configs"`

	resolved []byte // the configuration exactly as Compose printed it
}

func (m model) serviceNames() []string { return sortedKeys(m.Services) }

func (m model) image(name string) string {
	if image := m.Services[name].Image; image != "" {
		return image
	}
	return m.Name + "-" + name
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

var unsetVariable = regexp.MustCompile(`The \\*"([A-Za-z_][A-Za-z0-9_]*)\\*" variable is not set`)

// resolve asks Compose for the final configuration. Compose has already merged
// files, read .env and left out services whose profile is inactive.
func resolve(ctx context.Context, o Options, h Host, r *Report) (model, error) {
	var raw, notes []byte
	var err error
	args := o.compose("config", "--format", "json")
	if h.Notes != nil {
		raw, notes, err = h.Notes(ctx, "docker", args...)
	} else {
		raw, err = h.Run(ctx, "docker", args...)
	}
	if err != nil {
		switch {
		case errors.Is(err, exec.ErrNotFound):
			r.add("COMPOSE", "blocker", "", "The docker command was not found.", "Install the Docker CLI with Compose v2, or check your PATH.")
		case ctx.Err() != nil:
			r.add("COMPOSE", "blocker", "", "Docker Compose did not answer in time.", "Run docker compose config to see what is slow.")
		default:
			r.add("COMPOSE", "blocker", "", "Docker Compose could not read this project.", "Run docker compose config to see the detailed error.")
		}
		return model{}, errors.New("compose validation failed")
	}
	// config escapes every literal dollar sign as "$$" so that its output can be
	// used as a Compose file again. Undo it to get the values containers receive.
	resolved := raw
	raw = bytes.ReplaceAll(raw, []byte("$$"), []byte("$"))
	var m model
	if json.Unmarshal(raw, &m) != nil || m.Name == "" {
		r.add("COMPOSE", "blocker", "", "Docker Compose returned a configuration that BeforeUp cannot read.", "Run docker compose config to inspect it.")
		return model{}, errors.New("invalid compose output")
	}
	m.resolved = resolved
	r.Project = m.Name
	r.add("COMPOSE", "pass", "", "Docker Compose configuration is valid.", "")
	unset := map[string]bool{}
	for _, match := range unsetVariable.FindAllSubmatch(notes, -1) {
		unset[string(match[1])] = true
	}
	if len(unset) > 0 {
		r.add("VARIABLE_UNSET", "warning", "", "Not set, so Compose uses an empty value: "+strings.Join(sortedKeys(unset), ", ")+".", "Set it in .env or in your shell, or give it a default with ${NAME:-value}.")
	}
	if len(m.Services) == 0 {
		r.add("NO_ACTIVE_SERVICES", "warning", "", "No service is selected.", "Check the Compose file, or enable a profile with --profile.")
	}
	return m, nil
}

// serviceHashes returns the value Compose compares with the label of existing
// containers to decide whether they must be recreated.
func serviceHashes(ctx context.Context, o Options, h Host) map[string]string {
	raw, err := h.Run(ctx, "docker", o.compose("config", "--hash", "*")...)
	if err != nil {
		return nil
	}
	return parseHashes(raw)
}

// resolvedHashes computes the same values from the resolved configuration.
// Compose 2 ignores the content of env_file in "config --hash", although "up"
// does not. Once resolved, those variables are part of the configuration.
func resolvedHashes(ctx context.Context, m model, h Host) map[string]string {
	if h.Pipe == nil {
		return nil
	}
	raw, err := h.Pipe(ctx, m.resolved, "docker", "compose", "-p", m.Name, "-f", "-", "--profile", "*", "config", "--hash", "*")
	if err != nil {
		return nil
	}
	return parseHashes(raw)
}

func parseHashes(raw []byte) map[string]string {
	hashes := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		if f := strings.Fields(line); len(f) == 2 && len(f[1]) == 64 {
			hashes[f[0]] = f[1]
		}
	}
	return hashes
}

// composeVersion returns 2.40.3 as 24003, or a recent version if unknown.
func composeVersion(ctx context.Context, h Host) int {
	raw, err := h.Run(ctx, "docker", "compose", "version", "--short")
	if err == nil {
		if m := versionNumber.FindSubmatch(raw); m != nil {
			n := 0
			for _, part := range m[1:] {
				v, _ := strconv.Atoi(string(part))
				n = n*100 + v
			}
			return n
		}
	}
	return 50000
}

var versionNumber = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)
