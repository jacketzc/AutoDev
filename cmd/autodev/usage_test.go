package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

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
	report := Session{Version: 1, Agent: codexAgent, ID: "sample", Proxy: proxy, Previous: []string{oldProxy, proxy}, Created: created}

	write := func(path, data string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(id, role, task, resume, observed, tree string) {
		t.Helper()
		r := Run{ID: id, Role: role, Task: task, Resume: resume, Tree: tree, Started: created,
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
	run("start", "worker", "work", "", worker, tree)
	run("interrupted", "worker", "work", worker, "", tree)
	run("review", "reviewer", "work", "", reviewer, integration(dir))
	run("conflict", "reviewer", "", reviewer, unrelated, integration(dir))
	rollout(proxy, integration(dir), start+snapshot(20, 8, 5, 2)+end, false)
	rollout(oldProxy, integration(dir), start+snapshot(4, 0, 1, 0)+end, true)
	rollout(worker, tree, start+context+snapshot(100, 70, 8, 2)+end+start+snapshot(160, 95, 18, 5)+"{\"type\":", false)
	rollout(reviewer, integration(dir), start+end, false)
	rollout(unrelated, integration(dir), snapshot(100000, 0, 0, 0), false)

	got := sessionUsage(dir, report)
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
	duplicate := sessionUsage(dir, report)
	if duplicate.Roles["proxy"].Total == nil || *duplicate.Roles["proxy"].Total != 5 || len(duplicate.Threads[1].Issues) == 0 {
		t.Fatal("potentially overlapping native rollouts were included")
	}

	report.Agent = dshAgent
	if dsh := sessionUsage(dir, report); dsh.Coverage != "unknown" || dsh.Observed.Total != nil ||
		len(dsh.Threads) != 0 || len(dsh.Runs) != 0 {
		t.Fatalf("unexpected DeepSeek usage: %+v", dsh)
	}
}

func TestUsageRolloutUnverifiedCounters(t *testing.T) {
	const id = "41111111-1111-4111-a111-111111111111"
	const meta = `{"type":"session_meta","payload":{"id":"` + id + `","cwd":"/work","source":"cli"}}` + "\n"
	snapshot := func(data string) string {
		return `{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":` + data + `}}}` + "\n"
	}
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
	snapshot := func(data string) string {
		return `{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":` + data + `}}}` + "\n"
	}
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
	for _, tc := range []struct {
		name, data string
		want       uint64
		line       int
		gap        bool
	}{
		{"compaction omitted by token count", meta + pair + nextResponse + compacted + snapshot(first) + newest + snapshot(both), 51, 7, false},
		{"verified newer response", meta + pair + nextResponse, 38, 4, false},
		{"secondary only", meta + firstResponse, 0, 0, true},
		{"duplicate response", meta + pair + native("resp_one", next, both) + snapshot(first), 25, 5, true},
		{"unexplained disagreement", meta + pair + nextResponse + snapshot(first), 25, 5, true},
		{"unconfirmed compaction", meta + pair + nextResponse + compacted, 25, 3, true},
		{"arithmetic mismatch", meta + pair + native("resp_two", next, first), 25, 3, true},
		{"missing method version", strings.Replace(meta, "0.174.0", "0.175.0", 1) + pair + nextResponse, 25, 3, true},
		{"corrupt tail", meta + pair + nextResponse + "{", 25, 3, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			thread := usageThread{ID: id, tree: "/work"}
			thread.scanRollout(strings.NewReader(tc.data), "rollout")
			total := thread.Observed.Total
			if thread.Line != tc.line || (total == nil) != (tc.line == 0) || total != nil && *total != tc.want ||
				(len(thread.Issues) > 0) != tc.gap {
				t.Fatalf("unexpected response accounting: %+v", thread)
			}
		})
	}
}

func TestUsageRunFiles(t *testing.T) {
	const id = "41111111-1111-4111-a111-111111111111"
	validResult := fmt.Sprintf(`{"Thread":%q}`, id)
	validStdout := fmt.Sprintf("{\"type\":\"thread.started\",\"thread_id\":%q}\n", id)
	for _, tc := range []struct {
		name, result, stdout, resume string
		link, fifo, issue, bound     bool
	}{
		{name: "missing optional files", resume: id, bound: true},
		{name: "valid projected records", result: validResult, stdout: validStdout, bound: true},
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
				if err := unix.Mkfifo(filepath.Join(dir, "stdout"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			root, err := openUsageRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			got, issue := runUsageThread(root, tc.resume)
			if (got == id) != tc.bound || (issue != "") != tc.issue {
				t.Fatalf("unexpected binding %q, issue %q", got, issue)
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
	got := sessionUsage(dir, Session{Agent: codexAgent, Proxy: id, Created: date})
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
	got = sessionUsage(filepath.Dir(runs), Session{Agent: codexAgent})
	if len(got.Runs) != 2 || len(got.Threads) != 0 || got.Runs[0].Issue == "" || got.Runs[1].Issue == "" {
		t.Fatalf("unexpected linked Run discovery: %+v", got)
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
