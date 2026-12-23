package main

import (
	"os"
	"os/exec"
	"testing"
)

// Optional offline protocol probe. Use a fresh home and a real Git worktree.
// Never start a model turn or read a developer's saved credentials.
func TestOfficialCodex(t *testing.T) {
	path := os.Getenv("AUTODEV_TEST_CODEX")
	if path == "" {
		t.Skip("official CLI not requested")
	}
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("CODEX_API_KEY", "")
	dir := t.TempDir()
	dshTestGit(t, dir, "init", "-b", "main")
	dshTestGit(t, dir, "-c", "user.name=test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-m", "base")
	out, err := exec.Command(path, "--version").CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	t.Log(string(out))
	id, err := openProxyThread(path, dir, newID(), nil, "No model turn.")
	if err != nil || !threadID.MatchString(id) {
		t.Fatal("app-server thread", err)
	}
}

func TestReceiverShortRequest(t *testing.T) {
	testReceiverLifetime(t, true, func(cmd *exec.Cmd) {
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
	})
}
