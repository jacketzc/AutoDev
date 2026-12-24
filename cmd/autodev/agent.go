package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

func flags(name string) *flag.FlagSet {
	f := flag.NewFlagSet(name, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	return f
}

func exactly(args []string, n int) error {
	if len(args) != n {
		return errors.New("unexpected arguments; see autodev tools")
	}
	return nil
}

type agentOptions struct {
	task, prompt, file, base, head, from, model, effort, remedy, image string
	repo                                                               string
	fix, backendDefaults                                               bool
}

func agentFlags(args []string) (agentOptions, error) {
	var a agentOptions
	f := flags("agent")
	f.StringVar(&a.repo, "repo", "", "")
	f.StringVar(&a.task, "task", "", "")
	f.StringVar(&a.prompt, "prompt", "", "")
	f.StringVar(&a.file, "file", "", "")
	f.StringVar(&a.image, "image", "", "")
	f.StringVar(&a.base, "base", "", "")
	f.StringVar(&a.head, "head", "", "")
	f.StringVar(&a.from, "for", "", "")
	f.StringVar(&a.model, "model", "", "")
	f.StringVar(&a.effort, "effort", "", "")
	f.BoolVar(&a.backendDefaults, "backend-defaults", false, "")
	f.BoolVar(&a.fix, "fix", false, "")
	f.StringVar(&a.remedy, "remedy", "", "")
	if err := f.Parse(args); err != nil {
		return a, err
	}
	if err := exactly(f.Args(), 0); err != nil {
		return a, err
	}
	if a.file != "" {
		if a.prompt != "" {
			return a, errors.New("choose --prompt or --file")
		}
		var err error
		a.prompt, err = copyPrompt(a.file)
		if err != nil {
			return a, err
		}
	}
	if strings.TrimSpace(a.prompt) == "" {
		return a, errors.New("provide --prompt or --file")
	}
	if a.fix && a.remedy != "" {
		return a, errors.New("choose --fix or --remedy")
	}
	if a.remedy != "" && strings.TrimSpace(a.remedy) == "" {
		return a, errors.New("remedy requires a new solution")
	}
	return a, nil
}

func agents(dir string, s Session, args []string) error {
	if len(args) < 1 {
		return errors.New("see autodev tools")
	}
	switch args[0] {
	case "models":
		if err := exactly(args[1:], 0); err != nil {
			return err
		}
		if s.Agent != codexAgent {
			return errors.New("agent models requires Codex")
		}
		c, _, err := loadConfig(s.Project.Path, os.Getenv("AUTODEV_CONFIG_FILE"))
		if err != nil {
			return err
		}
		executable, err := executableFor(s.Agent, c)
		if err != nil {
			return err
		}
		return listCodexModels(executable, integration(dir))
	case "start", "resume":
		if len(args) < 2 {
			return errors.New("provide a role or execution ID")
		}
		o, err := agentFlags(args[2:])
		if err != nil {
			return err
		}
		if args[0] == "resume" && o.backendDefaults {
			return errors.New("resume inherits omitted settings; --backend-defaults is for start only")
		}
		if args[0] == "start" && (s.Agent == dshAgent || os.Getenv("AUTODEV_ROLE") == "proxy") &&
			!o.backendDefaults && (strings.TrimSpace(o.model) == "" || strings.TrimSpace(o.effort) == "") {
			return errors.New("choose --model and --effort for this implementation or review by difficulty and risk (Codex: agent models); use --backend-defaults only for requested defaults or unverifiable settings")
		}
		return startAgent(dir, s, args[0], args[1], o)
	case "status", "result":
		return statuses(dir, s.Agent, args[1:], []string{"worker", "reviewer", "verify"}, args[0] == "result")
	case "capture":
		return captureWorker(dir, s, args[1:])
	case "stop":
		return stopSelected(dir, args[1:], []string{"worker", "reviewer", "verify"})
	case "wait":
		return waitAgents(dir, s.Agent, args[1:])
	default:
		return errors.New("unknown agent operation")
	}
}

func hasRole(r Run, roles []string) bool {
	for _, role := range roles {
		if role == r.Role {
			return true
		}
	}
	return false
}
func selectedRun(dir, id string, roles []string) (Run, error) {
	r, err := loadRun(dir, id)
	if err == nil && !hasRole(r, roles) {
		err = errors.New("execution has the wrong role")
	}
	return r, err
}

type nativeRecovery struct {
	Backend   string
	NativeID  string `json:",omitempty"`
	LastEvent string `json:",omitempty"`
	Logs      string
}

func inspectNativeRecovery(dir, backend string, r Run) nativeRecovery {
	logs := runDir(dir, r.ID)
	recovery := nativeRecovery{Backend: backend, Logs: logs}
	stdout := filepath.Join(logs, "stdout")
	switch backend {
	case codexAgent:
		recovery.NativeID, _, recovery.LastEvent = executionEvents(stdout, r.Resume)
	case dshAgent:
		recovery.NativeID, _, _ = scanDSHExecution(stdout, r, &recovery.LastEvent)
		if recovery.NativeID != "" && r.Role == "reviewer" {
			r.Resume = recovery.NativeID
			var last string
			scanDSHExecution(stdout+".format-repair", r, &last)
			if last != "" {
				recovery.LastEvent = last
			}
		}
	}
	return recovery
}

func agentStatus(dir, backend string, r Run) (RunStatus, error) {
	state, err := runStatus(dir, r)
	if err == nil {
		annotateAgentRecovery(dir, backend, &state)
	}
	return state, err
}

func annotateAgentRecovery(dir, backend string, state *RunStatus) {
	if active(*state) || (state.Role != "worker" && state.Role != "reviewer") {
		return
	}
	result := state.Result
	missingTerminal := result != nil && result.Turn != "turn.completed" && result.Turn != "turn.failed"
	formatIncomplete := result != nil && result.FormatIssue != "" && result.Review == nil
	if resultNativeID(backend, *state) == "" || missingTerminal || formatIncomplete {
		recovery := inspectNativeRecovery(dir, backend, state.Run)
		state.Recovery = &recovery
	}
	if missingTerminal && result.Error == "" && !result.Stopped {
		state.Issue = "no validated native terminal event; cause unknown; inspect execution logs before retrying"
	}
}

func resultNativeID(backend string, state RunStatus) string {
	if state.Result == nil {
		return ""
	}
	id := state.Result.Thread
	if state.Resume != "" && id != state.Resume {
		return ""
	}
	if backend == codexAgent && threadID.MatchString(id) || backend == dshAgent && validDSHSessionID(id) {
		return id
	}
	return ""
}

type agentSummary struct {
	ID, Role, Status string
	Task             string `json:",omitempty"`
	Repo             string `json:",omitempty"`
	Head             string `json:",omitempty"`
	Verdict          string `json:",omitempty"`
	Exit             *int   `json:",omitempty"`
	Issue            string `json:",omitempty"`
	NativeID         string `json:",omitempty"`
	LastEvent        string `json:",omitempty"`
	ResumeRun        string `json:",omitempty"`
	Logs             string
}

func summarizeAgent(dir string, state RunStatus) agentSummary {
	summary := agentSummary{ID: state.ID, Role: state.Role, Task: state.Task, Repo: state.Repo, Status: state.Status,
		Head: state.Head, Issue: state.Issue, Logs: runDir(dir, state.ID)}
	if r := state.Result; r != nil {
		summary.Exit = &r.Exit
		if r.Head != "" && state.Role == "worker" {
			summary.Head = r.Head
		}
		if r.Review != nil {
			summary.Verdict = r.Review.Verdict
		}
		if summary.Issue == "" {
			summary.Issue = r.Issue
		}
		if summary.Issue == "" {
			summary.Issue = r.Error
		}
		if summary.Issue == "" && (r.Review == nil || r.ReviewConcern) {
			summary.Issue = r.FormatIssue
		}
		if r.Stopped && summary.Issue == "" {
			summary.Issue = "stopped"
		}
	}
	if state.Captured != "" {
		summary.Head = state.Captured
	}
	if state.Recovery != nil {
		summary.NativeID, summary.LastEvent = state.Recovery.NativeID, state.Recovery.LastEvent
	}
	return summary
}

func statuses(dir, backend string, ids, roles []string, resultOnly bool) error {
	if len(ids) > 1 || (resultOnly && len(ids) != 1) {
		return errors.New("provide an execution ID")
	}
	if len(ids) == 1 {
		r, err := selectedRun(dir, ids[0], roles)
		if err != nil {
			return err
		}
		state, err := agentStatus(dir, backend, r)
		if err != nil {
			return err
		}
		return emit(map[string]any{"execution": state, "logs": runDir(dir, r.ID)})
	}
	states := make([]RunStatus, 0)
	for _, id := range subdirs(filepath.Join(dir, "runs")) {
		r, err := loadRun(dir, id)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			continue
		}
		if hasRole(r, roles) {
			state, err := runStatus(dir, r)
			if err != nil {
				return err
			}
			states = append(states, state)
		}
	}
	return emit(agentSummaries(dir, backend, states))
}

