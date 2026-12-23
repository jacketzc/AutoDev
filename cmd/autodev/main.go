package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

const usage = `AutoDev v` + version + `
  autodev [--agent codex|deepseek] [path]
                                   start a native agent session in a directory
  autodev resume [--all] [id]     resume a Proxy thread from this directory or all sessions
  autodev resume --recover [--all] [id]
                                   open a replacement thread using retained context
  autodev relocate ID PATH        reconnect a moved Git repository
  autodev status [--refresh] [id] list local sessions or inspect one
  autodev usage [SESSION_ID] [--json]
                                   report observed native token usage offline
  autodev stop [--cancel | --abandon] [id]
                                   pause, cancel or abandon a session and preserve results
  autodev clean [--apply] [id]    inspect or remove safely integrated worktrees
  autodev forceclean [id]         remove idle Worker worktrees, discarding local changes
  autodev config [--edit]        show effective TOML or edit the user file
  autodev session grant-remedy SESSION_ID --task NAME [--count N]
                                   grant extra repair attempts while the native Proxy is closed
  autodev remote add|list|check|remove [SSH_HOST]
  autodev serve --desktop         receive approved functional checks on this desktop
  autodev tools                   describe Proxy commands
  autodev --version
Use --approve-for-me as a prefix to use native Codex automatic approval review.
DeepSeek follows the TUI permission preset. Full access runs development tasks unattended.
Use AUTODEV_CONFIG_FILE for an optional per-invocation TOML override.`

const toolHelp = `AutoDev Proxy tools (JSON, session inherited from environment)
  remote list | remote check SSH_HOST
  remote submit SSH_HOST ID FULL_COMMIT TEXT [--mode develop|verify] [--attach FILE]... [--check NAME]
  remote status ID | remote result ID | remote reply ID REPLY_ID TEXT [--base FULL_COMMIT] [--mode develop|verify] [--check NAME]
  remote collect ID | remote confirm ID LOCAL_VERIFY_RUN
  remote stop ID [pause|cancel|abandon]
  remote desktop ID SCOPE REQUEST_ID   request a named check during active delegated Verify
  repo add PATH
  repo list
  agent models                     list Codex models and supported effort levels
  agent start worker --task NAME --prompt TEXT [--base COMMIT] [--fix | --remedy REASON] --model NAME --effort LEVEL
  agent start reviewer --for WORKER_RUN --prompt TEXT [--image FILE] --model NAME --effort LEVEL
  agent resume WORKER_RUN --prompt TEXT [--fix | --remedy REASON] [--model NAME] [--effort LEVEL]
  agent resume REVIEWER_RUN --prompt TEXT [--for CORRECTED_WORKER_RUN] [--model NAME] [--effort LEVEL]
  agent status [RUN]
  agent result RUN
  agent capture RUN [--commit-message MESSAGE -- PATH...]
                                     record the worker commit, or commit explicit paths and record it
  agent wait [--any] [--timeout 15m] RUN_OR_remote:ID...
  agent stop RUN
  git verify -- COMMAND ARGS...
  git integrate --remote ID [--resolved COMMIT --review REVIEW_RUN | --retry]
  git integrate --from WORKER_RUN [--review REVIEW_RUN | --reason EVIDENCE]
  git integrate --from WORKER_RUN ... [--resolved COMMIT | --retry]
  session record --kind requirement|disposition|acceptance|delivery|pause|complete --text TEXT [--task NAME] [--run RUN] [--commit COMMIT]
  session round --task NAME [--remedy REASON]   reserve the Worker worktree for Proxy repair
  session round --task NAME --cancel            release an abandoned Proxy reservation
  agent capture WORKER_RUN --proxy-repair       record the committed Proxy repair as a new result
  preview start [--source | --artifact] -- COMMAND ARGS...
  preview status [RUN]
  preview stop RUN
  preview restart RUN
  desktop grant --scope TEXT       only after temporary Human consent, or when session mode applies
  desktop run -- COMMAND ARGS...   runs one authorized automation; releases on finish
  desktop revoke
When the session has no initial repository or has multiple repositories, specify
--repo ID_OR_PATH for a new Worker, standalone review, preview start, or --commit
record whose task or run does not identify a repository. The initial repository is primary.
Use --file FILE instead of --prompt to read an ordinary task file.
For each Proxy start, choose both settings by implementation difficulty or review risk.
Honor user overrides. Use --backend-defaults only for omitted settings explicitly left
at default or unavailable after checking. Manual starts retain backend defaults for
omitted settings. Resume inherits omitted settings; reassess for fixes and re-reviews.
Status lists active runs and the latest handoff per task and role. Use status RUN or result RUN for full details and logs.
ResumeRun points to an earlier resumable run when the latest handoff has no native ID.
Find older run IDs under executions in autodev status SESSION_ID.
Resume inactive Workers with their original run request, or start a replacement with that request and the same --task.
Use --fix or --remedy only for code defects.
For a review retry on the same target, omit --for. For standalone integration review use
  agent start reviewer --head COMMIT --base COMMIT --prompt TEXT --model NAME --effort LEVEL
Use your native approval mechanism when an operation needs access outside the
current Codex sandbox. Never start approval-dependent operations from a Worker.`

