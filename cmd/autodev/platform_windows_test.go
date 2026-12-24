package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func makeFIFO(t *testing.T, _ string, _ uint32) error { t.Skip("POSIX FIFO"); return nil }

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		os.Exit(0)
	}
	// Hosted Windows images can supply TMP as an 8.3 alias. Fixtures
	// representing persisted session paths must use the same form as storage().
	if dir, err := canonical(os.TempDir()); err == nil {
		os.Setenv("TMP", dir)
		os.Setenv("TEMP", dir)
	}
	os.Exit(m.Run())
}

func TestWindowsSetup(t *testing.T) {
	root := t.TempDir()
	t.Setenv("APPDATA", root)
	t.Setenv("LOCALAPPDATA", filepath.Join(root, "local"))
	t.Setenv("PATH", root)
	// A native executable accepting --version, without model access.
	fixture, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "codex.exe"), fixture, 0700); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	ok, err := runSetup(configPath(), strings.NewReader(strings.Repeat("\n", 20)), &out, "", "", "")
	if err != nil || !ok {
		t.Fatalf("%v: %s", err, out.String())
	}
	if configPath() != filepath.Join(root, "autodev", "config.toml") || storage() != filepath.Join(root, "local", "autodev", "sessions") {
		t.Fatal("unexpected defaults")
	}
	c, _, err := loadConfig("", "")
	if err != nil || c.DefaultAgent != "codex" {
		t.Fatal(c, err)
	}
	if _, err := executableFor(dshAgent, c); !errors.Is(err, errDSHUnsupported) {
		t.Fatal(err)
	}
	if err := publishFile(configPath(), []byte("overwrite"), renameNewConfig); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	if _, _, err := loadConfig("", ""); err != nil {
		t.Fatal(err)
	}
}

func TestWindowsRunnerConsole(t *testing.T) {
	const role = "AUTODEV_TEST_CONSOLE"
	child := exec.Command(os.Args[0], "-test.run=^TestWindowsRunnerConsole$", "")
	var out bytes.Buffer
	child.Stdout, child.Stderr = &out, &out
	switch os.Getenv(role) {
	case "":
		child.Env = append(os.Environ(), role+"=runner")
		if err := startLeased(child, nil, detachedProcess); err != nil {
			t.Fatal(err)
		}
		if err := child.Wait(); err != nil {
			t.Fatal(err, out.String())
		}
	case "runner":
		child.Env = append(os.Environ(), role+"=command")
		if err := child.Run(); err != nil {
			t.Fatal(err, out.String())
		}
	case "command":
		var ids [8]uint32
		list := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleProcessList")
		n, _, err := list.Call(uintptr(unsafe.Pointer(&ids[0])), uintptr(len(ids)))
		if n == 0 || n > uintptr(len(ids)) || !slices.Contains(ids[:n], uint32(os.Getppid())) {
			t.Fatalf("command did not inherit Runner console: %v (%d, %v)", ids, n, err)
		}
	}
}

func TestWindowsLease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	lease, err := lock(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLeaseChild$")
	if err := startLeased(cmd, []*os.File{lease}, leaseOnly); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	lease.Close()
	if f, err := lock(path, false); !errors.Is(err, errBusy) {
		if f != nil {
			f.Close()
		}
		t.Fatal("lost lease", err)
	}
	cmd.Process.Kill()
	cmd.Wait()
	f, err := lock(path, false)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
}

func TestLeaseChild(t *testing.T) {
	if len(os.Args) == 2 && os.Args[1] == "-test.run=^TestLeaseChild$" {
		time.Sleep(time.Minute)
	}
}

