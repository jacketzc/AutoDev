package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestConfigLayering(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := t.TempDir()
	write := func(path, contents string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	c, _, err := loadConfig(root, "")
	if err != nil || c.Workers != 3 || c.Reviewers != 2 || c.Subagents != 2 || c.Retries != 2 || !c.Visual || c.Desktop != "temporary" || c.DefaultAgent != codexAgent || c.Agents.Codex.Executable != "codex" || c.Agents.DeepSeek.Executable != "dsh" {
		t.Fatalf("defaults: %+v %v", c, err)
	}
	write(configPath(), "max_workers = 2\nallow_visual_review = false\n")
	write(filepath.Join(root, ".autodev.toml"), "max_workers = 29\nmax_reviewers = 1\n")
	overlay := filepath.Join(root, "overlay.toml")
	write(overlay, "max_reviewers = 7\ndesktop_control = 'session'\n")
	c, g, err := loadConfig(root, overlay)
	if err != nil || c.Workers != 2 || c.Reviewers != 2 || c.Visual || c.Desktop != "session" || g.Workers != 2 {
		t.Fatalf("layers: %+v, global: %+v, error: %v", c, g, err)
	}
	write(overlay, "desktop_control = 'typo'\n")
	if _, _, err := loadConfig(root, overlay); err == nil {
		t.Fatal("invalid mode accepted")
	}
}

func TestRounds(t *testing.T) {
	var task Task
	if nextRound(&task, 0, "") == nil || nextRound(&task, 0, "new cause") == nil {
		t.Fatal("disabled rounds accepted")
	}
	if nextRound(&task, 2, "premature remedy") == nil {
		t.Fatal("premature remedy accepted")
	}
	for i := 0; i < 2; i++ {
		if err := nextRound(&task, 2, ""); err != nil {
			t.Fatal(err)
		}
	}
	if nextRound(&task, 2, "") == nil {
		t.Fatal("exhausted regular round accepted")
	}
	if err := nextRound(&task, 2, "alternative implementation"); err != nil {
		t.Fatal(err)
	}
	if nextRound(&task, 2, "another remedy") == nil || len(task.Rounds) != 3 || !task.Rounds[2].Remedy {
		t.Fatal(task.Rounds)
	}
}

func TestEventsAndReview(t *testing.T) {
	path := filepath.Join(t.TempDir(), "output")
	id := "01a2593e-1603-7db3-9429-2f8efa537020"
	raw := "{\"type\":\"thread.started\",\"thread_id\":\"" + id + "\"}\n{\"type\":\"future_event\"}\ninvalid\n{\"type\":\"turn.failed\"}"
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	thread, turn := executionEvents(path)
	if thread != id || turn != "turn.failed" {
		t.Fatalf("parsed %q %q", thread, turn)
	}
	for _, tc := range []struct {
		raw   string
		valid bool
	}{
		{`{"verdict":"PASS","findings":[],"verification":"ran tests"}`, true},
		{`{"verdict":"PASS","verification":"missing findings"}`, false},
		{`{"verdict":"PASS","findings":[{"summary":"broken","evidence":"test","severity":"major"}],"verification":"test failed"}`, false},
		{`{"verdict":"BLOCKED","findings":[],"verification":"requires unavailable fixture"}`, true},
	} {
		if err := os.WriteFile(path, []byte(tc.raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readReview(path); (err == nil) != tc.valid {
			t.Fatalf("%s: %v", tc.raw, err)
		}
	}
}

func TestStaleIdentity(t *testing.T) {
	p, err := identity(os.Getpid())
	if err != nil || !p.alive() {
		t.Fatalf("identity %+v: %v", p, err)
	}
	p.Start++
	if p.alive() || !errors.Is(p.send(unix.Signal(0)), os.ErrProcessDone) {
		t.Fatal("stale identity considered live")
	}
}

func TestRoleParameters(t *testing.T) {
	r := Run{ID: "run", Role: "worker"}
	joined := strings.Join(agentCommand("/tmp/session", r, Config{Subagents: 0}), " ")
	if !strings.Contains(joined, "agents.enabled=false") || !strings.Contains(joined, "--sandbox workspace-write") {
		t.Fatal(joined)
	}
	r.Role, r.Resume = "reviewer", "01a2593e-1603-7db3-9429-2f8efa537020"
	joined = strings.Join(agentCommand("/tmp/session", r, Config{}), " ")
	if !strings.Contains(joined, "sandbox_mode=\"read-only\"") || !strings.Contains(joined, "--output-schema") ||
		!strings.HasSuffix(joined, r.Resume+" -") {
		t.Fatal(joined)
	}
}

func TestAgentSettingsTrustAndPrecedence(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := atomicFile(path, []byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	projectConfig := filepath.Join(root, ".autodev.toml")
	overlay := filepath.Join(root, "override.toml")
	write(configPath(), "default_agent = 'deepseek'\n[agents.codex]\nexecutable = '/trusted/codex'\n")
	write(projectConfig, "default_agent = 'codex'\n")
	write(overlay, "default_agent = 'deepseek'\n")
	c, _, err := loadConfig(root, overlay)
	if err != nil || c.DefaultAgent != dshAgent || c.Agents.Codex.Executable != "/trusted/codex" {
		t.Fatalf("effective agent settings: %+v, %v", c, err)
	}
	write(projectConfig, "[agents.codex]\nexecutable = '/project/program'\n")
	if _, _, err := loadConfig(root, overlay); err == nil || !strings.Contains(err.Error(), "user configuration") {
		t.Fatalf("project executable accepted: %v", err)
	}
	write(projectConfig, "default_agent = 'codex'\n")
	write(overlay, "[agents.deepseek]\nexecutable = '/override/program'\n")
	if _, _, err := loadConfig(root, overlay); err == nil || !strings.Contains(err.Error(), "user configuration") {
		t.Fatalf("override executable accepted: %v", err)
	}
}

func TestSavedAgent(t *testing.T) {
	dir := t.TempDir()
	s := Session{Version: 1, ID: filepath.Base(dir), Project: Project{Common: "/git/common"}}
	if err := saveSession(dir, s); err != nil {
		t.Fatal(err)
	}
	got, err := loadSession(dir)
	if err != nil || got.Agent != codexAgent || got.Version != 1 {
		t.Fatalf("legacy state: %+v, %v", got, err)
	}
	state := filepath.Join(dir, "state.json")
	s.Version = 2
	if err := writeJSON(state, s); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSession(dir); err == nil {
		t.Fatal("new state with missing agent accepted via legacy backup")
	}
	s.Agent = dshAgent
	if err := writeJSON(state, s); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSession(dir); err == nil {
		t.Fatal("conflicting agent accepted")
	}
	if err := saveSession(dir, s); err != nil {
		t.Fatal(err)
	}
	if err := atomicFile(state, []byte("{")); err != nil {
		t.Fatal(err)
	}
	got, err = loadSession(dir)
	if err != nil || got.Agent != dshAgent {
		t.Fatalf("DeepSeek backup: %+v, %v", got, err)
	}
}