func agentSummaries(dir, backend string, states []RunStatus) []agentSummary {
	sort.SliceStable(states, func(i, j int) bool {
		if active(states[i]) != active(states[j]) {
			return active(states[i])
		}
		return states[i].Started.After(states[j].Started)
	})
	summaries := make([]agentSummary, 0, len(states))
	type handoffSummary struct {
		index     int
		resumable bool
	}
	handoff := map[[3]string]handoffSummary{}
	for _, state := range states {
		if active(state) {
			summaries = append(summaries, summarizeAgent(dir, state))
			continue
		}
		key := [3]string{state.Task, state.Role, state.Repo}
		entry, seen := handoff[key]
		if seen && entry.resumable {
			continue
		}
		annotateAgentRecovery(dir, backend, &state)
		resumable := resultNativeID(backend, state) != "" || state.Recovery != nil && state.Recovery.NativeID != ""
		if seen {
			if resumable {
				summaries[entry.index].ResumeRun = state.ID
				entry.resumable = true
				handoff[key] = entry
			}
			continue
		}
		handoff[key] = handoffSummary{index: len(summaries), resumable: resumable}
		summaries = append(summaries, summarizeAgent(dir, state))
	}
	return summaries
}

func stopSelected(dir string, args, roles []string) error {
	if err := exactly(args, 1); err != nil {
		return err
	}
	r, err := selectedRun(dir, args[0], roles)
	if err != nil {
		return err
	}
	if err := stopRun(dir, r, "explicit stop"); err != nil {
		return err
	}
	return emit(map[string]string{"stop_requested": r.ID})
}

