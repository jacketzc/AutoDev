package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func init() {
	if len(os.Args) == 2 && os.Args[1] == "_receive" {
		main()
		os.Exit(0)
	}
}

// The check cannot finish until the test has seen _receive exit and closed
// its job. A PID, a ready signal or a successful submit is not sufficient.
func TestReceiverProbe(t *testing.T) {
	root := os.Getenv("AUTODEV_PROBE_ROOT")
	if root == "" {
		t.Skip("subprocess only")
	}
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); {
		if _, err := os.Stat(filepath.Join(root, "release")); err == nil {
			if err := writeJSON(filepath.Join(root, "done"), true); err != nil {
				t.Fatal(err)
			}
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("receiver never exited")
}

func testReceiverLifetime(t *testing.T, allowed bool, request func(*exec.Cmd)) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range []string{"APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_DATA_HOME"} {
		t.Setenv(key, t.TempDir())
	}
	t.Setenv("AUTODEV_ROLE", "")
	t.Setenv("AUTODEV_SESSION", "")
	root, repo := t.TempDir(), t.TempDir()
	t.Setenv("AUTODEV_PROBE_ROOT", root)
	const name = "example.invalid/test/probe"
	dshTestGit(t, repo, "init", "-b", "main")
	dshTestGit(t, repo, "-c", "user.name=test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-m", "base")
	dshTestGit(t, repo, "remote", "add", "origin", "https://"+name+".git")
	bin, err := os.Executable()
	must(err)
	must(os.MkdirAll(configRoot(), 0700))
	must(writeJSON(filepath.Join(configRoot(), "receiver.json"), receiverPolicy{
		Enabled: true, Projects: map[string]string{name: repo},
		Checks: map[string]map[string][]string{name: {"probe": {bin, "-test.run=^TestReceiverProbe$"}}},
	}))
	q := remoteRequest{Version: remoteProtocol, Action: "submit", ID: newID(), Key: newID(), Repo: name,
		Base: dshTestGit(t, repo, "rev-parse", "HEAD"), Mode: "verify", Check: "probe", Text: "probe"}
	data, err := json.Marshal(q)
	must(err)
	out, err := os.Create(filepath.Join(root, "response"))
	must(err)
	defer out.Close()
	cmd := exec.Command(bin, "_receive")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(data), out, os.Stderr
	request(cmd)
	var submit remoteResponse
	must(readJSON(out.Name(), &submit))
	if submit.Error != "" || submit.Session == "" || submit.Run == "" {
		t.Fatalf("submit: %+v", submit)
	}
	path := runDir(filepath.Join(storage(), submit.Session), submit.Run)
	query := remoteRequest{Version: remoteProtocol, Action: "result", ID: q.ID, Key: q.Key}
	readResult := func() remoteResponse {
		t.Helper()
		data, err := json.Marshal(query)
		must(err)
		status := exec.Command(bin, "_receive")
		status.Stdin, status.Stderr = bytes.NewReader(data), os.Stderr
		raw, err := status.Output()
		must(err)
		var snapshot remoteResponse
		must(json.Unmarshal(raw, &snapshot))
		return snapshot
	}
	var result Result
	if !allowed {
		if _, err := os.Stat(filepath.Join(path, "runner.json")); !os.IsNotExist(err) {
			t.Fatal("unexpected Runner after job denial", err)
		}
		snapshot := readResult()
		must(readJSON(filepath.Join(path, "result.json"), &result))
		if submit.Status != "interrupted" || !strings.Contains(submit.Issue, "CREATE_BREAKAWAY_FROM_JOB") ||
			snapshot.Status != "interrupted" || snapshot.Issue != submit.Issue || snapshot.Exit != nil ||
			result.Exit != -1 || result.Error != submit.Issue || result.Finished.IsZero() {
			t.Fatalf("lost launch failure: %+v %+v %+v", submit, snapshot, result)
		}
		return
	}
	if submit.Status != "starting" {
		t.Fatalf("receiver did not start: %+v", submit)
	}
	must(writeJSON(filepath.Join(root, "release"), true))
	for deadline := time.Now().Add(20 * time.Second); ; {
		snapshot := readResult()
		if (snapshot.Status != "starting" && snapshot.Status != "running") || time.Now().After(deadline) {
			if !snapshot.confirms(q) || snapshot.Check != q.Check || snapshot.Thread != "" || snapshot.Run != submit.Run ||
				snapshot.Head != q.Base || snapshot.Tree != dshTestGit(t, repo, "rev-parse", "HEAD^{tree}") {
				t.Fatalf("check did not complete after receiver exit: %+v", snapshot)
			}
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	var done bool
	must(readJSON(filepath.Join(root, "done"), &done))
	must(readJSON(filepath.Join(path, "result.json"), &result))
	if !done || result.Exit != 0 || result.Finished.IsZero() || result.Head != q.Base {
		t.Fatalf("incomplete check: %+v", result)
	}
}