func emit(v any) error { return writeOutput(os.Stdout, v) }

func main() {
	args := os.Args[1:]
	if err := dispatch(args); err != nil {
		if len(args) > 0 && (args[0] == "agent" || args[0] == "git" || args[0] == "session" || args[0] == "preview" || args[0] == "desktop") {
			emit(map[string]any{"ok": false, "error": err.Error()})
		} else {
			fmt.Fprintln(os.Stderr, "autodev:", err)
		}
		os.Exit(1)
	}
}

var errDSHAutoReview = errors.New("--approve-for-me is only supported for Codex. DeepSeek follows the TUI permission preset (/permission)")

func dispatch(args []string) error {
	if id := os.Getenv("AUTODEV_SESSION"); id != "" && (len(args) == 0 || args[0] != "_run") {
		if _, s, err := sessionID(id); err == nil && s.Delegation != "" {
			if len(args) == 0 {
				return errors.New("nested session forbidden")
			}
			if s.DelegationMode == "verify" && (args[0] == "git" || args[0] == "session" || args[0] == "agent" && len(args) > 1 && args[1] != "status" && args[1] != "result") {
				return errors.New("Verify does not authorize development")
			}
			switch args[0] {
			case "tools", "agent", "git", "status", "--version":
			case "desktop":
				if len(args) != 3 || args[1] != "wait" || s.DelegationMode != "verify" || os.Getenv("AUTODEV_ROLE") != "proxy" {
					return errors.New("delegated desktop control forbidden")
				}
				return waitDesktop(s, args[2])
			case "session":
				if len(args) < 2 || args[1] != "round" {
					return errors.New("session decisions belong to the controller")
				}
			default:
				return errors.New("delegated session permits only local agent, git and inspection tools")
			}
		}
	}
	if len(args) == 0 {
		return startSession(".", "")
	}
	if args[0] == "--approve-for-me" {
		if err := os.Setenv("AUTODEV_NATIVE_AUTO_REVIEW", "1"); err != nil {
			return err
		}
		return dispatch(args[1:])
	}
	if args[0] == "--agent" || strings.HasPrefix(args[0], "--agent=") {
		f := flags("start")
		agent := f.String("agent", "", "")
		auto := f.Bool("approve-for-me", false, "")
		if err := f.Parse(args); err != nil {
			return err
		}
		if *agent == dshAgent && !supportsDSH {
			return errDSHUnsupported
		}
		if !validAgent(*agent) {
			return fmt.Errorf("unknown agent %q (choose codex or deepseek)", *agent)
		}
		if *agent == dshAgent && (*auto || os.Getenv("AUTODEV_NATIVE_AUTO_REVIEW") == "1") {
			return errDSHAutoReview
		}
		if *auto {
			if err := os.Setenv("AUTODEV_NATIVE_AUTO_REVIEW", "1"); err != nil {
				return err
			}
		}
		path := "."
		switch f.NArg() {
		case 0:
		case 1:
			path = f.Arg(0)
		default:
			return errors.New("usage: autodev --agent NAME [PATH]")
		}
		return startSession(path, *agent)
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Println(usage)
	case "--version", "version":
		fmt.Println("autodev v" + version)
	case "tools":
		fmt.Println(toolHelp)
	case "serve":
		if len(args) != 2 || args[1] != "--desktop" {
			return errors.New("expected serve --desktop")
		}
		return serveDesktop()
	case "remote":
		return remoteCommand(args[1:])
	case "_receive":
		if len(args) != 1 || os.Getenv("AUTODEV_ROLE") != "" {
			return errors.New("invalid receiver invocation")
		}
		return receiveRemote()
	case "_dsh":
		return dispatchDSH(args[1:])
	case "_run":
		if len(args) != 4 {
			return errors.New("invalid runner arguments")
		}
		return runProcess(args[1], args[2], args[3])
	case "resume":
		return resumeCommand(args[1:])
	case "relocate":
		if len(args) != 3 {
			return errors.New("usage: autodev relocate ID PATH")
		}
		dir, s, err := sessionID(args[1])
		if err != nil {
			return err
		}
		if err := relocate(dir, s, args[2]); err != nil {
			return err
		}
		fmt.Println("Relocated session", s.ID, "to", args[2])
		return nil
	case "status":
		if len(args) == 1 {
			return listSessions()
		}
		refresh, rest := presence(args[1:], "--refresh")
		dir, s, err := chooseSession(rest)
		if err != nil {
			return err
		}
		if refresh {
			if s.Delegation != "" || os.Getenv("AUTODEV_ROLE") != "" && (os.Getenv("AUTODEV_ROLE") != "proxy" || s.ID != os.Getenv("AUTODEV_SESSION")) {
				return errors.New("only a controller can refresh its session")
			}
			if err := reconcile(dir, s, ""); err != nil {
				fmt.Fprintln(os.Stderr, err)
			}
		}
		return inspect(dir, s)
	case "usage":
		return usageCommand(args[1:])
	case "stop":
		intent, rest := "pause", args[1:]
		if len(rest) > 0 {
			switch rest[0] {
			case "--cancel":
				intent, rest = "cancel", rest[1:]
			case "--abandon":
				intent, rest = "abandon", rest[1:]
			}
		}
		dir, s, err := chooseSession(rest)
		if err != nil {
			return err
		}
		return stopSession(dir, s, intent)
	case "config":
		return configCommand(args[1:])
	case "clean", "forceclean":
		force := args[0] == "forceclean"
		apply, rest := false, args[1:]
		if force {
			if role := os.Getenv("AUTODEV_ROLE"); role != "" && role != "proxy" {
				return errors.New("only Human or Proxy may force clean")
			}
		} else {
			apply, rest = presence(rest, "--apply")
		}
		dir, s, err := chooseSession(rest)
		if err != nil {
			return err
		}
		if apply && (s.Delegation != "" || os.Getenv("AUTODEV_ROLE") != "" && (os.Getenv("AUTODEV_ROLE") != "proxy" || s.ID != os.Getenv("AUTODEV_SESSION"))) {
			return errors.New("clean from the owning controller")
		}
		return clean(dir, s, apply || force, force)
	case "repo", "agent", "git", "preview", "session", "desktop":
		if args[0] == "session" && len(args) > 1 && args[1] == "grant-remedy" {
			return grantRemedy(args[2:])
		}
		dir, s, err := internalContext()
		if err != nil {
			return err
		}
		if s.Agent == dshAgent {
			return errors.New("DeepSeek managed operations require the native autodev_managed tool")
		}
		return managedCommand(dir, s, args, false)
	default:
		if len(args) != 1 || strings.HasPrefix(args[0], "-") {
			return errors.New("see autodev --help")
		}
		return startSession(args[0], "")
	}
	return nil
}

