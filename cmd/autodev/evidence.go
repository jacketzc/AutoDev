package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"
)

func treeID(tree, oid string) (string, error) {
	if !fullCommit.MatchString(oid) {
		return "", errors.New("invalid candidate")
	}
	return git(tree, "rev-parse", "--verify", oid+"^{tree}")
}

func verifyPath(dir, id string) string { return filepath.Join(dir, "verify-"+id) }

// Git-ignored build outputs are fine. Untracked source files, index changes,
// commits and unfinished Git operations invalidate a check.
func verifySource(tree, base string) error {
	if got, err := head(tree); err != nil || got != base {
		return errors.New("verification HEAD changed")
	}
	return cleanTree(tree)
}

const dllInitIssue = "Windows process initialization failed (0xC0000142 STATUS_DLL_INIT_FAILED)"

func dllInitFailed(code int64) bool {
	return code == -1073741502 || code == 0xC0000142
}

func fixedOutcome(run Run, state RunStatus, r *remoteResponse) error {
	result := state.Result
	if result == nil || r.Status != "finished" {
		return nil
	}
	r.Exit = &result.Exit
	if result.Stopped || result.Exit != 0 || result.Error != "" || result.Issue != "" {
		r.Status, r.Outcome, r.Issue = "failed", "failed", "check failed; inspect runs/"+run.ID
		if dllInitFailed(int64(result.Exit)) {
			r.Issue = dllInitIssue + " starting check; inspect runs/" + run.ID
		}
	} else if result.Head != run.Base || result.Dirty || r.Dirty || r.Head != run.Base || verifySource(run.Tree, run.Base) != nil {
		r.Status, r.Outcome, r.Issue = "failed", "failed", "verification source changed"
	} else {
		r.Outcome = "done"
	}
	return nil
}

// Compare paths, old/new object IDs and modes, independent of cherry-pick metadata.
func delta(tree, base, target string) (string, error) {
	raw, err := git(tree, "diff-tree", "--no-commit-id", "--no-abbrev", "--no-renames", "-r", "--raw", "-z", base, target)
	if err != nil || raw == "" {
		return "", errors.New("empty or unavailable candidate diff")
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(raw))), nil
}

type reviewProof struct {
	Run, Base, Head, Tree, Delta, Verdict, Verification string
}

func productEvidence(dir string, s Session, run Run, r *remoteResponse) error {
	if r.Dirty || r.Head == run.Base || !ancestor(run.Tree, run.Base, r.Head) || cleanTree(run.Tree) != nil {
		return errors.New("expected a clean descendant commit")
	}
	diff, err := delta(run.Tree, run.Base, r.Head)
	if err != nil {
		return err
	}
	var latest, failed time.Time
	for _, id := range subdirs(filepath.Join(dir, "runs")) {
		review, err := loadRun(dir, id)
		if err != nil {
			return err
		}
		if review.Role != "reviewer" || review.Repo != "" {
			continue
		}
		st, err := runStatus(dir, review)
		if err != nil {
			return err
		}
		if !usableReview(dir, s.Agent, st) || !passing(st.Result.Review.Verdict) {
			if st.Result != nil && st.Result.Finished.After(failed) {
				failed = st.Result.Finished
			}
			r.Failures = append(r.Failures, id)
			continue
		}
		if review.Base != run.Base || !review.Started.After(latest) {
			continue
		}
		reviewed, err := treeID(run.Tree, review.Head)
		if err != nil || reviewed != r.Tree {
			continue
		}
		if review.From != "" {
			worker, err := selectedRun(dir, review.From, []string{"worker"})
			if err != nil || worker.Base != review.Base || worker.Task != review.Task || worker.Repo != review.Repo {
				continue
			}
			found := false
			for _, n := range integrations(dir) {
				if n.Kind == "integrated" && n.Run == worker.ID && n.Text == review.Head && n.Commit == r.Head {
					found = true
				}
			}
			if !found {
				continue
			}
		} else if review.Head != r.Head {
			continue
		}
		if err := reviewDecision(dir, s.Agent, review, review.Head, id, ""); err != nil {
			continue
		}
		v := st.Result.Review
		r.Review = &reviewProof{id, review.Base, review.Head, reviewed, diff, v.Verdict, v.Verification}
		latest = review.Started
	}
	if r.Review == nil || !latest.After(failed) {
		return errors.New("need a fresh passing review of the exact base and result")
	}
	return nil
}

