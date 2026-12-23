package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

func replyDigest(q remoteRequest) string {
	if q.Mode == "" && q.Base == "" {
		return hashKey(q.Text)
	}
	raw, _ := json.Marshal([]string{q.Text, q.Mode, q.Check, q.Base})
	return hashKey(string(raw))
}

// One slot per receiver session, candidate and check in this delegation.
// A zero exit still needs a matching verified file. A nil exit supersedes
// older evidence without claiming a result.
type checkReceipt struct {
	Run, Tree, Platform string
	Exit                *int `json:",omitempty"`
}

func (r remoteResponse) checkKey(name string) string {
	return r.Session + "/" + r.Base + "/" + name
}

func (d *delegation) remember(r remoteResponse, name, run string, exit *int) {
	if d.LatestChecks == nil {
		d.LatestChecks = make(map[string]checkReceipt)
	}
	d.LatestChecks[r.checkKey(name)] = checkReceipt{run, r.Tree, r.Platform, exit}
}

func (d *delegation) rememberFixed(r remoteResponse) {
	if r.Mode != "verify" || !identifier.MatchString(r.Check) || !identifier.MatchString(r.Session) ||
		!identifier.MatchString(r.Run) || r.ID != d.Task.ID || r.Key != d.Task.Key || !fullCommit.MatchString(r.Base) {
		return
	}
	var exit *int
	failed := r.Status == "failed" && r.Outcome == "failed" && r.Exit != nil && *r.Exit > 0 &&
		!r.Stopped && r.Intent == "" && !r.Dirty && !r.BeforeLaunch && r.Error == ""
	if r.Version == remoteProtocol && r.Head == r.Base && (r.confirms(d.Task) || failed) {
		exit = r.Exit
	}
	d.remember(r, r.Check, r.Run, exit)
}

// Older state has only one ordered receipt preceding Last. Do not guess
// the order of older attempts from the names or timestamps of proof files.
func (d *delegation) restorePreviousCheck() {
	if r := d.LastResult; r != nil && d.LatestChecks[r.checkKey(r.Check)].Run == "" {
		d.rememberFixed(*r)
	}
}

func (d *delegation) record(r remoteResponse) {
	if r.Usage != nil {
		d.Usage = r.Usage
	}
	// Both replies and polling serialize accepted snapshots under the
	// delegation lock. A refresh of the same Run never changes their order.
	if d.Last.Run != r.Run {
		d.restorePreviousCheck()
		d.rememberFixed(d.Last)
		d.rememberDesktopFailures()
		if d.Last.Run != "" && (d.Last.Status == "finished" || d.Last.Status == "failed" || d.Last.Status == "stopped") {
			previous := d.Last
			d.LastResult = &previous
		}
		d.Desktop, d.DesktopResults = nil, nil
	}
	d.Last = r
}

func delegationIDs(dir string) []string {
	var ids []string
	for _, id := range subdirs(filepath.Join(dir, "delegations")) {
		if _, err := os.Stat(filepath.Join(dir, "delegations", id, "state.json")); !errors.Is(err, os.ErrNotExist) {
			ids = append(ids, id)
		}
	}
	return ids
}

func readDelegation(dir, id string) (delegation, error) {
	var d delegation
	if !identifier.MatchString(id) || !filepath.IsLocal(id) {
		return d, errors.New("invalid delegation ID")
	}
	root, err := openUsageRoot(dir)
	if err != nil {
		return d, err
	}
	defer root.Close()
	f, err := openUsagePath(root, filepath.Join("delegations", id, "state.json"), false)
	if err != nil {
		return d, err
	}
	defer f.Close()
	// A task, pending request and two responses may each fill a control frame.
	dec := json.NewDecoder(io.LimitReader(f, 6*remoteLimit))
	if dec.Decode(&d) != nil || dec.Decode(new(any)) != io.EOF || d.Task.ID != id || !hostAlias.MatchString(d.Host) {
		return d, errors.New("unknown or damaged delegation")
	}
	return d, nil
}

// Each host makes progress independently. Never retry a submit or a reply here.
func reconcile(dir string, s Session, intent string) error {
	if s.Delegation != "" || s.Agent != codexAgent {
		return nil
	}
	ids := delegationIDs(dir)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, len(ids))
	for _, id := range ids {
		go func() {
			a := []string{"status", id}
			if intent != "" {
				a = []string{"stop", id, intent}
			}
			err := controlRemote(ctx, dir, s, a, false)
			if err != nil {
				err = fmt.Errorf("%s: %w", id, err)
			}
			done <- err
		}()
	}
	var issues []error
	for range ids {
		issues = append(issues, <-done)
	}
	return errors.Join(issues...)
}