func managedCommand(dir string, s Session, args []string, unattended bool) error {
	switch args[0] {
	case "repo":
		return repoCommand(dir, s, args[1:])
	case "agent":
		return agents(dir, s, args[1:])
	case "git":
		return integrateCommand(dir, s, args[1:])
	case "preview":
		return previews(dir, s, args[1:])
	case "session":
		return sessionCommand(dir, s, args[1:], unattended)
	case "desktop":
		return desktop(dir, s, args[1:])
	}
	return errors.New("unsupported managed command")
}

func presence(args []string, key string) (bool, []string) {
	if len(args) > 0 && args[0] == key {
		return true, args[1:]
	}
	return false, args
}

func configCommand(args []string) error {
	if len(args) > 0 {
		if len(args) != 1 || args[0] != "--edit" {
			return errors.New("usage: autodev config [--edit]")
		}
		editor := os.Getenv("EDITOR")
		if editor == "" {
			editor = "vi"
			if runtime.GOOS == "windows" {
				editor = "notepad.exe"
			}
		}
		path := configPath()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		cmd := exec.Command(editor, path)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		return cmd.Run()
	}
	project, _ := projectAt(".")
	c, _, err := loadConfig(project.Path, os.Getenv("AUTODEV_CONFIG_FILE"))
	if err != nil {
		return err
	}
	fmt.Printf("default_agent = %q\n", c.DefaultAgent)
	fmt.Printf("max_workers = %d\nmax_reviewers = %d\nmax_subagents_per_worker = %d\nmax_review_retries = %d\nallow_visual_review = %t\ndesktop_control = %q\n", c.Workers, c.Reviewers, c.Subagents, c.Retries, c.Visual, c.Desktop)
	return nil
}

