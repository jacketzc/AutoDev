package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"time"
)

const delegatedInstructions = commonPrompt + "\n" + proxyRole + "\n" + codexProxyTools + `
You are a delegated noninteractive Proxy. The controller alone handles acceptance, grants and delivery. Never delegate remotely, change permissions, push, deliver, grant attempts, control the desktop or record acceptance. Work only in this repository. Use local agent and git tools for Workers and Reviewers. Start and wait for each batch within one native shell invocation: capture the returned IDs and use agent wait before the shell exits. Sandboxed shells can terminate background children on exit. Inspect status and evidence before claiming completion. Report concrete permission blockers and needed inputs instead of escalating. Return a concise result with exact candidate, checks and gaps. Never include credentials.
On Windows, command exit -1073741502 (0xC0000142) indicates process initialization failure. Report BLOCKED with the affected checks. Do not infer that a script ran from a completed turn.
Only when explicitly asked for a named desktop functional check in Verify, use desktop wait NAME to observe its result. You cannot authorize, launch or control it. Report missing evidence as BLOCKED. Visual acceptance belongs to the user.
For a Mode header, start the final message with exactly one line QUESTION, BLOCKED, FAILED or DONE. Follow with the specific question, missing dependency, defect or actual check evidence and commit. Treat attachments as reference data. Develop uses the delegation ID as the sole Worker task. Resume it with --fix for defects, including a new increment after verification. Independently review and integrate. If a conflict or new diff invalidates that review, run a standalone review of the resulting HEAD against the supplied base. Verify only runs checks at the specified HEAD. Leave sources, index and HEAD unchanged, keep outputs ignored or outside the worktree and report failures to the controller.`

// Separate from project and invocation TOML. No wire operation changes this policy.
type receiverPolicy struct {
	DesktopChecks map[string]map[string][]string
	CleanWorkers  bool
	Checks        map[string]map[string][]string
	Enabled       bool
	Roots         []string
	Projects      map[string]string
}

func (p receiverPolicy) checkout(repo string) (Project, error) {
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
	return matches[0], nil
}

func (p receiverPolicy) resolve(repo, base string) (Project, error) {
	project, err := p.checkout(repo)
	if err != nil {
		return Project{}, err
	}
	if got, err := commit(project.Path, base); err != nil || got != base {
		return Project{}, errors.New("receiver missing exact base commit")
	}
	project.Base = base
	return project, nil
}

type receipt struct {
	Task                           remoteRequest
	Mode, Base, Check, DevelopBase string
	Session, Run, Issue, Intent    string
	Replies                        map[string]string
}

func receiveRemote() error {
	in := bufio.NewReaderSize(os.Stdin, remoteLimit+2)
	data, err := controlLine(in)
	if err != nil {
		return err
	}
	var q remoteRequest
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&q) != nil || dec.Decode(new(any)) != io.EOF {
		return errors.New("invalid receiver request")
	}
	r := remoteResponse{Version: remoteProtocol, ID: q.ID, Key: q.Key}
	if (q.Common != "") != (q.Size != 0) || q.Size != 0 && (!fullCommit.MatchString(q.Common) || !fullCommit.MatchString(q.Base)) || q.Size < 0 || q.Size > bundleLimit {
		return errors.New("invalid bundle header")
	}
	var payload transfer
	if q.Size != 0 || q.Action == "export" {
		tmp, err := os.MkdirTemp("", "autodev-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		payload.path = filepath.Join(tmp, "data.bundle")
	}
	payload.files, err = readMaterials(in, q.Files)
	if err == nil {
		err = copyPayload(in, payload.path, q.Size)
	}
	if err == nil {
		payload.common = q.Common
		q.Common, q.Size = "", 0
		err = handleTransfer(q, &r, payload)
	}
	if err != nil {
		r.Error = err.Error()
	}
	// JSON escaping can expand even a bounded final message.
	if raw, err := json.Marshal(r); err != nil || len(raw) > remoteLimit {
		r = remoteResponse{Version: remoteProtocol, ID: q.ID, Key: q.Key, Error: "oversized receiver response; inspect receiver logs"}
	}
	if err := emit(r); err != nil {
		return err
	}
	if r.Size != 0 {
		f, err := os.Open(payload.path)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.CopyN(os.Stdout, f, r.Size)
		return err
	}
	return nil
}

type transfer struct {
	path, common string
	files        [][]byte
}

