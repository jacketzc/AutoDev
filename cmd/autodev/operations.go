package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"time"
)

type integrationSource struct{ Task, ID, Repo, Base, Target, Diff string }

func integrateCommand(dir string, s Session, args []string) error {
	if len(args) > 0 && args[0] == "verify" {
		return localCheck(dir, s, args[1:])
	}
	if len(args) < 1 || args[0] != "integrate" {
		return errors.New("see autodev tools")
	}
	f := flags("integrate")
	from := f.String("from", "", "")
	remote := f.String("remote", "", "")
	review := f.String("review", "", "")
	reason := f.String("reason", "", "")
	resolved := f.String("resolved", "", "")
	retry := f.Bool("retry", false, "")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if err := exactly(f.Args(), 0); err != nil {
		return err
	}
	if *retry && *resolved != "" {
		return errors.New("choose --resolved or --retry")
	}
	if (*from == "") == (*remote == "") {
		return errors.New("choose --from WORKER_RUN or --remote ID")
	}
	var r integrationSource
	if *remote != "" {
		if s.Intent != "" || s.Agent != codexAgent || s.Delegation != "" || !identifier.MatchString(*remote) || !filepath.IsLocal(*remote) || *reason != "" || *review != "" && *resolved == "" {
			return errors.New("invalid remote integration or review options")
		}
		root := filepath.Join(dir, "delegations", *remote)
		guard, err := lock(filepath.Join(root, "lock"), false)
		if err != nil {
			return err
		}
		defer guard.Close()
		var d delegation
		if err := readJSON(filepath.Join(root, "state.json"), &d); err != nil {
			return err
		}
		if d.Task.ID != *remote || d.Pending != nil || d.Connection != "online" || validateProduct(d.development(), d.Last) != nil {
			return errors.New("collect the completed delegation first")
		}
		var product remoteResponse
		if readJSON(filepath.Join(root, "product-"+d.Last.Run+".json"), &product) != nil || !sameExecution(product, d.Last) {
			return errors.New("missing or changed collection evidence")
		}
		if d.Last.Intent == "pause" {
			// Recheck the receiver worktree and review after the controller resumes.
			current, err := exchange(d.Host, remoteRequest{Action: "status", ID: *remote, Key: d.Task.Key})
			if err != nil {
				return err
			}
			if current.Intent != "pause" || !sameExecution(d.Last, current) {
				return errors.New("paused remote result changed; inspect remote status")
			}
		}
		if err := checkProduct(s.Project.Path, d.development(), product); err != nil {
			return err
		}
		r = integrationSource{Task: "remote:" + *remote + ":" + product.Base, ID: "remote-" + hashKey(d.Task.Key+product.Run), Base: product.Base, Target: product.Head, Diff: product.Review.Delta}
	} else {
		if *review == "" && strings.TrimSpace(*reason) == "" {
			return errors.New("identify the relevant review or give the evidence for an explicit low-risk decision")
		}
		workerRun, err := selectedRun(dir, *from, []string{"worker"})
		if err != nil {
			return err
		}
		worker, err := treeLock(workerRun.Tree)
		if err != nil {
			return fmt.Errorf("worker worktree: %w", err)
		}
		defer worker.Close()
		var task Task
		if err := readJSON(taskPath(dir, workerRun.Task), &task); err != nil {
			return err
		}
		if _, pending, err := pendingProxyRound(dir, task); err != nil {
			return err
		} else if pending {
			return errors.New("capture the pending Proxy repair before integration")
		}
		state, err := runStatus(dir, workerRun)
		if err != nil {
			return err
		}
		target, err := workerResult(dir, s, workerRun, state)
		if err != nil {
			return err
		}
		if err := reviewDecision(dir, s.Agent, workerRun, target, *review, *reason); err != nil {
			return err
		}

		r = integrationSource{Task: workerRun.Task, ID: workerRun.ID, Repo: workerRun.Repo, Base: workerRun.Base, Target: target}
	}
	target := r.Target
	tree := repoTree(dir, r.Repo)
	integrationGuard, err := treeLock(tree)
	if err != nil {
		return fmt.Errorf("integration worktree: %w", err)
	}
	defer integrationGuard.Close()
	if err := verifyIntegration(dir, s, r.Repo); err != nil {
		return err
	}
	if err := cleanTree(tree); err != nil {
		return err
	}
	old, err := head(tree)
	if err != nil {
		return err
	}
	if !ancestor(tree, r.Base, old) {
		return errors.New("worker baseline is not part of the current integration history")
	}
	var previous Note
	for _, n := range integrations(dir) {
		if n.Kind == "integration_started" && n.Repo == r.Repo && n.Run == r.ID && n.Text == target && n.Time.After(previous.Time) {
			previous = n
		}
		if n.Kind == "integrated" && n.Repo == r.Repo && n.Task == r.Task && ancestor(tree, n.Commit, old) {
			if s.DelegationMode == "develop" && n.Base != "" && n.Base != r.Base {
				continue
			}
			if n.Run == r.ID {
				return emit(map[string]string{"already_integrated": n.Commit})
			}
			return errors.New("this logical task already has an integrated result; start a new increment")
		}
	}
	if err := retain(tree, s.ID, r.ID, target); err != nil {
		return err
	}
	if *resolved != "" {
		revision, err := commit(tree, *resolved)
		if err != nil {
			return err
		}
		if previous.Kind == "" || revision != old || revision == previous.Commit || !ancestor(tree, previous.Commit, revision) {
			return errors.New("resolution must be the checked-out descendant of a recorded integration attempt")
		}
		if *remote != "" {
			rev, err := selectedRun(dir, *review, []string{"reviewer"})
			if err != nil || rev.From != "" || rev.Repo != "" || rev.Base != previous.Commit || rev.Head != revision || !rev.Started.After(previous.Time) {
				return errors.New("supply a fresh standalone --review of the resolved HEAD against " + previous.Commit)
			}
			st, err := runStatus(dir, rev)
			if err != nil || !usableReview(dir, s.Agent, st) || !passing(st.Result.Review.Verdict) {
				return errors.New("resolution review did not pass")
			}
			if err := reviewDecision(dir, s.Agent, rev, revision, *review, ""); err != nil {
				return err
			}
		}
	} else if previous.Kind != "" && (*remote != "" || !ancestor(tree, target, old)) {
		if !*retry || old != previous.Commit {
			return errors.New("prior integration attempt exists; inspect Git and use --resolved at the verified HEAD, or --retry after returning to the previous HEAD")
		}
	}
	if *resolved == "" && !ancestor(tree, target, old) {
		// Without the terminator Git can stat the revision range as a path,
		// exceeding MAX_PATH in a nested Windows receiver worktree.
		merges, err := git(tree, "rev-list", "--merges", r.Base+".."+target, "--")
		if err != nil {
			return err
		}
		if merges != "" {
			return errors.New("worker range contains merge commits; select and integrate the reviewed changes explicitly")
		}
		if err := note(dir, Note{Repo: r.Repo, Kind: "integration_started", Task: r.Task, Run: r.ID, Commit: old, Text: target}); err != nil {
			return err
		}
		if _, err := git(tree, "cherry-pick", "-x", r.Base+".."+target, "--"); err != nil {
			return fmt.Errorf("%w; inspect and resolve the native Git state in %s", err, tree)
		}
	}
	current, err := head(tree)
	if err != nil {
		return err
	}
	if r.Diff != "" && *resolved == "" && current != old {
		if diff, err := delta(tree, old, current); err != nil || diff != r.Diff {
			return errors.New("integrated diff changed; review HEAD against " + old + " and use --resolved with --review")
		}
	}
	if err := note(dir, Note{Repo: r.Repo, Kind: "integrated", Base: r.Base, Review: *review, Task: r.Task, Run: r.ID, Commit: current, Text: target}); err != nil {
		return err
	}
	return emit(map[string]string{"integrated": current, "source": target})
}

