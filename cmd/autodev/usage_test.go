package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func usageTestReport(t *testing.T, dir string, s Session) usageReport {
	t.Helper()
	session, err := openUsageRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	return sessionUsage(dir, s, session)
}

func TestSessionUsage(t *testing.T) {
	const (
		proxy     = "21111111-1111-4111-a111-111111111111"
		oldProxy  = "31111111-1111-4111-a111-111111111111"
		worker    = "41111111-1111-4111-a111-111111111111"
		reviewer  = "51111111-1111-4111-a111-111111111111"
		unrelated = "61111111-1111-4111-a111-111111111111"
	)
	dir, home := filepath.Join(t.TempDir(), "sample"), t.TempDir()
	t.Setenv("CODEX_HOME", home)
	created := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	report := Session{Version: 1, Agent: codexAgent, ID: "sample", Proxy: proxy,
		Project: Project{Path: home, Common: home}, Previous: []string{oldProxy, proxy}, Created: created}

	write := func(path, data string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(id, role, task, resume, observed, tree, repo string) {
		t.Helper()
		r := Run{ID: id, Role: role, Task: task, Resume: resume, Tree: tree, Repo: repo, Started: created,
			Prompt: "SECRET_PROMPT", Args: []string{"SECRET_ARGS"}, Model: "requested-model", Effort: "high"}
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		base := runDir(dir, id)
		write(filepath.Join(base, "run.json"), string(data))
		if observed != "" {
			write(filepath.Join(base, "stdout"), fmt.Sprintf("{\"type\":\"thread.started\",\"thread_id\":%q}\n", observed))
		}
	}
	rollout := func(id, tree, records string, archived bool) string {
		t.Helper()
		folder := filepath.Join("sessions", "2026", "12", "10")
		if archived {
			folder = "archived_sessions"
		}
		path := filepath.Join(home, folder, "rollout-2026-12-10T12-00-00-"+id+".jsonl")
		write(path, fmt.Sprintf("{\"type\":\"session_meta\",\"payload\":{\"id\":%q,\"cwd\":%q,\"source\":\"exec\",\"base_instructions\":\"SECRET_INSTRUCTIONS\"}}\n", id, tree)+records)
		return path
	}
	snapshot := func(input, cached, output, reasoning int) string {
		return fmt.Sprintf("{\"type\":\"event_msg\",\"payload\":{\"type\":\"token_count\",\"info\":{\"total_token_usage\":{\"input_tokens\":%d,\"cached_input_tokens\":%d,\"output_tokens\":%d,\"reasoning_output_tokens\":%d,\"total_tokens\":%d}}}}\n",
			input, cached, output, reasoning, input+output)
	}
	const start = "{\"type\":\"event_msg\",\"payload\":{\"type\":\"task_started\"}}\n"
	const end = "{\"type\":\"event_msg\",\"payload\":{\"type\":\"task_complete\"}}\n"
	const context = "{\"type\":\"turn_context\",\"payload\":{\"model\":\"native-model\",\"effort\":\"medium\",\"instructions\":\"SECRET_TURN\"}}\n"

	tree := workerTree(dir, "work")
	run("start", "worker", "work", "", worker, tree, "")
	run("interrupted", "worker", "work", worker, "", tree, "")
	run("review", "reviewer", "work", "", reviewer, integration(dir), "")
	run("conflict", "reviewer", "", reviewer, unrelated, integration(dir), "")
	rollout(proxy, integration(dir), start+snapshot(20, 8, 5, 2)+end, false)
	rollout(oldProxy, integration(dir), start+snapshot(4, 0, 1, 0)+end, true)
	rollout(worker, tree, start+context+snapshot(100, 70, 8, 2)+end+start+snapshot(160, 95, 18, 5)+"{\"type\":", false)
	rollout(reviewer, integration(dir), start+end, false)
	rollout(unrelated, integration(dir), snapshot(100000, 0, 0, 0), false)

	got := usageTestReport(t, dir, report)
	if got.Coverage != "partial" || len(got.Threads) != 4 || len(got.Runs) != 4 {
		t.Fatalf("unexpected coverage or attribution: %+v", got)
	}
	if u := got.Observed; u.Total == nil || *u.Total != 208 || *u.Reasoning != 7 || *u.Uncached != 81 ||
		u.HitRate == nil || *u.HitRate != 103.0/184 {
		t.Fatalf("unexpected usage: %+v", u)
	}
	if got.Roles["reviewer"].Total != nil || got.Runs[0].Issue == "" || got.Runs[1].Thread != worker ||
		got.Runs[1].Requested.Model != "requested-model" {
		t.Fatalf("unexpected run metadata: %+v", got.Runs)
	}
	for _, thread := range got.Threads {
		if thread.ID == worker && (thread.Line != 7 || len(thread.Issues) != 2 || len(thread.Settings) != 1 ||
			thread.Settings[0] != (usageSettings{"native-model", "medium"})) {
			t.Fatalf("unexpected worker evidence: %+v", thread)
		}
	}
	raw, err := json.Marshal(got)
	if err != nil || strings.Contains(string(raw), "SECRET") || strings.Contains(string(raw), unrelated) {
		t.Fatalf("unexpected marshaled usage, err=%v", err)
	}

	rollout(proxy, integration(dir), snapshot(200, 80, 50, 20), true)
	duplicate := usageTestReport(t, dir, report)
	if duplicate.Roles["proxy"].Total == nil || *duplicate.Roles["proxy"].Total != 5 || len(duplicate.Threads[1].Issues) == 0 {
		t.Fatal("potentially overlapping native rollouts were included")
	}

	t.Run("associated repository", func(t *testing.T) {
		const (
			attachedWorker = "71111111-1111-4111-a111-111111111111"
			attachedReview = "81111111-1111-4111-a111-111111111111"
			wrongCheckout  = "91111111-1111-4111-a111-111111111111"
		)
		multi := report
		multi.Version = 3
		multi.Project.Common = "/primary/.git"
		common := "/attached/.git"
		repo := hashKey(common)
		multi.Repos = map[string]Project{repo: {Common: common}}
		tree := workerTree(dir, "attached")
		run("attached-start", "worker", "attached", "", attachedWorker, tree, repo)
		run("attached-resume", "worker", "attached", attachedWorker, attachedWorker, tree, repo)
		run("attached-review", "reviewer", "attached", "", attachedReview, repoTree(dir, repo), repo)
		run("wrong-checkout", "reviewer", "", "", wrongCheckout, repoTree(dir, repo), repo)
		rollout(attachedWorker, tree, start+snapshot(12, 2, 2, 0)+end, false)
		rollout(attachedReview, repoTree(dir, repo), start+snapshot(10, 0, 3, 0)+end, false)
		rollout(wrongCheckout, integration(dir), start+snapshot(900, 0, 1, 0)+end, false)
		got := usageTestReport(t, dir, multi)
		for role, total := range map[string]uint64{"worker": 192, "reviewer": 13} {
			if actual := got.Roles[role].Total; actual == nil || *actual != total {
				t.Fatalf("unexpected %s usage: %+v", role, got.Roles[role])
			}
		}
		wrong := slices.IndexFunc(got.Threads, func(thread *usageThread) bool { return thread.ID == wrongCheckout })
		if wrong < 0 || got.Threads[wrong].Observed.Total != nil || len(got.Threads[wrong].Issues) == 0 {
			t.Fatalf("unexpected attribution for the attached review with a primary checkout: %+v", got.Threads)
		}
	})

	report.Agent = dshAgent
	if dsh := usageTestReport(t, dir, report); dsh.Coverage != "unknown" || dsh.Observed.Total != nil ||
		len(dsh.Threads) != 0 || len(dsh.Runs) != 0 {
		t.Fatalf("unexpected DeepSeek usage: %+v", dsh)
	}
}

func usageSnapshot(data string) string {
	return `{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":` + data + `}}}` + "\n"
}

func TestUsageRolloutUnverifiedCounters(t *testing.T) {
	const id = "41111111-1111-4111-a111-111111111111"
	const meta = `{"type":"session_meta","payload":{"id":"` + id + `","cwd":"/work","source":"cli"}}` + "\n"
	snapshot := usageSnapshot
	first := snapshot(`{"input_tokens":20,"output_tokens":5,"total_tokens":25}`)
	for _, tc := range []struct {
		name, data string
		want       uint64
		known      bool
	}{
		{"missing optional counters", meta + first, 25, true},
		{"incompatible total", meta + first + snapshot(`{"input_tokens":30,"output_tokens":10,"reasoning_output_tokens":3,"total_tokens":43}`), 25, true},
		{"cumulative reset", meta + first + snapshot(`{"input_tokens":10,"output_tokens":3}`) + snapshot(`{"input_tokens":30,"output_tokens":10}`), 25, true},
		{"foreign worktree", strings.Replace(meta, "/work", "/other", 1) + first, 0, false},
		{"fork", strings.Replace(meta, `"source":"cli"`, `"source":"cli","forked_from_id":"parent"`, 1) + first, 0, false},
		{"subagent", strings.Replace(meta, `"cli"`, `{"subagent":{"thread_spawn":{}}}`, 1) + first, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			thread := usageThread{ID: id, tree: "/work"}
			thread.scanRollout(strings.NewReader(tc.data), "rollout")
			got := thread.Observed.Total
			if len(thread.Issues) == 0 || (got != nil) != tc.known || got != nil && *got != tc.want ||
				thread.Observed.Cached != nil || thread.Observed.Reasoning != nil {
				t.Fatalf("unexpected coverage: %+v", thread)
			}
		})
	}
}

