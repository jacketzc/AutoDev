package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		switch key {
		case "GIT_DIR", "GIT_COMMON_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE",
			"GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_QUARANTINE_PATH",
			"GIT_NAMESPACE", "GIT_PREFIX":
		default:
			cmd.Env = append(cmd.Env, item)
		}
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSuffix(string(out), "\n"), nil
}

func projectAt(dir string) (Project, error) {
	root, err := git(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return Project{}, err
	}
	root, err = canonical(root)
	if err != nil {
		return Project{}, err
	}
	common, err := git(root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return Project{}, err
	}
	common, err = canonical(common)
	if err != nil {
		return Project{}, err
	}
	base, err := git(root, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return Project{}, errors.New("project has no HEAD commit; create an initial commit before starting AutoDev")
	}
	branch, _ := git(root, "symbolic-ref", "--quiet", "--short", "HEAD")
	return Project{Path: root, Common: common, Branch: branch, Base: base}, nil
}

func head(tree string) (string, error) { return git(tree, "rev-parse", "--verify", "HEAD^{commit}") }
func commit(tree, revision string) (string, error) {
	return git(tree, "rev-parse", "--verify", "--end-of-options", revision+"^{commit}")
}
func dirty(tree string) (bool, error) {
	result, err := git(tree, "status", "--porcelain=v1", "--untracked-files=all")
	return result != "", err
}

func cleanTree(tree string) error {
	changed, err := dirty(tree)
	if err != nil {
		return err
	}
	if changed {
		return fmt.Errorf("%s has uncommitted or untracked changes", tree)
	}
	return idleGit(tree)
}

func idleGit(tree string) error {
	for _, operation := range []string{"CHERRY_PICK_HEAD", "MERGE_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply", "sequencer"} {
		path, err := git(tree, "rev-parse", "--path-format=absolute", "--git-path", operation)
		if err != nil {
			return err
		}
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return errors.New("Git operation in progress; resolve it explicitly")
		}
	}
	return nil
}

func ancestor(tree, a, b string) bool {
	_, err := git(tree, "merge-base", "--is-ancestor", a, b)
	return err == nil
}

func verifyTree(project Project, tree string) error {
	actual, err := projectAt(tree)
	if err != nil {
		return err
	}
	if actual.Path != tree || actual.Common != project.Common {
		return errors.New("worktree ownership could not be verified")
	}
	return nil
}

func addTree(project Project, session, source, tree, name, base string) error {
	branch := "autodev/" + session + "/" + name
	if _, err := git(source, "worktree", "add", "-b", branch, tree, base); err != nil {
		return err
	}
	return verifyTree(project, tree)
}

func retain(tree, session, run, revision string) error {
	_, err := git(tree, "update-ref", "refs/autodev/"+session+"/"+run, revision)
	return err
}

func integrations(dir string) []Note {
	entries, _ := os.ReadDir(filepath.Join(dir, "notes"))
	var result []Note
	for _, entry := range entries {
		var n Note
		if readJSON(filepath.Join(dir, "notes", entry.Name()), &n) == nil {
			result = append(result, n)
		}
	}
	return result
}

// Relocation requires the stored integration worktree to be registered in the
// destination repository. A fresh clone with the same remote or HEAD is insufficient.
func relocate(dir string, s Session, path string) error {
	project, err := projectAt(path)
	if err != nil {
		return err
	}
	if project.Common == s.Project.Common && project.Path == s.Project.Path {
		return nil
	}
	if id, ok := s.repoID(project.Common); ok && id != "" {
		return errors.New("destination belongs to an associated repository")
	}
	lease, err := lock(filepath.Join(dir, "proxy.lock"), false)
	if err != nil {
		return fmt.Errorf("Proxy must be inactive: %w", err)
	}
	defer lease.Close()
	trees := []string{integration(dir)}
	for _, task := range subdirs(filepath.Join(dir, "trees")) {
		repo, err := taskRepo(dir, task)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if repo == "" {
			trees = append(trees, workerTree(dir, task))
		}
	}
	for _, tree := range trees {
		guard, err := treeLock(tree)
		if err != nil {
			return err
		}
		defer guard.Close()
	}
	for _, id := range subdirs(filepath.Join(dir, "runs")) {
		r, err := loadRun(dir, id)
		if err != nil {
			return err
		}
		if r.Repo != "" {
			continue
		}
		status, err := runStatus(dir, r)
		if err != nil {
			return err
		}
		if active(status) {
			return errors.New("stop active instances before relocating their repository")
		}
	}
	list, err := git(project.Path, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return err
	}
	found := false
	for _, line := range strings.Split(list, "\x00") {
		if line == "worktree "+integration(dir) {
			found = true
			break
		}
	}
	if !found {
		return errors.New("destination is missing this session's registered integration worktree")
	}
	if _, err := git(project.Path, append([]string{"worktree", "repair"}, trees...)...); err != nil {
		return err
	}
	for _, tree := range trees {
		if err := verifyTree(project, tree); err != nil {
			return err
		}
	}
	return withState(dir, func() error {
		current, err := loadSession(dir)
		if err != nil {
			return err
		}
		current.Project.Path = project.Path
		current.Project.Common = project.Common
		return saveSession(dir, current)
	})
}