func reviewDecision(dir, backend string, worker Run, target, reviewID, reason string) error {
	var blocking []RunStatus
	var latestValid, priorFailure time.Time
	for _, id := range subdirs(filepath.Join(dir, "runs")) {
		r, err := loadRun(dir, id)
		if err != nil {
			continue
		}
		if r.Role != "reviewer" || r.Repo != worker.Repo || r.Task != worker.Task {
			continue
		}
		state, err := runStatus(dir, r)
		if err != nil {
			return err
		}
		if r.Head != target || r.Base != worker.Base {
			if !active(state) && (state.Result != nil && state.Result.Review != nil &&
				(state.Result.Review.Verdict != "PASS" && state.Result.Review.Verdict != "PASS_WITH_NOTES") ||
				!usableReview(dir, backend, state) && reviewEvidenceBlocks(dir, backend, state, nil)) {
				failedAt := r.Started
				if state.Result != nil && state.Result.Finished.After(failedAt) {
					failedAt = state.Result.Finished
				}
				if failedAt.After(priorFailure) {
					priorFailure = failedAt
				}
			}
			continue
		}
		if active(state) {
			return errors.New("review for this revision is still active")
		}
		if !usableReview(dir, backend, state) {
			blocking = append(blocking, state)
			continue
		}
		if r.Started.After(latestValid) {
			latestValid = r.Started
		}
		switch state.Result.Review.Verdict {
		case "PASS", "PASS_WITH_NOTES":
		default:
			blocking = append(blocking, state)
		}
	}
	notes := integrations(dir)
	hasDisposition := func(id string) bool {
		for _, n := range notes {
			if n.Kind == "disposition" && n.Repo == worker.Repo && n.Run == id && n.Commit == target && strings.TrimSpace(n.Text) != "" {
				return true
			}
		}
		return false
	}
	for _, state := range blocking {
		failedAt := state.Started
		if state.Result != nil && state.Result.Finished.After(failedAt) {
			failedAt = state.Result.Finished
		}
		if latestValid.After(failedAt) && reviewRetryable(state) && !reviewEvidenceBlocks(dir, backend, state, nil) {
			continue
		}
		if !hasDisposition(state.ID) {
			return fmt.Errorf("review %s is unresolved; repair or record an evidence-based disposition for %s", state.ID, target)
		}
	}
	if !priorFailure.IsZero() && reviewID == "" {
		return errors.New("a prior candidate failed review; supply a passing independent review of this revision")
	}
	if reviewID != "" {
		r, err := selectedRun(dir, reviewID, []string{"reviewer"})
		if err != nil {
			return err
		}
		if r.Repo != worker.Repo || r.Head != target || r.Base != worker.Base || r.Task != worker.Task {
			return errors.New("review is for a different repository, revision, or task")
		}
		state, err := runStatus(dir, r)
		if err != nil {
			return err
		}
		passed := usableReview(dir, backend, state) &&
			(state.Result.Review.Verdict == "PASS" || state.Result.Review.Verdict == "PASS_WITH_NOTES")
		if !priorFailure.IsZero() && (!passed || !r.Started.After(priorFailure)) {
			return errors.New("a prior candidate failed review; supply a fresh passing independent review of this revision")
		}
		if !passed && !hasDisposition(reviewID) {
			return errors.New("review has no usable passing result or disposition")
		}
	}
	if strings.TrimSpace(reason) != "" {
		return note(dir, Note{Repo: worker.Repo, Kind: "disposition", Task: worker.Task, Run: worker.ID, Commit: target, Text: reason})
	}
	return nil
}