func TestUsageNativeResponseAccounting(t *testing.T) {
	const id = "41111111-1111-4111-a111-111111111111"
	const meta = `{"type":"session_meta","payload":{"id":"` + id + `","cwd":"/work","source":"cli","cli_version":"0.174.0"}}` + "\n"
	const compacted = `{"type":"compacted","payload":{}}` + "\n"
	counts := func(input, cached, output, reasoning int) string {
		return fmt.Sprintf(`{"input_tokens":%d,"cached_input_tokens":%d,"output_tokens":%d,"reasoning_output_tokens":%d,"total_tokens":%d}`,
			input, cached, output, reasoning, input+output)
	}
	snapshot := usageSnapshot
	native := func(response, usage, total string) string {
		return fmt.Sprintf(`{"type":"token_usage_record","payload":{"thread_id":%q,"turn_id":%q,"root_turn_id":%q,"response_id":%q,"usage":%s,"thread_token_usage":%s}}`+"\n",
			id, id, id, response, usage, total)
	}
	first := counts(20, 15, 5, 1)
	next := counts(10, 8, 3, 2)
	both := counts(30, 23, 8, 3)
	firstResponse := native("resp_one", first, first)
	nextResponse := native("resp_two", next, both)
	pair := firstResponse + snapshot(first)
	newest := native("resp_three", next, counts(40, 31, 11, 5))
	compactedPair := pair + nextResponse + compacted + snapshot(first)
	for _, tc := range []struct {
		name, data string
		want       uint64
		line       int
		gap        bool
	}{
		{"compaction omitted by token count", meta + compactedPair + newest + snapshot(both), 51, 7, false},
		{"verified newer response", meta + pair + nextResponse, 38, 4, false},
		{"secondary only", meta + firstResponse, 0, 0, true},
		{"duplicate response", meta + pair + native("resp_one", next, both) + snapshot(first), 25, 5, true},
		{"unexplained disagreement", meta + pair + nextResponse + snapshot(first), 25, 5, true},
		{"unconfirmed compaction", meta + pair + nextResponse + compacted, 25, 3, true},
		{"arithmetic mismatch", meta + pair + native("resp_two", next, first), 25, 3, true},
		{"missing method version", strings.Replace(meta, "0.174.0", "0.175.0", 1) + pair + nextResponse, 25, 3, true},
		{"corrupt tail", meta + pair + nextResponse + "{", 25, 3, true},
		{"torn tail after corroborated compaction", meta + compactedPair + "{", 38, 4, true},
		{"larger token count after malformed record", meta + compactedPair + "{\n" + snapshot(counts(69, 55, 11, 4)), 80, 8, true},
		{"torn tail after uncorroborated response", meta + compactedPair + newest + "{", 38, 4, true},
		{"malformed token count after newer corroboration", meta + compactedPair + newest + snapshot(both) + snapshot(`{"input_tokens":"bad"}`), 51, 7, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			thread := usageThread{ID: id, tree: "/work"}
			thread.scanRollout(strings.NewReader(tc.data), "rollout")
			total := thread.Observed.Total
			if thread.Line != tc.line || (total == nil) != (tc.line == 0) || total != nil && *total != tc.want ||
				(len(thread.Issues) > 0) != tc.gap {
				t.Fatalf("unexpected response accounting: %+v", thread)
			}
			if tc.gap && tc.want >= 38 && !strings.Contains(strings.Join(thread.Issues, " "), "Native response coverage is incomplete") {
				t.Fatalf("missing native response coverage issue: %v", thread.Issues)
			}
		})
	}
}

