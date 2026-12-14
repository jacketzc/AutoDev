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

const recoveryThread = "41111111-1111-4111-a111-111111111111"
const reviewFinding = `{"severity":"minor","summary":"Missing case","evidence":"case A"}`
const reviewNotes = `{"verdict":"PASS_WITH_NOTES","verification":"checked","findings":[` + reviewFinding + `]}`
const reviewPass = `{"verdict":"PASS","verification":"checked","findings":[]}`
const reviewBlocked = `{"verdict":"NEEDS_HUMAN","verification":"checked","findings":[]}`

func dshReviewEvents(t *testing.T, path, tree, id, final string) {
	t.Helper()
	start, _ := json.Marshal(map[string]string{"type": "session", "cwd": tree, "sessionId": id})
	end, _ := json.Marshal(map[string]any{"type": "final", "sessionId": id, "text": final, "reason": map[string]string{"kind": "completed"}})
	writeReviewEvidence(t, path, string(start)+"\n"+string(end)+"\n")
}

func writeReviewEvidence(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	dshTestWrite(t, path, content)
}

func TestFailedReviewPreservesNativeEvidence(t *testing.T) {
	for _, backend := range []string{codexAgent, dshAgent} {
		t.Run(backend, func(t *testing.T) {
			dir := t.TempDir()
			start := time.Now()
			r := Run{ID: "original", Role: "reviewer", Task: "task", Base: "base", Head: "target", Tree: dir, Started: start}
			path := runDir(dir, r.ID)
			result := Result{Exit: 1, Stopped: true, Head: r.Head, Finished: start.Add(time.Second)}
			if backend == codexAgent {
				writeReviewEvidence(t, filepath.Join(path, "message"), reviewBlocked)
				readCodexReview(path, r.Resume, &result)
			} else {
				dshReviewEvents(t, filepath.Join(path, "stdout"), dir, "session-"+recoveryThread, reviewBlocked)
				readDSHResult(dir, Session{}, r, process{}, nil, nil, nil, &result)
			}
			if !result.ReviewConcern || result.Review != nil {
				t.Fatalf("failed run did not retain the blocking report: %+v", result)
			}
			result.ReviewConcern = false // Legacy result without this field.
			retry := r
			retry.ID, retry.Started = "retry", start.Add(time.Minute)
			pass := Result{Head: r.Head, Thread: recoveryThread, Turn: "turn.completed", Review: &Review{Verdict: "PASS"}, Finished: retry.Started}
			for _, record := range []struct {
				run Run
				out Result
			}{{r, result}, {retry, pass}} {
				p := runDir(dir, record.run.ID)
				if err := os.MkdirAll(p, 0700); err != nil {
					t.Fatal(err)
				}
				if err := writeJSON(filepath.Join(p, "run.json"), record.run); err != nil {
					t.Fatal(err)
				}
				if err := writeJSON(filepath.Join(p, "result.json"), record.out); err != nil {
					t.Fatal(err)
				}
			}
			check := func(wantBlocked bool) {
				t.Helper()
				err := reviewDecision(dir, backend, Run{Task: r.Task, Base: r.Base}, r.Head, retry.ID, "")
				if (err != nil) != wantBlocked || err != nil && !strings.Contains(err.Error(), "original is unresolved") {
					t.Fatalf("blocked=%t, decision: %v", wantBlocked, err)
				}
			}
			check(true)
			// A genuine format fault is superseded, but an identity conflict is not.
			stdout := filepath.Join(path, "stdout")
			if backend == codexAgent {
				dshTestWrite(t, filepath.Join(path, "message"), "invalid JSON")
				check(false)
				if err := os.Remove(filepath.Join(path, "message")); err != nil {
					t.Fatal(err)
				}
				item := fmt.Sprintf(`"item":{"id":"item_1","type":"agent_message","text":%q}`, reviewBlocked)
				start := fmt.Sprintf(`{"type":"thread.started","thread_id":%q}`+"\n", recoveryThread)
				completed := `{"type":"item.completed",` + item + "}\n"
				dshTestWrite(t, stdout, completed+start)
				check(false) // The completed item preceded thread attribution.
				dshTestWrite(t, stdout, start+`{"type":"item.updated",`+item+"}\n")
				check(false)
				dshTestWrite(t, stdout, start+completed)
				for i, message := range []string{"", "", "invalid JSON"} {
					if i != 0 {
						dshTestWrite(t, filepath.Join(path, "message"), message)
					}
					observed := result
					observed.Thread = recoveryThread
					readCodexReview(path, r.Resume, &observed)
					if !observed.ReviewConcern || observed.Review != nil {
						t.Fatalf("stdout-only review was not retained: %+v", observed)
					}
					check(true) // Legacy failed result.
				}
				dshTestWrite(t, filepath.Join(path, "message"), "")
				if err := os.Remove(filepath.Join(path, "result.json")); err != nil {
					t.Fatal(err)
				}
				check(true) // Interrupted run with stdout and a precreated empty message.
				dshTestWrite(t, stdout, `{"type":"thread.started","thread_id":"invalid"}`+"\n")
			} else {
				dshReviewEvents(t, stdout, dir, result.Thread, "invalid JSON")
				check(false)
				repairLog := stdout + ".format-repair"
				dshReviewEvents(t, repairLog, dir, result.Thread, "invalid JSON")
				check(true) // The legacy Runner recorded no post-repair tree check.
				result.FormatRepairTreeChecked = true
				if err := writeJSON(filepath.Join(path, "result.json"), result); err != nil {
					t.Fatal(err)
				}
				check(false)
				dshReviewEvents(t, stdout, filepath.Join(dir, "wrong-tree"), result.Thread, "invalid JSON")
			}
			check(true)
		})
	}
}

func TestDSHReviewRepairEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, draft, final string
		stop, dirty, move  bool
		wrongRepo          bool
		crlfFence          bool
		exit               int
	}{
		{name: "preserved note", draft: reviewNotes, final: reviewNotes},
		{name: "dropped note", draft: reviewNotes, final: reviewPass},
		{name: "dropped verdict", draft: reviewBlocked, final: reviewPass},
		{name: "dropped CRLF-fenced verdict and finding", draft: strings.Replace(reviewNotes, "PASS_WITH_NOTES", "CHANGES_REQUIRED", 1),
			final: reviewPass, crlfFence: true},
		{name: "dropped CRLF-fenced finding", draft: reviewNotes, final: reviewPass, crlfFence: true},
		{name: "stopped and dirty", draft: reviewPass, final: reviewPass, stop: true, dirty: true},
		{name: "failed and changed head", draft: reviewPass, final: "bad", exit: 1, move: true},
		{name: "failed ownership check", draft: reviewPass, final: "bad", exit: 1, wrongRepo: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, dir, tree, common, _ := dshTestWorktree(t)
			id := "session-" + recoveryThread
			r := Run{ID: "review", Role: "reviewer", Tree: tree, Head: dshTestGit(t, tree, "rev-parse", "HEAD")}
			path := runDir(dir, r.ID)
			draft := strings.TrimSuffix(tc.draft, "}") + `,"extra":true}`
			if tc.crlfFence {
				draft = "```json\r\n" + tc.draft + "\r\n```\r\n"
			}
			dshReviewEvents(t, filepath.Join(path, "stdout"), tree, id, draft)
			dshReviewEvents(t, filepath.Join(path, "stdout.format-repair"), tree, id, tc.final)
			if tc.dirty {
				dshTestWrite(t, filepath.Join(tree, "draft"), "changed during format repair")
			}
			if tc.move {
				dshTestGit(t, tree, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "changed")
			}
			result := Result{Head: r.Head, Thread: id, Turn: "turn.completed", FormatIssue: "unknown field"}
			repair := r
			repair.Resume = id
			if tc.wrongRepo {
				common = filepath.Join(dir, "foreign")
			}
			finishDSHReviewRepair(path, Project{Common: common}, repair, draft, Result{Exit: tc.exit, Stopped: tc.stop}, nil, &result)
			state := RunStatus{Run: r, Result: &result, Status: "finished"}
			if !result.FormatRepairTreeChecked || result.Dirty != (tc.dirty || tc.wrongRepo) || (result.Head != r.Head) != tc.move {
				t.Fatalf("incorrect post-repair tree record: %+v", result)
			}
			if got := usableReview(dir, dshAgent, state); got != (tc.name == "preserved note") {
				t.Fatalf("usable=%t, result: %+v", got, result)
			}
			if result.ReviewConcern != strings.HasPrefix(tc.name, "dropped") || reviewRetryable(state) {
				t.Fatalf("review should remain usable or require disposition: %+v", result)
			}
		})
	}
}

func TestAgentSummaryRecoveryFallback(t *testing.T) {
	for _, backend := range []string{codexAgent, dshAgent} {
		t.Run(backend, func(t *testing.T) {
			dir := t.TempDir()
			start := time.Now()
			old := Run{ID: "older", Role: "worker", Task: "task", Tree: dir, Started: start}
			stdout := filepath.Join(runDir(dir, old.ID), "stdout")
			if backend == codexAgent {
				writeReviewEvidence(t, stdout, fmt.Sprintf("{\"type\":\"thread.started\",\"thread_id\":%q}\n", recoveryThread))
			} else {
				dshReviewEvents(t, stdout, dir, "session-"+recoveryThread, "fixture")
			}
			latest := old
			latest.ID, latest.Started = "latest", start.Add(time.Minute)
			states := []RunStatus{{Run: old, Status: "interrupted"}, {Run: latest, Status: "finished", Result: &Result{Exit: -1}}}
			got := agentSummaries(dir, backend, states)
			if len(got) != 1 || got[0].ID != latest.ID || got[0].ResumeRun != old.ID || got[0].NativeID != "" {
				t.Fatalf("unexpected compact fallback: %+v", got)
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
	credentials = filepath.Join(root, "synthetic 'credentials' .yml")
	dshTestWrite(t, credentials, "# SYNTHETIC-STORE-CANARY\n")
	return
}