func startSession(path, selected string) error {
	startDir, project, err := launchProject(path)
	if err != nil {
		return err
	}
	explicit := os.Getenv("AUTODEV_CONFIG_FILE")
	if proceed, err := firstRunConfig(project.Path, explicit, selected); err != nil || !proceed {
		return err
	}
	c, _, err := loadConfig(project.Path, explicit)
	if err != nil {
		return err
	}
	if selected == "" {
		selected = c.DefaultAgent
	}
	executable, err := executableFor(selected, c)
	if err != nil {
		return err
	}
	if selected == dshAgent {
		if _, err := nativeDSHModules(executable, c); err != nil {
			return err
		}
		if _, err := dshCredentials(c); err != nil {
			return err
		}
	}
	if selected == dshAgent && os.Getenv("AUTODEV_NATIVE_AUTO_REVIEW") == "1" {
		return errDSHAutoReview
	}
	s := Session{Version: 4, Agent: selected, ID: newID(), Project: project, StartDir: startDir, Created: time.Now()}
	dir := filepath.Join(storage(), s.ID)
	if err := initializeSession(dir, s); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "AutoDev session", s.ID, "in", integration(dir))
	return proxy(dir, s, false)
}

func initializeSession(dir string, s Session) error {
	if err := os.MkdirAll(storage(), 0700); err != nil {
		return err
	}
	project := s.Project
	for _, sub := range []string{"trees", "runs", "tasks", "notes"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0700); err != nil {
			return err
		}
	}
	if project.Common == "" {
		if err := os.Mkdir(integration(dir), 0700); err != nil {
			return err
		}
	}
	if err := saveSession(dir, s); err != nil {
		return err
	}
	if err := atomicFile(filepath.Join(dir, "review-schema.json"), []byte(reviewSchema)); err != nil {
		return err
	}
	if project.Common != "" {
		if err := addTree(project, s.ID, project.Path, integration(dir), "integration", project.Base); err != nil {
			return err
		}
		if changed, err := dirty(project.Path); err == nil && changed {
			fmt.Fprintln(os.Stderr, "Original worktree has uncommitted changes. The integration worktree starts at", project.Base)
		}
	}
	return nil
}

func sessionID(id string) (string, Session, error) {
	if !identifier.MatchString(id) {
		return "", Session{}, errors.New("invalid session ID")
	}
	dir := filepath.Join(storage(), id)
	s, err := loadSession(dir)
	return dir, s, err
}

