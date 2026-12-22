package main

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"time"
)

type remoteEvent struct {
	Remote string
	Last   remoteResponse
	Error  string `json:",omitempty"`
}

// Poll read-only status, never replay a reply from a waiter. Commit a snapshot
// only if a concurrent submit/reply/stop has not superseded the query.
func pollRemote(ctx context.Context, dir, id string, out chan<- remoteEvent) {
	root := filepath.Join(dir, "delegations", id)
	path := filepath.Join(root, "state.json")
	for ctx.Err() == nil {
		var d delegation
		if err := readJSON(path, &d); err != nil || d.Task.ID != id {
			out <- remoteEvent{Remote: id, Error: "unknown delegation"}
			return
		}
		r, err := exchangeData(ctx, d.Host, remoteRequest{Action: "status", ID: id, Key: d.Task.Key}, nil, "")
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			if r.Error != "" {
				err = errors.New(r.Error)
			} else if problem := d.snapshotError("status", r); problem != "" {
				err = errors.New(problem)
			}
		}
		if gate, busy := lock(filepath.Join(root, "lock"), false); busy == nil {
			var current delegation
			if readJSON(path, &current) == nil && reflect.DeepEqual(current, d) {
				if err != nil {
					d.Connection = "offline"
					d.Issue = err.Error()
				} else {
					d.Connection, d.Issue = "online", ""
					d.record(r)
					if d.Pending != nil && d.Pending.Action == "submit" && r.Status != "missing" {
						d.Pending = nil
					}
				}
				if !reflect.DeepEqual(current, d) {
					err = errors.Join(err, writeJSON(path, d))
				}
				gate.Close()
				if err != nil {
					out <- remoteEvent{Remote: id, Error: err.Error()}
					return
				}
				if d.Pending != nil {
					out <- remoteEvent{Remote: id, Error: "pending operation; reconcile with remote status"}
					return
				}
				switch r.Status {
				case "starting", "running", "stopping":
				default:
					out <- remoteEvent{Remote: id, Last: r}
					return
				}
			} else {
				gate.Close()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func remoteAttention(dir string) map[string]string {
	result := map[string]string{}
	for _, id := range subdirs(filepath.Join(dir, "delegations")) {
		var d delegation
		if readJSON(filepath.Join(dir, "delegations", id, "state.json"), &d) == nil && d.Last.Intent == "" {
			switch d.Last.Outcome {
			case "question", "blocked", "turn":
				result[id] = d.Last.Outcome
			}
		}
	}
	return result
}
