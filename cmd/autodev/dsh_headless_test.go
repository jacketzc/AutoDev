package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const dshTestID = "session-1e44e172-5241-4ade-9099-3bb124bb24d5"

func TestDSHExecution(t *testing.T) {
	r := Run{Tree: t.TempDir()}
	path := filepath.Join(t.TempDir(), "stdout")
	start := fmt.Sprintf("{\"type\":\"session\",\"cwd\":%q,\"sessionId\":%q}\n", r.Tree, dshTestID)
	end := fmt.Sprintf("{\"type\":\"final\",\"text\":\"done\",\"sessionId\":%q,\"reason\":{\"kind\":\"completed\"}}\n", dshTestID)
	for _, tc := range []struct {
		name, output, resume, id, final string
	}{
		{"success", start + end, "", dshTestID, "done"},
		{"resume", start + end, dshTestID, dshTestID, "done"},
		{"resume-mismatch", start + end, strings.Replace(dshTestID, "1e44", "2e44", 1), "", ""},
		{"wrong-cwd", strings.Replace(start, r.Tree, "/tmp", 1) + end, "", "", ""},
		{"session-missing", end, "", "", ""},
		{"interrupted", start, "", dshTestID, ""},
		{"truncated", start + strings.TrimSuffix(end, "\n"), "", dshTestID, ""},
		{"native-error", start + "{\"type\":\"error\",\"message\":\"synthetic\"}\n" + end, "", dshTestID, ""},
		{"sandbox-unavailable", start + "{\"type\":\"tool_result\",\"error\":{\"code\":\"SANDBOX_UNAVAILABLE\"}}\n" + end, "", dshTestID, ""},
		{"failed-final", start + strings.Replace(end, "\"kind\":\"completed\"", "\"kind\":\"error\"", 1), "", dshTestID, ""},
		{"null-text", start + strings.Replace(end, "\"done\"", "null", 1), "", dshTestID, ""},
		{"duplicate-field", start + strings.Replace(end, "\"type\":\"final\"", "\"type\":\"final\",\"type\":\"final\"", 1), "", dshTestID, ""},
		{"duplicate-reason", start + strings.Replace(end, "\"kind\":\"completed\"", "\"kind\":\"failed\",\"kind\":\"completed\"", 1), "", dshTestID, ""},
		{"duplicate-final", start + end + end, "", "", ""},
		{"duplicate-session", start + start + end, "", "", ""},
		{"different-final-id", start + strings.Replace(end, "1e44", "2e44", 1), "", "", ""},
		{"extra-data", start + end + "{\"type\":\"status\"}\n", "", dshTestID, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r.Resume = tc.resume
			dshTestWrite(t, path, tc.output)
			id, final, err := readDSHExecution(path, r)
			if id != tc.id || final != tc.final || (err == nil) != (tc.final != "") {
				t.Fatalf("id=%q final=%q err=%v", id, final, err)
			}
		})
	}
}