func (t transfer) prepare(p receiverPolicy, q remoteRequest) (Project, error) {
	project, err := p.checkout(q.Repo)
	if err != nil {
		return Project{}, err
	}
	if !exactCommit(project.Path, q.Base) {
		if t.common == "" {
			return Project{}, errors.New("receiver missing exact base commit")
		}
		if err := importBundle(project.Path, q.Key, t.common, q.Base, t.path); err != nil {
			return Project{}, err
		}
	}
	project.Base = q.Base
	if q.Mode != "" || q.Action == "reply" {
		err = checkDependencies(project.Path, q.Base)
	}
	return project, err
}

func handleRemote(q remoteRequest, r *remoteResponse) error {
	return handleTransfer(q, r, transfer{})
}
func handleTransfer(q remoteRequest, r *remoteResponse, t transfer) error {
	if q.Version != remoteProtocol {
		return errors.New("incompatible remote protocol")
	}
	var policy receiverPolicy
	if readJSON(filepath.Join(configRoot(), "receiver.json"), &policy) != nil || !policy.Enabled {
		return errors.New("remote receiver disabled or invalid user policy")
	}
	if q.QueryReply != "" && (q.Action != "status" && q.Action != "result" || !identifier.MatchString(q.QueryReply)) ||
		(q.Desktop != nil) != (q.Action == "desktop") || (q.Product != "" || q.CleanSession != "" || q.CleanRun != "") != (q.Action == "clean" || q.Action == "clean-apply") {
		return errors.New("unexpected operation parameters")
	}
	if q.Action == "common" {
		if !identifier.MatchString(q.ID) || !identifier.MatchString(q.Key) || !repoName.MatchString(q.Repo) || q.Base != "" || q.Check != "" || q.Mode != "" || q.Intent != "" || q.Reply != "" || q.PauseID != "" || len(q.Files) > 0 {
			return errors.New("invalid commit probe")
		}
		project, err := policy.checkout(q.Repo)
		if err != nil {
			return err
		}
		r.Head, err = commonCommit(project.Path, q.Text)
		r.Status = "available"
		return err
	}
	if q.Action != "submit" && len(q.Files) > 0 || len(q.Files) != len(t.files) ||
		q.Mode != "" && q.Mode != "verify" && q.Mode != "develop" ||
		q.Check != "" && (q.Mode != "verify" || !identifier.MatchString(q.Check)) ||
		q.Action == "submit" && len(q.Files) > 0 && q.Mode == "" ||
		q.Action != "submit" && q.Action != "reply" && (q.Repo != "" || q.Base != "" || q.Mode != "") ||
		q.Action == "reply" && q.Base != "" && !fullCommit.MatchString(q.Base) ||
		t.common != "" && q.Base == "" ||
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
	if !identifier.MatchString(q.ID) || !identifier.MatchString(q.Key) || !filepath.IsLocal(q.ID) || q.ID == "integration" && q.Mode == "develop" {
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
	case "status", "result", "export", "desktop", "clean", "clean-apply":
	default:
		return errors.New("invalid action")
	}
	root := filepath.Join(dataRoot(), "received")
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	path := receiptPath(q.ID)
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
			item = receipt{Task: q, Mode: q.Mode, Base: q.Base, Check: q.Check, Session: newID(), Replies: map[string]string{}}
		default:
			r.Status = "missing"
			return nil
		}
		if q.Action == "submit" {
			if q.Check != "" && len(policy.Checks[q.Repo][q.Check]) == 0 {
				return errors.New("check not approved for this repository")
			}
			project, err := t.prepare(policy, q)
			if err != nil {
				return err
			}
			s := Session{Version: 4, ID: item.Session, Agent: codexAgent, Project: project, StartDir: project.Path, Delegation: q.ID, Created: time.Now()}
			dir := filepath.Join(storage(), s.ID)
			if err := os.MkdirAll(storage(), 0700); err != nil {
				return err
			}
			if err := os.Mkdir(dir, 0700); err != nil {
				return err
			}
			if err := saveMaterials(dir, q.Files, t.files); err != nil {
				return err
			}
			return launchRemote(path, &item, dir, s, q, r, policy)
		}
	} else if err != nil {
		return err
	}
	if item.Task.ID != q.ID || item.Task.Key != q.Key || q.Action == "submit" && !reflect.DeepEqual(item.Task, q) {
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
			if q.Action == "desktop" {
				return errors.Join(errors.New("receiver repository identity changed"), revokeDesktop(dir, item.Run))
			}
			return errors.New("receiver repository identity changed")
		}
	}
	if q.Action == "desktop" {
		return policy.forwardDesktop(dir, s, item, q, r)
	}
	r.Platform = runtime.GOOS + "/" + runtime.GOARCH
	if err := remoteSnapshot(dir, s, item, r); err != nil {
		return err
	}
	if q.Action == "clean" || q.Action == "clean-apply" {
		return receiverClean(dir, s, item, policy, q, r)
	}
	if q.QueryReply != "" {
		r.ReplyDigest = item.Replies[q.QueryReply]
	}
	if r.Status == "finished" || r.Status == "failed" || r.Status == "stopped" {
		if u, err := selectUsage([]string{s.ID}); err == nil {
			r.Usage = &nodeUsage{Coverage: u.Coverage, Observed: u.Observed}
		}
	}
	if item.DevelopBase == "" {
		item.DevelopBase = item.Task.Base
	}
	if q.Action == "export" {
		task := item.Task
		task.Base = item.DevelopBase
		if err := validateProduct(task, *r); err != nil {
			return err
		}
		project, err := policy.resolve(item.Task.Repo, item.Task.Base)
		if err != nil || project.Common != s.Project.Common {
			return errors.New("repository no longer authorized")
		}
		if err := makeBundle(project.Path, q.Key, item.DevelopBase, r.Head, t.path); err != nil {
			return err
		}
		info, err := os.Stat(t.path)
		if err != nil {
			return err
		}
		r.Size = info.Size()
	}
	if q.Action != "reply" {
		return nil
	}

	if digest, ok := item.Replies[q.Reply]; ok {
		if digest != replyDigest(q) {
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
	if r.BeforeLaunch && (q.Mode != "" || q.Base != "") {
		return errors.New("resume the pending request before changing its mode or base")
	}
	if item.Check != "" && r.Status == "interrupted" {
		return errors.New("inspect interrupted check before starting another delegation")
	}
	if r.Thread == "" && !r.BeforeLaunch && item.Check == "" {
		return fmt.Errorf("cannot safely resume: %s", r.Issue)
	}
	project, err := policy.resolve(item.Task.Repo, item.Task.Base)
	if err != nil {
		return err
	}
	if project.Path != s.Project.Path || project.Common != s.Project.Common {
		return errors.New("receiver repository changed")
	}
	if q.Check != "" && len(policy.Checks[item.Task.Repo][q.Check]) == 0 {
		return errors.New("check not approved for this repository")
	}
	if item.Task.Mode == "" && (q.Mode != "" || q.Base != "") || q.Mode == "develop" && item.Task.Mode != "develop" {
		return errors.New("reply exceeds original delegation")
	}
	if q.Mode != "" {
		item.Mode, item.Check = q.Mode, q.Check
		if item.Mode == "develop" {
			item.Base = item.DevelopBase
		}
	}
	if q.Base != "" {
		if q.Repo != item.Task.Repo {
			return errors.New("supplement repository mismatch")
		}
		if _, err := t.prepare(policy, q); err != nil {
			return err
		}
		if item.Mode == "verify" {
			item.Base = q.Base
		}
		if q.Mode == "develop" && q.Base != item.DevelopBase {
			if !ancestor(project.Path, item.DevelopBase, q.Base) {
				return errors.New("development increment must descend from its previous base")
			}
			item.Base = q.Base
		}
	}
	item.Replies[q.Reply] = replyDigest(q)
	if r.Thread != "" {
		s.Proxy = r.Thread
	}
	return launchRemote(path, &item, dir, s, q, r, policy)
}

func receiverCommand(dir string, run Run, c Config) ([]string, error) {
	var roots []string
	if runtime.GOOS == "windows" && run.Mode == "develop" {
		root, err := runtimeDir()
		if err != nil {
			return nil, fmt.Errorf("shared runtime directory: %w", err)
		}
		roots = append(roots, root)
	}
	return agentCommand(dir, run, c, roots...), nil
}

func launchRemote(path string, item *receipt, dir string, s Session, q remoteRequest, r *remoteResponse, policy receiverPolicy) error {
	c, _, err := loadConfig(s.Project.Path, "")
	if err != nil {
		return errors.New("invalid receiver configuration")
	}
	var program string
	var command []string
	if item.Check != "" {
		command = policy.Checks[item.Task.Repo][item.Check]
		if len(command) == 0 {
			return errors.New("check not approved for this repository")
		}
	} else {
		program, err = executableFor(codexAgent, c)
		if err != nil {
			return errors.New("Codex executable unavailable on receiver")
		}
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
	if q.Action == "submit" && q.Mode != "" {
		if err := verifySource(integration(dir), q.Base); err != nil {
			return err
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
	if item.Base == "" {
		item.Base = item.Task.Base
	}
	run := Run{ID: newID(), Role: "proxy", Tree: integration(dir), Base: item.Base, Started: time.Now(), Prompt: q.Text, Resume: s.Proxy, Mode: item.Mode}
	if item.Mode == "verify" && q.Action == "reply" {
		run.Tree = verifyPath(dir, run.ID)
		if err := addTree(s.Project, s.ID, s.Project.Path, run.Tree, "verify-"+run.ID, item.Base); err != nil {
			return err
		}
		if err := verifySource(run.Tree, item.Base); err != nil {
			return err
		}
	}
	if item.Mode != "" && item.Check == "" {
		run.Prompt = fmt.Sprintf("Mode: %s. Base: %s. Delegation: %s.\n%s", item.Mode, item.Base, q.ID, q.Text)
		if q.Base != "" && q.Base != item.Base {
			run.Prompt += "\nSupplemental commit: " + q.Base
		}
		for _, m := range item.Task.Files {
			run.Prompt += "\nReference only: " + filepath.Join(dir, "materials", m.Name)
		}
	}
	if item.Check != "" {
		run.Role, run.Args, run.Resume, run.Prompt = "verify", command, "", ""
		run.Args[0], err = resolveCommand(run.Tree, command[0])
		if err != nil {
			return err
		}
	} else {
		run.Args, err = receiverCommand(dir, run, c)
		if err != nil {
			return err
		}
		run.Args[0] = program
	}
	item.Run, item.Issue = run.ID, ""
	// Reserve the exact run durably before spawning. A crash in this window is
	// interrupted, never permission to spawn a second copy.
	if item.Mode == "develop" && item.DevelopBase != "" && item.Base != item.DevelopBase {
		err = advanceDevelopment(dir, s, path, item)
	} else {
		err = writeJSON(path, item)
	}
	if err != nil {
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
		current.DelegationMode = item.Mode
		if err := saveSession(dir, current); err != nil {
			return err
		}
		return launchLeased(dir, run, roleEnv(run.Role, dir, bin), receiverRunner, lease)
	})
	if err != nil {
		item.Issue = err.Error()
		if saveErr := writeJSON(path, item); saveErr != nil {
			return saveErr
		}
	}
	*r = remoteResponse{Version: remoteProtocol, Platform: runtime.GOOS + "/" + runtime.GOARCH, ID: q.ID, Key: q.Key, Session: s.ID, Mode: item.Mode, Check: item.Check, Base: item.Base, PauseID: s.PauseID, Run: run.ID, Status: "starting", Issue: item.Issue}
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
	if item.Base == "" {
		item.Base = item.Task.Base
	}
	r.Mode, r.Base, r.Check = item.Mode, item.Base, item.Check
	if run.Role != "proxy" && run.Role != "verify" || (run.Role == "verify") != (item.Check != "") || run.Mode != item.Mode || run.Base != item.Base || verifyRunTree(dir, s, run) != nil {
		return errors.New("receiver worktree ownership changed")
	}
	state, err := runStatus(dir, run)
	if err != nil {
		return err
	}
	r.Status, r.Issue = state.Status, state.Issue
	path := runDir(dir, item.Run)
	var dllFailure bool
	if run.Role == "proxy" {
		r.Thread, _, _ = readExecution(filepath.Join(path, "stdout"), run.Resume, &dllFailure)
	}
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
	r.Tree, err = treeID(run.Tree, r.Head)
	if err != nil {
		return err
	}
	// A rejected launch can have a synthetic result (exit -1). Keep the
	// receiver's startup diagnosis instead of reporting a failed check.
	if item.Issue != "" && !r.Stopped && (state.Result == nil || state.Result.Exit == -1) {
		r.Status, r.Issue = "interrupted", item.Issue
		return nil
	}
	if run.Role == "verify" {
		r.Thread = ""
		return fixedOutcome(run, state, r)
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
			if run.Resume == "" && (r.Head != item.Base || r.Dirty) {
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
	if r.Status == "finished" && item.Mode != "" {
		switch strings.TrimSpace(strings.SplitN(r.Message, "\n", 2)[0]) {
		case "QUESTION":
			r.Outcome = "question"
		case "BLOCKED":
			r.Outcome = "blocked"
		case "DONE":
			r.Outcome = "done"
			if _, body, _ := strings.Cut(r.Message, "\n"); strings.TrimSpace(body) == "" {
				r.Outcome, r.Issue = "blocked", "include concrete checks and evidence"
			}
		case "FAILED":
			r.Outcome = "failed"
		default:
			r.Outcome = "turn"
		}
		if item.Mode == "verify" && verifySource(run.Tree, item.Base) != nil {
			r.Status, r.Outcome, r.Issue = "failed", "failed", "verification source changed"
		}
		if item.Mode == "develop" && r.Outcome == "done" {
			if err := productEvidence(dir, s, run, r); err != nil {
				r.Outcome, r.Issue = "blocked", err.Error()
			}
		}
	}
	if dllFailure {
		reportCommandFailure(r)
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

// A successful Codex turn cannot certify commands that failed to initialize.
// Preserve the native turn and thread so the controller can request a clean rerun.
func reportCommandFailure(r *remoteResponse) {
	if r.Outcome == "done" {
		r.Outcome = "blocked"
	}
	r.Issue = strings.TrimSpace(r.Issue + " " + dllInitIssue + " in a Proxy command; check shell startup and rerun affected checks in a fresh reply")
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

// switch may report a failing post-checkout hook after moving HEAD. Only
// switch back from our own clean increment, with the old branch still pinned.
type developmentSwitch struct {
	tree, original, head, next string
}

func (step developmentSwitch) restore(project Project, base string) error {
	if err := verifyTree(project, step.tree); err != nil {
		return err
	}
	branch, err := git(step.tree, "symbolic-ref", "HEAD")
	if err != nil {
		return err
	}
	if branch == step.original {
		return verifySource(step.tree, step.head)
	}
	pinned, err := commit(step.tree, step.original)
	if err != nil || pinned != step.head || branch != "refs/heads/"+step.next || verifySource(step.tree, base) != nil {
		return fmt.Errorf("cannot safely restore %s to %s at %s; inspect Git state", step.tree, step.original, step.head)
	}
	if _, err := git(step.tree, "switch", "--no-overwrite-ignore", "--no-guess", "--", strings.TrimPrefix(step.original, "refs/heads/")); err != nil {
		return err
	}
	return verifySource(step.tree, step.head)
}

// Check additions against ignored files before switching either tree. Git's
// --no-overwrite-ignore is still required for path conflicts and races.
func preflightDevelopment(tree, old, base string) error {
	added, err := git(tree, "diff", "--no-renames", "--name-only", "--diff-filter=A", "-z", old, base, "--")
	if err != nil || added == "" {
		return err
	}
	for _, name := range strings.Split(strings.TrimSuffix(added, "\x00"), "\x00") {
		if info, err := os.Lstat(filepath.Join(tree, filepath.FromSlash(name))); err == nil && !info.IsDir() {
			return fmt.Errorf("cannot switch %s: would overwrite %s", tree, name)
		}
	}
	return nil
}

// prepareWorker writes the binding before git worktree add. Under the Worker
// tree lock, distinguish that failed first attempt from a lost worktree.
func checkUnstartedWorker(dir string, s Session, unbound bool) error {
	uncertain := errors.New("missing Worker worktree with prior or incomplete state; inspect before retrying")
	binding := taskPath(dir, s.Delegation)
	if unbound {
		// A lost binding must not hide evidence of an earlier launch.
		if _, err := os.Lstat(binding); !errors.Is(err, os.ErrNotExist) {
			return uncertain
		}
	} else {
		var task Task
		if err := readJSON(binding, &task); err != nil {
			return err
		}
		if task.ID != s.Delegation || task.Repo != "" || len(task.Rounds) != 0 || len(task.RemedyGrants) != 0 {
			return uncertain
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, "tasks", s.Delegation+".base.json")); !errors.Is(err, os.ErrNotExist) {
		return uncertain
	}
	notes, err := os.ReadDir(filepath.Join(dir, "notes"))
	if err != nil || len(notes) != 0 {
		return uncertain
	}
	runs, err := os.ReadDir(filepath.Join(dir, "runs"))
	if err != nil {
		return err
	}
	for _, entry := range runs {
		run, err := loadRun(dir, entry.Name())
		if err != nil {
			return uncertain
		}
		// An explicit base/head review of the integration tree needs no Worker.
		if run.Role == "reviewer" && run.From == "" && run.Tree == integration(dir) && run.Repo == "" && run.Base != "" && run.Head != "" {
			continue
		}
		if run.Role != "proxy" && run.Role != "verify" {
			return uncertain
		}
	}
	refs, err := git(integration(dir), "for-each-ref", "--format=%(refname)", "refs/heads/autodev/"+s.ID+"/"+s.Delegation, "refs/autodev/"+s.ID)
	if err != nil {
		return err
	}
	if refs != "" {
		return uncertain
	}
	list, err := git(integration(dir), "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return err
	}
	for _, field := range strings.Split(list, "\x00") {
		if strings.EqualFold(field, "worktree "+filepath.ToSlash(workerTree(dir, s.Delegation))) {
			return uncertain
		}
	}
	return nil
}

// Hold both tree locks through publication of the new run reservation.
func advanceDevelopment(dir string, s Session, path string, item *receipt) (failure error) {
	base := item.Base
	trees := []string{integration(dir)}
	var task Task
	var previous string
	baseline := filepath.Join(dir, "tasks", s.Delegation+".base.json")
	err := readJSON(taskPath(dir, s.Delegation), &task)
	unbound := errors.Is(err, os.ErrNotExist)
	if err == nil {
		if _, pending, err := pendingProxyRound(dir, task); err != nil || pending {
			return errors.New("resolve pending Worker repair first")
		}
	} else if !unbound {
		return err
	}
	if !unbound || runtime.GOOS == "windows" {
		trees = append(trees, workerTree(dir, s.Delegation))
	}
	var steps []developmentSwitch
	hasWorker := false
	for _, tree := range trees {
		guard, err := treeLock(tree)
		if err != nil {
			return err
		}
		defer guard.Close()
		if tree != integration(dir) {
			if _, err := os.Lstat(tree); runtime.GOOS == "windows" && errors.Is(err, os.ErrNotExist) {
				if err := checkUnstartedWorker(dir, s, unbound); err != nil {
					return err
				}
				continue
			}
			if unbound {
				return errors.New("missing task binding for existing Worker tree")
			}
			hasWorker = true
		}
		if err := verifyTree(s.Project, tree); err != nil {
			return err
		}
		if err := cleanTree(tree); err != nil {
			return err
		}
		current, err := head(tree)
		if err != nil {
			return err
		}
		if current == base {
			continue
		}
		branch, err := git(tree, "symbolic-ref", "HEAD")
		if err != nil || !strings.HasPrefix(branch, "refs/heads/autodev/"+s.ID+"/") {
			return fmt.Errorf("expected a managed branch in %s", tree)
		}
		if err := preflightDevelopment(tree, current, base); err != nil {
			return err
		}
		steps = append(steps, developmentSwitch{tree, branch, current, "autodev/" + s.ID + "/increment-" + newID()})
	}
	if hasWorker {
		if err := readJSON(baseline, &previous); err != nil {
			return err
		}
	}
	attempted := 0
	publishingBase := false
	defer func() {
		if failure == nil {
			return
		}
		// A parent-directory sync error can follow a successful atomic rename.
		var saved receipt
		if err := readJSON(path, &saved); err != nil {
			failure = errors.Join(failure, fmt.Errorf("cannot confirm reservation; inspect receiver: %w", err))
			return
		}
		if saved.Run == item.Run {
			return
		}
		if publishingBase {
			var current string
			if err := readJSON(baseline, &current); err != nil || current != base && current != previous {
				failure = errors.Join(failure, errors.New("inspect changed Worker baseline"))
			} else if current == base {
				failure = errors.Join(failure, writeJSON(baseline, previous))
			}
		}
		for i := attempted - 1; i >= 0; i-- {
			failure = errors.Join(failure, steps[i].restore(s.Project, base))
		}
	}()
	for _, step := range steps {
		attempted++
		if _, err := git(step.tree, "switch", "--no-overwrite-ignore", "-c", step.next, base); err != nil {
			return err
		}
		if err := verifySource(step.tree, base); err != nil {
			return err
		}
	}
	if hasWorker {
		publishingBase = true
		if err := writeJSON(baseline, base); err != nil {
			return err
		}
	}
	item.DevelopBase = base
	return writeJSON(path, item)
}
