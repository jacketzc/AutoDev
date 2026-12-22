package main

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBundleRoundTrip(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	gitTest := func(dir string, args ...string) string { return dshTestGit(t, dir, args...) }
	change := func(dir string) string {
		gitTest(dir, "-c", "user.name=test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-m", "change")
		return gitTest(dir, "rev-parse", "HEAD")
	}
	gitTest(a, "init", "-b", "main")
	base := change(a)
	gitTest(b, "init", "-b", "main")
	gitTest(b, "fetch", a, "main")
	gitTest(b, "checkout", "-B", "main", base)
	sync := func(from, to, common string) string {
		target := change(from)
		old := gitTest(to, "rev-parse", "HEAD")
		got, err := commonCommit(to, target+" "+common)
		if err != nil || got != common {
			t.Fatal(got, err)
		}
		file := filepath.Join(t.TempDir(), "transfer.bundle")
		if err := makeBundle(from, "task", got, target, file); err != nil {
			t.Fatal(err)
		}
		if err := importBundle(to, "other", got, target, file); err == nil || exactCommit(to, target) {
			t.Fatal("wrong task ref accepted")
		}
		if err := importBundle(to, "task", got, target, file); err != nil {
			t.Fatal(err)
		}
		if !exactCommit(to, target) || gitTest(to, "rev-parse", "HEAD") != old {
			t.Fatal("wrong target or user branch changed")
		}
		return target
	}
	target := sync(a, b, base)
	gitTest(b, "checkout", "--detach", target)
	sync(b, a, target)
}

func TestTransferBounds(t *testing.T) {
	for _, name := range []string{"../file", "..", "/abs", "x/y", "x\\y", "C:stream", "file."} {
		if validMaterial(name) {
			t.Fatalf("accepted %q", name)
		}
	}
	if !validMaterial("需求 1.md") {
		t.Fatal("ordinary attachment rejected")
	}
	for _, m := range []material{{Name: "bad", Size: materialLimit + 1}, {Name: "bad", Size: -1}, {Name: "bad", Size: 1, Digest: "wrong"}} {
		if _, err := readMaterials(strings.NewReader("x"), []material{m}); err == nil {
			t.Fatal(m)
		}
	}
	line := bufio.NewReaderSize(strings.NewReader(strings.Repeat("x", remoteLimit+1)), remoteLimit+2)
	if _, err := controlLine(line); err == nil {
		t.Fatal("oversized JSON")
	}
	for _, size := range []int64{0, 5, bundleLimit + 1} {
		if err := copyPayload(bufio.NewReader(strings.NewReader("x")), filepath.Join(t.TempDir(), "test"), size); err == nil {
			t.Fatal(size)
		}
	}
}

func TestExternalDependencies(t *testing.T) {
	tree := t.TempDir()
	run := func(args ...string) string { return dshTestGit(t, tree, args...) }
	run("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(tree, "data"), []byte("version https://git-lfs.github.com/spec/v1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	run("add", "data")
	change := func() string {
		run("-c", "user.name=test", "-c", "user.email=test@example.invalid", "commit", "-m", "test")
		return run("rev-parse", "HEAD")
	}
	pointer := change()
	if err := checkDependencies(tree, pointer); err == nil || !strings.Contains(err.Error(), "LFS") {
		t.Fatal(err)
	}
	run("update-index", "--add", "--cacheinfo", "160000,"+pointer+",dep")
	if err := checkDependencies(tree, change()); err == nil || !strings.Contains(err.Error(), "submodule") {
		t.Fatal(err)
	}
	if got, err := commonCommit(tree, strings.Repeat("f", 40)); err != nil || got != "" {
		t.Fatal(got, err)
	}
}
