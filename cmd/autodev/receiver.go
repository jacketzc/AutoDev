package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const delegatedInstructions = commonPrompt + "\n" + proxyRole + "\n" + codexProxyTools + `
You are a delegated noninteractive Proxy. The controller alone handles acceptance, grants and delivery. Never delegate remotely, change permissions, push, deliver, grant attempts, use desktop tools or record acceptance. Work only in this repository. Use local agent and git tools for Workers and Reviewers. Start and wait for each batch within one native shell invocation: capture the returned IDs and use agent wait before the shell exits. Sandboxed shells can terminate background children on exit. Inspect status and evidence before claiming completion. Report concrete permission blockers and needed inputs instead of escalating. Return a concise result with exact candidate, checks and gaps. Never include credentials.`

// Separate from project and invocation TOML. No wire operation changes this policy.
type receiverPolicy struct {
	Enabled  bool
	Roots    []string
	Projects map[string]string
}

func (p receiverPolicy) resolve(repo, base string) (Project, error) {
	var matches []Project
	paths := []string{}
	if path, ok := p.Projects[repo]; ok {
		paths = append(paths, path)
	} else {
		for _, root := range p.Roots {
			if !filepath.IsAbs(root) {
				return Project{}, errors.New("receiver root must be absolute")
			}
			root, err := canonical(root)
			if err != nil {
				return Project{}, errors.New("receiver root unavailable")
			}
			entries, err := os.ReadDir(root)
			if err != nil {
				return Project{}, errors.New("receiver root unreadable")
			}
			for _, entry := range entries {
				if entry.IsDir() {
					paths = append(paths, filepath.Join(root, entry.Name()))
				}
			}
		}
	}
	for _, path := range paths {
		if !filepath.IsAbs(path) {
			return Project{}, errors.New("receiver mapping must be absolute")
		}
		resolved, err := canonical(path)
		if err != nil || filepath.Clean(path) != resolved {
			continue
		}
		// Limit discovery to ordinary checkouts. A gitfile or linked common dir could escape policy.
		marker := filepath.Join(resolved, ".git")
		if checkDirectory(marker) != nil {
			continue
		}
		project, err := projectAt(resolved)
		if err != nil || project.Path != resolved || project.Common != marker {
			continue
		}
		name, err := remoteRepo(resolved)
		if err == nil && name == repo {
			matches = append(matches, project)
		}
	}
	if len(matches) == 0 {
		return Project{}, errors.New("no permitted checkout matches origin")
	}
	if len(matches) != 1 {
		return Project{}, errors.New("ambiguous checkout: configure an explicit receiver mapping")
	}
	project := matches[0]
	if got, err := commit(project.Path, base); err != nil || got != base {
		return Project{}, errors.New("receiver missing exact base commit")
	}
	project.Base = base
	return project, nil
}

type receipt struct {
	Task                        remoteRequest
	Session, Run, Issue, Intent string
	Replies                     map[string]string
}

func receiveRemote() error {
	data, err := io.ReadAll(io.LimitReader(os.Stdin, remoteLimit+1))
	if err != nil || len(data) > remoteLimit {
		return errors.New("invalid request size")
	}
	var q remoteRequest
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&q) != nil || dec.Decode(new(any)) != io.EOF {
		return errors.New("invalid receiver request")
	}
	r := remoteResponse{Version: remoteProtocol, ID: q.ID, Key: q.Key}
	if err := handleRemote(q, &r); err != nil {
		r.Error = err.Error()
	}
	return emit(r)
}