func usableReview(dir, backend string, state RunStatus) bool {
	r := state.Result
	return r != nil && r.Review != nil && !r.ReviewConcern && !r.Dirty && r.Head == state.Head && successfulTurn(*r) &&
		(backend != dshAgent || r.FormatIssue == "" || !reviewEvidenceBlocks(dir, backend, state, r.Review))
}

func reviewRetryable(state RunStatus) bool {
	r := state.Result
	if r == nil {
		return state.Status == "interrupted"
	}
	if r.Review != nil || r.ReviewConcern || r.Dirty || (r.Head != "" || r.Thread != "") && r.Head != state.Head ||
		strings.HasPrefix(r.Issue, "reviewed tree ") {
		return false
	}
	return r.FormatIssue != "" || r.Stopped || r.Error != "" ||
		(r.Head == state.Head && (r.Exit != 0 || r.Turn != "turn.completed" ||
			strings.HasPrefix(r.Issue, "review output unavailable:")))
}

// Recheck native evidence before ignoring a fault. Older results may have
// stopped before persisting findings or a post-repair tree snapshot.
func reviewEvidenceBlocks(dir, backend string, state RunStatus, repaired *Review) bool {
	path := runDir(dir, state.ID)
	stdout := filepath.Join(path, "stdout")
	result := state.Result
	thread := ""
	if result != nil {
		thread = result.Thread
	} else if _, err := os.Stat(filepath.Join(path, "result.json")); !errors.Is(err, os.ErrNotExist) {
		return true
	}
	switch backend {
	case codexAgent:
		concern, err := codexReviewEvidence(path, state.Resume, thread)
		return err != nil || concern
	case dshAgent:
		id, first, anomaly := dshReviewEvidence(stdout, state.Run, repaired != nil)
		if anomaly || thread != "" && id != thread || hasReviewConcern([]byte(first), repaired) {
			return true
		}
		repair := state.Run
		repair.Resume = id
		repairLog := stdout + ".format-repair"
		retryID, final, anomaly := dshReviewEvidence(repairLog, repair, repaired != nil)
		if anomaly || retryID != "" && retryID != id {
			return true
		}
		if repaired != nil {
			parsed, err := parseDSHReview(final)
			return id == "" || retryID == "" || err != nil || !reflect.DeepEqual(parsed, repaired)
		}
		if result == nil || !result.FormatRepairTreeChecked {
			_, err := os.Stat(repairLog)
			if !errors.Is(err, os.ErrNotExist) || result != nil && result.FormatRepairExit != nil {
				return true
			}
		}
		return hasReviewConcern([]byte(final), nil)
	default:
		return true
	}
}