func TestUsageRunFiles(t *testing.T) {
	const id = "41111111-1111-4111-a111-111111111111"
	validResult := fmt.Sprintf(`{"Thread":%q}`, id)
	validStdout := fmt.Sprintf("{\"type\":\"thread.started\",\"thread_id\":%q}\n", id)
	conflictingStdout := validStdout + "{\"type\":\"item.completed\"}\n" +
		strings.Replace(validStdout, id, "51111111-1111-4111-a111-111111111111", 1)
	for _, tc := range []struct {
		name, result, stdout, resume string
		link, fifo, issue, bound     bool
	}{
		{name: "missing optional files", resume: id, bound: true},
		{name: "valid projected records", result: validResult, stdout: validStdout, bound: true},
		{name: "repeated same ID", stdout: validStdout + validStdout, bound: true},
		{name: "conflicting starts with empty result binding", result: `{"Thread":""}`, stdout: conflictingStdout, issue: true},
		{name: "independent result with conflicting stdout", result: validResult, stdout: conflictingStdout, issue: true, bound: true},
		{name: "independent resume with conflicting stdout", resume: id, stdout: conflictingStdout, issue: true, bound: true},
		{name: "torn final ordinary event", stdout: validStdout + `{"type":"item.completed","item":`, issue: true, bound: true},
		{name: "torn final closing brace", stdout: validStdout + `{"type":"item.completed","item":{}`, issue: true, bound: true},
		{name: "invalid UTF-8 in torn final event", stdout: validStdout + "{\"type\":\"item.completed\",\"item\":\"\xff\"", issue: true},
		{name: "mis-cased torn final type", stdout: validStdout + `{"Type":"item.completed","item":`, issue: true},
		{name: "null later identity field", stdout: validStdout + "{\"type\":\"item.completed\",\"thread_id\":null}\n", issue: true},
		{name: "invalid final byte", stdout: validStdout + `{"type":"item.completed","item":!`, issue: true},
		{name: "duplicate type in torn final event", stdout: validStdout + `{"type":"item.completed","type":"thread.started","item":`, issue: true},
		{name: "mis-cased identity fields", stdout: validStdout + "{\"Type\":\"thread.started\",\"Thread_ID\":\"51111111-1111-4111-a111-111111111111\"}\n", issue: true},
		{name: "invalid later event type", stdout: validStdout + "{\"type\":17}\n", issue: true},
		{name: "torn final startup", stdout: validStdout + `{"type":"thread.started","thread_id":`, issue: true},
		{name: "duplicate ID in subsequent startup", stdout: validStdout + fmt.Sprintf("{\"type\":\"thread.started\",\"thread_id\":%q,\"thread_id\":%q}\n", "51111111-1111-4111-a111-111111111111", id), issue: true},
		{name: "oversized subsequent event", stdout: validStdout + strings.Repeat(" ", 16*1024*1024) + "\n", issue: true},
		{name: "partially decoded result", result: fmt.Sprintf(`{"Thread":%q,"Thread":17}`, id), issue: true},
		{name: "partially decoded stdout", stdout: strings.Replace(validStdout, "}\n", ",\"type\":17}\n", 1), issue: true},
		{name: "valid resume with malformed evidence", result: "{", stdout: "{", resume: id, issue: true, bound: true},
		{name: "symlinked metadata", result: validResult, stdout: validStdout, link: true, issue: true},
		{name: "fifo stdout", fifo: true, issue: true},
		{name: "oversized metadata", result: validResult + strings.Repeat(" ", 1<<20), issue: true},
		{name: "oversized stdout", stdout: strings.TrimSuffix(validStdout, "\n") + strings.Repeat(" ", 4096) + "\n", issue: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, value := range map[string]string{"result.json": tc.result, "stdout": tc.stdout} {
				if value == "" {
					continue
				}
				path := filepath.Join(dir, name)
				dest := path
				if tc.link {
					dest = filepath.Join(t.TempDir(), name)
					if err := os.Symlink(dest, path); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(dest, []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.fifo {
				if err := makeFIFO(t, filepath.Join(dir, "stdout"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			root, err := openUsageRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			got, issue := runUsageThread(root, tc.resume)
			if (tc.bound && got != id) || (!tc.bound && got != "") || (issue != "") != tc.issue {
				t.Fatalf("unexpected binding %q, issue %q", got, issue)
			}
			if tc.stdout == conflictingStdout && !strings.Contains(issue, "startup IDs conflict") {
				t.Fatalf("missing conflict diagnostic: %q", issue)
			}
		})
	}
}

func TestUsageConfinedDiscovery(t *testing.T) {
	const id = "41111111-1111-4111-a111-111111111111"
	const rollout = "rollout-2026-12-10T12-00-00-" + id + ".jsonl"
	home, dir, outside := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", home)
	date := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	outsideDay := filepath.Join(outside, "2026", "12", "10")
	if err := os.MkdirAll(outsideDay, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outsideDay, rollout), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(home, "sessions")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "runs")); err != nil {
		t.Fatal(err)
	}
	got := usageTestReport(t, dir, Session{Agent: codexAgent, Proxy: id, Created: date})
	if len(got.Runs) != 0 || len(got.Threads) != 1 || got.Threads[0].Source != "" || len(got.Threads[0].Issues) != 2 ||
		!strings.Contains(strings.Join(got.Limits, " "), "Run metadata directory is unavailable") {
		t.Fatalf("unexpected discovery: %+v", got)
	}
	// Exercise both the Run directory and its metadata leaf under a real runs directory.
	runs := filepath.Join(t.TempDir(), "runs")
	local := filepath.Join(runs, "linked-file")
	if err := os.MkdirAll(local, 0700); err != nil {
		t.Fatal(err)
	}
	for link, dest := range map[string]string{
		filepath.Join(runs, "linked-dir"): outside,
		filepath.Join(local, "run.json"):  filepath.Join(outside, "run.json"),
	} {
		if err := os.Symlink(dest, link); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(outside, "run.json"),
		[]byte(fmt.Sprintf(`{"ID":"linked-file","Role":"worker","Resume":%q}`, id)), 0600); err != nil {
		t.Fatal(err)
	}
	got = usageTestReport(t, filepath.Dir(runs), Session{Agent: codexAgent})
	if len(got.Runs) != 2 || len(got.Threads) != 0 || got.Runs[0].Issue == "" || got.Runs[1].Issue == "" {
		t.Fatalf("unexpected linked Run discovery: %+v", got)
	}
}

func TestUsageCLISelection(t *testing.T) {
	repo := t.TempDir()
	dshTestGit(t, repo, "init", "-q")
	dshTestGit(t, repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "fixture")
	project, err := projectAt(repo)
	if err != nil {
		t.Fatal(err)
	}
	legacy := Session{Version: 1, ID: "fixture", Project: project}
	for _, tc := range []struct {
		name, primary, backup, selection, wantIssue string
	}{
		{name: "implicit selection", primary: "valid", selection: "implicit"},
		{name: "ambiguous project", primary: "valid", selection: "ambiguous", wantIssue: "multiple sessions"},
		{name: "bound session", primary: "valid", selection: "bound"},
		{name: "symlinked primary recovers from backup", primary: "link", backup: "valid"},
		{name: "symlinked backup rejected", backup: "link", wantIssue: "state and backup unavailable"},
		{name: "symlinked backup flagged", primary: "valid", backup: "link"},
		{name: "FIFO primary recovers from backup", primary: "fifo", backup: "valid"},
		{name: "oversized primary recovers from backup", primary: "oversized", backup: "valid"},
		{name: "malformed primary rejected", primary: "malformed", wantIssue: "state and backup unavailable"},
		{name: "symlinked session rejected", primary: "valid", selection: "linked", wantIssue: "state and backup unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := t.TempDir()
			t.Setenv("XDG_DATA_HOME", data)
			t.Setenv("LOCALAPPDATA", data)
			t.Setenv("CODEX_HOME", t.TempDir())
			t.Setenv("AUTODEV_ROLE", "")
			t.Setenv("AUTODEV_SESSION", "")
			dir := filepath.Join(storage(), legacy.ID)
			if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
				t.Fatal(err)
			}
			if tc.selection == "linked" {
				target := t.TempDir()
				if err := os.Symlink(target, dir); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			for name, kind := range map[string]string{"state.json": tc.primary, "state.json.bak": tc.backup} {
				path := filepath.Join(dir, name)
				value, err := json.Marshal(legacy)
				if err != nil {
					t.Fatal(err)
				}
				switch kind {
				case "":
					continue
				case "fifo":
					if err := makeFIFO(t, path, 0600); err != nil {
						t.Fatal(err)
					}
					continue
				case "link":
					target := filepath.Join(t.TempDir(), name)
					if err := os.Symlink(target, path); err != nil {
						t.Fatal(err)
					}
					path = target
				case "oversized":
					value = append(value, bytes.Repeat([]byte(" "), 1<<20)...)
				case "malformed":
					value = append(value[:len(value)-1], []byte(`,"ID":17}`)...)
				}
				if err := os.WriteFile(path, value, 0600); err != nil {
					t.Fatal(err)
				}
			}
			args := []string{"usage", "--json"}
			switch tc.selection {
			case "ambiguous":
				other := legacy
				other.ID = "other"
				otherDir := filepath.Join(storage(), other.ID)
				if err := os.Mkdir(otherDir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := writeJSON(filepath.Join(otherDir, "state.json"), other); err != nil {
					t.Fatal(err)
				}
			case "implicit":
				for id, role := range map[string]string{"mystery": "unrecognized", "missing": "", "preview": "preview", "desktop": "desktop"} {
					run := runDir(dir, id)
					if err := os.MkdirAll(run, 0700); err != nil {
						t.Fatal(err)
					}
					if err := writeJSON(filepath.Join(run, "run.json"), Run{ID: id, Role: role, Resume: "41111111-1111-4111-a111-111111111111"}); err != nil {
						t.Fatal(err)
					}
				}
			case "bound":
				t.Setenv("AUTODEV_SESSION", legacy.ID)
				t.Setenv("AUTODEV_ROLE", "proxy")
			default:
				args = append(args, legacy.ID)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestUsageCLIMain$", "--"}, args...)...)
			cmd.Dir = repo
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if tc.wantIssue != "" {
				if err == nil || !strings.Contains(stderr.String(), tc.wantIssue) {
					t.Fatalf("expected %q, got %v and %q", tc.wantIssue, err, stderr.String())
				}
				return
			}
			if err != nil {
				t.Fatalf("usage CLI: %v, %s", err, stderr.String())
			}
			var report usageReport
			if err := json.Unmarshal(out, &report); err != nil || report.Session != legacy.ID || report.Backend != codexAgent {
				t.Fatalf("unexpected usage JSON: %s, %v", out, err)
			}
			if tc.backup == "valid" && !strings.Contains(stderr.String(), "Using backup state") {
				t.Fatalf("fallback was not reported: %s", stderr.String())
			}
			if tc.backup != "" && !strings.Contains(stderr.String(), "unreadable or malformed") {
				t.Fatalf("malformed state file was not reported: %s", stderr.String())
			}
			if tc.selection == "implicit" {
				if len(report.Runs) != 2 || len(report.Threads) != 0 {
					t.Fatalf("unexpected Run attribution: %+v", report)
				}
				for _, run := range report.Runs {
					if run.Role != "" || !strings.Contains(run.Issue, "role is missing or unrecognized") {
						t.Fatalf("unexpected Run attribution: %+v", run)
					}
				}
			}
		})
	}
}

func TestUsageCLIMain(t *testing.T) {
	if sep := slices.Index(os.Args, "--"); sep != -1 {
		os.Args = append(os.Args[:1], os.Args[sep+1:]...)
		main()
		os.Exit(0) // Keep Go test status text out of CLI output.
	}
}

func TestUsageSessionScope(t *testing.T) {
	t.Setenv("AUTODEV_SESSION", "bound")
	t.Setenv("AUTODEV_ROLE", "proxy")
	if err := dispatch([]string{"usage", "other", "--json"}); err == nil || !strings.Contains(err.Error(), "restricted") {
		t.Fatalf("usage crossed a managed session boundary: %v", err)
	}
	if err := dispatch([]string{"_dsh", "bound", "generation", "41111111-1111-4111-a111-111111111111", "usage", "--json"}); err == nil ||
		!strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("usage entered managed DeepSeek dispatch: %v", err)
	}
}