func handleRemote(q remoteRequest, r *remoteResponse) error {
	if q.Version != remoteProtocol {
		return errors.New("incompatible remote protocol")
	}
	var policy receiverPolicy
	if readJSON(filepath.Join(configRoot(), "receiver.json"), &policy) != nil || !policy.Enabled {
		return errors.New("remote receiver disabled or invalid user policy")
	}
	if q.Action != "submit" && (q.Repo != "" || q.Base != "") ||
		q.Action != "reply" && (q.Reply != "" || q.PauseID != "") ||
		q.Action != "stop" && q.Intent != "" ||
		q.Action != "submit" && q.Action != "reply" && q.Text != "" {
		return errors.New("unexpected action arguments")
	}
	if q.Action == "check" {
		if q.ID != "" || q.Key != "" {
			return errors.New("unexpected check parameters")
		}
		c, _, err := loadConfig("", "")
		if err != nil {
			return errors.New("invalid user configuration")
		}
		gitPath, gitErr := exec.LookPath("git")
		if gitErr == nil {
			gitErr = probeAgentVersion("git", gitPath)
		}
		codexPath, codexErr := executableFor(codexAgent, c)
		if codexErr == nil {
			codexErr = probeAgentVersion(codexAgent, codexPath)
		}
		r.Probe = &remoteProbe{runtime.GOOS + "/" + runtime.GOARCH, version, gitErr == nil, codexErr == nil, runtime.NumCPU(), c.Workers, c.Reviewers}
		return nil
	}
	if !identifier.MatchString(q.ID) || !identifier.MatchString(q.Key) {
		return errors.New("invalid task identity")
	}
	switch q.Action {
	case "submit":
		if !repoName.MatchString(q.Repo) || !fullCommit.MatchString(q.Base) || strings.TrimSpace(q.Text) == "" {
			return errors.New("invalid submit")
		}
	case "reply":
		if !identifier.MatchString(q.Reply) || strings.TrimSpace(q.Text) == "" {
			return errors.New("invalid reply")
		}
	case "stop":
		if !stopIntent(q.Intent) {
			return errors.New("invalid stop intent")
		}
	case "status", "result":
	default:
		return errors.New("invalid action")
	}
	root := filepath.Join(dataRoot(), "received")
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	path := filepath.Join(root, hashKey(q.ID))
	gate, err := lock(path+".lock", true)
	if err != nil {
		return err
	}
	defer gate.Close()
	var item receipt
	err = readJSON(path, &item)
	if errors.Is(err, os.ErrNotExist) {
		switch q.Action {
		case "stop":
			// Fence a late submit whose SSH connection failed before the request arrived.
			item = receipt{Task: q, Intent: q.Intent}
		case "submit":
			item = receipt{Task: q, Session: newID(), Replies: map[string]string{}}
		default:
			r.Status = "missing"
			return nil
		}
		if q.Action == "submit" {
			project, err := policy.resolve(q.Repo, q.Base)
			if err != nil {
				return err
			}
			s := Session{Version: 4, ID: item.Session, Agent: codexAgent, Project: project, StartDir: project.Path, Delegation: q.ID, Created: time.Now()}
			dir := filepath.Join(storage(), s.ID)
			return launchRemote(path, &item, dir, s, q, r)
		}
	} else if err != nil {
		return err
	}
	if item.Task.ID != q.ID || item.Task.Key != q.Key || q.Action == "submit" && item.Task != q {
		return errors.New("delegation ID conflict")
	}
	if item.Session == "" {
		if q.Action == "stop" {
			item.Intent = q.Intent
		}
		r.Intent, r.Status, r.Stopped = item.Intent, "stopped", true
		return writeJSON(path, item)
	}
	dir, s, err := sessionID(item.Session)
	if err != nil || s.Delegation != q.ID || s.Agent != codexAgent {
		return errors.New("receiver session identity mismatch")
	}
	if (s.Intent == "cancel" || s.Intent == "abandon") && q.Action == "stop" && q.Intent == "pause" {
		return errors.New("terminal intent cannot be paused")
	}
	if q.Action == "stop" {
		if err := stopSession(dir, s, q.Intent); err != nil {
			return err
		}
		s, err = loadSession(dir)
		if err != nil {
			return err
		}
	}
	if q.Action != "stop" {
		name, err := remoteRepo(s.Project.Path)
		if err != nil || name != item.Task.Repo {
			return errors.New("receiver repository identity changed")
		}
	}
	if err := remoteSnapshot(dir, s, item, r); err != nil {
		return err
	}
	if q.Action != "reply" {
		return nil
	}
	if digest, ok := item.Replies[q.Reply]; ok {
		if digest != hashKey(q.Text) {
			return errors.New("reply ID conflict")
		}
		return nil
	}
	if r.Status != "finished" && r.Status != "stopped" && r.Status != "failed" && r.Status != "interrupted" {
		return errors.New("previous execution still active")
	}
	if s.Intent != "" && s.Intent != "pause" {
		return errors.New("terminal delegation cannot resume")
	}
	// Keep the fence after resumption so older requests cannot become valid again.
	if q.PauseID != s.PauseID || s.Intent == "pause" && s.PauseID == "" {
		return errors.New("stale reply; check remote status and explicitly reply after the latest pause")
	}
	if r.Thread == "" && !r.BeforeLaunch {
		return fmt.Errorf("cannot safely resume: %s", r.Issue)
	}
	project, err := policy.resolve(item.Task.Repo, item.Task.Base)
	if err != nil {
		return err
	}
	if project.Path != s.Project.Path || project.Common != s.Project.Common {
		return errors.New("receiver repository changed")
	}
	item.Replies[q.Reply] = hashKey(q.Text)
	s.Proxy = r.Thread
	return launchRemote(path, &item, dir, s, q, r)
}

