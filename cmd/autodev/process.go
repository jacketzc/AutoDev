package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type process struct {
	PID   int
	Start uint64
	Boot  string
}

func treeLock(tree string) (*os.File, error) {
	root, err := runtimeDir()
	if err != nil {
		return nil, fmt.Errorf("shared runtime directory: %w", err)
	}
	// Two spellings of a new task can race before its directory exists.
	// Coalesce lock names only. Ownership checks still use exact canonical paths.
	if runtime.GOOS == "windows" {
		tree = strings.ToUpper(tree)
	}
	f, err := lock(filepath.Join(root, "tree-"+hashKey(tree)), false)
	if err != nil {
		return nil, fmt.Errorf("worktree lock: %w", err)
	}
	return f, nil
}

func acquireSlot(role, project string, effective, global int) (*os.File, error) {
	root, err := runtimeDir()
	if err != nil {
		return nil, fmt.Errorf("shared runtime directory: %w", err)
	}
	gate, err := lock(filepath.Join(root, "allocate-"+role), true)
	if err != nil {
		return nil, err
	}
	defer gate.Close()
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	prefix := "slot-" + role + "-"
	active, projectActive := 0, 0
	projectPrefix := prefix + hashKey(project) + "-"
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), prefix) {
			f, err := lock(filepath.Join(root, entry.Name()), false)
			if errors.Is(err, errBusy) {
				active++
				if strings.HasPrefix(entry.Name(), projectPrefix) {
					projectActive++
				}
				continue
			}
			if err != nil {
				return nil, err
			}
			f.Close()
		}
	}
	if active >= global || projectActive >= effective {
		return nil, fmt.Errorf("%s_slots_busy: %d / %d active", role, active, global)
	}
	for n := 0; n <= active; n++ {
		f, err := lock(filepath.Join(root, projectPrefix+strconv.Itoa(n)), false)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, errBusy) {
			return nil, err
		}
	}
	return nil, errBusy
}

type leaseMode uint8

const (
	leaseOnly leaseMode = iota
	detachedProcess
	receiverRunner
)

func launch(dir string, r Run, env []string, guards ...*os.File) error {
	return launchLeased(dir, r, env, detachedProcess, guards...)
}