type nodeUsage struct {
	Coverage string     `json:"coverage"`
	Observed tokenUsage `json:"observed"`
}

// Each receiver session owns one cumulative snapshot, independent of the
// number of replies, waits, exports and confirmations.
func usageByNode(report usageReport) map[string]nodeUsage {
	dir := filepath.Join(storage(), report.Session)
	nodes := map[string]nodeUsage{}
	seen := map[string]bool{}
	overflow := map[string]bool{}
	for _, id := range delegationIDs(dir) {
		d, err := readDelegation(dir, id)
		if err != nil {
			continue
		}
		key := d.Host + "/" + d.Last.Session
		u := nodes[d.Host]
		u.Coverage = "unknown"
		if !seen[key] && d.Last.Session != "" && d.Usage != nil && d.Usage.Observed.validate() {
			seen[key] = true
			if !overflow[d.Host] {
				counts := u.Observed.add(d.Usage.Observed.tokenCounts)
				overflow[d.Host] = counts.Total == nil
				if overflow[d.Host] {
					u.Observed = tokenUsage{}
				} else {
					u.Observed = counts.usage()
				}
			}
		}
		if u.Observed.Total != nil {
			u.Coverage = "partial"
		}
		nodes[d.Host] = u
	}
	if len(nodes) > 0 {
		nodes["(local)"] = nodeUsage{report.Coverage, report.Observed}
	}
	return nodes
}

type checkLine struct {
	Host, Platform, Check, Conclusion, Reason, Evidence string
	Commit, Tree                                        string
}
type nodeLine struct {
	PreviousResult                           *remoteResponse `json:",omitempty"`
	Host, Connection, Pending, Gap, Question string
	Last                                     remoteResponse
	Desktop                                  *desktopEvidence `json:",omitempty"`
}
type candidateReport struct {
	Commit, Tree, HumanAcceptance string
	Nodes                         map[string]nodeLine
	Checks                        []checkLine
}

// Confirmation files prove success, never which attempt ran last.
func (d delegation) confirmedChecks(dir, commit, tree string, local map[string]bool) map[string]string {
	if len(local) == 0 {
		return nil
	}
	root, err := openUsageRoot(dir)
	if err != nil {
		return nil
	}
	defer root.Close()
	files, err := openUsagePath(root, filepath.Join("delegations", d.Task.ID), true)
	if err != nil {
		return nil
	}
	defer files.Close()
	names, err := files.Readdirnames(-1)
	if err != nil {
		return nil
	}
	slices.Sort(names)
	proofs := map[string]string{}
	for _, name := range names {
		if !strings.HasPrefix(name, "verified-") || !strings.HasSuffix(name, ".json") {
			continue
		}
		var proof verificationProof
		if readUsageJSON(files, name, &proof) != nil || proof.Host != d.Host || proof.Commit != commit || proof.Tree != tree ||
			!local[proof.Local] || proof.LocalExit == nil || *proof.LocalExit != 0 {
			continue
		}
		r := proof.Remote
		if name != "verified-"+proof.Local+"-"+r.Run+".json" || proofs[r.Run] != "" || !r.confirms(d.Task) ||
			r.Version != remoteProtocol || r.Session != d.Last.Session || r.Head != commit || r.Tree != tree {
			continue
		}
		if r.Run == d.Last.Run {
			if !sameExecution(r, d.Last) {
				continue
			}
		} else if r.Check == "" || d.LatestChecks[r.checkKey(r.Check)].Run != r.Run {
			continue
		}
		proofs[r.Run] = "delegations/" + d.Task.ID + "/" + name
	}
	return proofs
}

