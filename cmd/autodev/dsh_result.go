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
	if r.Role == "reviewer" {
		result.ReviewConcern = hasReviewConcern([]byte(final), nil)
		if result.Issue != "" {
			return
		}
	}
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
	result.Review, err = parseDSHReview(final)
	if err == nil {
		result.ReviewConcern = false
		return
	}
	result.FormatIssue = err.Error()
	result.Issue = "review format repair did not complete"
	if stopping() {
		result.Stopped = true
		result.Issue = "review format repair stopped"
		return
	}
	project, err := s.repository(r.Repo)
	if err != nil {
		result.Issue = err.Error()
		return
	}
	c, _, err := loadConfig(project.Path, os.Getenv("AUTODEV_CONFIG_FILE"))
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
	repair.Args, err = prepareDSHHeadless(dir, repair, r.Args[0], credentials, dshModelRoute(c))
	if err != nil {
		result.Issue = err.Error()
		return
	}
	// Launch checks both the stop marker and queued signals after preparing the
	// next native invocation.
	correction := Result{Exit: -1}
	err = runManagedProcess(dir, path, s, repair, ".format-repair", runner, files, control, stopping, &correction)
	finishDSHReviewRepair(path, project, repair, final, correction, err, result)
}

func finishDSHReviewRepair(path string, project Project, repair Run, draft string, correction Result, runErr error, result *Result) {
	result.FormatRepairExit = &correction.Exit
	result.Stopped = correction.Stopped
	clean := checkReviewedTree(project, repair, result)
	result.FormatRepairTreeChecked = true
	same, final, err := readDSHExecution(filepath.Join(path, "stdout.format-repair"), repair)
	result.ReviewConcern = result.ReviewConcern || hasReviewConcern([]byte(final), nil)
	if !clean {
		return
	}
	if correction.Stopped {
		result.Issue = "review format repair stopped"
		return
	}
	if runErr != nil {
		result.Issue = runErr.Error()
		return
	}
	if err != nil {
		result.Issue = err.Error()
		return
	}
	if correction.Exit != 0 || same != repair.Resume {
		return
	}
	result.Review, err = parseDSHReview(final)
	if err != nil {
		result.Issue = fmt.Sprintf("invalid review after one format repair: %v", err)
		return
	}
	result.ReviewConcern = hasReviewConcern([]byte(draft), result.Review)
	if result.ReviewConcern {
		result.Issue = "review format repair did not preserve the original findings or blocking verdict"
	} else {
		result.Issue = ""
	}
}
