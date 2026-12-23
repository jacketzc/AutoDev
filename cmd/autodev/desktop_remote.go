package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// No command, environment, path or permission can be supplied over SSH.
type desktopRequest struct {
	Session, Proxy, Commit, Scope, Request, Client string
	Pulse                                          bool
}
type desktopEvidence struct {
	Proxy, Commit, Tree, Scope, Run, Conclusion, Reason string
	Exit                                                *int `json:",omitempty"`
}
type desktopBinding struct {
	Server, Runner, Child     process
	Ticket, Key, Commit, Tree string
	Command                   []string
}
type desktopCall struct {
	Request            desktopRequest
	Ticket, Run, Issue string
	Last               time.Time
}

const desktopTTL = 6 * time.Second

func recent(t time.Time, limit time.Duration) bool {
	age := time.Since(t)
	return age >= 0 && age < limit
}

func (q desktopRequest) runID() string { return "ui-" + hashKey(q.Proxy+"\n"+q.Request) }

func (e desktopEvidence) terminal() bool {
	return identifier.MatchString(e.Run) && strings.HasPrefix(e.Run, "ui-") && identifier.MatchString(e.Scope) && e.Exit != nil &&
		(e.Conclusion == "PASS" && *e.Exit == 0 || e.Conclusion == "FAIL" && *e.Exit > 0)
}

// Keep only terminal Runs for this Proxy, including the previous single-result
// format. A later denial must not erase a check that actually ran.
func (d *delegation) recordDesktop(e desktopEvidence) {
	if old := d.Desktop; old != nil && old.Proxy == d.Last.Run && old.terminal() {
		if d.DesktopResults == nil {
			d.DesktopResults = make(map[string]desktopEvidence)
		}
		d.DesktopResults[old.Run] = *old
	}
	if e.terminal() {
		// A replay of an older request must not reorder checks of this scope.
		if _, seen := d.DesktopResults[e.Run]; !seen && e.Proxy == d.Last.Run && e.Commit == d.Last.Base {
			d.remember(d.Last, "desktop "+e.Scope, e.Run, nil)
		}
		delete(d.DesktopResults, e.Run)
	}
	d.Desktop = &e
}

func controlDesktop(dir string, s Session, args []string) error {
	if len(args) != 3 || !identifier.MatchString(args[1]) || !identifier.MatchString(args[2]) {
		return errors.New("expected remote desktop ID SCOPE REQUEST_ID")
	}
	id := args[0]
	d, err := readDelegation(dir, id)
	if err != nil {
		return err
	}
	last := d.Last
	req := desktopRequest{Session: last.Session, Proxy: last.Run, Commit: last.Base, Scope: args[1], Request: args[2], Client: newID()}
	e := desktopEvidence{Proxy: req.Proxy, Commit: req.Commit, Scope: req.Scope, Run: req.runID(), Conclusion: "PENDING", Reason: "need active delegated Verify Proxy"}
	offline := false
	if s.Intent == "" && d.Pending == nil && last.Mode == "verify" && last.Check == "" && last.Run != "" && last.Intent == "" {
		startDeadline := time.Now().Add(2 * desktopTTL)
		for {
			ctx, cancel := context.WithTimeout(context.Background(), desktopTTL)
			r, err := exchangeData(ctx, d.Host, remoteRequest{Action: "desktop", ID: id, Key: d.Task.Key, Desktop: &req}, nil, "")
			cancel()
			if err != nil {
				e.Reason = "connection lost; verify stop and obtain fresh authorization"
				offline = true
				break
			}
			if r.Error != "" || r.Desktop == nil || r.Session != req.Session || r.Desktop.Run != req.runID() || r.Desktop.Commit != req.Commit || r.Desktop.Proxy != req.Proxy || r.Desktop.Scope != req.Scope {
				e.Reason = "unconfirmed desktop request; inspect receiver"
				break
			}
			e = *r.Desktop
			if r.Status == "starting" && time.Now().After(startDeadline) {
				e.Reason = "desktop receiver did not acknowledge launch; check the target before retrying"
				break
			}
			if r.Status != "running" && r.Status != "starting" {
				break
			}
			req.Pulse = true
			time.Sleep(time.Second)
		}
	}
	root := filepath.Join(dir, "delegations", id)
	gate, err := lock(filepath.Join(root, "lock"), true)
	if err != nil {
		return err
	}
	defer gate.Close()
	current, err := readDelegation(dir, id)
	if err != nil {
		return err
	}
	if current.Task.Key == d.Task.Key && current.Last.Run == last.Run {
		current.recordDesktop(e)
		if offline {
			current.Connection = "offline"
		}
		if err := writeJSON(filepath.Join(root, "state.json"), current); err != nil {
			return err
		}
	}
	return emit(e)
}