func passing(verdict string) bool { return verdict == "PASS" || verdict == "PASS_WITH_NOTES" }

// Stopped acknowledges control of the session. The receiver reports an
// interrupted execution as stopped, never finished with a done outcome.
func (r remoteResponse) completed() bool {
	if r.Status != "finished" || r.Outcome != "done" || r.Dirty || r.BeforeLaunch || r.Error != "" || r.Issue != "" {
		return false
	}
	return r.Intent == "" && !r.Stopped || r.Intent == "pause" && r.Stopped && identifier.MatchString(r.PauseID)
}

// Both snapshots must be independently usable. Only pause control metadata
// may change between completion, collection and integration.
func sameExecution(a, b remoteResponse) bool {
	if !a.completed() || !b.completed() {
		return false
	}
	a.Usage, b.Usage = nil, nil
	a.Intent, a.Stopped, a.PauseID = b.Intent, b.Stopped, b.PauseID
	return reflect.DeepEqual(a, b)
}

func validateProduct(task remoteRequest, r remoteResponse) error {
	p := r.Review
	if task.Mode != "develop" || r.Mode != "develop" || r.Key != task.Key || r.ID != task.ID || !r.completed() ||
		r.Base != task.Base || !fullCommit.MatchString(r.Head) || r.Head == task.Base ||
		!fullCommit.MatchString(r.Tree) || !identifier.MatchString(r.Session) || !identifier.MatchString(r.Run) ||
		p == nil || p.Tree != r.Tree || p.Base != task.Base || !fullCommit.MatchString(p.Head) || !identifier.MatchString(p.Run) || !passing(p.Verdict) || strings.TrimSpace(p.Verification) == "" {
		return errors.New("missing or mismatched Develop result and review")
	}
	return nil
}

func checkProduct(tree string, task remoteRequest, r remoteResponse) error {
	if err := validateProduct(task, r); err != nil {
		return err
	}
	if name, err := remoteRepo(tree); err != nil || name != task.Repo {
		return errors.New("controller repository changed")
	}
	got, err := treeID(tree, r.Head)
	if err != nil || got != r.Tree || !ancestor(tree, task.Base, r.Head) {
		return errors.New("candidate tree or ancestry mismatch")
	}
	diff, err := delta(tree, task.Base, r.Head)
	if err != nil || diff != r.Review.Delta {
		return errors.New("reviewed diff mismatch")
	}
	return checkDependencies(tree, r.Head)
}

func collect(dir string, s Session, d delegation) error {
	r := d.Last
	task := d.development()
	if d.Pending != nil {
		return errors.New("pending delegation operation")
	}
	if err := validateProduct(task, r); err != nil {
		return err
	}
	tree := s.Project.Path
	if name, err := remoteRepo(tree); err != nil || name != task.Repo || !exactCommit(tree, task.Base) {
		return errors.New("controller repository or base changed")
	}
	if !exactCommit(tree, r.Head) {
		tmp, err := os.MkdirTemp("", "autodev-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		path := filepath.Join(tmp, "result.bundle")
		q := remoteRequest{Action: "export", ID: task.ID, Key: task.Key}
		got, err := exchangeData(context.Background(), d.Host, q, nil, path)
		if err != nil {
			return err
		}
		if got.Error != "" {
			return errors.New(got.Error)
		}
		got.Size = 0 // export framing only
		if !sameExecution(r, got) {
			return errors.New("remote candidate changed during collection")
		}
		if err := importBundle(tree, task.Key, task.Base, r.Head, path); err != nil {
			return err
		}
	}
	if err := checkProduct(tree, task, r); err != nil {
		return err
	}
	if err := retain(tree, s.ID, "remote-"+hashKey(task.ID+r.Run), r.Head); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(dir, "delegations", task.ID, "product-"+r.Run+".json"), r); err != nil {
		return err
	}
	return emit(r)
}

