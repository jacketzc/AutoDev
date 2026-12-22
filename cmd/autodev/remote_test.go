package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestReceiverCheckout(t *testing.T) {
	root := t.TempDir()
	const repo = "example.invalid/team/test"
	makeProject := func(path string) string {
		t.Helper()
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		dshTestGit(t, path, "init", "-b", "main")
		dshTestGit(t, path, "-c", "user.name=test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-m", "base")
		dshTestGit(t, path, "remote", "add", "origin", "https://user:secret@example.invalid/team/test.git?token=hidden")
		return dshTestGit(t, path, "rev-parse", "HEAD")
	}
	outside := t.TempDir()
	base := makeProject(outside)
	policy := receiverPolicy{Enabled: true, Roots: []string{root}}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Log("symlink unavailable", err)
	}
	if _, err := policy.resolve(repo, base); err == nil {
		t.Fatal("matched external checkout")
	}
	first := filepath.Join(root, "first")
	base = makeProject(first)
	if name, err := remoteRepo(first); err != nil || name != repo {
		t.Fatal(name, err)
	}
	if _, err := policy.resolve(repo, strings.Repeat("1", 40)); err == nil {
		t.Fatal("missing commit accepted")
	}
	makeProject(filepath.Join(root, "second"))
	if _, err := policy.resolve(repo, base); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatal(err)
	}
	policy.Projects = map[string]string{repo: first, "example.invalid/team/other": first}
	if _, err := policy.resolve("example.invalid/team/other", base); err == nil {
		t.Fatal("mapping bypassed origin check")
	}
	if p, err := policy.resolve(repo, base); err != nil || p.Base != base {
		t.Fatal(p, err)
	}
}

func TestReceiverProtocol(t *testing.T) {
	for _, key := range []string{"APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_DATA_HOME"} {
		t.Setenv(key, t.TempDir())
	}
	if err := os.MkdirAll(configRoot(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(filepath.Join(configRoot(), "receiver.json"), receiverPolicy{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	stop := remoteRequest{Version: remoteProtocol, Action: "stop", Intent: "cancel", ID: "same", Key: "key"}
	var r remoteResponse
	if err := handleRemote(stop, &r); err != nil || r.Status != "stopped" {
		t.Fatal(r, err)
	}
	late := remoteRequest{Version: remoteProtocol, Action: "submit", ID: "same", Key: "key", Repo: "example.invalid/a", Base: strings.Repeat("a", 40), Text: "late"}
	if err := handleRemote(late, &r); err == nil || !strings.Contains(err.Error(), "conflict") {
		t.Fatal("late submit was not fenced", err)
	}
	for _, bad := range []remoteRequest{
		{Version: 99, Action: "check"},
		{Version: remoteProtocol, Action: "check", Text: "command"},
		{Version: remoteProtocol, Action: "stop", ID: "../outside", Key: "key", Intent: "cancel"},
		{Version: remoteProtocol, Action: "status", ID: "same", Key: "other"},
		{Version: remoteProtocol, Action: "run", ID: "same", Key: "key"},
	} {
		if err := handleRemote(bad, &r); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}

func TestRemoteReceiptConflict(t *testing.T) {
	for _, key := range []string{"APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_DATA_HOME"} {
		t.Setenv(key, t.TempDir())
	}
	root := filepath.Join(dataRoot(), "received")
	for _, dir := range []string{configRoot(), root} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeJSON(filepath.Join(configRoot(), "receiver.json"), receiverPolicy{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	task := remoteRequest{Version: remoteProtocol, Action: "submit", ID: "task", Key: "key", Repo: "example.invalid/repo", Base: strings.Repeat("a", 40), Text: "original"}
	path := filepath.Join(root, hashKey(task.ID))
	if err := writeJSON(path, receipt{Task: task, Session: "existing", Run: "reserved"}); err != nil {
		t.Fatal(err)
	}
	changed := task
	changed.Text = "different"
	if err := handleRemote(changed, new(remoteResponse)); err == nil || !strings.Contains(err.Error(), "conflict") {
		t.Fatal(err)
	}
	var saved receipt
	if err := readJSON(path, &saved); err != nil || !reflect.DeepEqual(saved.Task, task) || saved.Run != "reserved" {
		t.Fatal(saved, err)
	}
}

func TestRemotePermissionDiagnostic(t *testing.T) {
	path := t.TempDir()
	if err := os.WriteFile(filepath.Join(path, "stderr"), []byte("Permission denied: private value"), 0600); err != nil {
		t.Fatal(err)
	}
	if reason := remoteBlocker(path); reason != "receiver: permission denied" {
		t.Fatal(reason)
	}
	if err := os.Symlink(filepath.Join(path, "stderr"), filepath.Join(path, "message")); err == nil {
		if msg, err := readRemoteMessage(path); err == nil || msg != "" {
			t.Fatal("returned symlink target")
		}
	}
}

func TestPausedExecutionIdentity(t *testing.T) {
	done := remoteResponse{Session: "session", Run: "run", Status: "finished", Outcome: "done", Head: "commit", Base: "base", Tree: "tree", Review: &reviewProof{Run: "review"}}
	paused := done
	paused.Intent, paused.PauseID, paused.Stopped = "pause", "fence", true
	if !sameExecution(done, paused) {
		t.Fatal("confirmed pause invalidated completion")
	}
	for name, alter := range map[string]func(*remoteResponse){
		"cancel":      func(r *remoteResponse) { r.Intent = "cancel" },
		"abandon":     func(r *remoteResponse) { r.Intent = "abandon" },
		"unconfirmed": func(r *remoteResponse) { r.Stopped = false },
		"no fence":    func(r *remoteResponse) { r.PauseID = "" },
		"interrupted": func(r *remoteResponse) { r.Status = "stopped" },
		"dirty":       func(r *remoteResponse) { r.Dirty = true },
		"session":     func(r *remoteResponse) { r.Session = "other" },
		"run":         func(r *remoteResponse) { r.Run = "other" },
		"base":        func(r *remoteResponse) { r.Base = "other" },
		"commit":      func(r *remoteResponse) { r.Head = "other" },
		"tree":        func(r *remoteResponse) { r.Tree = "other" },
		"review":      func(r *remoteResponse) { r.Review = &reviewProof{Run: "other"} },
		"check":       func(r *remoteResponse) { r.Check = "other" },
	} {
		changed := paused
		alter(&changed)
		if sameExecution(done, changed) || sameExecution(changed, done) {
			t.Errorf("accepted %s", name)
		}
	}
}
