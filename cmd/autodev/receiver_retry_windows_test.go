package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestReceiverBindingRetry(t *testing.T) {
	for _, state := range []string{"same", "advance", "run", "branch", "baseline", "round", "result", "registration", "unknown", "first", "lost-run", "lost-base", "unbound-tree", "worker-review"} {
		t.Run(state, func(t *testing.T) {
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("AUTODEV_SESSION", "")
			t.Setenv("LOCALAPPDATA", t.TempDir())
			repo := t.TempDir()
			git := func(args ...string) string { return dshTestGit(t, repo, args...) }
			git("init", "-b", "main")
			for _, key := range []string{"user.name", "user.email"} {
				git("config", key, "fixture@example.invalid")
			}
			git("commit", "--allow-empty", "-m", "base")
			project, err := projectAt(repo)
			must(err)
			git("commit", "--allow-empty", "-m", "next")
			next := git("rev-parse", "HEAD")
			s := Session{Version: 4, ID: newID(), Project: project, Agent: codexAgent, Delegation: "task", DelegationMode: "develop"}
			dir := filepath.Join(storage(), s.ID)
			must(initializeSession(dir, s))
			task := Task{ID: s.Delegation, Prompt: "original"}
			if state == "round" {
				task.Rounds = []Round{{Run: newID()}}
			}
			binding := taskPath(dir, task.ID)
			must(writeJSON(binding, task))
			before, err := os.ReadFile(binding)
			must(err)
			tree := workerTree(dir, task.ID)
			baseline := filepath.Join(dir, "tasks", "task.base.json")
			run := Run{ID: newID(), Task: task.ID, Role: "worker", Tree: tree}
			// A Proxy turn exists even when git worktree add failed before the Worker launch.
			proxy := Run{ID: newID(), Role: "proxy", Tree: integration(dir)}
			must(os.Mkdir(runDir(dir, proxy.ID), 0700))
			must(writeJSON(filepath.Join(runDir(dir, proxy.ID), "run.json"), proxy))
			switch state {
			case "unbound-tree":
				_, err := prepareWorker(dir, s, project, &run, agentOptions{prompt: task.Prompt})
				must(err)
				must(os.Remove(binding))
				path := filepath.Join(dir, "receipt.json")
				item := receipt{Base: next, DevelopBase: project.Base, Run: newID()}
				must(writeJSON(path, item))
				beforeReceipt, err := os.ReadFile(path)
				must(err)
				beforeBase, err := os.ReadFile(baseline)
				must(err)
				if err := advanceDevelopment(dir, s, path, &item); err == nil || item.DevelopBase != project.Base {
					t.Fatal("advanced an unbound existing tree")
				}
				afterReceipt, err := os.ReadFile(path)
				must(err)
				afterBase, err := os.ReadFile(baseline)
				must(err)
				if string(beforeReceipt) != string(afterReceipt) || string(beforeBase) != string(afterBase) {
					t.Fatal("modified receipt or base")
				}
				for _, worktree := range []string{integration(dir), tree} {
					if dshTestGit(t, worktree, "rev-parse", "HEAD") != project.Base {
						t.Fatal("HEAD changed", worktree)
					}
				}
				if _, err := prepareWorker(dir, s, project, &run, agentOptions{fix: true}); err == nil {
					t.Error("rebound an existing Worker")
				}
				if _, err := os.Lstat(binding); !errors.Is(err, os.ErrNotExist) {
					t.Error("replaced lost binding")
				}
				return
			case "first", "lost-run", "lost-base":
				must(os.Remove(binding))
				switch state {
				case "first":
					review := Run{ID: newID(), Role: "reviewer", Tree: integration(dir), Base: project.Base, Head: next}
					must(os.Mkdir(runDir(dir, review.ID), 0700))
					must(writeJSON(filepath.Join(runDir(dir, review.ID), "run.json"), review))
					item := receipt{Base: next, DevelopBase: project.Base, Run: newID()}
					must(advanceDevelopment(dir, s, filepath.Join(dir, "receipt.json"), &item))
					got, err := prepareWorker(dir, s, project, &run, agentOptions{prompt: task.Prompt})
					must(err)
					var saved Task
					must(readJSON(binding, &saved))
					if got != next || saved.ID != task.ID || len(saved.Rounds) != 0 || len(saved.RemedyGrants) != 0 {
						t.Fatal("unexpected initial Worker state")
					}
					return
				case "lost-run":
					must(os.Mkdir(runDir(dir, run.ID), 0700))
					must(writeJSON(filepath.Join(runDir(dir, run.ID), "run.json"), run))
					run.ID = newID()
				case "lost-base":
					must(writeJSON(baseline, next))
				}
				item := receipt{Base: next, DevelopBase: project.Base, Run: newID()}
				if err := advanceDevelopment(dir, s, filepath.Join(dir, "receipt.json"), &item); err == nil || item.DevelopBase != project.Base {
					t.Error("advanced after losing binding")
				}
				if _, err := prepareWorker(dir, s, project, &run, agentOptions{prompt: task.Prompt}); err == nil {
					t.Error("recreated Worker after losing binding")
				}
				for _, path := range []string{binding, tree} {
					if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
						t.Errorf("unexpected change at %s", path)
					}
				}
				var saved string
				err = readJSON(baseline, &saved)
				if state == "lost-base" {
					must(err)
					if saved != next {
						t.Error("overwrote existing baseline")
					}
				} else if !errors.Is(err, os.ErrNotExist) {
					t.Error("published a baseline")
				}
				return
			}
			switch state {
			case "worker-review":
				review := Run{ID: newID(), Role: "reviewer", Tree: tree, From: run.ID, Task: task.ID}
				must(os.Mkdir(runDir(dir, review.ID), 0700))
				must(writeJSON(filepath.Join(runDir(dir, review.ID), "run.json"), review))
			case "run":
				must(os.Mkdir(runDir(dir, run.ID), 0700))
				must(writeJSON(filepath.Join(runDir(dir, run.ID), "run.json"), run))
			case "branch":
				git("branch", "autodev/"+s.ID+"/task", project.Base)
			case "baseline":
				must(writeJSON(baseline, project.Base))
			case "result":
				must(retain(repo, s.ID, run.ID, project.Base))
			case "registration":
				git("worktree", "add", "--detach", tree, project.Base)
				must(os.Rename(tree, tree+"-moved"))
			case "unknown":
				must(os.Mkdir(runDir(dir, run.ID), 0700))
			}
			path := filepath.Join(dir, "receipt.json")
			item := receipt{Base: next, DevelopBase: project.Base, Run: newID()}
			want := project.Base
			if state != "same" {
				err = advanceDevelopment(dir, s, path, &item)
				if state == "advance" {
					must(err)
					want = next
					if item.DevelopBase != next {
						t.Fatal("increment not published")
					}
					if _, err := os.Stat(baseline); !errors.Is(err, os.ErrNotExist) {
						t.Fatal("published a Worker baseline before creation")
					}
				} else {
					if err == nil || item.DevelopBase != project.Base {
						t.Fatal("advanced ambiguous task", state)
					}
					if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
						t.Fatal("published an unsafe reservation")
					}
					if _, err := prepareWorker(dir, s, project, &run, agentOptions{prompt: task.Prompt}); err == nil {
						t.Fatal("recreated missing Worker", state)
					}
					if _, err := os.Lstat(tree); !errors.Is(err, os.ErrNotExist) {
						t.Fatal("modified missing tree", state)
					}
				}
			}
			if state == "same" || state == "advance" {
				if _, err := prepareWorker(dir, s, project, &run, agentOptions{fix: true}); err == nil {
					t.Fatal("accepted a repair before first launch")
				}
				got, err := prepareWorker(dir, s, project, &run, agentOptions{prompt: task.Prompt})
				must(err)
				if got != want || run.Base != want || dshTestGit(t, tree, "rev-parse", "HEAD") != want {
					t.Fatal("wrong retry baseline")
				}
				var saved string
				must(readJSON(baseline, &saved))
				if saved != want {
					t.Fatal("wrong recorded base")
				}
			}
			after, err := os.ReadFile(binding)
			must(err)
			if string(before) != string(after) || dshTestGit(t, integration(dir), "rev-parse", "HEAD") != want || git("rev-parse", "HEAD") != next || git("status", "--porcelain") != "" {
				t.Fatal("binding or repository changed")
			}
		})
	}
}
