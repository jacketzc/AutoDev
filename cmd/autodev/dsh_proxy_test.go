//go:build linux

package main

import (
	"os"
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