// The helper models a runner with a long-lived candidate and grandchild.
func TestWindowsJob(t *testing.T) {
	marker := os.Getenv("AUTODEV_JOB_MARKER")
	child := func(role string) *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=^TestWindowsJob$")
		cmd.Env = append(os.Environ(), "AUTODEV_JOB_ROLE="+role, "AUTODEV_JOB_MARKER="+marker)
		return cmd
	}
	switch os.Getenv("AUTODEV_JOB_ROLE") {
	case "runner":
		tree, err := treeLock(marker)
		if err != nil {
			t.Fatal(err)
		}
		defer tree.Close()
		slot, err := acquireSlot("worker", marker, 1, 1)
		if err != nil {
			t.Fatal(err)
		}
		defer slot.Close()
		lease, err := lock(marker+".lease", false)
		if err != nil {
			t.Fatal(err)
		}
		defer lease.Close()
		t.Setenv("AUTODEV_JOB_ROLE", "candidate")
		cmd := exec.Command(os.Args[0], "-test.run=^TestWindowsJob$")
		m, err := startManaged(cmd, []*os.File{lease, tree, slot}, process{})
		if err != nil {
			t.Fatal(err)
		}
		defer m.close()
		// Check the exact job, not membership in the CI runner's enclosing job.
		pid, err := windows.GetProcessId(m.child)
		if err != nil {
			t.Fatal(err)
		}
		var members struct {
			assigned, count uint32
			ids             [4]uintptr
		}
		if err := windows.QueryInformationJobObject(m.job, windows.JobObjectBasicProcessIdList, uintptr(unsafe.Pointer(&members)), uint32(unsafe.Sizeof(members)), nil); err != nil {
			t.Fatal(err)
		}
		if members.count == 0 || !slices.Contains(members.ids[:members.count], uintptr(pid)) {
			t.Fatal("child outside managed job")
		}
		// Close the runner's copies while the tree is still live. A crash must
		// not depend on the kernel closing the job handle before the leases.
		tree.Close()
		slot.Close()
		lease.Close()
		if err := writeJSON(marker+".handed", true); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
	case "candidate":
		if err := child("grandchild").Run(); err != nil {
			t.Fatal(err)
		}
	case "grandchild":
		p, err := identity(os.Getpid())
		if err != nil {
			t.Fatal(err)
		}
		if err := writeJSON(marker, p); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
	default:
		t.Setenv("LOCALAPPDATA", t.TempDir())
		marker = filepath.Join(t.TempDir(), "identity.json")
		cmd := child("runner")
		cmd.Stderr = os.Stderr
		cmd.Stdout = os.Stdout
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer cmd.Process.Kill()
		var p process
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline) && readJSON(marker, &p) != nil; {
			time.Sleep(50 * time.Millisecond)
		}
		if !p.alive() {
			t.Fatal("grandchild not observed")
		}
		var handed bool
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && readJSON(marker+".handed", &handed) != nil; {
			time.Sleep(10 * time.Millisecond)
		}
		if !handed {
			t.Fatal("runner did not close its own leases")
		}
		if f, err := treeLock(marker); !errors.Is(err, errBusy) {
			if f != nil {
				f.Close()
			}
			t.Fatal("tree admitted another worker or reviewer", err)
		}
		if f, err := acquireSlot("worker", marker, 1, 1); err == nil {
			f.Close()
			t.Fatal("slot released early")
		} else if !strings.Contains(err.Error(), "worker_slots_busy") {
			t.Fatal(err)
		}
		if reason := cleanWorker("", Session{}, marker, "task", nil, true, true); reason != "worktree in use or ownership unknown" {
			t.Fatal("cleanup crossed lease", reason)
		}
		if err := cmd.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		cmd.Wait()
		for _, acquire := range []func() (*os.File, error){
			func() (*os.File, error) { return lock(marker+".lease", false) },
			func() (*os.File, error) { return treeLock(marker) },
			func() (*os.File, error) { return acquireSlot("worker", marker, 1, 1) },
		} {
			deadline := time.Now().Add(10 * time.Second)
			for {
				f, err := acquire()
				if err == nil {
					f.Close()
					if p.alive() {
						t.Fatal("lease reacquired with live grandchild")
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("lease not released after crash", err)
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
	}
}

func TestOfficialCodex(t *testing.T) {
	path := os.Getenv("AUTODEV_TEST_CODEX")
	if path == "" {
		t.Skip("official CLI not requested")
	}
	exe, err := agentPath(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, arg := range []string{"--version", "--help"} {
		out, err := exec.Command(exe, arg).CombinedOutput()
		if err != nil || len(out) == 0 {
			t.Fatal(err, string(out))
		}
		if arg == "--version" {
			t.Log(string(out))
		}
	}
	// Exercise the native CLI inside the runner job without starting a model turn.
	cmd := exec.Command(exe, "exec", "--help")
	job, err := startManaged(cmd, nil, process{})
	if err != nil {
		t.Fatal(err)
	}
	defer job.close()
	if _, err := job.wait(cmd); err != nil {
		t.Fatal(err)
	}
	id, err := openProxyThread(exe, t.TempDir(), newID(), nil, "No model turn.")
	if err != nil || !threadID.MatchString(id) {
		t.Fatal("app-server thread", id, err)
	}
}

func TestWindowsBusyState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := atomicFile(path, []byte("old")); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if err := atomicFile(path, []byte("new")); err == nil {
		t.Fatal("overwrote a file lacking delete sharing")
	}
	reader.Close()
	if b, err := os.ReadFile(path); err != nil || string(b) != "old" {
		t.Fatal("lost previous state", err)
	}
	if err := atomicFile(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
}

func TestWindowsJunction(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "中文 & git")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	dshTestGit(t, target, "init", "-q")
	dshTestGit(t, target, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "base")
	alias := filepath.Join(root, "junction")
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "New-Item -ItemType Junction -Path $env:LINK_PATH -Target $env:LINK_TARGET -ErrorAction Stop")
	cmd.Env = append(os.Environ(), "LINK_PATH="+alias, "LINK_TARGET="+target)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	p, err := projectAt(alias)
	if err != nil {
		t.Fatal(err)
	}
	if p.Path != target || p.Common != filepath.Join(target, ".git") {
		t.Fatalf("duplicate identity: %+v", p)
	}
	if err := verifyTree(p, alias); err == nil {
		t.Fatal("accepted a redirected managed tree")
	}
	if f, err := openUsageRoot(alias); err == nil {
		f.Close()
		t.Fatal("followed a junction in usage discovery")
	}
	if temp := os.Getenv("RUNNER_TEMP"); temp != "" && !strings.EqualFold(filepath.VolumeName(temp), filepath.VolumeName(root)) {
		dir, err := os.MkdirTemp(temp, "autodev-")
		if err != nil {
			t.Fatal(err)
		}
		defer os.Remove(dir)
		tree := filepath.Join(dir, "integration")
		if err := addTree(p, newID(), p.Path, tree, "integration", p.Base); err != nil {
			t.Fatal(err)
		}
		dshTestGit(t, p.Path, "worktree", "remove", tree)
	}
}

func TestHistoricalTreeUsage(t *testing.T) {
	const id = "41111111-1111-4111-a111-111111111111"
	root := t.TempDir()
	tree := filepath.Join(root, "trees", "中文 Task")
	if err := os.MkdirAll(tree, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(tree); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path  string
		match bool
	}{
		{tree, true}, {filepath.ToSlash(tree), true}, {strings.ToLower(tree[:1]) + tree[1:], true},
		{`\\?\` + tree, true}, {filepath.Join(root, "trees", "other"), false},
		{tree + `\..\中文 Task`, false},
	} {
		raw := fmt.Sprintf("{\"type\":\"session_meta\",\"payload\":{\"id\":%q,\"cwd\":%q,\"source\":\"exec\"}}\n", id, tc.path)
		thread := usageThread{ID: id, tree: tree}
		thread.scanRollout(strings.NewReader(raw+usageSnapshot(`{"input_tokens":20,"output_tokens":5,"total_tokens":25}`)), "rollout")
		total := thread.Observed.Total
		if (total != nil) != tc.match || total != nil && *total != 25 {
			t.Fatalf("cwd %q: %+v", tc.path, thread)
		}
	}
}

func TestProxyGroupStop(t *testing.T) {
	const role = "AUTODEV_TEST_STOP"
	cmd := exec.Command(os.Args[0], "-test.run=^TestProxyGroupStop$")
	switch os.Getenv(role) {
	case "":
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_CONSOLE, HideWindow: true}
		cmd.Env = append(os.Environ(), role+"=controller")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	case "controller":
		for _, mode := range []string{"cooperate", "ignore"} {
			path := filepath.Join(t.TempDir(), "ready")
			child := exec.Command(os.Args[0], "-test.run=^TestProxyGroupStop$")
			child.Env = append(os.Environ(), role+"="+mode, "AUTODEV_STOP_MARKER="+path)
			if err := startLeased(child, nil, leaseOnly); err != nil {
				t.Fatal(err)
			}
			defer child.Process.Kill()
			var p process
			for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline) && readJSON(path, &p) != nil; {
				time.Sleep(10 * time.Millisecond)
			}
			if !p.alive() {
				t.Fatal("proxy fixture never started")
			}
			if err := p.interrupt(); err != nil {
				t.Fatal(err)
			}
			err := child.Wait()
			if (err == nil) != (mode == "cooperate") {
				t.Fatalf("mode %s: %v", mode, err)
			}
			if _, err := os.Stat(path + ".break"); err != nil {
				t.Fatal(mode, err)
			}
		}
	default:
		events := make(chan os.Signal, 1)
		signal.Notify(events, os.Interrupt)
		path := os.Getenv("AUTODEV_STOP_MARKER")
		p, err := identity(os.Getpid())
		if err != nil {
			t.Fatal(err)
		}
		if err := writeJSON(path, p); err != nil {
			t.Fatal(err)
		}
		select {
		case <-events:
		case <-time.After(10 * time.Second):
			t.Fatal("no directed Ctrl+Break")
		}
		if err := writeJSON(path+".break", true); err != nil {
			t.Fatal(err)
		}
		if os.Getenv(role) == "ignore" {
			time.Sleep(15 * time.Second)
		}
	}
}

func TestWindowsReceiverJob(t *testing.T) {
	for _, allowed := range []bool{true, false} {
		t.Run(fmt.Sprintf("breakaway=%t", allowed), func(t *testing.T) {
			testReceiverLifetime(t, allowed, func(cmd *exec.Cmd) {
				job, err := windows.CreateJobObject(nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer windows.CloseHandle(job)
				var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
				limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
				if allowed {
					limits.BasicLimitInformation.LimitFlags |= windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
				}
				if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
					uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
					t.Fatal(err)
				}
				// Assign the receiver at creation, before it can start a Runner.
				// Close the SSH-like job on return without waiting for descendants.
				m, err := createInJob(cmd, job)
				if err != nil {
					t.Fatal(err)
				}
				defer windows.CloseHandle(m.child)
				if state, err := windows.WaitForSingleObject(m.child, 30000); err != nil || state != windows.WAIT_OBJECT_0 {
					t.Fatalf("receiver wait: %d %v", state, err)
				}
				var code uint32
				if err := windows.GetExitCodeProcess(m.child, &code); err != nil || code != 0 {
					t.Fatalf("receiver exit: %d %v", code, err)
				}
				if err := <-m.input; err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}
