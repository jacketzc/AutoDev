package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func readDSHResult(dir string, s Session, r Run, runner process, files []*os.File,
	control <-chan os.Signal, stopping func() bool, result *Result) {
	path := runDir(dir, r.ID)
	id, final, err := readDSHExecution(filepath.Join(path, "stdout"), r)
	result.Thread = id
	switch {
	case err != nil:
		result.Issue = err.Error()
		return
	case result.Exit != 0 || result.Stopped || id == "":
		result.Issue = "DeepSeek execution did not complete"
		return
	}
	result.Turn = "turn.completed"
	if r.Role != "reviewer" {
		// Match the Codex handoff path, preserving DSH's original stream for fallback.
		if err := atomicFile(filepath.Join(path, "message"), []byte(final)); err != nil {
			fmt.Fprintln(os.Stderr, "worker message unavailable:", err)
		}
		return
	}
	if result.Head != r.Head || result.Dirty {
		result.Issue = "reviewed tree changed during execution"
		return
	}
	result.Review, err = parseDSHReview(final)
	if err == nil {
		return
	}
	result.FormatIssue = err.Error()
	result.ReviewConcern = hasReviewConcern([]byte(final))
	result.Issue = "review format repair did not complete"
	if stopping() {
		result.Stopped = true
		result.Issue = "review format repair stopped"
		return
	}
	c, _, err := loadConfig(s.Project.Path, os.Getenv("AUTODEV_CONFIG_FILE"))
	if err != nil {
		result.Issue = err.Error()
		return
	}
	credentials, err := dshCredentials(c)
	if err != nil {
		result.Issue = err.Error()
		return
	}
	repair := r
	repair.ID = newID()
	repair.Resume = id
	repair.Prompt = dshAgentInput(Run{Role: r.Role, Task: r.Task, Base: r.Base, Head: r.Head,
		Prompt: "Re-emit your previous review for the same target using the schema. Return only JSON. Preserve findings and verdict. Validation failed: " + result.FormatIssue})
	repair.Args, err = prepareDSHHeadless(dir, repair, r.Args[0], credentials)
	if err != nil {
		result.Issue = err.Error()
		return
	}
	// Launch checks both the stop marker and queued signals after preparing the
	// next native invocation.
	correction := Result{Exit: -1}
	err = runManagedProcess(dir, path, s, repair, ".format-repair", runner, files, control, stopping, &correction)
	result.FormatRepairExit = &correction.Exit
	result.Stopped = correction.Stopped
	if correction.Stopped {
		result.Issue = "review format repair stopped"
		return
	}
	if err != nil {
		result.Issue = err.Error()
		return
	}
	same, final, err := readDSHExecution(filepath.Join(path, "stdout.format-repair"), repair)
	if err != nil {
		result.Issue = err.Error()
		return
	}
	if correction.Exit != 0 || same != id {
		return
	}
	current, err := head(r.Tree)
	if err != nil || current != r.Head || cleanTree(r.Tree) != nil {
		result.Issue = "reviewed tree changed during format repair"
		return
	}
	result.Review, err = parseDSHReview(final)
	if err != nil {
		result.ReviewConcern = result.ReviewConcern || hasReviewConcern([]byte(final))
		result.Issue = fmt.Sprintf("invalid review after one format repair: %v", err)
		return
	}
	result.Issue = ""
}
