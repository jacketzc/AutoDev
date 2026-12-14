package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"golang.org/x/sys/unix"
)

const version = "0.2.1.2"

const (
	codexAgent = "codex"
	dshAgent   = "deepseek"
)

type AgentPrograms struct {
	Codex struct {
		Executable string `toml:"executable"`
	} `toml:"codex"`
	DeepSeek struct {
		Executable  string `toml:"executable"`
		TUIModules  string `toml:"tui_modules"`
		Credentials string `toml:"credentials"`
		Provider    string `toml:"provider"`
		Model       string `toml:"model"`
		BaseURL     string `toml:"base_url"`
	} `toml:"deepseek"`
}

type Config struct {
	Workers      int           `toml:"max_workers"`
	Reviewers    int           `toml:"max_reviewers"`
	Subagents    int           `toml:"max_subagents_per_worker"`
	Retries      int           `toml:"max_review_retries"`
	Visual       bool          `toml:"allow_visual_review"`
	Desktop      string        `toml:"desktop_control"`
	DefaultAgent string        `toml:"default_agent"`
	Agents       AgentPrograms `toml:"agents"`
}

type Project struct {
	Path, Common, Branch, Base string
}

type Session struct {
	Version  int
	Agent    string `json:",omitempty"`
	ID       string
	Project  Project
	StartDir string             `json:",omitempty"`
	Repos    map[string]Project `json:",omitempty"`
	Proxy    string
	Previous []string
	Intent   string
	Created  time.Time
}

type Note struct {
	Time                          time.Time
	Repo                          string `json:",omitempty"`
	Kind, Task, Run, Commit, Text string
}

type Round struct {
	Number    int
	Remedy    bool
	Reason    string
	Kind      string `json:",omitempty"`
	Run       string `json:",omitempty"`
	Head      string `json:",omitempty"`
	Cancelled bool   `json:",omitempty"`
}

type Task struct {
	ID, Prompt   string
	Repo         string `json:",omitempty"`
	Rounds       []Round
	RemedyGrants []int `json:",omitempty"`
}

type Run struct {
	ID, Role, Task, Tree, Base, Head, Prompt, Resume, From, Model, Effort string
	Repo                                                                  string `json:",omitempty"`
	Image                                                                 string `json:",omitempty"`
	WorkspaceSource                                                       bool
	WorkerRequestKey                                                      string `json:",omitempty"`
	WorkerInput                                                           bool   `json:",omitempty"`
	Round                                                                 int
	Args                                                                  []string
	Owner                                                                 process
	ProxyToken                                                            string
	Started                                                               time.Time
}

type Result struct {
	BeforeLaunch            bool   `json:",omitempty"`
	FormatIssue             string `json:",omitempty"`
	FormatRepairExit        *int   `json:",omitempty"`
	FormatRepairTreeChecked bool   `json:",omitempty"`
	ReviewConcern           bool   `json:",omitempty"`
	Exit                    int
	Error                   string
	Thread                  string
	Turn                    string
	Head                    string
	Dirty                   bool
	Review                  *Review
	Issue                   string
	Stopped                 bool
	Finished                time.Time
}

func xdg(key, fallback string) string {
	if dir := os.Getenv(key); filepath.IsAbs(dir) {
		return filepath.Join(dir, "autodev")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, fallback, "autodev")
}

func configPath() string { return filepath.Join(xdg("XDG_CONFIG_HOME", ".config"), "config.toml") }
func storage() string {
	path := filepath.Join(xdg("XDG_DATA_HOME", ".local/share"), "sessions")
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}

func defaultConfig() Config {
	c := Config{Workers: 3, Reviewers: 2, Retries: 2, Visual: true, Desktop: "temporary", DefaultAgent: codexAgent}
	c.Agents.Codex.Executable = codexAgent
	c.Agents.DeepSeek.Executable = "dsh"
	c.Agents.DeepSeek.Provider = dshAccountProvider
	c.Agents.DeepSeek.Model = dshProfileDefaultModel
	return c
}

func loadConfig(project, explicit string) (Config, Config, error) {
	global := defaultConfig()
	path := configPath()
	if err := decodeConfig(path, &global, true); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, Config{}, fmt.Errorf("%s: %w", path, err)
	}
	effective, err := applyConfigOverrides(global, project, explicit)
	if err != nil {
		return Config{}, Config{}, err
	}
	effective.Workers = min(effective.Workers, global.Workers)
	effective.Reviewers = min(effective.Reviewers, global.Reviewers)
	return effective, global, nil
}

func applyConfigOverrides(c Config, project, explicit string) (Config, error) {
	if project != "" {
		path := filepath.Join(project, ".autodev.toml")
		if err := decodeConfig(path, &c, false); err != nil && !errors.Is(err, os.ErrNotExist) {
			return Config{}, fmt.Errorf("%s: %w", path, err)
		}
	}
	if explicit != "" {
		if err := decodeConfig(explicit, &c, false); err != nil {
			return Config{}, fmt.Errorf("%s: %w", explicit, err)
		}
	}
	return c, nil
}

func decodeConfig(path string, c *Config, trusted bool) error {
	meta, err := toml.DecodeFile(path, c)
	if err != nil {
		return err
	}
	if keys := meta.Undecoded(); len(keys) > 0 {
		return fmt.Errorf("unknown setting %s", keys[0])
	}
	if !trusted {
		for _, key := range meta.Keys() {
			if len(key) != 0 && strings.EqualFold(key[0], "agents") {
				return errors.New("agents settings are only allowed in the user configuration")
			}
		}
	}
	return validateConfig(*c)
}