// The fixed SSH entry may leave one short-lived request for the logged-in
// process. It cannot create a grant, start a Runner, or renew an expired call.
func (p receiverPolicy) forwardDesktop(dir string, s Session, item receipt, q remoteRequest, r *remoteResponse) error {
	a := *q.Desktop
	if !identifier.MatchString(a.Scope) || !identifier.MatchString(a.Request) || !identifier.MatchString(a.Client) || !fullCommit.MatchString(a.Commit) {
		return errors.New("invalid desktop request")
	}
	r.Status, r.Session = "pending", s.ID
	e := &desktopEvidence{Proxy: a.Proxy, Commit: a.Commit, Scope: a.Scope, Run: a.runID(), Conclusion: "PENDING", Reason: "active Verify Proxy or candidate mismatch"}
	r.Desktop = e
	if a.Session != s.ID || a.Proxy != item.Run || item.Mode != "verify" || item.Check != "" || item.Base != a.Commit || s.Intent != "" {
		return nil
	}
	if !p.permitsDesktop(item.Task.Repo, s.Project) {
		e.Reason = "desktop project no longer authorized"
		return revokeDesktop(dir, item.Run)
	}
	return withState(dir, func() error {
		status := "starting"
		if run, err := loadRun(dir, e.Run); err == nil {
			status = "running"
			if run.Role != "desktop" || run.From != a.Proxy || run.Task != a.Scope || run.Base != a.Commit {
				e.Reason = "desktop request ID conflict"
				return nil
			}
			state, err := runStatus(dir, run)
			if err != nil {
				return err
			}
			if !active(state) {
				e.Tree, _ = treeID(run.Tree, run.Base)
				e.Reason = "check interrupted, revoked or evidence missing"
				result := state.Result
				if result != nil && !result.Stopped && result.Exit >= 0 {
					e.Exit = &result.Exit
					if result.BeforeLaunch || result.Issue != "" || result.Head != run.Base || result.Dirty || verifyRunTree(dir, s, run) != nil || verifySource(run.Tree, run.Base) != nil || e.Tree == "" {
						e.Reason = "candidate changed or incomplete evidence"
					} else if result.Exit != 0 {
						e.Conclusion, e.Reason = "FAIL", "desktop check failed"
					} else if result.Error == "" {
						e.Conclusion, e.Reason = "PASS", ""
					}
				}
				r.Status = "finished"
				return nil
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		path := filepath.Join(dir, "desktop-call.json")
		var old desktopCall
		err := readJSON(path, &old)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if old.Run == e.Run && old.Issue != "" {
			e.Reason = old.Issue
			return nil
		}
		var g desktopGrant
		if readJSON(filepath.Join(dir, "desktop.json"), &g) != nil || g.Managed == nil || g.Token != item.Run || g.Scope != a.Scope || g.Managed.Key != q.Key || g.Managed.Commit != a.Commit {
			e.Reason = "no matching grant; start serve --desktop on an unlocked local desktop and explicitly authorize"
			return nil
		}
		b := g.Managed
		if !b.Server.alive() || !b.Runner.alive() || !b.Child.alive() {
			e.Reason = "desktop receiver or Proxy exited"
			return nil
		}
		if g.Used != "" && g.Used != e.Run {
			e.Reason = "temporary grant already consumed"
			return nil
		}
		if old.Ticket == b.Ticket {
			if old.Run == e.Run {
				if old.Request.Client != a.Client || old.Request.Scope != a.Scope || !recent(old.Last, desktopTTL) {
					e.Reason = "request already reserved or expired"
					return nil
				}
			} else {
				var previous Result
				if readJSON(filepath.Join(runDir(dir, old.Run), "result.json"), &previous) != nil || previous.Stopped || old.Issue != "" {
					e.Reason = "desktop occupied or previous request interrupted; verify grant"
					return nil
				}
				if a.Pulse {
					e.Reason = "stale desktop heartbeat"
					return nil
				}
			}
		} else if a.Pulse {
			e.Reason = "authorization changed"
			return nil
		}
		if !a.Pulse && old.Run != e.Run {
			if _, err := os.Stat(runDir(dir, e.Run)); !errors.Is(err, os.ErrNotExist) {
				e.Reason = "request ID already reserved"
				return nil
			}
		}
		r.Status, e.Reason, e.Tree = status, "waiting for managed desktop check", b.Tree
		return writeJSON(path, desktopCall{Request: a, Ticket: b.Ticket, Run: e.Run, Last: time.Now()})
	})
}

// A delegated Proxy can only observe a named check. It cannot enqueue one.
func waitDesktop(s Session, scope string) error {
	if !identifier.MatchString(scope) {
		return errors.New("invalid scope")
	}
	dir := filepath.Join(storage(), s.ID)
	var item receipt
	if readJSON(receiptPath(s.Delegation), &item) != nil || item.Session != s.ID || item.Mode != "verify" || item.Check != "" {
		return errors.New("missing active Verify receipt")
	}
	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) {
		var c desktopCall
		if readJSON(filepath.Join(dir, "desktop-call.json"), &c) == nil && c.Request.Proxy == item.Run && c.Request.Scope == scope {
			if c.Issue != "" {
				return errors.New(c.Issue)
			}
			var res Result
			if readJSON(filepath.Join(runDir(dir, c.Run), "result.json"), &res) == nil {
				if res.Stopped || res.Error != "" || res.Exit != 0 || res.Head != item.Base || res.Dirty || res.Issue != "" {
					return errors.New("desktop check not passed; inspect runs/" + c.Run)
				}
				return emit(map[string]string{"check": scope, "run": c.Run, "commit": res.Head})
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return errors.New("PENDING: desktop check not observed")
}

func receiptPath(id string) string { return filepath.Join(dataRoot(), "received", hashKey(id)) }

// The grant and launch already resolved a unique checkout. Check membership
// without enumerating every repository on each SSH pulse or service tick.
func (p receiverPolicy) permitsDesktop(repo string, project Project) bool {
	path, err := canonical(project.Path)
	if err != nil || path != project.Path || project.Common != filepath.Join(path, ".git") || checkDirectory(project.Common) != nil {
		return false
	}
	if mapped, ok := p.Projects[repo]; ok {
		return filepath.IsAbs(mapped) && filepath.Clean(mapped) == path
	}
	allowed := false
	for _, root := range p.Roots {
		resolved, err := canonical(root)
		if !filepath.IsAbs(root) || err != nil {
			return false
		}
		allowed = allowed || resolved == filepath.Dir(path)
	}
	return allowed
}

func (p *receiverPolicy) desktopPolicy(s Session, repo, scope string) (string, []string, error) {
	if readJSON(filepath.Join(configRoot(), "receiver.json"), p) != nil || !p.Enabled || !p.permitsDesktop(repo, s.Project) {
		return "", nil, errors.New("receiver disabled or project no longer authorized")
	}
	args := p.DesktopChecks[repo][scope]
	if len(args) == 0 || !filepath.IsAbs(args[0]) {
		return "", nil, errors.New("scope requires a trusted absolute DesktopChecks executable")
	}
	c, global, err := loadConfig(s.Project.Path, "")
	if err != nil || c.Desktop == "disabled" || global.Desktop == "disabled" {
		return "", nil, errors.New("desktop disabled or invalid configuration")
	}
	mode := c.Desktop
	if global.Desktop == "temporary" {
		mode = "temporary"
	}
	return mode, args, nil
}

type desktopService struct {
	dir    string
	s      Session
	proxy  Run
	grant  desktopGrant
	policy receiverPolicy
	probe  func() bool
}

func (v *desktopService) authorize(a []string) error {
	if len(a) != 4 || !identifier.MatchString(a[0]) || !identifier.MatchString(a[1]) || !fullCommit.MatchString(a[2]) || !identifier.MatchString(a[3]) {
		return errors.New("expected grant DELEGATION PROXY_RUN COMMIT SCOPE")
	}
	if v.dir != "" {
		if v.grant.Managed.Child.alive() {
			return errors.New("revoke current grant first")
		}
		if err := v.revoke(); err != nil {
			return err
		}
	}
	if !v.probe() {
		return errors.New("desktop locked, unavailable or login cannot be verified")
	}
	var item receipt
	if readJSON(receiptPath(a[0]), &item) != nil || item.Task.ID != a[0] || item.Run != a[1] || item.Base != a[2] || item.Mode != "verify" || item.Check != "" {
		return errors.New("need matching active Verify delegation")
	}
	dir, s, err := sessionID(item.Session)
	if err != nil || s.Agent != codexAgent || s.Delegation != a[0] || s.Intent != "" || s.DelegationMode != "verify" {
		return errors.New("inactive delegation")
	}
	var policy receiverPolicy
	mode, args, err := policy.desktopPolicy(s, item.Task.Repo, a[3])
	if err != nil {
		return err
	}
	proxy, err := loadRun(dir, item.Run)
	if err != nil || proxy.Role != "proxy" || proxy.Mode != "verify" || proxy.Base != item.Base || verifyRunTree(dir, s, proxy) != nil || verifySource(proxy.Tree, item.Base) != nil {
		return errors.New("unverified Proxy worktree")
	}
	project, err := policy.resolve(item.Task.Repo, item.Base)
	if err != nil || project.Common != s.Project.Common {
		return errors.New("repository no longer authorized")
	}
	state, err := runStatus(dir, proxy)
	var child process
	if err != nil || state.Status != "running" || state.Identity == nil || proxyStatus(dir) != "active" || readJSON(filepath.Join(runDir(dir, item.Run), "child.json"), &child) != nil || !child.alive() {
		return errors.New("cannot prove active Proxy")
	}
	server, err := identity(os.Getpid())
	if err != nil {
		return err
	}
	tree, err := treeID(proxy.Tree, item.Base)
	if err != nil {
		return err
	}
	binding := &desktopBinding{Server: server, Runner: *state.Identity, Child: child, Ticket: newID(), Key: item.Task.Key, Commit: item.Base, Tree: tree, Command: args}
	grant := desktopGrant{Token: item.Run, Scope: a[3], Mode: mode, Managed: binding}
	if err := withState(dir, func() error { return writeJSON(filepath.Join(dir, "desktop.json"), grant) }); err != nil {
		return err
	}
	v.dir, v.s, v.proxy, v.grant, v.policy = dir, s, proxy, grant, policy
	fmt.Fprintf(os.Stderr, "Authorized %s %s on %s at %s (%s)\n", mode, a[3], a[0], item.Base, tree)
	return nil
}

func (v *desktopService) revoke() error {
	if v.dir == "" {
		return nil
	}
	err := revokeDesktop(v.dir, v.grant.Token)
	v.dir = ""
	return err
}

func serveDesktop() error {
	if os.Getenv("AUTODEV_ROLE") != "" || os.Getenv("AUTODEV_SESSION") != "" || os.Getenv("SSH_CONNECTION") != "" || !terminal(os.Stdin) || !desktopAvailable() {
		return errors.New("PENDING: use a local terminal on a logged-in, unlocked desktop")
	}
	root, err := runtimeDir()
	if err != nil {
		return err
	}
	guard, err := lock(filepath.Join(root, "desktop-service"), false)
	if err != nil {
		return err
	}
	defer guard.Close()
	v := desktopService{probe: desktopAvailable}
	defer v.revoke()
	lines := make(chan string)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
	}()
	fmt.Fprintln(os.Stderr, "No grant. Enter grant DELEGATION PROXY_RUN COMMIT SCOPE | revoke | quit")
	ticker := time.NewTicker(350 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case line, ok := <-lines:
			if !ok || line == "quit" {
				return nil
			}
			words := strings.Fields(line)
			switch {
			case line == "revoke":
				err = v.revoke()
			case len(words) > 0 && words[0] == "grant":
				err = v.authorize(words[1:])
			default:
				err = errors.New("expected grant, revoke or quit")
			}
		case <-ticker.C:
			if v.dir == "" {
				continue
			}
			err = v.tick()
			if err != nil {
				err = errors.Join(err, v.revoke())
			}
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "PENDING:", err)
		}
	}
}

func (v *desktopService) tick() error {
	dir, g := v.dir, v.grant
	b := g.Managed
	var item receipt
	var c desktopCall
	path := filepath.Join(dir, "desktop-call.json")
	if readJSON(path, &c) != nil || c.Ticket != b.Ticket || c.Issue != "" {
		return nil
	}
	var res Result
	if readJSON(filepath.Join(runDir(dir, c.Run), "result.json"), &res) == nil {
		if res.Stopped {
			return errors.New("desktop operation stopped; grant expired")
		}
		return nil
	}
	if !b.Child.alive() || !b.Runner.alive() || stopRequested(runDir(dir, g.Token)) || readJSON(receiptPath(v.s.Delegation), &item) != nil || item.Run != g.Token || item.Task.Key != b.Key || item.Session != v.s.ID {
		return errors.New("Proxy exited or delegation changed")
	}
	if !recent(c.Last, desktopTTL) {
		return errors.New("controller heartbeat expired")
	}
	if !v.probe() {
		return errors.New("desktop locked or unavailable")
	}
	var policy receiverPolicy
	repo := item.Task.Repo
	mode, args, err := policy.desktopPolicy(v.s, repo, g.Scope)
	if err != nil || mode != g.Mode || !slices.Equal(args, b.Command) {
		return errors.New("desktop policy changed")
	}
	// A changed discovery policy may have introduced an ambiguous checkout.
	if policy.Projects[repo] != v.policy.Projects[repo] || !slices.Equal(policy.Roots, v.policy.Roots) {
		project, err := policy.resolve(repo, b.Commit)
		if err != nil || project.Common != v.s.Project.Common {
			return errors.New("repository no longer authorized")
		}
		v.policy = policy
	}
	if run, err := loadRun(dir, c.Run); err == nil {
		status, err := runStatus(dir, run)
		if err != nil || status.Status == "interrupted" {
			return errors.New("desktop Runner interrupted")
		}
		return v.publishHealth()
	}
	return withState(dir, func() error {
		var current desktopCall
		if readJSON(path, &current) != nil || current.Run != c.Run || current.Ticket != b.Ticket || current.Issue != "" {
			return errors.New("request changed")
		}
		if err := v.start(current); err != nil {
			current.Issue = err.Error()
			return errors.Join(err, writeJSON(path, current))
		}
		return nil
	})
}

type desktopHealth struct {
	Ticket string
	At     time.Time
}

func (v *desktopService) publishHealth() error {
	return writeJSON(filepath.Join(v.dir, "desktop-health.json"), desktopHealth{v.grant.Managed.Ticket, time.Now()})
}

func (v *desktopService) start(call desktopCall) error {
	dir, g, p := v.dir, v.grant, v.proxy
	b := g.Managed
	q := call.Request
	if q.Proxy != p.ID || q.Scope != g.Scope || q.Session != v.s.ID || q.Commit != p.Base || call.Run != q.runID() || !recent(call.Last, desktopTTL) {
		return errors.New("desktop request expired or mismatched")
	}
	var grant desktopGrant
	if readJSON(filepath.Join(dir, "desktop.json"), &grant) != nil || grant.Managed == nil || grant.Managed.Ticket != b.Ticket || grant.Used != "" || g.Used != "" {
		return errors.New("authorization revoked or consumed")
	}
	root, err := runtimeDir()
	if err != nil {
		return err
	}
	guard, err := lock(filepath.Join(root, "desktop"), false)
	if err != nil {
		return errors.New("desktop occupied")
	}
	defer guard.Close()
	tree, err := treeLock(p.Tree)
	if err != nil {
		return errors.New("candidate in use")
	}
	defer tree.Close()
	s, err := loadSession(dir)
	var policy receiverPolicy
	var item receipt
	if err != nil || readJSON(receiptPath(v.s.Delegation), &item) != nil || item.Run != p.ID || item.Task.Key != b.Key || item.Session != v.s.ID ||
		readJSON(filepath.Join(configRoot(), "receiver.json"), &policy) != nil || !policy.Enabled {
		return errors.New("desktop delegation or policy changed")
	}
	project, err := policy.resolve(item.Task.Repo, p.Base)
	if err != nil || project.Common != v.s.Project.Common || s.Intent != "" || verifyRunTree(dir, s, p) != nil || verifySource(p.Tree, p.Base) != nil || !b.Runner.alive() || !b.Child.alive() || !v.probe() {
		return errors.New("desktop, Proxy or candidate no longer verified")
	}
	if !recent(call.Last, desktopTTL) {
		return errors.New("controller heartbeat expired")
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	r := Run{Role: "desktop", Mode: "verify", ID: call.Run, Task: g.Scope, From: p.ID, ProxyToken: p.ID, Owner: b.Server, Tree: p.Tree, Base: p.Base, Head: p.Base, Args: b.Command, Started: time.Now(), DesktopTicket: b.Ticket}
	if g.Mode == "temporary" {
		v.grant.Used = r.ID
		grant.Used = r.ID
		if err := writeJSON(filepath.Join(dir, "desktop.json"), grant); err != nil {
			return err
		}
	}
	// Synchronous Git and desktop checks can outlast a health interval.
	// Publish only after rechecking the request and immediately before launch.
	if err := v.publishHealth(); err != nil {
		return err
	}
	return launch(dir, r, roleEnv("desktop", dir, bin), guard, tree)
}

// Runner checks both independent liveness signals. A completed SSH command
// alone says nothing about connectivity. Old heartbeats cannot revive a run.
func checkManagedDesktop(dir string, r Run) error {
	var g desktopGrant
	var c desktopCall
	var health desktopHealth
	// Use the existing directory-relative reader. On Windows these handles
	// share delete access with atomic heartbeat replacement.
	root, err := openUsageRoot(dir)
	if err != nil {
		return errors.New("desktop session unavailable")
	}
	defer root.Close()
	if readUsageJSON(root, "desktop.json", &g) != nil || g.Managed == nil || g.Token != r.From || g.Scope != r.Task ||
		g.Managed.Ticket != r.DesktopTicket || g.Managed.Server != r.Owner || g.Managed.Commit != r.Base || !slices.Equal(g.Managed.Command, r.Args) ||
		g.Mode == "temporary" && g.Used != r.ID {
		return errors.New("desktop grant unavailable or changed")
	}
	if !g.Managed.Child.alive() || !g.Managed.Runner.alive() || stopRequested(runDir(dir, r.From)) {
		return errors.New("desktop Proxy exited or stopping")
	}
	if readUsageJSON(root, "desktop-call.json", &c) != nil || c.Ticket != g.Managed.Ticket || c.Run != r.ID {
		return errors.New("desktop request unavailable or changed")
	}
	if !recent(c.Last, desktopTTL) {
		return fmt.Errorf("invalid request age %v", time.Since(c.Last))
	}
	if readUsageJSON(root, "desktop-health.json", &health) != nil || health.Ticket != c.Ticket {
		return errors.New("desktop health unavailable or changed")
	}
	if !recent(health.At, 3*time.Second) {
		return fmt.Errorf("invalid health age %v", time.Since(health.At))
	}
	return nil
}
