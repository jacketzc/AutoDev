package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

func repoTree(dir, repo string) string {
	if repo == "" {
		return integration(dir)
	}
	return filepath.Join(dir, "repos", repo)
}

func (s Session) repository(repo string) (Project, error) {
	if repo == "" {
		if s.Project.Common == "" {
			return Project{}, errors.New("session has no primary repository; use repo add PATH and specify --repo ID_OR_PATH")
		}
		return s.Project, nil
	}
	p, ok := s.Repos[repo]
	if !ok || repo != hashKey(p.Common) || p.Common == s.Project.Common {
		return Project{}, fmt.Errorf("unknown session repository %q", repo)
	}
	return p, nil
}

func (s Session) repoID(common string) (string, bool) {
	if common == "" {
		return "", false
	}
	if common == s.Project.Common {
		return "", true
	}
	id := hashKey(common)
	p, ok := s.Repos[id]
	return id, ok && p.Common == common
}

func (s Session) selectRepo(value string) (string, error) {
	if value == "" && len(s.Repos) != 0 {
		if s.Project.Common == "" {
			return "", errors.New("specify --repo ID_OR_PATH (use repo list)")
		}
		return "", errors.New("specify --repo ID_OR_PATH in a multi-repository session (use repo list)")
	}
	if value == "" || value == "primary" {
		_, err := s.repository("")
		return "", err
	}
	if _, ok := s.Repos[value]; ok {
		_, err := s.repository(value)
		return value, err
	}
	p, err := projectAt(value)
	if err != nil {
		return "", err
	}
	if id, ok := s.repoID(p.Common); ok {
		return id, nil
	}
	return "", fmt.Errorf("repository %q is not associated with this session", value)
}

func taskRepo(dir, task string) (string, error) {
	if !identifier.MatchString(task) {
		return "", errors.New("invalid task ID")
	}
	var t Task
	err := readJSON(taskPath(dir, task), &t)
	if err == nil && t.ID != task {
		return "", errors.New("task identity does not match its record")
	}
	return t.Repo, err
}

var errIncompleteCheckout = errors.New("associated integration checkout is incomplete; retry repo add")

func verifyIntegration(dir string, s Session, id string) error {
	project, err := s.repository(id)
	if err != nil {
		return err
	}
	tree := repoTree(dir, id)
	if err := verifyTree(project, tree); err != nil {
		return err
	}
	if id != "" {
		branch, err := git(tree, "symbolic-ref", "--quiet", "HEAD")
		if err != nil || branch != "refs/heads/"+integrationBranch(s) {
			return errors.New("associated integration worktree is not on its managed branch")
		}
		index, err := git(tree, "rev-parse", "--path-format=absolute", "--git-path", "index")
		if err != nil {
			return err
		}
		if _, err := os.Stat(index); errors.Is(err, os.ErrNotExist) {
			return errIncompleteCheckout
		} else if err != nil {
			return err
		}
	}
	return nil
}

func integrationBranch(s Session) string { return "autodev/" + s.ID + "/integration" }

func verifyRunTree(dir string, s Session, r Run) error {
	p, err := s.repository(r.Repo)
	if err != nil {
		return err
	}
	if r.Role == "desktop" && r.From != "" {
		proxy, err := loadRun(dir, r.From)
		if err != nil || s.Delegation == "" || proxy.Role != "proxy" || proxy.Mode != "verify" || proxy.Base != r.Base || proxy.Tree != r.Tree {
			return errors.New("desktop candidate ownership changed")
		}
		return verifyRunTree(dir, s, proxy)
	}
	if r.Mode == "verify" && (r.Role == "proxy" || r.Role == "verify") && r.Tree == verifyPath(dir, r.ID) {
		return verifyTree(p, r.Tree)
	}
	workerTreeRun := r.Role == "worker" || r.Role == "reviewer" && r.From != ""
	if workerTreeRun || r.Role == "reviewer" && r.Task != "" {
		repo, err := taskRepo(dir, r.Task)
		if err != nil && (workerTreeRun || !errors.Is(err, os.ErrNotExist)) {
			return err
		}
		if err == nil && repo != r.Repo {
			return errors.New("execution and task belong to different repositories")
		}
	}
	if workerTreeRun {
		if r.Tree != workerTree(dir, r.Task) {
			return errors.New("execution worktree does not match its task")
		}
		return verifyTree(p, r.Tree)
	}
	if r.Tree != repoTree(dir, r.Repo) {
		return errors.New("execution worktree does not match its repository")
	}
	return verifyIntegration(dir, s, r.Repo)
}

type repoInfo struct {
	ID, Integration, Head string
	Project               Project
	Issue                 string `json:",omitempty"`
}