func launchLeased(dir string, r Run, env []string, mode leaseMode, guards ...*os.File) error {
	path := runDir(dir, r.ID)
	if err := os.Mkdir(path, 0700); err != nil {
		return err
	}
	lease, err := lock(filepath.Join(path, "lease"), false)
	if err != nil {
		return err
	}
	defer lease.Close()
	if err := writeJSON(filepath.Join(path, "run.json"), r); err != nil {
		return err
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	log, err := os.OpenFile(filepath.Join(path, "runner.stderr"), os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	files := append([]*os.File{lease}, guards...)
	cmd := exec.Command(bin, "_run", dir, r.ID, strconv.Itoa(len(files)))
	cmd.Stderr = log
	cmd.Env = env

	if s, err := loadSession(dir); err != nil {
		return err
	} else if s.Agent == dshAgent {
		nonce := newID() + newID()
		entry := filepath.Join(path, "runner-entry")
		if err := atomicFile(entry, []byte(hashKey(nonce))); err != nil {
			return err
		}
		reader, writer, err := os.Pipe()
		if err != nil {
			return err
		}
		defer reader.Close()
		_, writeErr := io.WriteString(writer, nonce)
		if err := errors.Join(writeErr, writer.Close()); err != nil {
			return err
		}
		cmd.Stdin = reader
	}
	if err := startLeased(cmd, files, mode); err != nil {
		writeJSON(filepath.Join(path, "result.json"), Result{Exit: -1, Error: err.Error(), BeforeLaunch: r.WorkerInput, Finished: time.Now()})
		return err
	}
	return cmd.Process.Release()
}

type RunStatus struct {
	Run
	Status   string
	Identity *process        `json:",omitempty"`
	Result   *Result         `json:",omitempty"`
	Captured string          `json:",omitempty"`
	Issue    string          `json:",omitempty"`
	Recovery *nativeRecovery `json:",omitempty"`
}

func runStatus(dir string, r Run) (RunStatus, error) {
	status := RunStatus{Run: r, Status: "interrupted"}
	status.Prompt = ""
	path := runDir(dir, r.ID)
	f, err := lock(filepath.Join(path, "lease"), false)
	if errors.Is(err, errBusy) {
		status.Status = "starting"
		var p process
		if readJSON(filepath.Join(path, "runner.json"), &p) == nil {
			status.Identity = &p
			status.Status = "running"
			if !p.alive() {
				status.Status = "ownership_unknown"
			}
		}
		if stopRequested(path) && status.Status != "ownership_unknown" {
			status.Status = "stopping"
		}
		return status, nil
	}
	if err != nil {
		return status, err
	}
	defer f.Close()
	var result Result
	if r.Role == "worker" {
		readJSON(filepath.Join(path, "captured.json"), &status.Captured)
	}
	if readJSON(filepath.Join(path, "result.json"), &result) == nil && !result.Finished.IsZero() {
		status.Status = "finished"
		status.Result = &result
	} else if status.Captured != "" && len(r.Args) == 0 {
		status.Status = "finished"
	} else if _, err := os.Stat(filepath.Join(path, "runner.json")); errors.Is(err, os.ErrNotExist) {
		status.Issue = "runner startup was not observed; inspect runner.stderr and native command approvals"
	} else {
		status.Issue = "runner ended without a recorded result; cause unknown; inspect Git and execution logs before retrying"
	}
	return status, nil
}

func active(status RunStatus) bool {
	return status.Status != "finished" && status.Status != "interrupted"
}

func stopRequested(path string) bool {
	_, err := os.Stat(filepath.Join(path, "stop.json"))
	return err == nil
}

func stopRun(dir string, r Run, why string) error {
	path := runDir(dir, r.ID)
	status, err := runStatus(dir, r)
	if err != nil {
		return err
	}
	if !active(status) {
		return nil
	}
	if err := writeJSON(filepath.Join(path, "stop.json"), why); err != nil {
		return err
	}
	if status.Identity == nil {
		return nil
	}
	if err = status.Identity.wake(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	return nil
}

func runProcess(dir, id string, arg string) error {
	files, err := runnerFiles(arg)
	if err != nil {
		return err
	}
	for _, f := range files {
		defer f.Close()
	}
	r, err := loadRun(dir, id)
	if err != nil {
		return err
	}
	s, err := loadSession(dir)
	if err != nil {
		return err
	}
	path := runDir(dir, id)
	if s.Agent == dshAgent {
		entry := filepath.Join(path, "runner-entry")
		digest, err := os.ReadFile(entry)
		if err != nil {
			return errors.New("DeepSeek Runner requires an original launch receipt")
		}
		nonce, err := io.ReadAll(io.LimitReader(os.Stdin, 49))
		if err != nil || len(nonce) != 48 || hashKey(string(nonce)) != string(digest) {
			return errors.New("invalid DeepSeek Runner launch receipt")
		}
		if err := os.Remove(entry); err != nil {
			return err
		}
	}
	result := Result{Exit: -1, BeforeLaunch: r.Role == "worker" || r.Role == "proxy"}
	defer func() {
		result.Finished = time.Now()
		if err := writeJSON(filepath.Join(path, "result.json"), result); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}()
	fail := func(err error) error { result.Error = err.Error(); return nil }
	control := make(chan os.Signal, 1)
	notifyRunner(control)
	defer signal.Stop(control)
	p, err := identity(os.Getpid())
	if err != nil {
		return fail(err)
	}
	if err := checkRunner(p); err != nil {
		return fail(err)
	}
	if err := writeJSON(filepath.Join(path, "runner.json"), p); err != nil {
		return fail(err)
	}
	stopping := func() bool {
		if stopRequested(path) {
			return true
		}
		if r.Role == "desktop" && !r.Owner.alive() {
			return true
		}
		if r.Role == "desktop" && r.From != "" {
			if err := checkManagedDesktop(dir, r); err != nil {
				if !result.Stopped {
					fmt.Fprintln(os.Stderr, err)
				}
				return true
			}
			return false
		}
		if r.Role == "desktop" {
			c, _, err := loadConfig(s.Project.Path, os.Getenv("AUTODEV_CONFIG_FILE"))
			var auth desktopGrant
			return err != nil || c.Desktop == "disabled" ||
				readJSON(filepath.Join(dir, "desktop.json"), &auth) != nil || auth.Token != r.ProxyToken ||
				auth.Mode != c.Desktop
		}
		return false
	}
	if stopping() {
		result.Stopped = true
		return nil
	}
	if len(r.Args) == 0 {
		return fail(errors.New("empty managed command"))
	}
	if err := verifyRunTree(dir, s, r); err != nil {
		if r.Role == "reviewer" {
			result.Dirty = true
		}
		return fail(err)
	}
	if err := runManagedProcess(dir, path, s, r, "", p, files, control, stopping, &result); err != nil {
		return fail(err)
	}
	if r.Role == "verify" || r.Role == "desktop" && r.From != "" {
		if err := recordTreeState(r.Tree, &result); err != nil {
			result.Issue = err.Error()
		}
	}
	if r.Role == "proxy" || r.Role == "worker" || r.Role == "reviewer" {
		if s.Agent == codexAgent {
			result.Thread, result.Turn, _ = executionEvents(filepath.Join(path, "stdout"), r.Resume)
		}
		if r.Role == "reviewer" {
			project, _ := s.repository(r.Repo)
			checkReviewedTree(project, r, &result)
		} else if err := recordTreeState(r.Tree, &result); err != nil {
			result.Issue = err.Error()
			return nil
		}
		if r.Role == "worker" && result.Head != r.Base && ancestor(r.Tree, r.Base, result.Head) {
			if err := retain(r.Tree, s.ID, r.ID, result.Head); err != nil {
				result.Issue = "could not create result reference: " + err.Error()
			}
		}
		if s.Agent == dshAgent {
			readDSHResult(dir, s, r, p, files, control, stopping, &result)
		} else if r.Role == "reviewer" {
			readCodexReview(path, r.Resume, &result)
		}
	}
	return nil
}

func recordTreeState(tree string, result *Result) error {
	var err error
	result.Head, err = head(tree)
	if err != nil {
		return err
	}
	result.Dirty, err = dirty(tree)
	return err
}

func checkReviewedTree(project Project, r Run, result *Result) bool {
	err := verifyTree(project, r.Tree)
	if err == nil {
		err = recordTreeState(r.Tree, result)
	}
	if err != nil {
		result.Dirty = true
		result.Issue = "reviewed tree verification failed: " + err.Error()
	} else if result.Head != r.Head || result.Dirty {
		result.Issue = "reviewed tree changed during execution"
	} else {
		return true
	}
	return false
}

func readCodexReview(path, expected string, result *Result) {
	message := filepath.Join(path, "message")
	if result.Issue == "" && successfulTurn(*result) {
		review, err := readReview(message)
		if err == nil {
			result.Review = review
			return
		}
		result.Issue = "review output unavailable: " + err.Error()
	}
	if result.Issue == "" {
		result.Issue = "review execution did not complete"
	}
	result.ReviewConcern, _ = codexReviewEvidence(path, expected, result.Thread)
}

// os/exec reads from this pipe only after starting the native process.
// Record that launch before releasing any of the Worker request to it.
type workerInput struct {
	prompt   io.Reader
	receipt  string
	recorded bool
}

func (input *workerInput) Read(p []byte) (int, error) {
	if !input.recorded {
		if err := atomicFile(input.receipt, nil); err != nil {
			return 0, fmt.Errorf("record native Worker launch: %w", err)
		}
		input.recorded = true
	}
	return input.prompt.Read(p)
}

func runManagedProcess(dir, path string, s Session, r Run, suffix string, p process, files []*os.File,
	control <-chan os.Signal, stopping func() bool, result *Result) error {
	stdout, err := os.OpenFile(filepath.Join(path, "stdout"+suffix), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer stdout.Close()
	stderr, err := os.OpenFile(filepath.Join(path, "stderr"+suffix), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer stderr.Close()
	cmd := exec.Command(r.Args[0], r.Args[1:]...)
	if s.Agent == dshAgent && (r.Role == "worker" || r.Role == "reviewer") {
		cmd, err = dshHeadlessCommand(dir, r)
		if err != nil {
			return err
		}
	}
	cmd.Dir, cmd.Stdout, cmd.Stderr = r.Tree, stdout, stderr

	if s.Agent == codexAgent && (r.Role == "proxy" || r.Role == "worker" || r.Role == "reviewer") {
		cmd.Stdin = strings.NewReader(r.Prompt)
	}
	var input *workerInput
	if r.WorkerInput {
		input = &workerInput{prompt: cmd.Stdin, receipt: filepath.Join(path, "worker-started")}
		cmd.Stdin = input
	}
	select {
	case <-control:
		result.Stopped = true
	default:
	}
	if result.Stopped || stopping() {
		result.Stopped = true
		return nil
	}
	if r.Role == "desktop" && r.From != "" {
		if err := verifySource(r.Tree, r.Base); err != nil {
			return err
		}
		if stopping() {
			result.Stopped = true
			return nil
		}
	}
	finish, err := startManaged(cmd, files, p)
	if err != nil {
		return err
	}
	defer finish.close()
	if r.Role == "proxy" && s.Delegation != "" && r.Mode == "verify" {
		if child, e := identity(managedPID(cmd, finish)); e == nil {
			if writeJSON(filepath.Join(path, "child.json"), child) == nil {
				defer revokeDesktop(dir, r.ID)
			}
		}
	}
	if input == nil {
		result.BeforeLaunch = false
	}
	wait := make(chan error, 1)
	var exit int
	go func() {
		var err error
		exit, err = finish.wait(cmd)
		wait <- err
	}()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	var ended, stoppingSince time.Time
	done := false

	for {
		select {
		case err = <-wait:
			if input != nil {
				// wait also joins the stdin copy goroutine.
				result.BeforeLaunch = !input.recorded
			}
			done = true
			ended = time.Now()
			result.Exit = exit
			if err != nil {
				result.Error = err.Error()
			}
		case <-control:
			result.Stopped = true
		case <-ticker.C:
		}
		if stopping() {
			result.Stopped = true
		}
		if result.Stopped && stoppingSince.IsZero() {
			stoppingSince = time.Now()
		}
		if done || !stoppingSince.IsZero() {
			since := stoppingSince
			if since.IsZero() {
				since = ended
			}
			if finish.drain(since) && done {
				break
			}
		}
	}
	return nil
}

func successfulTurn(result Result) bool {
	return result.Exit == 0 && result.Thread != "" && result.Turn == "turn.completed" && !result.Stopped
}

func resolveCommand(tree, command string) (string, error) {
	if filepath.Base(command) != command && !filepath.IsAbs(command) {
		command = filepath.Join(tree, command)
	}
	return exec.LookPath(command)
}
