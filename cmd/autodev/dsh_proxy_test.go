//go:build linux

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
	_, err = prepareDSHProxy(dir, tree, filepath.Base(dir), "", "generation", "", executable, executable, dir, "", dshRoute{}, dshScope{})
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
		os.Getenv("AUTODEV_TEST_DSH_PROXY_EXECUTABLE"), os.Getenv("AUTODEV_TEST_DSH_PROXY_MODULES"), os.Getenv("AUTODEV_TEST_DSH_PROXY_CREDENTIALS"), dshRoute{}, dshScope{})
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

func TestDSHScopeFlags(t *testing.T) {
	t.Setenv("AUTODEV_NATIVE_AUTO_REVIEW", "")
	project := Project{Common: "/repo/.git"}
	parse := func(args ...string) (dshScope, error) {
		var scope dshScope
		f := flags("test")
		scope.flags(f)
		err := f.Parse(args)
		if err == nil {
			err = scope.validate(dshAgent, project)
		}
		return scope, err
	}
	for _, args := range [][]string{
		{"--unattended-task", "../other"},
		{"--unattended-task", "integration"},
		{"--unattended-preview", `["go","test"]`},
		{"--unattended-task", "one", "--unattended-preview", "go test"},
		{"--unattended-task", "one", "--unattended-preview", `[]`},
		{"--unattended-task", "one", "--unattended-preview", `["tool",null]`},
		{"--unattended-task", "one", "--unattended-preview", `["tool","\ud800"]`},
		{"--unattended-task", "one", "--unattended-preview", "[\"tool\",\"\xff\"]"},
		{"--unattended-task", "one", "--unattended-preview", `["tool","\u0000"]`},
	} {
		if _, err := parse(args...); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
	valid, err := parse("--unattended-task", "one", "--unattended-preview", `["tool","","\ud83d\ude00"]`)
	if err != nil || len(valid.Previews) != 1 || !slices.Equal(valid.Previews[0], []string{"tool", "", "😀"}) {
		t.Fatalf("preview arguments changed: %+v, err = %v", valid, err)
	}
	scope, err := parse("--unattended-task", "one", "--unattended-task=two", "--unattended-preview", `["go","test"]`)
	if err != nil || len(scope.Tasks) != 2 || len(scope.Previews) != 1 {
		t.Fatalf("scope = %+v, err = %v", scope, err)
	}
	if scope.validate(codexAgent, project) == nil || scope.validate(dshAgent, Project{}) == nil {
		t.Fatal("scope must require DeepSeek and a primary repository")
	}
	t.Setenv("AUTODEV_NATIVE_AUTO_REVIEW", "1")
	if err := scope.validate(dshAgent, project); err == nil || !strings.Contains(err.Error(), "--unattended-task") {
		t.Fatalf("expected actionable Codex-only error, got %v", err)
	}
}

func TestDSHScopeResolution(t *testing.T) {
	dir := t.TempDir()
	tree := integration(dir)
	for _, path := range []string{tree, filepath.Join(dir, "tasks"), filepath.Join(dir, "notes")} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	dshTestGit(t, tree, "init", "-q")
	commit := func() string {
		dshTestGit(t, tree, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "test")
		return dshTestGit(t, tree, "rev-parse", "HEAD")
	}
	head := commit()
	scope := dshScope{Tasks: []string{"demo", "otherRepo"}, Previews: [][]string{{"go", "test", "./..."}}}
	for _, r := range []Run{
		{ID: "worker", Task: "demo", Role: "worker"},
		{ID: "review", Task: "demo", Role: "reviewer", From: "worker"},
		{ID: "outside", Task: "other", Role: "worker"},
		{ID: "foreign", Task: "otherRepo", Role: "worker", Repo: "elsewhere"},
	} {
		if err := os.MkdirAll(runDir(dir, r.ID), 0700); err != nil {
			t.Fatal(err)
		}
		if err := writeJSON(filepath.Join(runDir(dir, r.ID), "run.json"), r); err != nil {
			t.Fatal(err)
		}
		if err := writeJSON(taskPath(dir, r.Task), Task{ID: r.Task, Repo: r.Repo}); err != nil {
			t.Fatal(err)
		}
	}
	preview := "preview start --source -- go test ./..."
	check := func(command, task string) {
		t.Helper()
		args := strings.Fields(command)
		op := scope.resolve(dir, args)
		if op.task != task || op.agent != nil && op.agent.repo != "primary" {
			t.Fatalf("%s resolved to %+v, expected task %q", command, op, task)
		}
		if (dshScope{}).resolve(dir, args).task != "" {
			t.Fatalf("default granted %s", command)
		}
	}
	for _, command := range []string{
		"agent start worker --task demo --prompt work",
		"agent start reviewer --for worker --prompt review",
		"agent resume worker --fix --prompt repair",
		"agent resume review --for worker --prompt recheck",
		"agent capture worker --commit-message message -- demo.txt",
		"git integrate --from worker --review review",
		"git integrate --from worker --reason evidence",
	} {
		check(command, "demo")
	}
	for _, command := range []string{
		"agent start worker --task demo --repo elsewhere --prompt work",
		"agent start worker --task demo --task other --prompt work",
		"agent start worker --task otherRepo --prompt work",
		"agent start reviewer --for foreign --prompt review",
		"agent resume review --for outside --prompt recheck",
		"agent capture foreign", "agent capture worker --proxy-repair",
		"git integrate --from outside --reason evidence",
		"git integrate --from worker --review foreign",
		"git integrate --from worker --reason evidence --from outside",
		"session record --kind acceptance", "repo add other", "clean --apply", "forceclean", preview,
	} {
		check(command, "")
	}
	if err := note(dir, Note{Kind: "integrated", Task: "demo", Run: "worker", Commit: head}); err != nil {
		t.Fatal(err)
	}
	check(preview, "demo")
	check(preview+" extra", "")
	check("preview start --repo elsewhere --source -- go test ./...", "")
	check("preview start --source -- sh -c anything", "")
	commit()
	check(preview, "")
}
