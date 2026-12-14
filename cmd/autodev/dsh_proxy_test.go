//go:build linux

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDSHProxyRejectsControlInNativeTemporaryStorage(t *testing.T) {
	dir := t.TempDir()
	tree := filepath.Join(dir, "integration")
	if err := os.Mkdir(tree, 0700); err != nil {
		t.Fatal(err)
	}
	if !dshProxyContains("/tmp", dir) {
		t.Skip("test temporary directory is outside /tmp")
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	_, err = prepareDSHProxy(dir, tree, filepath.Base(dir), "", "generation", "", executable, executable, dir, "", dshRoute{})
	if err == nil || !strings.Contains(err.Error(), "native sandbox writable root") {
		t.Fatalf("expected native temporary storage to be rejected, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "dsh-proxy")); !os.IsNotExist(err) {
		t.Fatalf("control directory was created before the path was validated: %v", err)
	}
}

// TestDSHProxyNativeHarness is the entry point for the opt-in controlling PTY
// test. It exercises the production launch, with a disposable CLI receipt
// fixture supplied by the driver in place of the Go dispatcher's real binary.
func TestDSHProxyNativeHarness(t *testing.T) {
	dir := os.Getenv("AUTODEV_TEST_DSH_PROXY_DIR")
	if dir == "" {
		t.Skip("requires a disposable DSH native PTY fixture")
	}
	cmd, err := prepareDSHProxy(dir, filepath.Join(dir, "integration"), filepath.Base(dir),
		os.Getenv("AUTODEV_TEST_DSH_PROXY_EXPECTED"), os.Getenv("AUTODEV_TEST_DSH_PROXY_GENERATION"),
		"The synthetic AutoDev role marker is PROXY_NATIVE_9361.", filepath.Join(dir, "receipt"),
		os.Getenv("AUTODEV_TEST_DSH_PROXY_EXECUTABLE"), os.Getenv("AUTODEV_TEST_DSH_PROXY_MODULES"), os.Getenv("AUTODEV_TEST_DSH_PROXY_CREDENTIALS"), dshRoute{})
	if err != nil {
		t.Fatal(err)
	}
	if patch := os.Getenv("AUTODEV_TEST_DSH_PROXY_PATCH"); patch != "" {
		cmd.Args = append(cmd.Args, "--patch", patch)
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
}

func TestDSHApprovalPolicy(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js needed for the DSH plugin test")
	}
	out, err := exec.Command(node, "dsh_proxy/policy_test.mjs", t.TempDir()).CombinedOutput()
	if err != nil {
		t.Fatalf("DSH policy: %v\n%s", err, out)
	}
}

func TestDSHUnattendedHumanRecords(t *testing.T) {
	for _, kind := range []string{"acceptance", "delivery"} {
		// Check the parsed kind, including repeated flags and alternate spellings.
		args := []string{"session", "record", "--kind", "requirement", "-kind=" + kind, "--text", "probe", "--commit", "HEAD"}
		err := managedCommand(t.TempDir(), Session{Agent: dshAgent}, args, true)
		if err == nil || !strings.Contains(err.Error(), "/permission workspace-write") {
			t.Fatalf("unattended %s: %v", kind, err)
		}
	}
}

func TestDSHDoesNotUseCodexAutoReview(t *testing.T) {
	t.Setenv("AUTODEV_NATIVE_AUTO_REVIEW", "")
	for _, args := range [][]string{
		{"--agent", "deepseek", "--approve-for-me"},
		{"--approve-for-me", "--agent", "deepseek"},
	} {
		if err := dispatch(args); err != errDSHAutoReview {
			t.Fatalf("%v: got %v", args, err)
		}
	}
}
