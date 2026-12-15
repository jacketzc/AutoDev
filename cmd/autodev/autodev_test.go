package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConfigLayering(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("APPDATA", t.TempDir())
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
	if err != nil || c.Workers != 3 || c.Reviewers != 2 || c.Subagents != 0 || c.Retries != 2 || !c.Visual || c.Desktop != "temporary" || c.DefaultAgent != codexAgent || c.Agents.Codex.Executable != "codex" || c.Agents.DeepSeek.Executable != "dsh" {
		t.Fatalf("defaults: %+v %v", c, err)
	}
	write(configPath(), "max_workers = 2\nallow_visual_review = false\n")
	write(filepath.Join(root, ".autodev.toml"), "max_workers = 29\nmax_reviewers = 1\n")
	overlay := filepath.Join(root, "overlay.toml")
	write(overlay, "max_reviewers = 7\nmax_subagents_per_worker = 2\ndesktop_control = 'session'\n")
	c, g, err := loadConfig(root, overlay)
	if err != nil || c.Workers != 2 || c.Reviewers != 2 || c.Subagents != 2 || c.Visual || c.Desktop != "session" || g.Workers != 2 {
		t.Fatalf("layers: %+v, global: %+v, error: %v", c, g, err)
	}
	write(overlay, "desktop_control = 'typo'\n")
	if _, _, err := loadConfig(root, overlay); err == nil {
		t.Fatal("invalid mode accepted")
	}
}

