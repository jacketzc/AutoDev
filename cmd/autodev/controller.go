package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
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

func (d *delegation) record(r remoteResponse) {
	if r.Usage != nil {
		d.Usage = r.Usage
	}
	if d.Last.Run != "" && r.Run != d.Last.Run && (d.Last.Status == "finished" || d.Last.Status == "failed" || d.Last.Status == "stopped") {
		previous := d.Last
		d.LastResult = &previous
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
		switch {
		case d.Connection != "online" || d.Pending != nil || d.Issue != "":
			c.Reason = "awaiting reconciliation"
		case !valid || r.Head != commit || r.Tree != report.Tree:
			c.Reason = "missing or different candidate"
		case r.Mode == "verify" && r.Outcome == "failed" && (r.Exit != nil && *r.Exit >= 0 || strings.HasPrefix(r.Message, "FAILED\n")):
			c.Conclusion, c.Reason = "FAIL", r.Issue
		case n.Gap != "":
			c.Reason = n.Gap
		case r.Mode == "verify" && r.Check == "" && r.completed() && (d.Desktop == nil || d.Desktop.Proxy != r.Run || d.Desktop.Conclusion != "PASS"):
			c.Reason = "Proxy reported completion; inspect its check evidence in Last.Message"
		case r.Mode == "verify" && r.completed():
			for run := range local {
				proof := "verified-" + run + "-" + r.Run + ".json"
				var saved struct {
					Commit, Tree, Host string
					Local              string `json:"local_run"`
					Remote             remoteResponse
				}
				if readJSON(filepath.Join(dir, "delegations", id, proof), &saved) == nil && saved.Commit == commit && saved.Tree == report.Tree && saved.Host == d.Host && saved.Local == run && sameExecution(saved.Remote, r) {
					c.Evidence = "delegations/" + id + "/" + proof
					c.Conclusion, c.Reason = "PASS", ""
					if r.Intent == "pause" {
						c.Conclusion, c.Reason = "REUSED", "confirmed run at "+r.Head+"; pause preserved execution and exact commit/tree"
					}
					break
				}
			}
		}
		report.Checks = append(report.Checks, c)
		if e := d.Desktop; e != nil {
			line := checkLine{Host: d.Host, Platform: r.Platform, Check: "desktop " + e.Scope, Evidence: id + "/" + r.Session + "/runs/" + e.Run, Commit: e.Commit, Tree: e.Tree, Conclusion: e.Conclusion, Reason: e.Reason}
			if line.Conclusion != "PENDING" && (!valid || e.Commit != commit || e.Tree != report.Tree || e.Proxy != r.Run || d.Connection != "online" || d.Pending != nil || d.Issue != "" || !r.completed()) {
				line.Conclusion, line.Reason = "PENDING", "desktop evidence not reconciled for current candidate"
			}
			report.Checks = append(report.Checks, line)
		}
	}
	return report
}