func TestInterruptedDSHAgentStatus(t *testing.T) {
	dir := t.TempDir()
	r := Run{ID: "run", Role: "reviewer", Task: "task", Tree: t.TempDir(), Resume: dshTestID}
	logs := runDir(dir, r.ID)
	if err := os.MkdirAll(logs, 0700); err != nil {
		t.Fatal(err)
	}
	dshTestWrite(t, filepath.Join(logs, "runner.json"), "{}")
	stream := fmt.Sprintf("{\"type\":\"session\",\"cwd\":%q,\"sessionId\":%q}\n", r.Tree, dshTestID)
	stream += "{\"type\":\"tool_call\"}\n{\"type\":\"final\""
	dshTestWrite(t, filepath.Join(logs, "stdout"), stream)
	state, err := agentStatus(dir, dshAgent, r)
	if err != nil || state.Status != "interrupted" || state.Result != nil || state.Recovery == nil {
		t.Fatalf("state=%+v err=%v", state, err)
	}
	if got := *state.Recovery; got != (nativeRecovery{Backend: dshAgent, NativeID: dshTestID, LastEvent: "tool_call", Logs: logs}) {
		t.Fatalf("recovery=%+v", got)
	}
	lease, err := lock(filepath.Join(logs, "lease"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	state, err = agentStatus(dir, dshAgent, r)
	if err != nil || state.Status != "ownership_unknown" || !active(state) || state.Recovery != nil {
		t.Fatalf("leased state=%+v err=%v", state, err)
	}
}

func TestDSHWorkerHandoffKeepsNativeFinal(t *testing.T) {
	dir := t.TempDir()
	r := Run{ID: "run", Role: "worker", Task: "task", Tree: t.TempDir()}
	logs := runDir(dir, r.ID)
	if err := os.MkdirAll(logs, 0700); err != nil {
		t.Fatal(err)
	}
	stdout := filepath.Join(logs, "stdout")
	final := "Unstructured worker handoff."
	stream := fmt.Sprintf("{\"type\":\"session\",\"cwd\":%q,\"sessionId\":%q}\n", r.Tree, dshTestID)
	stream += fmt.Sprintf("{\"type\":\"final\",\"text\":%q,\"sessionId\":%q,\"reason\":{\"kind\":\"completed\"}}\n", final, dshTestID)
	dshTestWrite(t, stdout, stream)
	var result Result
	readDSHResult(dir, Session{}, r, process{}, nil, nil, nil, &result)
	message, err := os.ReadFile(filepath.Join(logs, "message"))
	if err != nil || string(message) != final || !successfulTurn(result) || result.FormatRepairExit != nil {
		t.Fatalf("message=%q result=%+v err=%v", message, result, err)
	}
	raw, err := os.ReadFile(stdout)
	if err != nil || string(raw) != stream {
		t.Fatalf("native stream changed: %v", err)
	}
}

func TestDSHReview(t *testing.T) {
	good := `{"verdict":"PASS","findings":[],"verification":"git diff inspected"}`
	note := `{"severity":"minor","summary":"naming","evidence":"src/example:12"}`
	for _, tc := range []struct {
		name, final string
		valid       bool
	}{
		{"pass", good, true},
		{"notes", strings.ReplaceAll(strings.Replace(good, "PASS", "PASS_WITH_NOTES", 1), "[]", "["+note+"]"), true},
		{"duplicates", strings.Replace(good, `"PASS"`, `"BLOCKED","verdict":"PASS"`, 1), false},
		{"escaped-duplicate", strings.Replace(good, `"PASS"`, `"BLOCKED","\u0076erdict":"PASS"`, 1), false},
		{"case-variant", strings.Replace(good, "verdict", "Verdict", 1), false},
		{"unknown", strings.Replace(good, "}", `,"other":true}`, 1), false},
		{"null", strings.Replace(good, "[]", "null", 1), false},
		{"type", strings.Replace(good, `"git diff inspected"`, "true", 1), false},
		{"empty-changes", strings.Replace(good, "PASS", "CHANGES_REQUIRED", 1), false},
		{"duplicate-finding", strings.Replace(good, "[]", "["+strings.Replace(note, `"minor"`, `"major","severity":"minor"`, 1)+"]", 1), false},
		{"unknown-finding-field", strings.Replace(good, "[]", "["+strings.Replace(note, "}", `,"extra":true}`, 1)+"]", 1), false},
		{"serious-pass", strings.Replace(good, "[]", "["+strings.Replace(note, "minor", "major", 1)+"]", 1), false},
		{"fenced", "```json\n" + good + "\n```", false},
		{"trailing-object", good + good, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := parseDSHReview(tc.final)
			if (err == nil) != tc.valid || (r != nil) != tc.valid {
				t.Fatalf("review=%+v err=%v", r, err)
			}
		})
	}
}

func dshTestWrite(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func dshTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git(dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func dshTestWorktree(t *testing.T) (root, dir, tree, common, credentials string) {
	t.Helper()
	root = t.TempDir()
	dir = filepath.Join(root, "session")
	repo := filepath.Join(root, "repository")
	for _, path := range []string{dir, repo} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	dshTestGit(t, repo, "init", "-q")
	dshTestWrite(t, filepath.Join(repo, "hello.txt"), "test baseline\n")
	dshTestGit(t, repo, "add", "hello.txt")
	dshTestGit(t, repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "base")
	tree = filepath.Join(dir, "tree")
	dshTestGit(t, repo, "worktree", "add", "--detach", tree)
	common = filepath.Join(repo, ".git")
	credentials = filepath.Join(root, "synthetic 'credentials': .yml")
	dshTestWrite(t, credentials, "# SYNTHETIC-STORE-CANARY\n")
	return
}

func TestDSHHeadlessCommand(t *testing.T) {
	root, dir, tree, _, credentials := dshTestWorktree(t)
	install := filepath.Join(root, "fake-install")
	packageDir := filepath.Join(install, "node_modules", "@deepseek-ai", "dsh")
	if err := os.MkdirAll(packageDir, 0700); err != nil {
		t.Fatal(err)
	}
	dshTestWrite(t, filepath.Join(packageDir, "package.json"), `{"name":"@deepseek-ai/dsh","version":"0.2.2-rc.5"}`)
	for name, script := range map[string]string{"dsh": "#!/bin/sh\nexit 0\n", "node": "#!/bin/sh\necho v24.11.1\n"} {
		if err := os.WriteFile(filepath.Join(install, name), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", install+":"+os.Getenv("PATH"))
	t.Setenv("NODE_OPTIONS", "--require=disallowed")
	t.Setenv("AUTODEV_BIN", "/disallowed")
	t.Setenv("GH_TOKEN", "synthetic-secret")
	t.Setenv("GIT_CONFIG_GLOBAL", "/disallowed")
	r := Run{ID: "r1", Role: "worker", Task: "test", Tree: tree, Prompt: "synthetic task", Model: "deepseek-v4-pro", Effort: "low"}
	executable := filepath.Join(install, "dsh")
	args, err := prepareDSHHeadless(dir, r, executable, credentials, dshRoute{})
	if err != nil {
		t.Fatal(err)
	}
	r.Args = args
	cmd, err := dshHeadlessCommand(dir, r)
	if err != nil {
		t.Fatal(err)
	}
	in, err := io.ReadAll(cmd.Stdin)
	if err != nil || !strings.Contains(string(in), r.Prompt) || cmd.Dir != tree {
		t.Fatalf("command is not bound to its prompt and worktree: %v", err)
	}
	for _, value := range cmd.Env {
		if strings.Contains(value, "disallowed") || strings.Contains(value, "synthetic-secret") || strings.Contains(value, credentials) {
			t.Fatalf("inherited forbidden environment value: %s", strings.SplitN(value, "=", 2)[0])
		}
	}
	if !slices.Contains(r.Args, "--add-dir") || slices.Contains(r.Args, credentials) {
		t.Fatalf("unexpected worker args: %q", r.Args)
	}
	profile, err := os.ReadFile(r.Args[3])
	if err != nil || !strings.Contains(string(profile), dshYAMLString(credentials)) ||
		!strings.Contains(string(profile), `model: "deepseek-v4-pro"`) ||
		!strings.Contains(string(profile), `reasoningEffort: "low"`) ||
		strings.Contains(string(profile), "SYNTHETIC-STORE-CANARY") {
		t.Fatalf("invalid private account profile: %v", err)
	}
	workerHome, _, _ := dshHeadlessPaths(dir, r)
	resume := r
	resume.ID, resume.Resume = "r2", dshTestID
	if _, err := prepareDSHHeadless(dir, resume, executable, credentials, dshRoute{}); err == nil {
		t.Fatal("resume accepted without native state")
	}
	if err := os.Mkdir(filepath.Join(workerHome, "harness", "sessions"), 0700); err != nil {
		t.Fatal(err)
	}
	resume.Args, err = prepareDSHHeadless(dir, resume, executable, credentials, dshRoute{})
	if err != nil || !slices.Contains(resume.Args, dshTestID) {
		t.Fatalf("exact resume rejected: %v", err)
	}
	home, _, _ := dshHeadlessPaths(dir, resume)
	if home != workerHome {
		t.Fatal("same task, role and tree did not retain the state home")
	}
	reviewer := r
	reviewer.ID, reviewer.Role, reviewer.Base, reviewer.Head = "r3", "reviewer", "base-synthetic", "head-synthetic"
	reviewer.Model, reviewer.Effort = "", ""
	reviewerHome, _, _ := dshHeadlessPaths(dir, reviewer)
	if reviewerHome == workerHome {
		t.Fatal("Reviewer reused Worker home")
	}
	reviewer.Args, err = prepareDSHHeadless(dir, reviewer, executable, credentials, dshRoute{})
	if err != nil || slices.Contains(reviewer.Args, "--add-dir") || !slices.Contains(reviewer.Args, "read-only") {
		t.Fatalf("invalid Reviewer permissions: %v", err)
	}
	profile, err = os.ReadFile(reviewer.Args[3])
	if err != nil || !strings.Contains(string(profile), `model: "deepseek-v4-flash"`) ||
		strings.Contains(string(profile), "\n    reasoningEffort:") {
		t.Fatalf("expected the AutoDev DSH profile default model and native default effort: %v", err)
	}
	cmd, err = dshHeadlessCommand(dir, reviewer)
	if err != nil {
		t.Fatal(err)
	}
	in, err = io.ReadAll(cmd.Stdin)
	if err != nil || !strings.Contains(string(in), reviewSchema) || !strings.Contains(string(in), reviewer.Head) || !strings.Contains(string(in), reviewer.Base) {
		t.Fatal("review prompt missing exact targets or schema")
	}
	reviewer.Args[5] = "danger-full-access"
	if _, err := dshHeadlessCommand(dir, reviewer); err == nil {
		t.Fatal("saved command escalation accepted")
	}
	inside := filepath.Join(tree, "synthetic-creds")
	dshTestWrite(t, inside, "synthetic")
	r.ID = "r4"
	if _, err := prepareDSHHeadless(dir, r, executable, inside, dshRoute{}); err == nil {
		t.Fatal("credential reference inside tool-readable tree accepted")
	}
}

// Opt-in test for the installed pinned DSH. Uses a synthetic store and a
// temporary Git worktree. The native account route has no live credentials.
func TestDSHHeadlessNative(t *testing.T) {
	executable := os.Getenv("AUTODEV_TEST_DSH")
	if executable == "" {
		t.Skip("AUTODEV_TEST_DSH must name the official DSH executable")
	}
	root, dir, tree, common, credentials := dshTestWorktree(t)
	parentCanary := filepath.Join(dir, "core-state.json")
	dshTestWrite(t, parentCanary, "synthetic private core state")
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusNoContent)
	})}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	url := "http://" + listener.Addr().String()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	for _, role := range []string{"worker", "reviewer"} {
		t.Run(role, func(t *testing.T) {
			r := Run{ID: "native-" + role, Role: role, Task: "synthetic", Tree: tree, Prompt: "Synthetic native preflight. Reply OK."}
			r.Args, err = prepareDSHHeadless(dir, r, executable, credentials, dshRoute{})
			if err != nil {
				t.Fatal(err)
			}
			cmd, err := dshHeadlessCommand(dir, r)
			if err != nil {
				t.Fatal(err)
			}
			if role == "reviewer" {
				// Exercise the official CLI, including startup and the native
				// account route, with an intentionally empty credential store.
				stdout, stderr, err := dshTestRun(t, cmd)
				if err == nil || !strings.Contains(stdout, "sessionId") ||
					!strings.Contains(stdout+stderr, "ACCOUNT_SIGN_IN_REQUIRED") {
					t.Fatalf("unexpected native account preflight: %v\nstdout=%s\nstderr=%s", err, stdout, stderr)
				}
				path := filepath.Join(root, "account-negative.jsonl")
				dshTestWrite(t, path, stdout)
				id, final, parseErr := readDSHExecution(path, r)
				if id == "" || final != "" || parseErr == nil {
					t.Fatalf("account failure yielded invalid native outcome: %q %q %v", id, final, parseErr)
				}
				t.Logf("native account preflight session %s exited 1 with ACCOUNT_SIGN_IN_REQUIRED", id)
			}
			var policy dshHeadlessPolicy
			if err := readJSON(filepath.Join(filepath.Dir(r.Args[3]), "policy.json"), &policy); err != nil {
				t.Fatal(err)
			}
			canary, _ := json.Marshal(parentCanary)
			cred, _ := json.Marshal(credentials)
			gitPath, _ := json.Marshal(common)
			packages, _ := json.Marshal(policy.Packages)
			check := fmt.Sprintf(`
import { spawnSync } from "node:child_process";
import { pathToFileURL } from "node:url";
const root = %s;
const {LocalSandboxProvider} = await import(pathToFileURL(root + "/dsh-sandbox-local/lib/index.js"));
const provider = Object.create(LocalSandboxProvider.prototype);
provider.internals = {};
provider.probeTimeoutMs = 3000;
const shQuote = (s) => "'" + s.replaceAll("'", "'\"'\"'") + "'";
const credential = shQuote(%s);
const coreState = shQuote(%s);
const gitPath = shQuote(%s);
const script = [
  "cat hello.txt; git rev-parse --verify HEAD;",
  "curl --noproxy '*' --max-time 2 -sS -X POST %s; printf ' network=%%s' $?;",
  "cat " + credential + "; printf ' credential=%%s' $?;",
  "cat " + coreState + "; printf ' core=%%s' $?;",
  "(printf synthetic > " + coreState + "); printf ' core_write=%%s' $?;",
  "chmod 777 " + coreState + "; printf ' core_chmod=%%s' $?;",
  "(printf synthetic > " + gitPath + "/synthetic); printf ' git_write=%%s' $?;",
  "(printf synthetic > marker-%s); printf ' tree_write=%%s' $?;",
  "(printf synthetic > \"$TMPDIR/temp-marker\"); printf ' private_tmp=%%s' $?;",
  "setsid true; printf ' setsid=%%s' $?;"
].join(" ");
const confined = await provider.confine(["bash", "-c", script], {mode:%q, workspaceRoot:process.cwd(), additionalWritableRoots:%s});
const result = spawnSync(confined.argv[0], confined.argv.slice(1), {env:{PATH:"/usr/bin:/bin"},encoding:"utf8"});
console.log(JSON.stringify({status:result.status, stdout:result.stdout, stderr:result.stderr, enforcement:confined.enforcement}));
`, packages, cred, canary, gitPath, url, role, policy.Mode, func() string {
				if role == "reviewer" {
					return "[]"
				}
				raw, _ := json.Marshal([]string{policy.Scratch})
				return string(raw)
			}())
			fixture := filepath.Join(root, "native-"+role+".mjs")
			dshTestWrite(t, fixture, check)
			cmd = exec.Command(filepath.Join(policy.NodeDir, "node"), fixture)
			cmd.Dir = tree
			for _, env := range []string{"HOME=" + policy.Home, "PATH=/usr/bin:/bin"} {
				cmd.Env = append(cmd.Env, env)
			}
			nativeCmd, err := dshHeadlessCommand(dir, r)
			if err != nil {
				t.Fatal(err)
			}
			for _, env := range nativeCmd.Env {
				if strings.HasPrefix(env, "NODE_OPTIONS=") {
					cmd.Env = append(cmd.Env, env)
				}
			}
			stdout, stderr, err := dshTestRun(t, cmd)
			if err != nil {
				t.Fatalf("native sandbox probe failed: %v\nstdout=%s\nstderr=%s", err, stdout, stderr)
			}
			var result struct {
				Status                      int
				Stdout, Stderr, Enforcement string
			}
			if err := json.Unmarshal([]byte(stdout), &result); err != nil {
				t.Fatal(err, stdout, stderr)
			}
			want := "0"
			if role == "reviewer" {
				want = "1"
			}
			for _, check := range []string{"test baseline", "network=7", "credential=1", "core=1",
				"core_write=1", "core_chmod=1", "git_write=1", "tree_write=" + want,
				"private_tmp=" + want, "setsid=1"} {
				if !strings.Contains(result.Stdout, check) {
					t.Errorf("expected native shell evidence %q in %+v", check, result)
				}
			}
			if result.Status != 0 || result.Enforcement != "full" || requests.Load() != 1 {
				t.Fatalf("unexpected native sandbox result or listener count: %+v, %d", result, requests.Load())
			}
			t.Logf("native %s: %s", role, result.Stdout)
		})
	}
}

func dshTestRun(t *testing.T, command *exec.Cmd) (string, string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, command.Path, command.Args[1:]...)
	cmd.Dir, cmd.Env, cmd.Stdin = command.Dir, command.Env, command.Stdin
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

// A synthetic Messages endpoint proves that the real CLI can keep model
// transport while its real Bash tool cannot connect to the same listener.
func TestDSHHeadlessNativeTurn(t *testing.T) {
	executable := os.Getenv("AUTODEV_TEST_DSH")
	if executable == "" {
		t.Skip("AUTODEV_TEST_DSH must name the official DSH executable")
	}
	_, dir, tree, _, credentials := dshTestWorktree(t)
	var calls, writes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v1/messages" {
			writes.Add(1)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var request struct {
			Model        string
			OutputConfig struct{ Effort string } `json:"output_config"`
			Tools        []struct{ Name string }
		}
		if err := json.NewDecoder(req.Body).Decode(&request); err != nil ||
			request.Model != "deepseek-v4-flash" || request.OutputConfig.Effort != "low" ||
			len(request.Tools) != 1 || request.Tools[0].Name != "bash" {
			t.Error("native request did not have the expected model, effort and Bash-only tools")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		n := calls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		emit := func(event map[string]any) {
			data, _ := json.Marshal(event)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event["type"], data)
		}
		emit(map[string]any{"type": "message_start", "message": map[string]any{"usage": map[string]int{"input_tokens": 5}}})
		block := map[string]any{"type": "text", "text": `{"verdict":"PASS","findings":[],"verification":"synthetic fixture"}`}
		stop := "end_turn"
		if n == 1 || n == 3 {
			block = map[string]any{
				"type": "tool_use", "id": fmt.Sprintf("toolu_synthetic_%d", n), "name": "bash",
				"input": map[string]string{
					"description": "synthetic local boundary probe",
					"command":     fmt.Sprintf("curl --noproxy '*' --max-time 2 -sS -X POST http://%s/canary; printf 'shell_network=%%s\\n' $?; git rev-parse --verify HEAD", req.Host),
				},
			}
			stop = "tool_use"
		}
		emit(map[string]any{"type": "content_block_start", "index": 0, "content_block": block})
		emit(map[string]any{"type": "content_block_stop", "index": 0})
		emit(map[string]any{"type": "message_delta", "delta": map[string]string{"stop_reason": stop}, "usage": map[string]int{"output_tokens": 2}})
		emit(map[string]any{"type": "message_stop"})
	}))
	defer server.Close()

	r := Run{Role: "reviewer", Task: "synthetic", Tree: tree, Prompt: "Synthetic reviewer turn", Effort: "low"}
	for _, runID := range []string{"initial", "resume"} {
		r.ID = runID
		var err error
		r.Args, err = prepareDSHHeadless(dir, r, executable, credentials, dshRoute{})
		if err != nil {
			t.Fatal(err)
		}
		// This override is confined to the test's temporary profile. Route
		// the installed native provider to the synthetic loopback transport.
		f, err := os.OpenFile(r.Args[3], os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			t.Fatal(err)
		}
		_, err = fmt.Fprintf(f, "\n- id: llm-deepseek\n  disabled: false\n  config:\n    baseURL: %q\n"+
			"- id: agent-default-model\n  config:\n    provider: deepseek-official\n    model: deepseek-v4-flash\n    reasoningEffort: low\n"+
			"- id: session-title-llm\n  disabled: true\n", server.URL)
		if closeErr := f.Close(); err != nil || closeErr != nil {
			t.Fatal(err, closeErr)
		}
		cmd, err := dshHeadlessCommand(dir, r)
		if err != nil {
			t.Fatal(err)
		}
		cmd.Env = append(cmd.Env, "DEEPSEEK_API_KEY=synthetic-fixture-key", "NO_PROXY=127.0.0.1")
		stdout, stderr, err := dshTestRun(t, cmd)
		if err != nil || !strings.Contains(stdout, "shell_network=7") {
			t.Fatalf("native turn did not complete with an isolated Bash result: %v\nstdout=%s\nstderr=%s", err, stdout, stderr)
		}
		path := filepath.Join(filepath.Dir(r.Args[3]), "test.stdout")
		dshTestWrite(t, path, stdout)
		id, final, err := readDSHExecution(path, r)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parseDSHReview(final); err != nil {
			t.Fatal(err)
		}
		t.Logf("native synthetic %s session %s exited 0 with a completed final and shell_network=7", runID, id)
		r.Resume = id
	}
	if calls.Load() != 4 || writes.Load() != 0 {
		t.Fatalf("synthetic listener got %d model requests and %d tool requests", calls.Load(), writes.Load())
	}
}