func validateConfig(c Config) error {
	if c.Workers < 0 || c.Reviewers < 0 || c.Subagents < 0 || c.Retries < 0 {
		return errors.New("counts must be non-negative")
	}
	switch c.Desktop {
	case "temporary", "session", "disabled":
	default:
		return errors.New("desktop_control must be temporary, session or disabled")
	}
	return validateDSHRoute(c.Agents.DeepSeek.Provider, c.Agents.DeepSeek.Model, c.Agents.DeepSeek.BaseURL)
}

var identifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,79}$`)
var threadID = regexp.MustCompile(`^[a-fA-F0-9]{8}(-[a-fA-F0-9]{4}){3}-[a-fA-F0-9]{12}$`)

func newID() string {
	var id [12]byte
	if _, err := rand.Read(id[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(id[:])
}
func hashKey(value string) string {
	hash := sha256.Sum256([]byte(value))
	return hex.EncodeToString(hash[:16])
}

func readJSON(path string, into any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, into)
}

func atomicFile(path string, data []byte) error {
	return publishFile(path, data, os.Rename)
}

func publishFile(path string, data []byte, publish func(string, string) error) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".write-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := publish(f.Name(), path); err != nil {
		return err
	}
	parent, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Sync()
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return atomicFile(path, append(data, '\n'))
}

func loadSession(dir string) (Session, error) {
	return loadSessionWith(filepath.Base(dir), func(name string, s *Session) error {
		return readJSON(filepath.Join(dir, name), s)
	}, nil)
}

func loadSessionWith(id string, read func(string, *Session) error, invalid func(string)) (Session, error) {
	var state Session
	for _, name := range []string{"state.json", "state.json.bak"} {
		var s Session
		err := read(name, &s)
		if err != nil || s.ID != id || s.Version != 4 && s.Project.Common == "" {
			if invalid != nil && !errors.Is(err, os.ErrNotExist) {
				invalid(name)
			}
			continue
		}
		switch {
		case s.Version == 1 && len(s.Repos) == 0 && s.Agent == "":
			s.Agent = codexAgent
		case s.Version == 1 && len(s.Repos) == 0 && s.Agent == codexAgent:
		case s.Version == 2 && validAgent(s.Agent) && len(s.Repos) == 0:
		case s.Version == 3 && validAgent(s.Agent) && len(s.Repos) != 0:
		case s.Version == 4 && validAgent(s.Agent) && filepath.IsAbs(s.StartDir) &&
			(s.Project == (Project{}) || s.Project.Common != ""):
		default:
			if state.ID != "" {
				if invalid != nil {
					invalid(name)
				}
				return state, nil
			}
			return Session{}, fmt.Errorf("session %s: invalid state version or saved agent in %s", s.ID, name)
		}
		if state.ID != "" {
			if state.Agent != s.Agent {
				return Session{}, fmt.Errorf("session %s: saved agent conflicts with backup", s.ID)
			}
			return state, nil
		}
		if name == "state.json.bak" {
			fmt.Fprintln(os.Stderr, "Using backup state for session", s.ID)
		}
		state = s
	}
	if state.ID != "" {
		return state, nil
	}
	return Session{}, fmt.Errorf("session %s: state and backup unavailable", id)
}

func saveSession(dir string, s Session) error {
	path := filepath.Join(dir, "state.json")
	if err := writeJSON(path, s); err != nil {
		return err
	}
	return writeJSON(path+".bak", s)
}

var errBusy = errors.New("resource_busy")

func lock(path string, wait bool) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_CREAT|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	mode := unix.LOCK_EX
	if !wait {
		mode |= unix.LOCK_NB
	}
	for {
		err = unix.Flock(fd, mode)
		if err != unix.EINTR {
			break
		}
	}
	if err != nil {
		f.Close()
		if err == unix.EWOULDBLOCK {
			return nil, errBusy
		}
		return nil, err
	}
	return f, nil
}

func withState(dir string, update func() error) error {
	f, err := lock(filepath.Join(dir, "state.lock"), true)
	if err != nil {
		return err
	}
	defer f.Close()
	return update()
}

func subdirs(dir string) []string {
	entries, _ := os.ReadDir(dir)
	var names []string
	for _, entry := range entries {
		if entry.IsDir() && identifier.MatchString(entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	return names
}

func writeOutput(w io.Writer, value any) error { return json.NewEncoder(w).Encode(value) }

func canonical(path string) (string, error) {
	if !filepath.IsAbs(path) {
		var err error
		path, err = filepath.Abs(path)
		if err != nil {
			return "", err
		}
	}
	return filepath.EvalSymlinks(path)
}
func integration(dir string) string      { return filepath.Join(dir, "integration") }
func workerTree(dir, task string) string { return filepath.Join(dir, "trees", task) }
func runDir(dir, id string) string       { return filepath.Join(dir, "runs", id) }

func loadRun(dir, id string) (Run, error) {
	var r Run
	if !identifier.MatchString(id) {
		return r, errors.New("invalid execution ID")
	}
	err := readJSON(filepath.Join(runDir(dir, id), "run.json"), &r)
	if err == nil && r.ID != id {
		err = errors.New("execution record ID mismatch")
	}
	return r, err
}

func note(dir string, n Note) error {
	n.Time = time.Now()
	return writeJSON(filepath.Join(dir, "notes", newID()+".json"), n)
}

func roleEnv(role, dir, bin string) []string {
	var env []string
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		switch key {
		case "AUTODEV_ROLE", "AUTODEV_SESSION", "AUTODEV_BIN":
		default:
			env = append(env, item)
		}
	}
	return append(env, "AUTODEV_ROLE="+role, "AUTODEV_SESSION="+filepath.Base(dir), "AUTODEV_BIN="+bin)
}
