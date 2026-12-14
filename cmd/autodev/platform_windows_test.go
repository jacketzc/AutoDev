package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

func TestWindowsLease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	lease, err := lock(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLeaseChild$")
	if err := startLeased(cmd, []*os.File{lease}, false); err != nil {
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
		m, err := startManaged(child("candidate"), nil, process{})
		if err != nil {
			t.Fatal(err)
		}
		defer m.close()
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
		if err := cmd.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		cmd.Wait()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && p.alive(); {
			time.Sleep(50 * time.Millisecond)
		}
		if p.alive() {
			t.Fatal("grandchild survived runner crash")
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
	id, err := openProxyThread(exe, t.TempDir(), newID(), nil, "No model turn.")
	if err != nil || !threadID.MatchString(id) {
		t.Fatal("app-server thread", id, err)
	}
}
