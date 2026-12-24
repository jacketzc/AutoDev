package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestReceiverRoots(t *testing.T) {
	t.Setenv("AUTODEV_SESSION", "")
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("APPDATA", t.TempDir())
	dir := filepath.Join(storage(), newID())
	shared := filepath.Join(dataRoot(), "runtime")
	for _, mode := range []string{"develop", "verify", ""} {
		for _, resume := range []string{"", "01a2593e-1603-7db3-9429-2f8efa537020"} {
			args, err := receiverCommand(dir, Run{Role: "proxy", Mode: mode, Resume: resume}, Config{})
			if err != nil {
				t.Fatal(err)
			}
			want := []string{dir}
			if mode == "develop" {
				want = append(want, shared)
			}
			encoded, _ := json.Marshal(want)
			if !slices.Contains(args, "sandbox_workspace_write.writable_roots="+string(encoded)) {
				t.Fatal(mode, resume)
			}
		}
	}
	// Simulate Windows redirecting AppData when launching the native shell.
	config := configRoot()
	tree, err := treeLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()
	slot, err := acquireSlot("worker", "project", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer slot.Close()
	for _, kv := range roleEnv("proxy", dir, "test") {
		k, v, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "AUTODEV_") {
			t.Setenv(k, v)
		}
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("APPDATA", t.TempDir())
	if filepath.Dir(dir) != storage() || configRoot() != config {
		t.Fatal("lost launcher roots")
	}
	if f, err := treeLock(dir); !errors.Is(err, errBusy) {
		if f != nil {
			f.Close()
		}
		t.Fatal(err)
	}
	if f, err := acquireSlot("worker", "other", 1, 1); err == nil || !strings.Contains(err.Error(), "worker_slots_busy") {
		if f != nil {
			f.Close()
		}
		t.Fatal(err)
	}
}

func TestReceiverCommandExit(t *testing.T) {
	const id = "01a2593e-1603-7db3-9429-2f8efa537020"
	path := filepath.Join(t.TempDir(), "stdout")
	for _, code := range []int64{-1073741502, 3221225794, 1, 0} {
		events := fmt.Sprintf(`{"type":"thread.started","thread_id":"%s"}
{"type":"item.completed","item":{"type":"agent_message","exit_code":-1073741502}}
{"type":"item.completed","item":{"type":"command_execution","exit_code":%d,"command":"private"}}
{"type":"turn.completed"}`, id, code)
		if err := os.WriteFile(path, []byte(events), 0600); err != nil {
			t.Fatal(err)
		}
		var failed bool
		thread, turn, _ := readExecution(path, id, &failed)
		if thread != id || turn != "turn.completed" || failed != (code != 0 && code != 1) {
			t.Fatal(code, thread, turn, failed)
		}
		if code == 0 {
			continue
		}
		r := remoteResponse{Status: "finished"}
		if err := fixedOutcome(Run{}, RunStatus{Result: &Result{Exit: int(code)}}, &r); err != nil || r.Outcome != "failed" || strings.Contains(r.Issue, "0xC0000142") != failed {
			t.Fatal(r, err)
		}
	}
	for _, outcome := range []string{"done", "question", "failed", "blocked"} {
		r := remoteResponse{Status: "finished", Outcome: outcome}
		reportCommandFailure(&r)
		if r.completed() || r.Status != "finished" || r.Outcome == "done" || outcome != "done" && r.Outcome != outcome || !strings.Contains(r.Issue, "0xC0000142") {
			t.Fatal(r)
		}
	}
}