func internalContext() (string, Session, error) {
	role := os.Getenv("AUTODEV_ROLE")
	if role != "" && role != "proxy" {
		return "", Session{}, errors.New("only Proxy may coordinate AutoDev executions")
	}
	if id := os.Getenv("AUTODEV_SESSION"); id != "" {
		return sessionID(id)
	}
	return chooseSession(nil)
}

func matching() ([]Session, error) {
	return matchingWith(sessionID, storedSessionIDs)
}

type sessionLookup func(id string) (string, Session, error)

func storedSessionIDs() ([]string, error) { return subdirs(storage()), nil }

func matchingWith(lookup sessionLookup, list func() ([]string, error)) ([]Session, error) {
	cwd, project, err := launchProject(".")
	if err != nil {
		return nil, err
	}
	sessions, err := loadSessions(lookup, list)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(sessions, func(s Session) bool {
		_, associated := s.repoID(project.Common)
		return !associated && !(project.Common == "" && s.Project.Common == "" && cwd == s.StartDir)
	}), nil
}

func loadSessions(lookup sessionLookup, list func() ([]string, error)) ([]Session, error) {
	ids, err := list()
	if err != nil {
		return nil, err
	}
	var sessions []Session
	for _, id := range ids {
		_, s, err := lookup(id)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			continue
		}
		sessions = append(sessions, s)
	}
	return sessions, nil
}

func listSessions() error {
	sessions, err := matching()
	if err != nil {
		return err
	}
	for _, s := range sessions {
		dir := filepath.Join(storage(), s.ID)
		fmt.Printf("%s  %-10s  %s\n", s.ID, proxyStatus(dir), integration(dir))
	}
	return nil
}

func chooseSession(args []string) (string, Session, error) {
	return chooseSessionWith(args, sessionID, matching)
}

func chooseSessionWith(args []string, lookup sessionLookup, find func() ([]Session, error)) (string, Session, error) {
	if len(args) > 1 {
		return "", Session{}, errors.New("specify one session ID")
	}
	if len(args) == 1 {
		return lookup(args[0])
	}
	if id := os.Getenv("AUTODEV_SESSION"); id != "" {
		return lookup(id)
	}
	sessions, err := find()
	if err != nil {
		return "", Session{}, err
	}
	if len(sessions) == 0 {
		return "", Session{}, errors.New("no AutoDev session for this directory or repository")
	}
	if len(sessions) == 1 {
		return lookup(sessions[0].ID)
	}
	return "", Session{}, errors.New("multiple sessions; use autodev status and specify an ID")
}

type proxyProcess struct {
	Token string
	Owner process
	Child process
}

func proxyStatus(dir string) string {
	f, err := lock(filepath.Join(dir, "proxy.lock"), false)
	if err == nil {
		f.Close()
		return "inactive"
	}
	if errors.Is(err, errBusy) {
		return "active"
	}
	return "unknown"
}

func verifyProxyDir(dir string, s Session) error {
	if s.Project.Common == "" {
		return checkDirectory(integration(dir))
	}
	return verifyIntegration(dir, s, "")
}