func TestRounds(t *testing.T) {
	var task Task
	if nextRound("", &task, 0, "", "") == nil || nextRound("", &task, 0, "new cause", "") == nil {
		t.Fatal("disabled rounds accepted")
	}
	if nextRound("", &task, 2, "premature remedy", "") == nil {
		t.Fatal("premature remedy accepted")
	}
	for i := 0; i < 2; i++ {
		if err := nextRound("", &task, 2, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	if nextRound("", &task, 2, "", "") == nil {
		t.Fatal("exhausted regular round accepted")
	}
	if err := nextRound("", &task, 2, "alternative implementation", ""); err != nil {
		t.Fatal(err)
	}
	if nextRound("", &task, 2, "another remedy", "") == nil || len(task.Rounds) != 3 || !task.Rounds[2].Remedy {
		t.Fatal(task.Rounds)
	}
}

func TestWorkerInputRequiresLaunchReceipt(t *testing.T) {
	dir := t.TempDir()
	input := &workerInput{prompt: strings.NewReader("repair request"), receipt: dir}
	if got, err := io.ReadAll(input); len(got) != 0 || err == nil || input.recorded {
		t.Fatalf("released input without a launch receipt: %q, %v", got, err)
	}
	input.receipt = filepath.Join(dir, "worker-started")
	if got, err := io.ReadAll(input); string(got) != "repair request" || err != nil {
		t.Fatalf("did not release input after recording launch: %q, %v", got, err)
	}
	if _, err := os.Stat(input.receipt); err != nil {
		t.Fatal(err)
	}
}

func TestEventsAndReview(t *testing.T) {
	path := filepath.Join(t.TempDir(), "output")
	id := "01a2593e-1603-7db3-9429-2f8efa537020"
	raw := "{\"type\":\"thread.started\",\"thread_id\":\"" + id + "\"}\n{\"type\":\"future_event\"}\ninvalid\n{\"type\":\"turn.failed\"}"
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	thread, turn, last := executionEvents(path, id)
	if thread != id || turn != "turn.failed" || last != "turn.failed" {
		t.Fatalf("parsed %q %q %q", thread, turn, last)
	}
	if thread, turn, _ := executionEvents(path, "01a2593e-1603-7db3-9429-2f8efa537021"); thread != "" || turn != "" {
		t.Fatalf("accepted mismatched resumed thread %q %q", thread, turn)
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
	if p.alive() || !errors.Is(p.interrupt(), os.ErrProcessDone) {
		t.Fatal("stale identity considered live")
	}
}

func TestReviewRetryRequiresLaterExactReview(t *testing.T) {
	started := time.Now()
	worker := Run{Task: "feature", Base: "base"}
	first := Run{ID: "first", Role: "reviewer", Task: worker.Task, Base: worker.Base, Head: "target", Started: started}
	second := first
	second.ID, second.Started = "second", started.Add(time.Minute)
	for _, tc := range []struct {
		name   string
		change func(*Run, *Result)
		allow  bool
	}{
		{"matching retry", func(*Run, *Result) {}, true},
		{"different task", func(r *Run, _ *Result) { r.Task = "other" }, false},
		{"different base", func(r *Run, _ *Result) { r.Base = "other" }, false},
		{"different head", func(r *Run, _ *Result) { r.Head = "other" }, false},
		{"earlier review", func(r *Run, _ *Result) { r.Started = started.Add(-time.Minute) }, false},
		{"version fault", func(_ *Run, result *Result) { result.Dirty = true }, false},
		{"malformed report with concern", func(_ *Run, result *Result) { result.ReviewConcern = true }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			retry := second
			fault := Result{Head: first.Head, Turn: "turn.completed", FormatIssue: "invalid review", Finished: started.Add(time.Second)}
			tc.change(&retry, &fault)
			pass := Result{Head: retry.Head, Thread: "native-id", Turn: "turn.completed",
				Review: &Review{Verdict: "PASS"}, Finished: retry.Started.Add(time.Second)}
			for _, pair := range []struct {
				run    Run
				result Result
			}{{first, fault}, {retry, pass}} {
				path := runDir(dir, pair.run.ID)
				if err := os.MkdirAll(path, 0700); err != nil {
					t.Fatal(err)
				}
				if err := writeJSON(filepath.Join(path, "run.json"), pair.run); err != nil {
					t.Fatal(err)
				}
				if err := writeJSON(filepath.Join(path, "result.json"), pair.result); err != nil {
					t.Fatal(err)
				}
			}
			if err := reviewDecision(dir, codexAgent, worker, first.Head, "", ""); (err == nil) != tc.allow {
				t.Fatalf("review decision: %v", err)
			}
		})
	}
}

func TestRoleParameters(t *testing.T) {
	r := Run{ID: "run", Role: "worker"}
	joined := strings.Join(agentCommand("/tmp/session", r, Config{Subagents: 0}), " ")
	if !strings.Contains(joined, "agents.enabled=false") || !strings.Contains(joined, "--sandbox workspace-write") {
		t.Fatal(joined)
	}
	joined = strings.Join(agentCommand("/tmp/session", r, Config{Subagents: 2}), " ")
	if !strings.Contains(joined, "agents.enabled=true") || !strings.Contains(joined, "agents.max_concurrent_threads_per_session=2") {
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
	t.Setenv("APPDATA", t.TempDir())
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
	for _, table := range []string{"agents.codex", "Agents.Codex", "AGENTS.CODEX"} {
		write(projectConfig, "["+table+"]\nexecutable = '/project/program'\n")
		if _, _, err := loadConfig(root, overlay); err == nil || !strings.Contains(err.Error(), "user configuration") {
			t.Fatalf("project executable accepted via %s: %v", table, err)
		}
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
	invalidBackup := s
	invalidBackup.Version = 99
	if err := writeJSON(state+".bak", invalidBackup); err != nil {
		t.Fatal(err)
	}
	if got, err := loadSession(dir); err != nil || got.Agent != codexAgent {
		t.Fatalf("valid legacy primary with invalid backup: %+v, %v", got, err)
	}
	if err := writeJSON(state+".bak", s); err != nil {
		t.Fatal(err)
	}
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

func TestCanonicalSessionStorage(t *testing.T) {
	root := t.TempDir()
	link := filepath.Join(t.TempDir(), "data")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_DATA_HOME", link)
	t.Setenv("LOCALAPPDATA", link)
	if err := os.MkdirAll(storage(), 0700); err != nil {
		t.Fatal(err)
	}
	if got, want := storage(), filepath.Join(root, "autodev", "sessions"); got != want {
		t.Fatalf("storage = %q, expected %q", got, want)
	}
}

func TestRecoverDurableDSHBinding(t *testing.T) {
	dir := t.TempDir()
	tree := integration(dir)
	control := filepath.Join(dir, "dsh-proxy")
	for _, path := range []string{tree, control} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	state := Session{Version: 2, Agent: dshAgent, ID: filepath.Base(dir), Project: Project{Common: "/git/common"}}
	if err := saveSession(dir, state); err != nil {
		t.Fatal(err)
	}
	proxyPath := filepath.Join(dir, "proxy.json")
	if err := writeJSON(proxyPath, proxyProcess{Token: "original"}); err != nil {
		t.Fatal(err)
	}
	id := "17b0f5ad-4352-47af-8b64-8391a58f155f"
	binding := dshBinding{Generation: "original", NativeID: id, Tree: tree}
	if err := writeJSON(filepath.Join(control, "binding.json"), binding); err != nil {
		t.Fatal(err)
	}
	got, err := recoverDSHBinding(dir, state, true)
	if err != nil || got.Proxy != id {
		t.Fatalf("durable binding recovery: %+v, %v", got, err)
	}
	if err := writeJSON(proxyPath, proxyProcess{Token: "new-attempt"}); err != nil {
		t.Fatal(err)
	}
	if _, err := recoverDSHBinding(dir, state, false); err == nil {
		t.Fatal("stale binding adopted for empty state")
	}
	if recovered, err := recoverDSHBinding(dir, got, false); err != nil || recovered.Proxy != id {
		t.Fatalf("failed launch discarded exact saved binding: %+v, %v", recovered, err)
	}
	if err := atomicFile(proxyPath, []byte("{")); err != nil {
		t.Fatal(err)
	}
	if recovered, err := recoverDSHBinding(dir, got, false); err != nil || recovered.Proxy != id {
		t.Fatalf("unreadable controller discarded exact saved binding: %+v, %v", recovered, err)
	}
}

// TestDSHGatewayRouteConfig pins the user-level DSH route settings and their
// validation, so a gateway deployment cannot silently fall back to the
// subscription account provider.
func TestDSHGatewayRouteConfig(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(configPath()), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(contents string) {
		t.Helper()
		if err := os.WriteFile(configPath(), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("[agents.deepseek]\nprovider = 'deepseek-official'\nmodel = 'deepseek-flash'\nbase_url = 'https://gateway.example/v1'\n")
	c, _, err := loadConfig(root, "")
	if err != nil || c.Agents.DeepSeek.Provider != dshOfficialProvider || c.Agents.DeepSeek.Model != "deepseek-flash" ||
		c.Agents.DeepSeek.BaseURL != "https://gateway.example/v1" {
		t.Fatalf("gateway route: %+v %v", c.Agents.DeepSeek, err)
	}
	if route := dshModelRoute(c); route.Provider != dshOfficialProvider || route.Model != "deepseek-flash" || route.BaseURL != "https://gateway.example/v1" {
		t.Fatalf("route: %+v", route)
	}
	for _, contents := range []string{
		"[agents.deepseek]\nprovider = 'deepseek-personal'\n",
		"[agents.deepseek]\nbase_url = 'https://gateway.example/v1?tenant=1'\n",
		"[agents.deepseek]\nmodel = 'not a model id'\n",
		"[agents.deepseek]\nbase_url = 'https://gateway.example/v1'\n",
		"[agents.deepseek]\nprovider = 'deepseek-account'\nbase_url = 'https://gateway.example/v1'\n",
	} {
		write(contents)
		if _, _, err := loadConfig(root, ""); err == nil {
			t.Fatalf("invalid route accepted: %q", contents)
		}
	}
}

func TestDSHRouteDefaults(t *testing.T) {
	route := dshModelRoute(defaultConfig())
	if route.Provider != dshAccountProvider || route.Model != dshProfileDefaultModel || route.BaseURL != "" {
		t.Fatalf("default route: %+v", route)
	}
}

func TestProxyDelegationSettings(t *testing.T) {
	var c Config
	c.Agents.DeepSeek.Provider = dshOfficialProvider
	c.Agents.DeepSeek.Model = "gateway-model"
	for _, backend := range []string{codexAgent, dshAgent} {
		instructions := proxyInstructions(backend, c)
		for _, term := range []string{"--model", "--effort", "low", "medium", "high", "Reviewer", "--backend-defaults"} {
			if !strings.Contains(instructions, term) {
				t.Errorf("%s instructions missing %q", backend, term)
			}
		}
		if backend == codexAgent && !strings.Contains(instructions, "agent models") {
			t.Error("missing Codex model discovery")
		}
		if backend == dshAgent && (!strings.Contains(instructions, "gateway-model") ||
			strings.Contains(instructions, "deepseek-v4-pro") || strings.Contains(instructions, "agent models")) {
			t.Error("DSH instructions do not respect the configured gateway")
		}
	}
	// DSH runs through native admission without AUTODEV_ROLE.
	t.Setenv("AUTODEV_ROLE", "")
	for _, role := range []string{"worker", "reviewer"} {
		err := agents(t.TempDir(), Session{Agent: dshAgent}, []string{"start", role, "--prompt", "test"})
		if err == nil || !strings.Contains(err.Error(), "--effort") {
			t.Errorf("unchecked DSH %s start: %v", role, err)
		}
	}
}
