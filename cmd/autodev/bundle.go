package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

const bundleLimit = 256 << 20

func exactCommit(tree, oid string) bool {
	if !fullCommit.MatchString(oid) {
		return false
	}
	got, err := commit(tree, oid)
	return err == nil && got == oid
}

// Only disclose which of the offered ancestors exists, never the receiver's refs.
func commonCommit(tree, offers string) (string, error) {
	ids := strings.Fields(offers)
	if len(ids) == 0 || len(ids) > 4096 {
		return "", errors.New("invalid ancestor list")
	}
	for _, id := range ids {
		if !fullCommit.MatchString(id) {
			return "", errors.New("invalid ancestor")
		}
	}
	cmd := gitCommand(tree, "--no-replace-objects", "cat-file", "--batch-check=%(objectname) %(objecttype)")
	cmd.Env = append(cmd.Env, "GIT_NO_LAZY_FETCH=1")
	cmd.Stdin = strings.NewReader(strings.Join(ids, "\n") + "\n")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	for i, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if i < len(ids) && line == ids[i]+" commit" {
			return ids[i], nil
		}
	}
	return "", nil
}

func bundleRef(key, target string) string { return "refs/autodev/transfer/" + hashKey(key+" "+target) }

func makeBundle(tree, key, base, target, path string) error {
	if !exactCommit(tree, base) || !exactCommit(tree, target) || base == target || !ancestor(tree, base, target) {
		return errors.New("no confirmed common ancestor")
	}
	ref := bundleRef(key, target)
	// A private, immutable task ref lets Git advertise exactly one named tip.
	if _, err := git(tree, "update-ref", "--no-deref", ref, target); err != nil {
		return err
	}
	if _, err := git(tree, "bundle", "create", path, ref, "^"+base); err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() > bundleLimit {
		return errors.New("bundle missing or over 256 MiB")
	}
	return nil
}

func importBundle(tree, key, base, target, path string) error {
	if !exactCommit(tree, base) || !fullCommit.MatchString(target) || base == target {
		return errors.New("missing bundle prerequisite")
	}
	ref := bundleRef(key, target)
	if _, err := git(tree, "bundle", "verify", path); err != nil {
		return errors.New("bundle verification failed; check common history")
	}
	heads, err := git(tree, "bundle", "list-heads", path)
	if err != nil || heads != target+" "+ref {
		return errors.New("unexpected bundle target or ref")
	}
	// unbundle installs objects only. Do not run fetch, update FETCH_HEAD or follow tags.
	if _, err := git(tree, "bundle", "unbundle", path); err != nil {
		return errors.New("incomplete or invalid bundle")
	}
	if !exactCommit(tree, target) || !ancestor(tree, base, target) {
		return errors.New("bundle target is not a descendant of the confirmed commit")
	}
	_, err = git(tree, "update-ref", "--no-deref", ref, target)
	return err
}

func checkDependencies(tree, target string) error {
	list, err := git(tree, "ls-tree", "-r", "-z", target)
	if err != nil {
		return err
	}
	for _, line := range strings.Split(list, "\x00") {
		if strings.HasPrefix(line, "160000 ") {
			return errors.New("submodule dependency: Git bundles do not transfer submodule repositories")
		}
	}
	cmd := gitCommand(tree, "grep", "-I", "-q", "-e", "^version https://git-lfs.github.com/spec/v1$", target, "--")
	if err := cmd.Run(); err == nil {
		return errors.New("Git LFS object required: bundle contains only pointers")
	} else {
		var status *exec.ExitError
		if !errors.As(err, &status) || status.ExitCode() != 1 {
			return fmt.Errorf("cannot inspect LFS dependencies: %w", err)
		}
	}
	return nil
}