func (d delegation) previousChecks(commit, tree string, proofs map[string]string) []checkLine {
	r := d.Last
	prefix := r.Session + "/" + commit + "/"
	var lines []checkLine
	for _, key := range slices.Sorted(maps.Keys(d.LatestChecks)) {
		name, ok := strings.CutPrefix(key, prefix)
		if !ok || r.Mode == "verify" && r.Base == commit && r.Check == name {
			continue
		}
		saved := d.LatestChecks[key]
		if saved.Run == r.Run || saved.Tree != tree || !identifier.MatchString(saved.Run) {
			continue
		}
		line := checkLine{Host: d.Host, Platform: saved.Platform, Check: name, Commit: commit, Tree: tree,
			Evidence: d.Task.ID + "/" + r.Session + "/runs/" + saved.Run, Conclusion: "PENDING", Reason: "need final Verify and remote confirm"}
		if saved.Exit != nil && *saved.Exit > 0 {
			line.Conclusion, line.Reason = "FAIL", "check failed; inspect runs/"+saved.Run
		} else if strings.HasPrefix(name, "desktop ") {
			continue // Historical desktop evidence cannot authorize or pass another Proxy.
		} else if saved.Exit != nil && *saved.Exit == 0 && proofs[saved.Run] != "" {
			line.Conclusion, line.Reason, line.Evidence = "PASS", "", proofs[saved.Run]
		}
		lines = append(lines, line)
	}
	return lines
}

func (d delegation) desktopResults() map[string]desktopEvidence {
	results := maps.Clone(d.DesktopResults)
	if results == nil {
		results = map[string]desktopEvidence{}
	}
	if e := d.Desktop; e != nil {
		if _, ok := results[e.Run]; !ok || e.terminal() {
			results[e.Run] = *e
		}
	}
	return results
}

// Only failures corroborated by the departing Proxy may survive a Run switch.
func (d *delegation) rememberDesktopFailures() {
	r := d.Last
	if d.Desktop == nil && len(d.DesktopResults) == 0 {
		return
	}
	results := d.desktopResults()
	// Older state has no ordering for multiple terminal runs of one scope.
	count := map[string]int{}
	for _, e := range results {
		if e.terminal() {
			count[e.Scope]++
		}
	}
	for run, e := range results {
		name := "desktop " + e.Scope
		latest := d.LatestChecks[r.checkKey(name)].Run
		if latest != run && !(latest == "" && count[e.Scope] == 1) {
			continue
		}
		if run == e.Run && e.Conclusion == "FAIL" && d.matchesDesktop(e, r.Base, r.Tree) {
			d.remember(r, name, run, e.Exit)
		}
	}
}

func (d delegation) matchesDesktop(e desktopEvidence, commit, tree string) bool {
	r := d.Last
	candidate := r.Mode == "verify" && r.Check == "" && identifier.MatchString(r.Run) &&
		identifier.MatchString(r.Session) && r.ID == d.Task.ID && r.Key == d.Task.Key && r.Base == commit && r.Head == commit && r.Tree == tree
	// A finished FAILED or BLOCKED turn can corroborate a failed check,
	// but only a completed turn may support a pass.
	failed := r.Status == "finished" && (r.Outcome == "failed" || r.Outcome == "blocked") &&
		!r.Stopped && !r.Dirty && !r.BeforeLaunch && r.Intent == "" && r.Error == "" && r.Issue == ""
	return candidate && e.terminal() && e.Proxy == r.Run && e.Commit == commit && e.Tree == tree &&
		(r.completed() || failed && e.Conclusion == "FAIL")
}

func (d delegation) desktopChecks(commit, tree string, reconciled bool) []checkLine {
	r := d.Last
	results := d.desktopResults()
	var lines []checkLine
	for _, run := range slices.Sorted(maps.Keys(results)) {
		e := results[run]
		line := checkLine{Host: d.Host, Platform: r.Platform, Check: "desktop " + e.Scope, Evidence: d.Task.ID + "/" + r.Session + "/runs/" + e.Run, Commit: e.Commit, Tree: e.Tree, Conclusion: e.Conclusion, Reason: e.Reason}
		if line.Conclusion != "PENDING" && (!reconciled || e.Run != run || !d.matchesDesktop(e, commit, tree)) {
			line.Conclusion, line.Reason = "PENDING", "desktop evidence not reconciled for current candidate"
		}
		lines = append(lines, line)
	}
	return lines
}