func localCheck(dir string, s Session, args []string) error {
	if s.Delegation != "" || s.Agent != codexAgent || len(args) < 2 || args[0] != "--" {
		return errors.New("expected local git verify -- COMMAND ARGS...")
	}
	if err := verifyIntegration(dir, s, ""); err != nil {
		return err
	}
	tree := integration(dir)
	guard, err := treeLock(tree)
	if err != nil {
		return err
	}
	defer guard.Close()
	base, err := head(tree)
	if err != nil {
		return err
	}
	if err := verifySource(tree, base); err != nil {
		return err
	}
	r := Run{Role: "verify", Mode: "verify", Tree: tree, Base: base, ID: newID(), Args: args[1:], Started: time.Now()}
	r.Args[0], err = resolveCommand(tree, r.Args[0])
	if err != nil {
		return err
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	// Serialize registration with stopSession's intent write before it scans runs.
	err = withState(dir, func() error {
		current, err := loadSession(dir)
		if err != nil {
			return err
		}
		if current.Intent != "" {
			return fmt.Errorf("session intent is %s", current.Intent)
		}
		return launch(dir, r, roleEnv(r.Role, dir, bin), guard)
	})
	if err != nil {
		return err
	}
	return emit(map[string]string{"id": r.ID, "commit": base, "logs": runDir(dir, r.ID)})
}

type verificationProof struct {
	Commit    string         `json:"commit"`
	Tree      string         `json:"tree"`
	Local     string         `json:"local_run"`
	LocalExit *int           `json:"local_exit"`
	Remote    remoteResponse `json:"remote"`
	Host      string         `json:"host"`
}

func (r remoteResponse) confirms(task remoteRequest) bool {
	return identifier.MatchString(r.Run) && identifier.MatchString(r.Session) && r.Mode == "verify" &&
		r.Base == r.Head && r.ID == task.ID && r.Key == task.Key && r.completed() &&
		(r.Check == "" || identifier.MatchString(r.Check) && r.Exit != nil && *r.Exit == 0)
}

func confirm(dir string, s Session, d delegation, id string) error {
	r := d.Last
	if d.Pending != nil || !r.confirms(d.Task) {
		return errors.New("remote verification incomplete")
	}
	if name, err := remoteRepo(s.Project.Path); err != nil || name != d.Task.Repo {
		return errors.New("controller repository changed")
	}
	guard, err := treeLock(integration(dir))
	if err != nil {
		return err
	}
	defer guard.Close()
	local, err := selectedRun(dir, id, []string{"verify"})
	if err != nil {
		return err
	}
	if err := verifyRunTree(dir, s, local); err != nil {
		return err
	}
	st, err := runStatus(dir, local)
	if err != nil {
		return err
	}
	tree, err := treeID(local.Tree, local.Base)
	if err != nil || tree != r.Tree || local.Base != r.Head || local.Tree != integration(dir) {
		return errors.New("different verification candidates")
	}
	outcome := remoteResponse{Status: st.Status, Head: local.Base}
	if err := fixedOutcome(local, st, &outcome); err != nil || outcome.Outcome != "done" {
		return errors.New("local verification incomplete or candidate changed")
	}
	proof := verificationProof{Commit: r.Head, Tree: tree, Local: id, LocalExit: outcome.Exit, Remote: r, Host: d.Host}
	if err := writeJSON(filepath.Join(dir, "delegations", d.Task.ID, "verified-"+id+"-"+r.Run+".json"), proof); err != nil {
		return err
	}
	return emit(proof)
}
