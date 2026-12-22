package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Run the normal Runner entrypoint from this test executable, including
// inherited leases and the native process tree. Only the OS login probe is fake.
func init() {
	if len(os.Args) == 5 && os.Args[1] == "_run" {
		main()
		os.Exit(0)
	}
}

func TestDesktopChild(t *testing.T) {
	if os.Getenv("AUTODEV_DESKTOP_FIXTURE") == "" {
		t.Skip("subprocess only")
	}
	if os.Getenv("AUTODEV_ROLE") == "desktop" {
		cwd, _ := os.Getwd()
		if !strings.HasPrefix(filepath.Base(cwd), "verify-") {
			t.Fatal("wrong candidate", cwd)
		}
		if err := os.WriteFile(filepath.Join(filepath.Dir(cwd), "started"), []byte(cwd), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(cwd), "hold")); err != nil {
			return
		}
	}
	time.Sleep(45 * time.Second)
}

func TestManagedDesktop(t *testing.T) {
	for _, key := range []string{"XDG_DATA_HOME", "XDG_CONFIG_HOME", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(key, t.TempDir())
	}
	t.Setenv("AUTODEV_DESKTOP_FIXTURE", "1")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	wait := func(fn func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for !fn() {
			if time.Now().After(deadline) {
				t.Fatal("timed out waiting for Runner")
			}
			time.Sleep(30 * time.Millisecond)
		}
	}
	repo := t.TempDir()
	dshTestGit(t, repo, "init", "-b", "main")
	commit := func(msg string) string {
		dshTestGit(t, repo, "-c", "user.name=test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-m", msg)
		return dshTestGit(t, repo, "rev-parse", "HEAD")
	}
	original := commit("base")
	candidate := commit("candidate")
	const name = "example.invalid/org/test"
	dshTestGit(t, repo, "remote", "add", "origin", "https://"+name+".git")
	project, err := projectAt(repo)
	must(err)
	project.Base = original
	s := Session{Version: 4, StartDir: repo, ID: newID(), Created: time.Now(), Project: project, Agent: codexAgent, Delegation: "demo", DelegationMode: "verify"}
	dir := filepath.Join(storage(), s.ID)
	must(initializeSession(dir, s))
	bin, err := os.Executable()
	must(err)
	command := []string{bin, "-test.run=^TestDesktopChild$"}
	must(os.MkdirAll(configRoot(), 0700))
	policy := receiverPolicy{Enabled: true, Projects: map[string]string{name: repo}, DesktopChecks: map[string]map[string][]string{name: {"ui": command}}}
	must(writeJSON(filepath.Join(configRoot(), "receiver.json"), policy))
	item := receipt{Task: remoteRequest{ID: "demo", Key: newID(), Repo: name}, Session: s.ID, Run: newID(), Mode: "verify", Base: candidate}
	must(os.MkdirAll(filepath.Dir(receiptPath("demo")), 0700))
	must(writeJSON(receiptPath("demo"), item))
	proxy := Run{ID: item.Run, Role: "proxy", Mode: "verify", Tree: verifyPath(dir, item.Run), Base: candidate, Args: command, Started: time.Now()}
	must(addTree(project, s.ID, repo, proxy.Tree, "verify-"+item.Run, candidate))
	lease, err := lock(filepath.Join(dir, "proxy.lock"), false)
	must(err)
	must(launch(dir, proxy, roleEnv("proxy", dir, bin), lease))
	lease.Close()
	defer func() { stopRun(dir, proxy, "end test"); awaitStop(dir, proxy) }()
	exists := func(path string) bool { _, err := os.Stat(path); return err == nil }
	wait(func() bool { return exists(filepath.Join(runDir(dir, item.Run), "child.json")) })
	ready := true
	v := desktopService{probe: func() bool { return ready }}
	defer v.revoke()
	grant := []string{"demo", proxy.ID, candidate, "ui"}
	a := desktopRequest{Session: s.ID, Proxy: proxy.ID, Commit: candidate, Scope: "ui", Request: "once", Client: newID()}
	send := func() remoteResponse {
		t.Helper()
		q := remoteRequest{Version: remoteProtocol, Action: "desktop", ID: "demo", Key: item.Task.Key, Desktop: &a}
		var r remoteResponse
		must(handleRemote(q, &r))
		return r
	}
	if send().Status != "pending" {
		t.Fatal("implicit desktop consent")
	}
	for _, bad := range [][]string{{"demo", proxy.ID, original, "ui"}, {"demo", proxy.ID, candidate, "other"}, {"demo", "stale", candidate, "ui"}} {
		if v.authorize(bad) == nil {
			t.Fatal("unsafe grant", bad)
		}
	}
	setMode := func(mode string) { must(os.WriteFile(configPath(), []byte("desktop_control=\""+mode+"\"\n"), 0600)) }
	setMode("disabled")
	if v.authorize(grant) == nil {
		t.Fatal("disabled desktop")
	}
	setMode("temporary")
	must(v.authorize(grant))
	a.Scope = "other"
	if send().Status != "pending" {
		t.Fatal("scope escalation")
	}
	a.Scope = "ui"
	marker := filepath.Join(dir, "started")
	start := func() Run {
		t.Helper()
		if r := send(); r.Status != "starting" {
			t.Fatal(r.Desktop)
		}
		must(v.tick())
		run, err := loadRun(dir, a.runID())
		must(err)
		wait(func() bool { return exists(marker) })
		must(os.Remove(marker))
		return run
	}
	run := start()
	must(awaitStop(dir, run))
	for i := 0; i < 2; i++ {
		if r := send(); r.Desktop.Conclusion != "PASS" || r.Desktop.Run != run.ID {
			t.Fatal("bad replay", r.Desktop)
		}
	}
	a.Request = "second"
	if send().Status != "pending" || exists(marker) {
		t.Fatal("temporary grant reused")
	}
	must(v.revoke())
	setMode("session")
	must(v.authorize(grant))
	a.Request = "busy"
	root, err := runtimeDir()
	must(err)
	busy, err := lock(filepath.Join(root, "desktop"), false)
	must(err)
	if send().Status != "starting" || v.tick() == nil {
		t.Fatal("occupied desktop accepted")
	}
	busy.Close()
	if r := send(); r.Status != "pending" || !strings.Contains(r.Desktop.Reason, "occupied") {
		t.Fatal(r.Desktop)
	}
	must(v.revoke())
	must(v.authorize(grant))
	for _, id := range []string{"session1", "session2"} {
		a.Request = id
		run = start()
		must(awaitStop(dir, run))
		if r := send(); r.Desktop.Conclusion != "PASS" {
			t.Fatal(r.Desktop)
		}
	}
	must(v.revoke())
	must(os.WriteFile(filepath.Join(dir, "hold"), nil, 0600))
	for _, reason := range []string{"revoke", "disconnect", "lock", "proxy"} {
		ready = true
		must(v.authorize(grant))
		a.Request = reason
		run = start()
		a.Pulse = true
		if r := send(); r.Status != "running" {
			t.Fatal("normal SSH round trip stopped check", r.Desktop)
		}
		a.Pulse = false
		must(v.tick())
		switch reason {
		case "disconnect":
			var c desktopCall
			path := filepath.Join(dir, "desktop-call.json")
			must(readJSON(path, &c))
			c.Last = time.Now().Add(-desktopTTL)
			must(writeJSON(path, c))
			if send().Status != "pending" {
				t.Fatal("revived expired call")
			}
		case "lock":
			ready = false
			if v.tick() == nil {
				t.Fatal("locked desktop accepted")
			}
			must(v.revoke())
		case "proxy":
			must(stopRun(dir, proxy, "stop managed Proxy"))
			must(awaitStop(dir, proxy))
		default:
			must(v.revoke())
		}
		must(awaitStop(dir, run))
		state, err := runStatus(dir, run)
		must(err)
		if state.Result == nil || !state.Result.Stopped {
			t.Fatal(reason, state)
		}
		if reason == "disconnect" {
			a.Request = "reconnected"
			if r := send(); r.Status != "pending" {
				t.Fatal("stale grant after reconnect")
			}
		}
		if reason != "proxy" {
			if st, err := runStatus(dir, proxy); err != nil || !active(st) {
				t.Fatal("ordinary task stopped", st)
			}
		}
		must(v.revoke())
		root, err := runtimeDir()
		must(err)
		free, err := lock(filepath.Join(root, "desktop"), false)
		must(err)
		free.Close()
	}
	if v.authorize(grant) == nil {
		t.Fatal("session reused after Proxy exited")
	}
}

func TestRemoteNodeUsage(t *testing.T) {
	for _, key := range []string{"XDG_DATA_HOME", "LOCALAPPDATA"} {
		t.Setenv(key, t.TempDir())
	}
	in, out := uint64(17), uint64(5)
	for id, session := range map[string]string{"one": "a", "replay": "a", "two": "b"} {
		dir := filepath.Join(storage(), "test", "delegations", id)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		d := delegation{Host: "target", Task: remoteRequest{ID: id}, Last: remoteResponse{Session: session}, Usage: &nodeUsage{Observed: tokenUsage{tokenCounts: tokenCounts{Input: &in, Output: &out}}}}
		if err := writeJSON(filepath.Join(dir, "state.json"), d); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		result := usageByNode(usageReport{Session: "test"})["target"]
		if result.Observed.Total == nil || *result.Observed.Total != 44 || result.Observed.Cached != nil || result.Coverage != "partial" {
			t.Fatal(result)
		}
	}
}