func dshReviewEvidence(path string, r Run, requireFinal bool) (id, final string, anomalous bool) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", "", false
	}
	if err != nil || !info.Mode().IsRegular() {
		return "", "", true
	}
	if info.Size() == 0 {
		return "", "", false
	}
	var last string
	id, final, err = scanDSHExecution(path, r, &last)
	return id, final, id == "" || err != nil && (requireFinal || last == "final")
}

type cleanItem struct{ Path, Task, Outcome, Reason string }

func clean(dir string, s Session, apply, force bool) error {
	if force {
		// Serialize removal with registration of repositories nested in a worker tree.
		return withState(dir, func() error {
			current, err := loadSession(dir)
			if err != nil {
				return err
			}
			return cleanWorkers(dir, current, apply, true)
		})
	}
	return cleanWorkers(dir, s, apply, false)
}

func cleanWorkers(dir string, s Session, apply, force bool) error {
	var notes []Note
	if !force {
		notes = integrations(dir)
	}
	var items []cleanItem
	for _, task := range subdirs(filepath.Join(dir, "trees")) {
		tree := workerTree(dir, task)
		item := cleanItem{Path: tree, Task: task, Outcome: "retained"}
		item.Reason = cleanWorker(dir, s, tree, task, notes, apply, force)
		if item.Reason == "" {
			item.Outcome = "eligible"
			if apply {
				item.Outcome = "removed"
			}
		}
		items = append(items, item)
	}
	if !force && s.Delegation == "" && s.Agent == codexAgent {
		items = append(items, cleanDelegations(dir, s, apply)...)
	}
	return emit(items)
}

func cleanWorker(dir string, s Session, tree, task string, notes []Note, apply, force bool) string {
	guard, err := treeLock(tree)
	if err != nil {
		return "worktree in use or ownership unknown"
	}
	defer guard.Close()
	var record Task
	if err := readJSON(taskPath(dir, task), &record); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err.Error()
	}
	if _, pending, err := pendingProxyRound(dir, record); err != nil {
		return err.Error()
	} else if pending {
		return "Proxy repair in progress; capture it or cancel the reservation before cleanup"
	}
	repo, err := taskRepo(dir, task)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err.Error()
	}
	project, err := s.repository(repo)
	if err != nil {
		return err.Error()
	}
	integratedTree := repoTree(dir, repo)
	if err := verifyIntegration(dir, s, repo); err != nil {
		return err.Error()
	}
	if err := verifyTree(project, tree); err != nil {
		return err.Error()
	}
	prefix := tree + string(filepath.Separator)
	inside := func(path string) bool { return path == tree || strings.HasPrefix(path, prefix) }
	if s.Project.Common == "" && inside(s.StartDir) {
		return "worktree contains the original launch directory"
	}
	if force {
		if err := idleGit(tree); err != nil {
			return err.Error()
		}
		cwd, err := canonical(".")
		if err != nil {
			return err.Error()
		}
		if inside(cwd) {
			return "worktree contains the current directory or original repository"
		}
		var projects []Project
		if s.Project.Common != "" {
			projects = append(projects, s.Project)
		}
		for _, p := range s.Repos {
			projects = append(projects, p)
		}
		for _, p := range projects {
			if inside(p.Path) || inside(p.Common) {
				return "worktree contains the current directory or original repository"
			}
			list, err := git(p.Common, "worktree", "list", "--porcelain", "-z")
			if err != nil {
				return err.Error()
			}
			for _, field := range strings.Split(list, "\x00") {
				if strings.HasPrefix(field, "worktree "+filepath.ToSlash(prefix)) {
					return "worktree contains another registered worktree"
				}
			}
		}
		// Git's forced worktree removal also deletes nested untracked repositories.
		// They can contain user history even when they were only read as references.
		if err := filepath.WalkDir(tree, func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.Name() != ".git" && !(runtime.GOOS == "windows" && strings.EqualFold(entry.Name(), ".git")) {
				return err
			}
			if filepath.Dir(path) != tree {
				return errors.New("worktree contains a nested Git repository")
			}
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}); err != nil {
			return err.Error()
		}
	} else {
		if err := cleanTree(tree); err != nil {
			return err.Error()
		}
		// Ignored files can still be valuable project data or build evidence.
		files, err := git(tree, "ls-files", "--others", "--exclude-standard", "--ignored")
		if err != nil {
			return err.Error()
		}
		if files != "" {
			return "worktree contains ignored files"
		}
	}
	branch, err := git(tree, "symbolic-ref", "--quiet", "HEAD")
	if err != nil || branch != "refs/heads/autodev/"+s.ID+"/"+task {
		return "managed branch is missing or changed"
	}
	if !force {
		revision, err := head(tree)
		if err != nil {
			return err.Error()
		}
		ok := false
		for _, n := range notes {
			if n.Kind == "integrated" && n.Repo == repo && n.Task == task && n.Text == revision &&
				ancestor(integratedTree, n.Commit, "HEAD") {
				ok = true
				break
			}
		}
		if !ok {
			return "current result has no confirmed integration"
		}
	}
	if apply {
		args := []string{"worktree", "remove"}
		if force {
			// A single --force preserves Git's explicit worktree lock.
			args = append(args, "--force")
		}
		if _, err := git(integratedTree, append(args, tree)...); err != nil {
			return err.Error()
		}
	}
	return ""
}

