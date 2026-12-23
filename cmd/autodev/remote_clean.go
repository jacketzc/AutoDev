package main

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

// The controller proves integration into its own current branch. The receiver
// independently checks its own integration, branch, worktree and leases.
func cleanDelegations(dir string, s Session, apply bool) []cleanItem {
	ids := delegationIDs(dir)
	items := make([]cleanItem, len(ids))
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	done := make(chan struct{}, len(ids))
	for i, id := range ids {
		go func() {
			item := cleanItem{Task: "remote:" + id, Outcome: "retained"}
			item.Reason = cleanDelegation(ctx, dir, s, id, apply)
			if item.Reason == "" {
				item.Outcome = "eligible"
				if apply {
					item.Outcome = "removed"
				}
			}
			items[i] = item
			done <- struct{}{}
		}()
	}
	for range ids {
		<-done
	}
	return items
}

func cleanDelegation(ctx context.Context, dir string, s Session, id string, apply bool) string {
	root := filepath.Join(dir, "delegations", id)
	gate, err := lock(filepath.Join(root, "lock"), false)
	if err != nil {
		return "delegation busy or ownership unknown"
	}
	defer gate.Close()
	d, err := readDelegation(dir, id)
	if err != nil || d.Pending != nil || d.Issue != "" || d.Connection != "online" || d.Task.Mode != "develop" || !identifier.MatchString(d.Last.Session) {
		return "offline, pending, or no confirmed Develop session"
	}
	if verifyIntegration(dir, s, "") != nil {
		return "unknown controller integration"
	}
	var product string
	files, _ := os.ReadDir(root)
	for _, file := range files {
		if ok, _ := filepath.Match("product-*.json", file.Name()); !ok || !file.Type().IsRegular() {
			continue
		}
		var p remoteResponse
		if readJSON(filepath.Join(root, file.Name()), &p) != nil || p.Session != d.Last.Session || checkProduct(s.Project.Path, d.development(), p) != nil {
			continue
		}
		for _, n := range integrations(dir) {
			if n.Kind == "integrated" && n.Run == "remote-"+hashKey(p.Key+p.Run) && n.Text == p.Head && n.Task == "remote:"+id+":"+p.Base && ancestor(integration(dir), n.Commit, "HEAD") {
				product = p.Head
			}
		}
	}
	if product == "" {
		return "no collected product integrated on controller"
	}
	q := remoteRequest{Action: "clean", ID: id, Key: d.Task.Key, Product: product, CleanSession: d.Last.Session, CleanRun: d.Last.Run}
	if apply {
		q.Action = "clean-apply"
	}
	r, err := exchangeData(ctx, d.Host, q, nil, "")
	if err != nil || r.Error != "" || r.Session != d.Last.Session || r.Cleanup == nil || r.Cleanup.Task != id {
		return "offline or receiver cleanup unconfirmed; inspect before retry"
	}
	if r.Cleanup.Outcome == "eligible" && !apply || r.Cleanup.Outcome == "removed" && apply {
		return ""
	}
	if r.Cleanup.Reason != "" {
		return r.Cleanup.Reason
	}
	return "receiver retained worktree"
}

func receiverClean(dir string, s Session, item receipt, policy receiverPolicy, q remoteRequest, r *remoteResponse) error {
	result := &cleanItem{Task: q.ID, Outcome: "retained", Reason: "cleanup disabled or execution not safely complete"}
	r.Cleanup = result
	if q.CleanSession != s.ID || q.CleanRun != item.Run || !policy.CleanWorkers || item.Task.Mode != "develop" || !r.completed() || !fullCommit.MatchString(q.Product) {
		return nil
	}
	p, err := policy.checkout(item.Task.Repo)
	if err != nil || p.Common != s.Project.Common {
		return nil
	}
	guard, err := lock(filepath.Join(dir, "proxy.lock"), false)
	if err != nil {
		return nil
	}
	defer guard.Close()
	var task Task
	if readJSON(taskPath(dir, q.ID), &task) != nil || task.ID != q.ID || task.Repo != "" {
		result.Reason = "unknown Worker ownership"
		return nil
	}
	var notes []Note
	for _, n := range integrations(dir) {
		if n.Kind == "integrated" && n.Task == q.ID && n.Commit == q.Product {
			notes = append(notes, n)
		}
	}
	if len(notes) == 0 {
		result.Reason = "no matching receiver integration"
		return nil
	}
	apply := q.Action == "clean-apply"
	if reason := cleanWorker(dir, s, workerTree(dir, q.ID), q.ID, notes, apply, false); reason != "" {
		result.Reason = "receiver Worker busy, changed, unintegrated or ownership unknown"
		return nil
	}
	result.Reason, result.Outcome = "", "eligible"
	if apply {
		result.Outcome = "removed"
	}
	return nil
}
