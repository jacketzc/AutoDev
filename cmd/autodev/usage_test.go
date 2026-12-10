package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
	native := func(data string) string {
		return `{"type":"token_usage_record","payload":{"thread_id":"` + id + `","turn_id":"` + id +
			`","root_turn_id":"` + id + `","thread_token_usage":` + data + `}}` + "\n"
	}
	first := snapshot(`{"input_tokens":20,"output_tokens":5,"total_tokens":25}`)
	same := native(`{"input_tokens":20,"output_tokens":5,"total_tokens":25}`)
	next := native(`{"input_tokens":30,"output_tokens":10,"total_tokens":40}`)
	for _, tc := range []struct {
		name, data string
		want       uint64
		known      bool
	}{
		{"missing optional counters", meta + first, 25, true},
		{"newer native record", meta + same + first + next, 40, true},
		{"counter disagreement", meta + next + first + next, 25, true},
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