func previews(dir string, s Session, args []string) error {
	if len(args) == 0 {
		return errors.New("see autodev tools")
	}
	switch args[0] {
	case "status":
		return statuses(dir, s.Agent, args[1:], []string{"preview"}, false)
	case "stop":
		return stopSelected(dir, args[1:], []string{"preview"})
	case "start":
		f := flags("preview")
		source := f.Bool("source", false, "")
		artifact := f.Bool("artifact", false, "")
		selector := f.String("repo", "", "")
		if err := f.Parse(args[1:]); err != nil {
			return err
		}
		if *source && *artifact {
			return errors.New("choose source or artifact")
		}
		if len(f.Args()) == 0 {
			return errors.New("provide the normal project command after --")
		}
		repo, err := s.selectRepo(*selector)
		if err != nil {
			return err
		}
		return launchPreview(dir, s, Run{Repo: repo, Args: f.Args(), WorkspaceSource: !*artifact}, false)
	case "restart":
		if err := exactly(args[1:], 1); err != nil {
			return err
		}
		r, err := selectedRun(dir, args[1], []string{"preview"})
		if err != nil {
			return err
		}
		tree := r.Tree
		if err := verifyRunTree(dir, s, r); err != nil {
			return err
		}
		if err := cleanTree(tree); err != nil {
			return err
		}
		current, err := head(tree)
		if err != nil {
			return err
		}
		if r.WorkspaceSource && current != r.Head {
			return errors.New("source revision changed; prepare an explicit new candidate")
		}
		if _, err := resolveCommand(tree, r.Args[0]); err != nil {
			return err
		}
		if err := stopRun(dir, r, "restart"); err != nil {
			return err
		}
		if err := awaitStop(dir, r); err != nil {
			return err
		}
		return launchPreview(dir, s, r, true)
	default:
		return errors.New("unknown preview operation")
	}
}