func sessionReport(dir string, s Session, states []RunStatus, commit string) candidateReport {
	report := candidateReport{Commit: commit, HumanAcceptance: "unrecorded", Nodes: map[string]nodeLine{}}
	tree := integration(dir)
	if commit != "" {
		report.Tree, _ = treeID(tree, commit)
	}
	valid := report.Tree != "" && verifyIntegration(dir, s, "") == nil && verifySource(tree, commit) == nil
	for _, n := range integrations(dir) {
		if valid && n.Kind == "acceptance" && n.Commit == commit && n.Repo == "" {
			report.HumanAcceptance = "recorded; inspect acceptance note"
		}
	}
	local := map[string]bool{}
	for _, st := range states {
		if st.Role != "verify" || st.Tree != tree {
			continue
		}
		c := checkLine{Host: "(local)", Platform: runtime.GOOS + "/" + runtime.GOARCH, Check: strings.Join(st.Args, " "), Evidence: "runs/" + st.ID, Commit: st.Base, Conclusion: "PENDING", Reason: "incomplete check or different candidate"}
		c.Tree, _ = treeID(tree, st.Base)
		if valid && st.Base == commit && st.Status == "finished" && st.Result != nil && !st.Result.Stopped && st.Result.Exit >= 0 {
			r := remoteResponse{Status: st.Status, Head: commit}
			fixedOutcome(st.Run, st, &r)
			if r.completed() {
				c.Conclusion, c.Reason = "PASS", ""
				local[st.ID] = true
			} else {
				c.Conclusion, c.Reason = "FAIL", r.Issue
			}
		}
		report.Checks = append(report.Checks, c)
	}
	if len(report.Checks) == 0 && s.Project.Common != "" {
		report.Checks = append(report.Checks, checkLine{Host: "(local)", Platform: runtime.GOOS + "/" + runtime.GOARCH, Conclusion: "PENDING", Reason: "no local git verify evidence"})
	}
	for _, id := range delegationIDs(dir) {
		d, err := readDelegation(dir, id)
		if err != nil {
			report.Nodes[id] = nodeLine{Gap: err.Error()}
			continue
		}
		r := d.Last
		n := nodeLine{PreviousResult: d.LastResult, Host: d.Host, Connection: d.Connection, Last: r, Gap: d.Issue, Desktop: d.Desktop}
		if d.Pending != nil {
			n.Pending = strings.TrimSpace(d.Pending.Action + " " + d.Pending.Intent)
		}
		if r.Outcome == "question" {
			n.Question = r.Message
		}
		if n.Gap == "" {
			n.Gap = r.Issue
		}
		if n.Gap == "" && (r.Outcome == "turn" || r.Outcome == "blocked" || r.Status == "missing") {
			n.Gap = "incomplete task evidence; inspect remote result"
		}
		report.Nodes[id] = n
		c := checkLine{Host: d.Host, Platform: r.Platform, Commit: r.Head, Tree: r.Tree, Check: r.Check, Evidence: id + "/" + r.Session + "/runs/" + r.Run, Conclusion: "PENDING", Reason: "need final Verify and remote confirm"}
		if c.Check == "" {
			c.Check = r.Mode + " Proxy"
		}
		online := d.Connection == "online" && d.Pending == nil && d.Issue == ""
		var proof string
		var previous []checkLine
		activeOrDone := r.Intent == "" && !r.Stopped && r.Status != "interrupted" && r.Status != "stopping" && r.Status != "stopped" || r.completed()
		if online && valid && activeOrDone && identifier.MatchString(r.Session) && identifier.MatchString(r.Run) {
			d.restorePreviousCheck()
			proofs := d.confirmedChecks(dir, commit, report.Tree, local)
			proof = proofs[r.Run]
			previous = d.previousChecks(commit, report.Tree, proofs)
		}
		desktop := d.desktopChecks(commit, report.Tree, online && valid)
		e := d.Desktop
		desktopPassed := e != nil && e.terminal() && e.Conclusion == "PASS" && e.Proxy == r.Run && e.Commit == commit && e.Tree == report.Tree
		switch {
		case !online:
			c.Reason = "awaiting reconciliation"
		case !valid || r.Head != commit || r.Tree != report.Tree:
			c.Reason = "missing or different candidate"
		case r.Mode == "verify" && r.Outcome == "failed" && (r.Exit != nil && *r.Exit >= 0 || strings.HasPrefix(r.Message, "FAILED\n")):
			c.Conclusion, c.Reason = "FAIL", r.Issue
		case n.Gap != "":
			c.Reason = n.Gap
		case r.Mode == "verify" && r.Check == "" && r.completed() && !desktopPassed:
			c.Reason = "Proxy reported completion; inspect its check evidence in Last.Message"
		case proof != "":
			c.Evidence, c.Conclusion, c.Reason = proof, "PASS", ""
			if r.Intent == "pause" {
				c.Conclusion, c.Reason = "REUSED", "confirmed run at "+r.Head+"; pause preserved execution and exact commit/tree"
			}
		}
		report.Checks = append(report.Checks, c)
		report.Checks = append(report.Checks, previous...)
		report.Checks = append(report.Checks, desktop...)
	}
	return report
}