func proxy(dir string, s Session, recoverMode bool) error {
	if s.Delegation != "" {
		return errors.New("use remote reply for delegated sessions")
	}
	lease, err := lock(filepath.Join(dir, "proxy.lock"), false)
	if err != nil {
		return fmt.Errorf("cannot launch Proxy: %w", err)
	}
	defer lease.Close()
	s, err = loadSession(dir)
	if err != nil {
		return err
	}
	if err := reconcile(dir, s, ""); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	c, _, err := loadConfig(s.Project.Path, os.Getenv("AUTODEV_CONFIG_FILE"))
	if err != nil {
		return err
	}
	executable, err := executableFor(s.Agent, c)
	if err != nil {
		return err
	}
	tree := integration(dir)
	if err := verifyProxyDir(dir, s); err != nil {
		return err
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	owner, err := identity(os.Getpid())
	if err != nil {
		return err
	}
	control := proxyProcess{Token: newID(), Owner: owner}
	controlPath := filepath.Join(dir, "proxy.json")
	if s.Agent == dshAgent {
		s, err = recoverDSHBinding(dir, s, recoverMode)
		if err != nil {
			return err
		}
	}
	if err := writeJSON(controlPath, control); err != nil {
		return err
	}
	defer revokeDesktop(dir, control.Token)
	instructions := proxyInstructions(s.Agent, c)
	if s.Project.Common == "" {
		instructions += fmt.Sprintf("\nThe user started AutoDev in %q. Resolve user-supplied relative paths against that directory and pass absolute paths to managed commands.", s.StartDir)
		instructions += "\nThe Proxy working directory is a plain session directory. Use repo add to associate authorized Git repositories and specify --repo for Git work when the task or run does not already identify the repository."
	}
	if recoverMode {
		instructions += recoveryContext(dir, s)
	}
	if err := withState(dir, func() error {
		current, err := loadSession(dir)
		if err != nil || current.Intent != "pause" {
			return err
		}
		current.Intent = ""
		return saveSession(dir, current)
	}); err != nil {
		return err
	}
	if s.Agent == dshAgent {
		if os.Getenv("AUTODEV_NATIVE_AUTO_REVIEW") == "1" {
			return errDSHAutoReview
		}
		return runDSHProxy(dir, s, c, bin, executable, instructions, control, lease, recoverMode)
	}
	// Codex 0.178 checks --add-dir against previously saved roots on resume.
	// Supply the same workspace-write configuration for new and existing threads.
	roots := "sandbox_workspace_write.writable_roots=[" + strconv.Quote(dir) + "]"
	if s.Proxy == "" || recoverMode {
		createOverrides := []string{"-c", roots}
		if os.Getenv("AUTODEV_NATIVE_AUTO_REVIEW") == "1" {
			createOverrides = append(createOverrides, "-c", `approvals_reviewer="auto_review"`)
		}
		id, err := openProxyThread(executable, tree, s.ID, createOverrides, instructions)
		if err != nil {
			return err
		}
		s, err = recordProxyID(dir, id)
		if err != nil {
			return err
		}
	}
	if !threadID.MatchString(s.Proxy) {
		return errors.New("invalid saved Codex thread ID; use resume --recover")
	}
	args := []string{"resume", "-C", tree, "-c", roots,
		"-c", "developer_instructions=" + strconv.Quote(instructions), s.Proxy}
	if os.Getenv("AUTODEV_NATIVE_AUTO_REVIEW") == "1" {
		args = append([]string{args[0], "--approve-for-me"}, args[1:]...)
	}
	cmd := exec.Command(executable, args...)
	cmd.Dir = tree
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = roleEnv("proxy", dir, bin)
	if err := startLeased(cmd, []*os.File{lease}, leaseOnly); err != nil {
		return err
	}
	control.Child, err = identity(cmd.Process.Pid)
	if err == nil {
		err = writeJSON(controlPath, control)
	}
	if err != nil {
		interruptChild(cmd)
	}
	waitErr := cmd.Wait()
	printProxyResumeHint(s.ID, waitErr != nil)
	if err != nil {
		return err
	}
	return waitErr
}

func printProxyResumeHint(id string, abnormal bool) {
	start, next := "\n", "\n"
	if abnormal {
		if terminal(os.Stderr) {
			// The terminal clamps the cursor to the bottom of the screen. Scroll
			// past the old TUI and use CR explicitly if output is still in raw mode.
			next = "\r\n\x1b[2K"
			start = "\x1b[9999;1H" + next
		}
	}
	fmt.Fprintf(os.Stderr, "%sTo continue with AutoDev, run:%s  autodev resume %s%s", start, next, id, next)
}

func recordProxyID(dir, id string) (Session, error) {
	var current Session
	err := withState(dir, func() error {
		var err error
		current, err = loadSession(dir)
		if err != nil || current.Proxy == id {
			return err
		}
		if current.Proxy != "" {
			current.Previous = append(current.Previous, current.Proxy)
		}
		current.Proxy = id
		return saveSession(dir, current)
	})
	return current, err
}

func recoveryContext(dir string, s Session) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\nUse repo list to locate the session integration worktrees.\nThis is a replacement for Proxy thread %s. Use actual records in %s. Do not recreate tasks, rerun completed Git operations, or restart canceled work.", s.Proxy, dir)
	for id, outcome := range remoteAttention(dir) {
		fmt.Fprintf(&b, "\nRemote %s has %s. Read remote result before replying.", id, outcome)
	}
	for _, n := range integrations(dir) {
		if (n.Kind == "requirement" || n.Kind == "acceptance" || n.Kind == "pause") && b.Len() < 12000 {
			repo := n.Repo
			if repo == "" {
				repo = "session"
				if s.Project.Common != "" {
					repo = "primary"
				}
			}
			fmt.Fprintf(&b, "\n%s (%s %s): %.1000s", n.Kind, repo, n.Commit, n.Text)
		}
	}
	return b.String()
}