func launchPreview(dir string, s Session, r Run, restart bool) error {
	r.ID, r.Role, r.Tree, r.Started = newID(), "preview", repoTree(dir, r.Repo), time.Now()
	if err := verifyRunTree(dir, s, r); err != nil {
		return err
	}
	guard, err := treeLock(r.Tree)
	if err != nil {
		return err
	}
	defer guard.Close()
	if err := cleanTree(r.Tree); err != nil {
		return err
	}
	current, err := head(r.Tree)
	if err != nil {
		return err
	}
	if !restart || r.WorkspaceSource {
		r.Head = current
	}
	command, err := resolveCommand(r.Tree, r.Args[0])
	if err != nil {
		return err
	}
	r.Args[0] = command
	if err := retain(r.Tree, s.ID, r.ID, r.Head); err != nil {
		return err
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	var guards []*os.File
	if r.WorkspaceSource {
		guards = append(guards, guard)
	}
	if err := launch(dir, r, roleEnv(r.Role, dir, bin), guards...); err != nil {
		return err
	}
	return emit(map[string]string{"id": r.ID, "commit": r.Head, "logs": runDir(dir, r.ID)})
}

type desktopGrant struct {
	Managed            *desktopBinding `json:",omitempty"`
	Used               string          `json:",omitempty"`
	Token, Mode, Scope string
}

func desktop(dir string, s Session, args []string) error {
	if s.Delegation != "" {
		return errors.New("delegated desktop control forbidden")
	}
	if len(args) < 1 {
		return errors.New("see autodev tools")
	}
	if args[0] == "revoke" {
		if err := exactly(args[1:], 0); err != nil {
			return err
		}
		if err := revokeDesktop(dir, ""); err != nil {
			return err
		}
		return emit(map[string]bool{"revoked": true})
	}
	var proxy proxyProcess
	if readJSON(filepath.Join(dir, "proxy.json"), &proxy) != nil || !proxy.Owner.alive() || !proxy.Child.alive() || proxyStatus(dir) != "active" {
		return errors.New("an active Proxy is required for real desktop automation")
	}
	c, _, err := loadConfig(s.Project.Path, os.Getenv("AUTODEV_CONFIG_FILE"))
	if err != nil {
		return err
	}
	if c.Desktop == "disabled" {
		return errors.New("real desktop automation disabled")
	}
	path := filepath.Join(dir, "desktop.json")
	switch args[0] {
	case "grant":
		f := flags("desktop grant")
		scope := f.String("scope", "", "")
		if err := f.Parse(args[1:]); err != nil {
			return err
		}
		if err := exactly(f.Args(), 0); err != nil {
			return err
		}
		if strings.TrimSpace(*scope) == "" {
			return errors.New("record the authorized scope")
		}
		if err := withState(dir, func() error {
			return writeJSON(path, desktopGrant{Token: proxy.Token, Mode: c.Desktop, Scope: *scope})
		}); err != nil {
			return err
		}
		return emit(map[string]string{"scope": *scope, "mode": c.Desktop})
	case "run":
		if len(args) < 3 || args[1] != "--" {
			return errors.New("provide COMMAND after --")
		}
		root, err := runtimeDir()
		if err != nil {
			return err
		}
		guard, err := lock(filepath.Join(root, "desktop"), false)
		if err != nil {
			return fmt.Errorf("desktop: %w", err)
		}
		defer guard.Close()
		var grant desktopGrant
		r := Run{ID: newID(), Role: "desktop", Tree: integration(dir), Started: time.Now(), Owner: proxy.Owner, ProxyToken: proxy.Token, Args: args[2:]}
		bin, err := os.Executable()
		if err != nil {
			return err
		}
		err = withState(dir, func() error {
			if readJSON(path, &grant) != nil || grant.Token != proxy.Token || grant.Mode != c.Desktop {
				return errors.New("record the authorized desktop scope first")
			}
			if grant.Mode == "temporary" && grant.Scope == "" {
				return errors.New("temporary desktop authorization was already used")
			}
			if grant.Mode == "temporary" {
				grant.Scope = ""
				if err := writeJSON(path, grant); err != nil {
					return err
				}
			}
			return launch(dir, r, roleEnv("desktop", dir, bin), guard)
		})
		if err != nil {
			return err
		}
		return emit(map[string]string{"id": r.ID, "logs": runDir(dir, r.ID)})
	default:
		return errors.New("unknown desktop operation")
	}
}

func revokeDesktop(dir, token string) error {
	path := filepath.Join(dir, "desktop.json")
	if err := withState(dir, func() error {
		var saved desktopGrant
		if err := readJSON(path, &saved); errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if token == "" || saved.Token == token {
			return writeJSON(path, desktopGrant{})
		}
		return nil
	}); err != nil {
		return err
	}
	var failures []error
	for _, id := range subdirs(filepath.Join(dir, "runs")) {
		r, err := loadRun(dir, id)
		if err == nil && r.Role == "desktop" && (token == "" || r.ProxyToken == token) {
			failures = append(failures, stopRun(dir, r, "desktop revoked"))
		}
	}
	return errors.Join(failures...)
}

func awaitStop(dir string, r Run) error {
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		state, err := runStatus(dir, r)
		if err != nil {
			return err
		}
		if !active(state) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("previous instance has not stopped")
}