func repositoryInfo(dir string, s Session, id string) repoInfo {
	tree := repoTree(dir, id)
	info := repoInfo{ID: id, Integration: tree}
	info.Project, _ = s.repository(id)
	if id == "" {
		info.ID = "primary"
	}
	err := verifyIntegration(dir, s, id)
	if err == nil {
		info.Head, err = head(tree)
	}
	if err != nil {
		info.Issue = err.Error()
	}
	return info
}

func repositories(dir string, s Session) []repoInfo {
	ids := make([]string, 0, len(s.Repos))
	for id := range s.Repos {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]repoInfo, 0, len(ids)+1)
	if s.Project.Common != "" {
		out = append(out, repositoryInfo(dir, s, ""))
	}
	for _, id := range ids {
		out = append(out, repositoryInfo(dir, s, id))
	}
	return out
}

func repoCommand(dir string, s Session, args []string) error {
	if len(args) == 1 && args[0] == "list" {
		return emit(repositories(dir, s))
	}
	if len(args) != 2 || args[0] != "add" {
		return errors.New("usage: autodev repo add PATH | autodev repo list")
	}
	return withState(dir, func() error {
		input, err := projectAt(args[1])
		if err != nil {
			return err
		}
		s, err := loadSession(dir)
		if err != nil {
			return err
		}
		id, exists := s.repoID(input.Common)
		if !exists {
			if s.Agent == dshAgent {
				if err := protectDSHState(dir, input.Common); err != nil {
					return err
				}
				if dshProxyContains(dir, input.Common) || dshProxyContains(input.Common, dir) {
					return errors.New("DeepSeek repository metadata must be separate from managed session state")
				}
			}
			if s.Repos == nil {
				s.Repos = make(map[string]Project)
			}
			s.Repos[id] = input
			if s.Version < 3 {
				s.Version = 3
			}
		}
		if id != "" && (!exists || verifyIntegration(dir, s, id) != nil) {
			// Persist the chosen baseline before Git writes. A retry uses the
			// same baseline even if the source was switched in the meantime.
			if err := saveSession(dir, s); err != nil {
				return err
			}
			if err := ensureRepoTree(dir, s, id, input.Path); err != nil {
				return err
			}
		}
		info := repositoryInfo(dir, s, id)
		if info.Issue != "" {
			return errors.New(info.Issue)
		}
		return emit(info)
	})
}

func ensureRepoTree(dir string, s Session, id, source string) error {
	p, err := s.repository(id)
	if err != nil {
		return err
	}
	tree := repoTree(dir, id)
	if err := verifyIntegration(dir, s, id); err == nil {
		return nil
	} else if errors.Is(err, errIncompleteCheckout) {
		guard, err := treeLock(tree)
		if err != nil {
			return err
		}
		defer guard.Close()
		current, err := head(tree)
		if err != nil {
			return err
		}
		if current != p.Base {
			return errors.New("incomplete integration checkout differs from the saved baseline")
		}
		// Re-check out the current branch, protecting ignored files as well.
		if _, err := git(tree, "checkout", "--no-overwrite-ignore", integrationBranch(s)); err != nil {
			return err
		}
		return verifyIntegration(dir, s, id)
	} else if stat, statErr := os.Lstat(tree); !errors.Is(statErr, os.ErrNotExist) {
		if statErr != nil || !stat.IsDir() {
			return err
		}
		entries, readErr := os.ReadDir(tree)
		if readErr != nil || len(entries) != 0 {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(tree), 0700); err != nil {
		return err
	}
	branch := integrationBranch(s)
	args := []string{"worktree", "add", "-b", branch, tree, p.Base}
	if saved, err := commit(source, "refs/heads/"+branch); err == nil {
		if saved != p.Base {
			return errors.New("managed integration branch differs from the saved baseline")
		}
		args = []string{"worktree", "add", tree, branch}
		list, err := git(source, "worktree", "list", "--porcelain", "-z")
		if err != nil {
			return err
		}
		for _, entry := range strings.Split(list, "\x00\x00") {
			fields := strings.Split(entry, "\x00")
			if !slices.Contains(fields, "branch refs/heads/"+branch) {
				continue
			}
			if fields[0] != "worktree "+filepath.ToSlash(tree) {
				return errors.New("managed integration branch is checked out in a different worktree")
			}
			// Git may have registered the exact path before an interruption.
			// Allow Git to replace that registration while honoring its lock.
			args = []string{"worktree", "add", "--force", tree, branch}
		}
	}
	if _, err := git(source, args...); err != nil {
		return err
	}
	return verifyIntegration(dir, s, id)
}