func launchRemote(path string, item *receipt, dir string, s Session, q remoteRequest, r *remoteResponse) error {
	c, _, err := loadConfig(s.Project.Path, "")
	if err != nil {
		return errors.New("invalid receiver configuration")
	}
	program, err := executableFor(codexAgent, c)
	if err != nil {
		return errors.New("Codex executable unavailable on receiver")
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	if q.Action == "submit" {
		if err := initializeSession(dir, s); err != nil {
			if errors.Is(err, os.ErrPermission) {
				return errors.New("permission denied creating receiver session or worktree")
			}
			return errors.New("cannot create receiver worktree; check local Git, hooks and write permissions")
		}
	}
	lease, err := lock(filepath.Join(dir, "proxy.lock"), false)
	if err != nil {
		return err
	}
	defer lease.Close()
	if r.BeforeLaunch {
		// The stopped turn never reached Codex. Carry its unconsumed request
		// forward only on an explicit, fresh reply, preserving reply deduplication.
		previous, err := loadRun(dir, item.Run)
		if err != nil {
			return err
		}
		q.Text = previous.Prompt + "\n\n" + q.Text
	}
	run := Run{ID: newID(), Role: "proxy", Tree: integration(dir), Base: s.Project.Base, Started: time.Now(), Prompt: q.Text, Resume: s.Proxy}
	run.Args = agentCommand(dir, run, c)
	run.Args[0] = program
	item.Run, item.Issue = run.ID, ""
	// Reserve the exact run durably before spawning. A crash in this window is
	// interrupted, never permission to spawn a second copy.
	if err := writeJSON(path, item); err != nil {
		return err
	}
	err = withState(dir, func() error {
		current, err := loadSession(dir)
		if err != nil {
			return err
		}
		if current.Intent != s.Intent || current.PauseID != s.PauseID {
			return errors.New("session intent changed")
		}
		current.Intent = ""
		if err := saveSession(dir, current); err != nil {
			return err
		}
		return launch(dir, run, roleEnv("proxy", dir, bin), lease)
	})
	if err != nil {
		item.Issue = err.Error()
		if saveErr := writeJSON(path, item); saveErr != nil {
			return saveErr
		}
	}
	*r = remoteResponse{Version: remoteProtocol, ID: q.ID, Key: q.Key, Session: s.ID, PauseID: s.PauseID, Run: run.ID, Status: "starting", Issue: item.Issue}
	if err != nil {
		r.Status = "interrupted"
	}
	return nil
}

func remoteSnapshot(dir string, s Session, item receipt, r *remoteResponse) error {
	r.Session, r.Run, r.Intent = s.ID, item.Run, s.Intent
	if s.Intent == "" {
		r.PauseID = s.PauseID
	}
	run, err := loadRun(dir, item.Run)
	if err != nil {
		r.Status, r.Issue = "interrupted", item.Issue
		if r.Issue == "" {
			r.Issue = "reserved execution missing"
		}
		r.Issue += "; inspect receiver runs/" + item.Run + " and Git before abandoning this delegation"
		return nil
	}
	if run.Role != "proxy" || run.Base != item.Task.Base || verifyRunTree(dir, s, run) != nil {
		return errors.New("receiver worktree ownership changed")
	}
	state, err := runStatus(dir, run)
	if err != nil {
		return err
	}
	r.Status, r.Issue = state.Status, state.Issue
	path := runDir(dir, item.Run)
	r.Thread, _, _ = executionEvents(filepath.Join(path, "stdout"), run.Resume)
	if active(state) {
		return nil
	}
	for _, id := range subdirs(filepath.Join(dir, "runs")) {
		if id == item.Run {
			continue
		}
		child, err := loadRun(dir, id)
		if err != nil {
			return err
		}
		status, err := runStatus(dir, child)
		if err != nil {
			return err
		}
		if active(status) {
			r.Status = "running"
			if s.Intent != "" {
				r.Status = "stopping"
			}
			return nil
		}
		if status.Status == "interrupted" && child.Started.After(run.Started) {
			r.Issue = "interrupted " + child.Role + " " + id + ": " + status.Issue
			r.Status = "interrupted"
		}
	}
	// Intent describes control, not the outcome of an already completed turn.
	r.PauseID = s.PauseID
	r.Stopped = s.Intent != ""
	if r.Stopped && (state.Result == nil || state.Result.Stopped) {
		r.Status = "stopped"
	}
	r.Head, err = head(run.Tree)
	if err != nil {
		return err
	}
	r.Dirty, err = dirty(run.Tree)
	if err != nil {
		return err
	}
	if result := state.Result; result != nil {
		if result.Head != "" && (r.Head != result.Head || r.Dirty != result.Dirty) {
			return errors.New("receiver Git state changed after turn")
		}
		if result.Thread != r.Thread {
			return errors.New("thread evidence changed; inspect receiver logs and Git before abandoning this delegation")
		}
		if result.BeforeLaunch && result.Stopped && s.Intent == "pause" {
			info, statErr := os.Lstat(filepath.Join(path, "stdout"))
			empty := errors.Is(statErr, os.ErrNotExist) || statErr == nil && info.Mode().IsRegular() && info.Size() == 0
			if !empty || result.Exit != -1 || result.Error != "" || result.Thread != "" || result.Turn != "" ||
				run.Resume != s.Proxy ||
				run.Resume != "" && !threadID.MatchString(run.Resume) {
				return errors.New("conflicting pre-launch evidence; inspect receiver logs and Git before abandoning this delegation")
			}
			if run.Resume == "" && (r.Head != item.Task.Base || r.Dirty) {
				return errors.New("receiver Git state changed before first launch")
			}
			r.BeforeLaunch = true
			r.Thread = run.Resume
			r.Issue = "Codex did not start; use remote reply with a new reply ID to continue the pending request"
		}
		if r.Status == "finished" && (!successfulTurn(*result) || result.Issue != "") {
			r.Status = "failed"
			r.Issue = fmt.Sprintf("Codex exit %d: %s %s; inspect receiver runs/%s/stderr", result.Exit, result.Error, result.Issue, run.ID)
			if reason := remoteBlocker(path); reason != "" {
				r.Issue = reason + "; " + r.Issue
			}
		}
		if msg, err := readRemoteMessage(path); err == nil {
			r.Message = msg
		} else if r.Status == "finished" {
			r.Status, r.Issue = "failed", "missing, unsafe or oversized Codex final message"
		}
	}
	if r.Thread != "" && s.Proxy != "" && r.Thread != s.Proxy {
		return errors.New("receiver thread mismatch; inspect receiver logs and Git")
	}
	if r.Thread != "" && s.Proxy == "" {
		if _, err := recordProxyID(dir, r.Thread); err != nil {
			return err
		}
	}
	if r.Thread == "" && !r.BeforeLaunch {
		r.Issue = strings.TrimSpace(r.Issue + " No verified thread. Please inspect receiver runs/" + run.ID +
			" and Git before using remote stop " + s.Delegation + " abandon. Do not retry automatically.")
	}

	return nil
}

// Do not return a symlink target, execution logs, or the receiver environment.
func readRemoteMessage(path string) (string, error) {
	root, err := openUsageRoot(path)
	if err != nil {
		return "", err
	}
	defer root.Close()
	file, err := openUsagePath(root, "message", false)
	if err != nil {
		return "", err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, remoteLimit+1))
	if len(raw) > remoteLimit {
		return "", errors.New("oversized result")
	}
	return string(raw), err
}

// Map diagnostics to fixed categories without forwarding raw logs or tokens.
func remoteBlocker(path string) string {
	for _, name := range []string{"stderr", "stdout"} {
		file, err := os.Open(filepath.Join(path, name))
		if err != nil {
			continue
		}
		data, _ := io.ReadAll(io.LimitReader(file, remoteLimit))
		file.Close()
		output := strings.ToLower(string(data))
		for _, reason := range []string{"permission denied", "access is denied", "read-only file system", "operation not permitted", "authentication required", "not logged in", "approval required", "sandbox denied"} {
			if strings.Contains(output, reason) {
				return "receiver: " + reason
			}
		}
	}
	return ""
}