func inspect(dir string, s Session) error {
	var states []RunStatus
	for _, id := range subdirs(filepath.Join(dir, "runs")) {
		r, err := loadRun(dir, id)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			continue
		}
		state, err := runStatus(dir, r)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			continue
		}
		states = append(states, state)
	}
	var commit, issue string
	if s.Project.Common != "" {
		var err error
		commit, err = head(integration(dir))
		if err != nil {
			issue = err.Error()
		}
	}
	allowances := map[string]remedyAllowance{}
	taskDir := filepath.Join(dir, "tasks")
	tasks, err := os.ReadDir(taskDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, entry := range tasks {
		name := strings.TrimSuffix(entry.Name(), ".json")
		if entry.IsDir() || name == entry.Name() || !identifier.MatchString(name) {
			continue
		}
		var task Task
		if readJSON(taskPath(dir, name), &task) == nil && task.ID == name && len(task.RemedyGrants) > 0 {
			_, used, _ := workerRepairUsage(dir, task)
			allowances[task.ID] = authorizedRemedies(task, used)
		}
	}
	return emit(map[string]any{"report": sessionReport(dir, s, states, commit), "remote_attention": remoteAttention(dir), "delegations": subdirs(filepath.Join(dir, "delegations")), "remedy_allowances": allowances, "session": s, "proxy_status": proxyStatus(dir), "integration": integration(dir), "head": commit, "git_issue": issue, "executions": states, "notes": integrations(dir), "repositories": repositories(dir, s)})
}

func stopSession(dir string, s Session, intent string) error {
	if err := withState(dir, func() error {
		current, err := loadSession(dir)
		if err != nil {
			return err
		}
		if current.Delegation != "" && intent == "pause" {
			if current.Intent == "cancel" || current.Intent == "abandon" {
				return errors.New("terminal delegation cannot be paused")
			}
			// Fence even a second pause that supersedes an in-flight resume.
			current.PauseID = newID()
		}
		current.Intent = intent
		return saveSession(dir, current)
	}); err != nil {
		return err
	}
	var issues []error
	for _, id := range subdirs(filepath.Join(dir, "runs")) {
		r, err := loadRun(dir, id)
		if err == nil && (r.Role == "worker" || r.Role == "reviewer" || r.Role == "desktop" || r.Role == "proxy" || r.Role == "verify") {
			err = stopRun(dir, r, intent)
		}
		if err != nil {
			issues = append(issues, err)
		}
	}
	var control proxyProcess
	if readJSON(filepath.Join(dir, "proxy.json"), &control) == nil && control.Child.alive() {
		issues = append(issues, revokeDesktop(dir, control.Token))
		err := control.Child.interrupt()
		if err != nil && !errors.Is(err, os.ErrProcessDone) {
			issues = append(issues, err)
		}
	}
	if s.Delegation == "" {
		issues = append(issues, reconcile(dir, s, intent))
	}
	return errors.Join(issues...)
}