func waitAgents(dir, backend string, args []string) error {
	f := flags("wait")
	waitAny := f.Bool("any", false, "")
	timeout := f.Duration("timeout", 15*time.Minute, "")
	if err := f.Parse(args); err != nil {
		return err
	}
	if len(f.Args()) == 0 || *timeout < 0 {
		return errors.New("provide execution IDs and a nonnegative timeout")
	}
	var runs []Run
	var remotes []string
	for _, id := range f.Args() {
		if name, ok := strings.CutPrefix(id, "remote:"); ok {
			session, err := loadSession(dir)
			if err != nil || session.Delegation != "" || backend != codexAgent || !identifier.MatchString(name) || !filepath.IsLocal(name) {
				return errors.New("invalid remote wait target")
			}
			remotes = append(remotes, name)
			continue
		}
		r, err := selectedRun(dir, id, []string{"worker", "reviewer", "verify"})
		if err != nil {
			return err
		}
		runs = append(runs, r)
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	var polls sync.WaitGroup
	defer func() { cancel(); polls.Wait() }()
	events := make(chan remoteEvent, len(remotes))
	for _, id := range remotes {
		polls.Add(1)
		go func() { defer polls.Done(); pollRemote(ctx, dir, id, events) }()
	}
	var received []remoteEvent
	for {
		var states []RunStatus
		for _, r := range runs {
			state, err := runStatus(dir, r)
			if err != nil {
				return err
			}
			if active(state) {
				continue
			}
			if *waitAny {
				annotateAgentRecovery(dir, backend, &state)
				return emit(state)
			}
			states = append(states, state)
		}
		allDone := len(states) == len(runs) && len(received) == len(remotes)
		if allDone || ctx.Err() != nil {
			var finished []any
			for i := range states {
				annotateAgentRecovery(dir, backend, &states[i])
				finished = append(finished, states[i])
			}
			for _, e := range received {
				finished = append(finished, e)
			}
			if allDone {
				return emit(finished)
			}
			return emit(map[string]any{"timed_out": true, "finished": finished})
		}
		select {
		case e := <-events:
			if *waitAny {
				return emit(e)
			}
			received = append(received, e)
		case <-ctx.Done():
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func startAgent(dir string, s Session, operation, key string, o agentOptions) error {
	r := Run{ID: newID(), Role: key, Task: o.task, Started: time.Now(), Model: o.model, Effort: o.effort}
	var prior RunStatus
	if operation == "resume" {
		old, err := selectedRun(dir, key, []string{"worker", "reviewer"})
		if err != nil {
			return err
		}
		prior, err = runStatus(dir, old)
		if err != nil {
			return err
		}
		if active(prior) {
			return errors.New("execution is still active")
		}
		if err := verifyRunTree(dir, s, old); err != nil {
			return err
		}
		r.Role, r.Task, r.Tree, r.Base, r.Head, r.From, r.Round = old.Role, old.Task, old.Tree, old.Base, old.Head, old.From, old.Round
		r.Repo = old.Repo
		r.Resume = resultNativeID(s.Agent, prior)
		if r.Resume == "" {
			r.Resume = inspectNativeRecovery(dir, s.Agent, old).NativeID
		}
		if r.Resume == "" {
			return errors.New("no exact native Session ID; start a replacement on the same logical task")
		}
		if o.model == "" {
			r.Model = old.Model
		}
		if o.effort == "" {
			r.Effort = old.Effort
		}
		if o.task != "" && o.task != r.Task {
			return errors.New("a resumed thread keeps its logical task")
		}
	}
	var repo string
	var err error
	if o.repo != "" {
		repo, err = s.selectRepo(o.repo)
		if err != nil {
			return err
		}
	}
	inferred := operation == "resume"
	switch r.Role {
	case "worker":
		if s.DelegationMode == "develop" && r.Task != s.Delegation {
			return errors.New("reuse the delegation ID as Worker task")
		}
		if !identifier.MatchString(r.Task) || !filepath.IsLocal(r.Task) || r.Task == "integration" {
			return errors.New("provide a logical --task ID")
		}
		if o.from != "" || o.head != "" {
			return errors.New("use --base for a worker")
		}
		bound, err := taskRepo(dir, r.Task)
		if err == nil {
			if operation == "resume" && r.Repo != bound || o.repo != "" && repo != bound {
				return errors.New("a Worker task keeps its repository")
			}
			repo, inferred = bound, true
		} else if operation == "resume" || !errors.Is(err, os.ErrNotExist) {
			return err
		}
		r.Repo = repo
		r.Tree = workerTree(dir, r.Task)
	case "reviewer":
		if o.fix || o.remedy != "" {
			return errors.New("review execution does not count as a defect repair")
		}
		if operation == "resume" && (o.head != "" || o.base != "") {
			return errors.New("use --for CORRECTED_WORKER_RUN to retarget a review, or omit --for to retry the same target")
		}
		if o.from != "" {
			worker, err := selectedRun(dir, o.from, []string{"worker"})
			if err != nil {
				return err
			}
			state, err := runStatus(dir, worker)
			if err != nil {
				return err
			}
			if active(state) {
				return errors.New("worker is still active")
			}
			if o.head != "" || o.base != "" {
				return errors.New("worker review uses the exact recorded result and base")
			}
			if o.task != "" && o.task != worker.Task || operation == "resume" && (r.Task != worker.Task || r.Repo != worker.Repo) {
				return errors.New("keep the same task and repository when resuming a review")
			}
			r.Repo, inferred = worker.Repo, true
			r.Tree, r.Base, r.Task, r.From = worker.Tree, worker.Base, worker.Task, worker.ID
			r.Head, err = workerResult(dir, s, worker, state)
			if err != nil {
				return err
			}
		} else if operation == "start" {
			if o.head == "" || o.base == "" {
				return errors.New("supply --for or explicit --base and --head")
			}
			r.Repo = repo
			if r.Task != "" {
				bound, err := taskRepo(dir, r.Task)
				if err == nil {
					r.Repo, inferred = bound, true
				} else if !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}
			r.Tree = repoTree(dir, r.Repo)
		}
		if o.repo != "" && repo != r.Repo {
			return errors.New("review target belongs to a different repository")
		}
	default:
		return errors.New("role must be worker or reviewer")
	}
	if o.repo == "" && !inferred {
		if _, err := s.selectRepo(""); err != nil {
			return err
		}
	}
	project, err := s.repository(r.Repo)
	if err != nil {
		return err
	}
	c, global, err := loadConfig(project.Path, os.Getenv("AUTODEV_CONFIG_FILE"))
	if err != nil {
		return err
	}
	executable, err := executableFor(s.Agent, c)
	if err != nil {
		return err
	}
	if s.Agent == dshAgent {
		if o.image != "" {
			return errors.New("visual review is unavailable with DeepSeek")
		}
		if err := protectDSHState(dir, project.Common); err != nil {
			return err
		}
	}
	tree, err := treeLock(r.Tree)
	if err != nil {
		return fmt.Errorf("worktree: %w", err)
	}
	defer tree.Close()
	if r.From != "" || r.Role == "worker" {
		var task Task
		err := readJSON(taskPath(dir, r.Task), &task)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if _, pending, err := pendingProxyRound(dir, task); err != nil {
			return err
		} else if pending {
			return errors.New("Proxy repair in progress; capture the repair before starting an agent on this worktree")
		}
	}
	limit, maximum := c.Workers, global.Workers
	if r.Role == "reviewer" {
		limit, maximum = c.Reviewers, global.Reviewers
	}
	slot, err := acquireSlot(r.Role, project.Common, limit, maximum)
	if err != nil {
		return fmt.Errorf("%s slot: %w", r.Role, err)
	}
	defer slot.Close()
	if o.image != "" {
		if r.Role != "reviewer" || !c.Visual {
			return errors.New("visual evidence requires an enabled Reviewer")
		}
		r.Image, err = canonical(o.image)
		if err != nil {
			return err
		}
		file, err := os.Stat(r.Image)
		if err != nil {
			return err
		}
		if !file.Mode().IsRegular() {
			return errors.New("visual evidence must be a regular file")
		}
	}
	var workerHead string
	if r.Role == "worker" {
		workerHead, err = prepareWorker(dir, s, project, &r, o)
		if err != nil {
			return err
		}
	} else {
		if err := verifyRunTree(dir, s, r); err != nil {
			return err
		}
		if r.From == "" && operation == "start" {
			r.Base, err = commit(r.Tree, o.base)
			if err != nil {
				return err
			}
			r.Head, err = commit(r.Tree, o.head)
			if err != nil {
				return err
			}
		}
		current, err := head(r.Tree)
		if err != nil {
			return err
		}
		if current != r.Head || !ancestor(r.Tree, r.Base, r.Head) {
			return errors.New("review target is not the checked-out version or base is not an ancestor")
		}
		if err := cleanTree(r.Tree); err != nil {
			return err
		}
	}

	r.WorkerInput = r.Role == "worker"
	if r.Role == "reviewer" {
		r.Prompt = reviewerRequest(dir, r, prior.Run, o.prompt)
	}
	if s.Agent == dshAgent {
		credentials, err := dshCredentials(c)
		if err != nil {
			return err
		}
		r.Args, err = prepareDSHHeadless(dir, r, executable, credentials, dshModelRoute(c))
		if err != nil {
			return err
		}
	} else {
		r.Args = agentCommand(dir, r, c)
		r.Args[0] = executable
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	err = withState(dir, func() error {
		current, err := loadSession(dir)
		if err != nil {
			return err
		}
		if current.Intent != "" {
			return fmt.Errorf("session intent is %s; resume or record a new requirement explicitly", current.Intent)
		}
		var task Task
		var before Task
		if r.Role == "worker" {
			path := taskPath(dir, r.Task)
			if err := readJSON(path, &task); err != nil {
				return err
			}
			before = task
			if o.fix || o.remedy != "" {
				if err := nextRound(dir, &task, c.Retries, o.remedy, r.ID); err != nil {
					return err
				}
				r.Round = len(task.Rounds)
			} else {
				last, err := recoverableWorker(dir, s.Agent, task, workerHead, o.prompt)
				if err != nil {
					return err
				}
				if operation == "resume" && (last.ID == "" || last.ID != key) {
					return errors.New("resume the latest interrupted Worker run, or use --fix or --remedy for code repair")
				}
				r.Round = last.Round
			}
			r.WorkerRequestKey = hashKey(o.prompt)
			r.Prompt = workerRequest(dir, r, task, workerHead, o.prompt)
			if err := writeJSON(path, task); err != nil {
				return err
			}
		}
		if s.Agent == dshAgent {
			r.Prompt = dshAgentInput(r)
		} else {
			r.Prompt = agentInput(r, c)
		}
		err = launch(dir, r, roleEnv(r.Role, dir, bin), tree, slot)
		if err != nil && (o.fix || o.remedy != "") {
			return errors.Join(err, writeJSON(taskPath(dir, r.Task), before))
		}
		return err
	})
	if err != nil {
		return err
	}
	return emit(map[string]string{"id": r.ID, "role": r.Role, "task": r.Task, "worktree": r.Tree, "base": r.Base, "head": r.Head})
}

func taskPath(dir, id string) string { return filepath.Join(dir, "tasks", id+".json") }

func workerRequest(dir string, r Run, task Task, current, request string) string {
	context := fmt.Sprintf("Current worktree HEAD: %s. Defect repair round: %d. Inspect the worktree for any unfinished changes.\n", current, r.Round)
	if r.Resume != "" {
		context += fmt.Sprintf("Continue under the original task requirements. Original task record: %s. If it is inaccessible or context is missing, ask Proxy for the necessary details.\n", taskPath(dir, r.Task))
	} else if task.Prompt != "" && task.Prompt != request {
		context += "Original task:\n" + task.Prompt + "\n\n"
	}
	return context + "\nCurrent request:\n" + request
}

func reviewerRequest(dir string, r, previous Run, request string) string {
	var context string
	if r.Resume != "" {
		context = fmt.Sprintf("Previous review base: %s. Previous review target: %s.\n", previous.Base, previous.Head)
		if previous.Head != r.Head {
			context += fmt.Sprintf("Inspect the actual repair diff with git diff %s %s.\n", previous.Head, r.Head)
		}
		if r.Task != "" {
			context += fmt.Sprintf("Original task record: %s. If it is inaccessible or context is missing, ask Proxy for the necessary details.\n", taskPath(dir, r.Task))
		}
	} else if r.Task != "" {
		var task Task
		if readJSON(taskPath(dir, r.Task), &task) == nil {
			context = "Original task:\n" + task.Prompt + "\n"
		}
	}
	if context == "" {
		return request
	}
	return context + "\nReview request:\n" + request
}

func prepareWorker(dir string, s Session, project Project, r *Run, o agentOptions) (string, error) {
	tree := repoTree(dir, r.Repo)
	if err := verifyIntegration(dir, s, r.Repo); err != nil {
		return "", err
	}
	bound, err := taskRepo(dir, r.Task)
	newTask := errors.Is(err, os.ErrNotExist) && r.Resume == ""
	if !newTask {
		if err != nil {
			return "", err
		}
		if bound != r.Repo {
			return "", errors.New("a Worker task keeps its repository")
		}
	}
	_, err = os.Lstat(r.Tree)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return "", err
	}
	if missing {
		if r.Resume != "" {
			return "", errors.New("the original worktree is unavailable; use a new task based on the applicable result")
		}
		if runtime.GOOS == "windows" && s.DelegationMode == "develop" {
			if o.fix || o.remedy != "" {
				return "", errors.New("inspect missing Worker tree; retry an unstarted task without --fix or --remedy")
			}
			if err := checkUnstartedWorker(dir, s, newTask); err != nil {
				return "", err
			}
		}
		revision := o.base
		if revision == "" {
			revision = "HEAD"
		}
		r.Base, err = commit(tree, revision)
		if err != nil {
			return "", err
		}
	} else if newTask {
		if runtime.GOOS == "windows" && s.DelegationMode == "develop" {
			return "", errors.New("missing task binding for existing Worker tree")
		}
		// Older sessions can have a primary tree from a failed launch.
		if r.Repo != "" {
			return "", errors.New("existing unbound worktree belongs to the initial repository")
		}
		if err := verifyTree(project, r.Tree); err != nil {
			return "", err
		}
	}
	if newTask {
		// The worker-tree lock serializes the initial repository binding.
		if err := writeJSON(taskPath(dir, r.Task), Task{ID: r.Task, Prompt: o.prompt, Repo: r.Repo}); err != nil {
			return "", err
		}
	}
	if missing {
		if err := addTree(project, s.ID, tree, r.Tree, r.Task, r.Base); err != nil {
			return "", err
		}
		return r.Base, writeJSON(filepath.Join(dir, "tasks", r.Task+".base.json"), r.Base)
	}
	if err := verifyRunTree(dir, s, *r); err != nil {
		return "", err
	}
	if o.base != "" {
		return "", errors.New("existing worker worktree retains its base")
	}
	var base string
	if err := readJSON(filepath.Join(dir, "tasks", r.Task+".base.json"), &base); err != nil {
		return "", err
	}
	r.Base = base
	current, err := head(r.Tree)
	if err != nil {
		return "", err
	}
	if !ancestor(r.Tree, base, current) {
		return "", errors.New("worker branch changed outside its baseline")
	}
	for _, n := range integrations(dir) {
		if n.Kind == "integrated" && n.Repo == r.Repo && n.Task == r.Task && ancestor(tree, n.Commit, "HEAD") {
			if s.DelegationMode == "develop" && n.Base != "" && n.Base != r.Base {
				continue
			}
			return "", errors.New("worker was integrated; start a new increment from the current integration version")
		}
	}
	return current, nil
}

func captureWorker(dir string, s Session, args []string) error {
	if len(args) == 0 {
		return errors.New("provide a worker execution ID")
	}
	f := flags("capture")
	message := f.String("commit-message", "", "")
	proxyRepair := f.Bool("proxy-repair", false, "")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	paths := f.Args()
	if (strings.TrimSpace(*message) == "") != (len(paths) == 0) {
		return errors.New("provide both --commit-message and an explicit list of paths after --")
	}
	r, err := selectedRun(dir, args[0], []string{"worker"})
	if err != nil {
		return err
	}
	guard, err := treeLock(r.Tree)
	if err != nil {
		return err
	}
	defer guard.Close()
	status, err := runStatus(dir, r)
	if err != nil {
		return err
	}
	if active(status) {
		return errors.New("worker still active")
	}
	if err := verifyRunTree(dir, s, r); err != nil {
		return err
	}
	target, err := head(r.Tree)
	if err != nil {
		return err
	}
	var task Task
	if err := readJSON(taskPath(dir, r.Task), &task); err != nil {
		return err
	}
	round, pending, err := pendingProxyRound(dir, task)
	if err != nil {
		return err
	}
	if *proxyRepair {
		if !pending || len(paths) != 0 {
			return errors.New("record a Proxy round first and capture its clean, committed worktree")
		}
		return captureProxyRepair(dir, s, r, round, target)
	}
	if pending {
		return errors.New("use agent capture RUN --proxy-repair to record the pending repair")
	}
	path := filepath.Join(runDir(dir, r.ID), "captured.json")
	var existing string
	if err := readJSON(path, &existing); err == nil {
		if existing != target || len(paths) != 0 {
			return errors.New("captured version already exists; use a new execution for changed code")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if len(paths) != 0 {
		if status.Result == nil || status.Result.Head != target || status.Result.Turn != "turn.completed" ||
			(s.Agent == dshAgent && !successfulTurn(*status.Result)) {
			return errors.New("commit handoff requires the unchanged HEAD of a completed worker turn")
		}
		if err := idleGit(r.Tree); err != nil {
			return err
		}
		if !ancestor(r.Tree, r.Base, target) {
			return errors.New("worker HEAD diverged from the recorded baseline")
		}
		for _, name := range paths {
			clean := filepath.Clean(name)
			if !filepath.IsLocal(name) || clean == "." {
				return fmt.Errorf("provide a path inside the worker worktree: %q", name)
			}
		}
		if _, err := git(r.Tree, append([]string{"--literal-pathspecs", "add", "--"}, paths...)...); err != nil {
			return err
		}
		if _, err := git(r.Tree, append([]string{"--literal-pathspecs", "commit", "--only", "-m", *message, "--"}, paths...)...); err != nil {
			return err
		}
		target, err = head(r.Tree)
		if err != nil {
			return err
		}
	} else if err := cleanTree(r.Tree); err != nil {
		return err
	}
	if target == r.Base || !ancestor(r.Tree, r.Base, target) {
		return errors.New("no descendant commit on the worker baseline")
	}
	if err := retain(r.Tree, s.ID, r.ID, target); err != nil {
		return err
	}
	if err := writeJSON(path, target); err != nil {
		return err
	}
	return emit(map[string]string{"captured": target})
}

func workerResult(dir string, s Session, r Run, state RunStatus) (string, error) {
	if active(state) {
		return "", errors.New("worker is active")
	}
	if err := verifyRunTree(dir, s, r); err != nil {
		return "", err
	}
	current, err := head(r.Tree)
	if err != nil {
		return "", err
	}
	var captured string
	err = readJSON(filepath.Join(runDir(dir, r.ID), "captured.json"), &captured)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if captured == "" && state.Result != nil && successfulTurn(*state.Result) {
		captured = state.Result.Head
	}
	if captured == "" || captured != current {
		return "", errors.New("usable worker HEAD differs from the recorded result; inspect and use agent capture if appropriate")
	}
	if current == r.Base || !ancestor(r.Tree, r.Base, current) {
		return "", errors.New("no descendant commit produced on the worker baseline")
	}
	if err := cleanTree(r.Tree); err != nil {
		return "", err
	}
	return current, nil
}

func pendingProxyRound(dir string, task Task) (Round, bool, error) {
	if len(task.Rounds) == 0 {
		return Round{}, false, nil
	}
	round := task.Rounds[len(task.Rounds)-1]
	if round.Kind != "proxy" || round.Cancelled {
		return Round{}, false, nil
	}
	_, err := loadRun(dir, round.Run)
	if errors.Is(err, os.ErrNotExist) {
		return round, true, nil
	}
	return round, false, err
}

func captureProxyRepair(dir string, s Session, source Run, round Round, target string) error {
	if err := cleanTree(source.Tree); err != nil {
		return err
	}
	if target == round.Head || !ancestor(source.Tree, round.Head, target) {
		return errors.New("commit the Proxy repair on top of the reserved HEAD before capture")
	}
	if !ancestor(source.Tree, source.Base, target) {
		return errors.New("no descendant commit on the worker baseline")
	}
	r := Run{ID: round.Run, Role: "worker", Task: source.Task, Repo: source.Repo, Tree: source.Tree,
		Base: source.Base, Head: target, From: source.ID, Round: round.Number, Started: time.Now()}
	if err := retain(r.Tree, s.ID, r.ID, target); err != nil {
		return err
	}
	path := runDir(dir, r.ID)
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(path, "captured.json"), target); err != nil {
		return err
	}
	// Publish the handoff last. Until then, the Proxy still owns the task tree.
	if err := writeJSON(filepath.Join(path, "run.json"), r); err != nil {
		return err
	}
	return emit(map[string]string{"id": r.ID, "captured": target})
}

func failedWorkerLaunch(dir, id string) bool {
	if id == "" {
		return false // Legacy round without a run link.
	}
	// The native process cannot receive its repair prompt before this
	// receipt. The tree lock rules out a handoff still in progress.
	_, err := os.Stat(filepath.Join(runDir(dir, id), "worker-started"))
	return errors.Is(err, os.ErrNotExist)
}

func recoverableWorker(dir, backend string, task Task, current, request string) (Run, error) {
	var last Run
	for _, id := range subdirs(filepath.Join(dir, "runs")) {
		r, err := loadRun(dir, id)
		if err != nil || r.Role != "worker" || r.Task != task.ID || r.Repo != task.Repo ||
			r.Round > len(task.Rounds) || !r.Started.After(last.Started) {
			continue
		}
		if r.WorkerInput && failedWorkerLaunch(dir, id) {
			continue
		}
		last = r
	}
	if last.ID == "" {
		return last, nil
	}
	state, err := runStatus(dir, last)
	if err != nil {
		return Run{}, err
	}
	var completed bool
	committed := current != last.Base
	if result := state.Result; result != nil {
		completed = successfulTurn(*result)
		committed = committed || result.Head != "" && result.Head != last.Base
	} else if path := runDir(dir, last.ID); !stopRequested(path) {
		stdout := filepath.Join(path, "stdout")
		if backend == dshAgent {
			_, _, err := readDSHExecution(stdout, last)
			completed = err == nil
		} else {
			id, turn, _ := executionEvents(stdout, last.Resume)
			completed = id != "" && turn == "turn.completed"
		}
	}
	// An initial uncommitted draft may continue under the original task
	// request. A new instruction after a completed turn is a repair.
	if state.Captured != "" || completed && (last.Round > 0 || committed || request != task.Prompt) {
		return Run{}, errors.New("a completed Worker result requires --fix or --remedy for further Worker repair")
	}
	if !sameWorkerRequest(dir, last, task, request) {
		return Run{}, errors.New("runtime recovery keeps the previous Worker request; use --fix or --remedy for a new defect repair")
	}
	return last, nil
}

func workerRepairUsage(dir string, task Task) (normal, authorized int, automaticRemedy bool) {
	for _, round := range task.Rounds {
		if round.Kind == "proxy" || failedWorkerLaunch(dir, round.Run) {
			continue
		}
		switch {
		case round.Kind == "authorized":
			authorized++
		case round.Remedy:
			automaticRemedy = true
		default:
			normal++
		}
	}

	return normal, authorized, automaticRemedy
}

func sameWorkerRequest(dir string, run Run, task Task, request string) bool {
	if run.WorkerRequestKey != "" {
		return run.WorkerRequestKey == hashKey(request)
	}
	// Compare the full rendered request for legacy handoffs. A heading
	// inside the request itself must not turn its suffix into a retry.
	_, body, found := strings.Cut(run.Prompt, "\nBase commit: "+run.Base+"\n\n")
	current, wrapped := strings.CutPrefix(body, "Current worktree HEAD: ")
	current, _, hasHead := strings.Cut(current, ". Defect repair round: ")
	if found && wrapped && hasHead {
		return body == workerRequest(dir, run, task, current, request)+"\n"
	}
	return task.Prompt == request
}

type remedyAllowance struct {
	Granted   *big.Int
	Used      int
	Remaining *big.Int
}

func authorizedRemedies(task Task, used int) remedyAllowance {
	total := new(big.Int)
	for _, count := range task.RemedyGrants {
		total.Add(total, big.NewInt(int64(count)))
	}
	remaining := new(big.Int).Sub(total, big.NewInt(int64(used)))
	if remaining.Sign() < 0 {
		remaining.SetInt64(0)
	}
	return remedyAllowance{Granted: total, Used: used, Remaining: remaining}
}

func nextRound(dir string, t *Task, max int, remedy, run string) error {
	normal, used, automaticRemedy := workerRepairUsage(dir, *t)
	kind := ""
	switch {
	case remedy == "":
		if max == 0 {
			return errors.New("automatic defect repair is disabled")
		}
		if automaticRemedy || normal >= max {
			return errors.New("normal defect rounds exhausted")
		}
	case strings.TrimSpace(remedy) == "":
		return errors.New("describe the new remedy")
	case max > 0 && !automaticRemedy && normal < max:
		return errors.New("normal defect rounds are still available")
	case max > 0 && !automaticRemedy:
		// Keep the existing single automatic remedy before using grants.
	default:
		if authorizedRemedies(*t, used).Remaining.Sign() == 0 {
			if automaticRemedy {
				return errors.New("the extra remedy has already been used; no maintainer grant remains")
			}
			return errors.New("automatic defect repair is disabled; no maintainer grant remains")
		}
		kind = "authorized"
	}
	t.Rounds = append(t.Rounds, Round{Number: len(t.Rounds) + 1, Remedy: remedy != "", Reason: remedy, Kind: kind, Run: run})
	return nil
}

func grantRemedy(args []string) error {
	if os.Getenv("AUTODEV_ROLE") != "" || len(args) < 1 {
		return errors.New("maintainer command: autodev session grant-remedy SESSION_ID --task NAME [--count N]")
	}
	f := flags("grant-remedy")
	task := f.String("task", "", "")
	count := f.Int("count", 1, "")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if f.NArg() != 0 || !identifier.MatchString(*task) || *count < 1 {
		return errors.New("provide an existing --task and a positive --count")
	}
	dir, session, err := sessionID(args[0])
	if session.Delegation != "" {
		return errors.New("delegated sessions cannot receive remedy grants")
	}
	if err != nil {
		return err
	}
	// Block even a Proxy that unsets its inherited role. Use the same
	// lease as native Proxy launch so a resume cannot race the grant.
	lease, err := lock(filepath.Join(dir, "proxy.lock"), false)
	if errors.Is(err, errBusy) {
		return errors.New("exit the native Proxy before granting a remedy from the maintainer terminal")
	}
	if err != nil {
		return err
	}
	defer lease.Close()
	return withState(dir, func() error {
		path := taskPath(dir, *task)
		var t Task
		if err := readJSON(path, &t); err != nil {
			return err
		}
		t.RemedyGrants = append(t.RemedyGrants, *count)
		if err := writeJSON(path, t); err != nil {
			return err
		}
		return emit(map[string]any{"task": *task, "granted": *count})
	})
}

func sessionCommand(dir string, s Session, args []string, unattended bool) error {
	if s.Delegation != "" && (len(args) == 0 || args[0] != "round") {
		return errors.New("session decisions belong to the controller")
	}
	if len(args) == 0 {
		return errors.New("see autodev tools")
	}
	f := flags("session")
	task := f.String("task", "", "")
	switch args[0] {
	case "record":
		kind := f.String("kind", "", "")
		run := f.String("run", "", "")
		revision := f.String("commit", "", "")
		selector := f.String("repo", "", "")
		msg := f.String("text", "", "")
		if err := f.Parse(args[1:]); err != nil {
			return err
		}
		if err := exactly(f.Args(), 0); err != nil {
			return err
		}
		if strings.TrimSpace(*msg) == "" {
			return errors.New("record text is required")
		}
		switch *kind {
		case "acceptance", "delivery":
			if unattended {
				return errors.New("acceptance and delivery records require explicit approval. Use /permission workspace-write")
			}
		case "requirement", "disposition", "pause", "complete":
		default:
			return errors.New("invalid record kind")
		}
		var repo string
		if *selector != "" {
			var err error
			repo, err = s.selectRepo(*selector)
			if err != nil {
				return err
			}
		}
		inferred := false
		if *run != "" {
			r, err := loadRun(dir, *run)
			if err != nil {
				return err
			}
			if *task != "" && r.Task != *task {
				return errors.New("record task does not match the execution")
			}
			if *selector != "" && r.Repo != repo {
				return errors.New("record repository does not match the execution")
			}
			repo, inferred = r.Repo, true
		}
		if *task != "" {
			bound, err := taskRepo(dir, *task)
			if err == nil {
				if (inferred || *selector != "") && bound != repo {
					return errors.New("record repository does not match the task")
				}
				repo, inferred = bound, true
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		if *revision != "" {
			if *selector == "" && !inferred {
				if _, err := s.selectRepo(""); err != nil {
					return err
				}
			}
			tree := repoTree(dir, repo)
			if err := verifyIntegration(dir, s, repo); err != nil {
				return err
			}
			resolved, err := commit(tree, *revision)
			if err != nil {
				return err
			}
			*revision = resolved
		} else if *kind == "acceptance" || *kind == "delivery" {
			return errors.New("specify the exact relevant --commit")
		}
		if err := withState(dir, func() error {
			if err := note(dir, Note{Repo: repo, Kind: *kind, Task: *task, Run: *run, Commit: *revision, Text: *msg}); err != nil {
				return err
			}
			if *kind == "requirement" || *kind == "complete" {
				current, err := loadSession(dir)
				if err != nil {
					return err
				}
				current.Intent = ""
				if *kind == "complete" {
					current.Intent = "complete"
				}
				return saveSession(dir, current)
			}
			return nil
		}); err != nil {
			return err
		}
		return emit(map[string]bool{"recorded": true})
	case "round":
		remedy := f.String("remedy", "", "")
		cancel := f.Bool("cancel", false, "")
		if err := f.Parse(args[1:]); err != nil {
			return err
		}
		if err := exactly(f.Args(), 0); err != nil {
			return err
		}
		if !identifier.MatchString(*task) {
			return errors.New("invalid task ID")
		}
		tree := workerTree(dir, *task)
		guard, err := treeLock(tree)
		if err != nil {
			return fmt.Errorf("worktree: %w", err)
		}
		defer guard.Close()
		return withState(dir, func() error {
			var t Task
			path := taskPath(dir, *task)
			if err := readJSON(path, &t); err != nil {
				return err
			}
			round, pending, err := pendingProxyRound(dir, t)
			if err != nil {
				return err
			}
			switch {
			case *cancel:
				if !pending {
					return errors.New("no pending Proxy repair")
				}
				round.Cancelled = true
				t.Rounds[len(t.Rounds)-1] = round
			case pending:
				return emit(round)
			default:
				r := Run{Role: "worker", Task: *task, Tree: tree, Repo: t.Repo}
				if err := verifyRunTree(dir, s, r); err != nil {
					return err
				}
				current, err := head(tree)
				if err != nil {
					return err
				}
				round = Round{Number: len(t.Rounds) + 1, Kind: "proxy", Reason: *remedy, Run: newID(), Head: current}
				if err := retain(tree, s.ID, round.Run+"-before", current); err != nil {
					return err
				}
				t.Rounds = append(t.Rounds, round)
			}
			if err := writeJSON(path, t); err != nil {
				return err
			}
			return emit(round)
		})
	default:
		return errors.New("unknown session operation")
	}
}