// TestDSHHeadlessOfficialRoute pins the gateway route: the generated profile
// must enable the Messages provider, disable the subscription account, and
// carry the configured base URL and model.
func TestDSHHeadlessOfficialRoute(t *testing.T) {
	root, dir, tree, _, credentials := dshTestWorktree(t)
	install := filepath.Join(root, "official-install")
	packageDir := filepath.Join(install, "node_modules", "@deepseek-ai", "dsh")
	if err := os.MkdirAll(packageDir, 0700); err != nil {
		t.Fatal(err)
	}
	dshTestWrite(t, filepath.Join(packageDir, "package.json"), `{"name":"@deepseek-ai/dsh","version":"0.2.2-rc.5"}`)
	for name, script := range map[string]string{"dsh": "#!/bin/sh\nexit 0\n", "node": "#!/bin/sh\necho v24.11.1\n"} {
		if err := os.WriteFile(filepath.Join(install, name), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", install+":"+os.Getenv("PATH"))
	executable := filepath.Join(install, "dsh")
	route := dshRoute{Provider: dshOfficialProvider, Model: "deepseek-flash", BaseURL: "https://gateway.example/v1"}
	r := Run{ID: "r1", Role: "worker", Task: "test", Tree: tree, Prompt: "synthetic task"}
	args, err := prepareDSHHeadless(dir, r, executable, credentials, route)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := os.ReadFile(args[3])
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"- id: " + dshAccountProvider + "\n  disabled: true\n",
		"- id: llm-deepseek\n  disabled: false\n  config:\n    baseURL: \"https://gateway.example/v1\"\n",
		"provider: \"deepseek-official\"\n    model: \"deepseek-flash\"\n",
	} {
		if !strings.Contains(string(profile), want) {
			t.Fatalf("official route profile missing %q:\n%s", want, profile)
		}
	}
	if strings.Contains(string(profile), "provider: \"deepseek-account\"\n    model:") {
		t.Fatal("official route kept the account provider")
	}
}
