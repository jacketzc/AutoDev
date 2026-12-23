package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
)

const remoteProtocol = 1
const remoteLimit = 1 << 20

var hostAlias = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
var fullCommit = regexp.MustCompile(`^[a-f0-9]{40}([a-f0-9]{24})?$`)
var repoName = regexp.MustCompile(`^[A-Za-z0-9.-]+(:[0-9]+)?(/[A-Za-z0-9_.-]+)+$`)

type remoteRequest struct {
	CleanSession, CleanRun                           string          `json:",omitempty"`
	QueryReply                                       string          `json:",omitempty"`
	Desktop                                          *desktopRequest `json:",omitempty"`
	Product                                          string          `json:",omitempty"`
	Mode, Check, Common                              string          `json:",omitempty"`
	Size                                             int64           `json:",omitempty"`
	Files                                            []material      `json:",omitempty"`
	PauseID                                          string          `json:",omitempty"`
	Version                                          int
	Action, ID, Key, Repo, Base, Text, Reply, Intent string
}
type remoteResponse struct {
	Platform, ReplyDigest                                                      string           `json:",omitempty"`
	Usage                                                                      *nodeUsage       `json:",omitempty"`
	Desktop                                                                    *desktopEvidence `json:",omitempty"`
	Cleanup                                                                    *cleanItem       `json:",omitempty"`
	Review                                                                     *reviewProof     `json:",omitempty"`
	Failures                                                                   []string         `json:",omitempty"`
	Size                                                                       int64            `json:",omitempty"`
	Mode, Outcome, Tree, Base, Check                                           string           `json:",omitempty"`
	Exit                                                                       *int             `json:",omitempty"`
	Stopped                                                                    bool             `json:",omitempty"`
	PauseID                                                                    string           `json:",omitempty"`
	BeforeLaunch                                                               bool             `json:",omitempty"`
	Version                                                                    int
	ID, Key, Session, Run, Thread, Status, Head, Message, Issue, Intent, Error string `json:",omitempty"`
	Dirty                                                                      bool
	Probe                                                                      *remoteProbe `json:",omitempty"`
}
type remoteProbe struct {
	Platform, AutoDev        string
	Git, Codex               bool
	CPUs, Workers, Reviewers int
}

// Only send a canonical repository name, never the raw origin or its credentials.
func remoteRepo(tree string) (string, error) {
	raw, err := git(tree, "config", "--get", "remote.origin.url")
	if err != nil {
		return "", errors.New("a Git origin is required")
	}
	if !strings.Contains(raw, "://") {
		host, path, ok := strings.Cut(raw, ":")
		if !ok || filepath.IsAbs(raw) {
			return "", errors.New("expected a network Git origin")
		}
		raw = "ssh://" + host + "/" + path
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "ssh" && u.Scheme != "http" && u.Scheme != "git") {
		return "", errors.New("invalid Git origin")
	}
	name := strings.ToLower(u.Host) + strings.TrimSuffix(strings.TrimSuffix(u.Path, "/"), ".git")
	if !repoName.MatchString(name) || strings.Contains(name+"/", "/../") || strings.Contains(name+"/", "/./") {
		return "", errors.New("invalid repository name")
	}
	return name, nil
}

func remoteCommand(a []string) error {
	if len(a) == 0 {
		return errors.New("see autodev tools")
	}
	role := os.Getenv("AUTODEV_ROLE")
	if role != "" && role != "proxy" {
		return errors.New("only the controller may use remote")
	}
	if os.Getenv("AUTODEV_SESSION") != "" {
		_, s, err := internalContext()
		if err != nil || s.Agent != codexAgent || s.Delegation != "" {
			return errors.New("requires a local Codex controller")
		}
	}
	switch a[0] {
	case "list", "add", "remove", "check":
		if a[0] == "list" && len(a) != 1 || a[0] != "list" && (len(a) != 2 || !hostAlias.MatchString(a[1])) {
			return errors.New("invalid SSH Host alias or arguments")
		}
		root := configRoot()
		if a[0] == "add" || a[0] == "remove" {
			if role != "" || os.Getenv("AUTODEV_SESSION") != "" {
				return errors.New("manage hosts outside a session")
			}
			if err := os.MkdirAll(root, 0700); err != nil {
				return err
			}
			f, err := lock(filepath.Join(root, "hosts.lock"), true)
			if err != nil {
				return err
			}
			defer f.Close()
		}
		hosts := map[string]bool{}
		path := filepath.Join(root, "hosts.json")
		if err := readJSON(path, &hosts); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if hosts == nil {
			return errors.New("invalid host registry")
		}
		switch a[0] {
		case "check":
			if !hosts[a[1]] {
				return errors.New("unknown SSH Host")
			}
			response, err := exchange(a[1], remoteRequest{Action: "check"})
			if err != nil {
				return err
			}
			if response.Error != "" {
				return errors.New(response.Error)
			}
			return emit(response)
		case "add", "remove":
			if a[0] == "add" {
				hosts[a[1]] = true
			} else {
				delete(hosts, a[1])
			}
			if err := writeJSON(path, hosts); err != nil {
				return err
			}
		}
		return emit(hosts)
	}
	dir, s, err := internalContext()
	if err != nil {
		return err
	}
	if s.Agent != codexAgent || s.Delegation != "" {
		return errors.New("requires a local Codex controller")
	}
	if a[0] == "desktop" {
		return controlDesktop(dir, s, a[1:])
	}
	return controlRemote(context.Background(), dir, s, a, true)
}

type delegation struct {
	LastResult       *remoteResponse `json:",omitempty"`
	Host, Connection string
	Issue            string                     `json:",omitempty"`
	Usage            *nodeUsage                 `json:",omitempty"`
	Desktop          *desktopEvidence           `json:",omitempty"`
	DesktopResults   map[string]desktopEvidence `json:",omitempty"`
	LatestChecks     map[string]checkReceipt    `json:",omitempty"`
	DevelopBase      string                     `json:",omitempty"`
	Task             remoteRequest
	Pending          *remoteRequest
	Last             remoteResponse
}

// A Verify reply never changes the authorized development baseline.
func (d delegation) development() remoteRequest {
	task := d.Task
	if d.DevelopBase != "" {
		task.Base = d.DevelopBase
	}
	return task
}

// A status refresh or session pause cannot replace the execution evidence
// of an already finished task. Only an explicit reply can start another run.
func (d delegation) snapshotError(action string, r remoteResponse) string {
	if d.Last.Session != "" && r.Session != d.Last.Session {
		return "remote session missing or changed; inspect receiver"
	}
	if action == "reply" || r.Intent == "cancel" || r.Intent == "abandon" || r.Status == "stopped" || r.Status == "stopping" {
		return ""
	}
	if d.Last.completed() && (r.Intent == "pause" || d.Last.Intent == "pause") && (r.Intent != "pause" || !sameExecution(d.Last, r)) {
		return "paused execution evidence changed; inspect receiver"
	}
	return ""
}

func controlRemote(ctx context.Context, dir string, s Session, a []string, printResult bool) error {
	if len(a) < 2 {
		return errors.New("missing delegation ID")
	}
	action, id := a[0], a[1]
	switch action {
	case "submit":
		if len(a) < 5 || !hostAlias.MatchString(a[1]) || !fullCommit.MatchString(a[3]) || strings.TrimSpace(a[4]) == "" {
			return errors.New("expected submit SSH_HOST ID FULL_COMMIT TEXT")
		}
		id = a[2]
	case "confirm":
		if len(a) != 3 {
			return errors.New("expected confirm ID LOCAL_VERIFY_RUN")
		}
	case "status", "result", "collect":
		if len(a) != 2 {
			return errors.New("expected one delegation ID")
		}
	case "reply":
		if len(a) < 4 || !identifier.MatchString(a[2]) || strings.TrimSpace(a[3]) == "" {
			return errors.New("expected reply ID REPLY_ID TEXT")
		}
	case "stop":
		if len(a) == 2 {
			a = append(a, "pause")
		}
		if len(a) != 3 || !stopIntent(a[2]) {
			return errors.New("expected stop ID [pause|cancel|abandon]")
		}
	default:
		return errors.New("unknown remote operation")
	}
	if !identifier.MatchString(id) || !filepath.IsLocal(id) {
		return errors.New("invalid delegation ID")
	}
	root := filepath.Join(dir, "delegations", id)
	if action == "submit" {
		if s.Project.Common == "" {
			return errors.New("remote submit needs a primary Git repository")
		}
		if err := os.MkdirAll(root, 0700); err != nil {
			return err
		}
	}
	lease, err := lock(filepath.Join(root, "lock"), printResult || action == "stop")
	if err != nil {
		return err
	}
	defer lease.Close()
	path := filepath.Join(root, "state.json")
	var d delegation
	err = readJSON(path, &d)
	fresh := errors.Is(err, os.ErrNotExist)
	if !fresh && err == nil && id != d.Task.ID {
		return errors.New("delegation ID mismatch")
	}
	if err != nil && !(fresh && action == "submit") {
		return err
	}
	if (action == "collect" || action == "confirm") && (s.Intent != "" || d.Pending != nil) {
		return errors.New("resume controller and reconcile pending operations before using results")
	}
	var materials []byte
	if action == "submit" {
		repo, err := remoteRepo(s.Project.Path)
		if err != nil {
			return err
		}
		if base, err := commit(s.Project.Path, a[3]); err != nil || base != a[3] {
			return errors.New("missing local base commit")
		}
		task := remoteRequest{Action: "submit", ID: id, Repo: repo, Base: a[3], Text: a[4]}
		task.Key = hashKey(s.ID + "\n" + id + "\n" + repo + "\n" + task.Base + "\n" + task.Text)
		if len(a) > 5 {
			paths, err := taskOptions(&task, a[5:])
			if err != nil {
				return err
			}
			task.Files, materials, err = selectMaterials(paths)
			if err != nil {
				return err
			}
			raw, _ := json.Marshal(task)
			task.Key = hashKey(s.ID + string(raw))
		}
		if !fresh && (!reflect.DeepEqual(task, d.Task) || d.Host != a[1]) {
			return errors.New("delegation ID conflict")
		}
		if fresh {
			var hosts map[string]bool
			if readJSON(filepath.Join(configRoot(), "hosts.json"), &hosts) != nil || !hosts[a[1]] {
				return errors.New("unknown SSH Host")
			}
			d = delegation{Host: a[1], Task: task, Pending: &task}
		}
	}
	q := remoteRequest{ID: id, Key: d.Task.Key, Action: action}
	if action == "stop" {
		q.Intent = a[2]
		// A subsequent session pause cannot downgrade a cancellation, even offline.
		if q.Intent == "pause" {
			if d.Pending != nil && d.Pending.Action == "stop" {
				q.Intent = d.Pending.Intent
			} else if d.Last.Intent == "cancel" || d.Last.Intent == "abandon" {
				q.Intent = d.Last.Intent
			}
		}
		d.Pending = &q
	} else if action == "reply" {
		q.Text, q.Reply = a[3], a[2]
		if len(a) > 4 {
			if _, err := taskOptions(&q, a[4:]); err != nil {
				return err
			}
			if q.Base != "" {
				q.Repo = d.Task.Repo
			}
		}
		q.PauseID = d.Last.PauseID
		if d.Last.Intent == "pause" && q.PauseID == "" {
			return errors.New("missing pause confirmation; repeat remote stop after updating the receiver")
		}
		if d.Pending != nil && !reflect.DeepEqual(*d.Pending, q) {
			return errors.New("check remote status first; if original reply is unconfirmed, explicitly retry it with the same ID or stop")
		}
		d.Pending = &q
	}
	if action == "submit" || action == "reply" {
		current, err := loadSession(dir)
		if err != nil {
			return err
		}
		if current.Intent != "" {
			return fmt.Errorf("session intent is %s", current.Intent)
		}
	}
	if err := writeJSON(path, d); err != nil {
		return err
	}
	// An ambiguous submit is always queried first. Only explicit submit can retry a missing task.
	query := remoteRequest{Action: "status", ID: id, Key: d.Task.Key}
	op := query
	if action == "result" {
		op.Action = "result"
	}
	if d.Pending != nil && d.Pending.Action == "reply" && action != "reply" {
		op.QueryReply = d.Pending.Reply
	}
	if d.Pending != nil && (fresh || d.Pending.Action == "stop" || action == "reply") {
		op = *d.Pending
	}
	send := func(req remoteRequest) (remoteResponse, error) {
		if req.Mode != "" || req.Action == "reply" && req.Base != "" {
			return sendTask(d.Host, s.Project.Path, req, materials)
		}
		return exchangeData(ctx, d.Host, req, nil, "")
	}
	r, transportErr := send(op)
	if transportErr != nil && op.Action == "submit" {
		// Never guess whether a failed SSH call reached the receiver.
		if seen, err := exchange(d.Host, query); err == nil && seen.Status != "" && seen.Status != "missing" && seen.Error == "" {
			r, transportErr = seen, nil
		}
	}
	if transportErr == nil && r.Status == "missing" && r.Error == "" &&
		action == "submit" && !fresh && d.Pending != nil && d.Pending.Action == "submit" {
		r, transportErr = send(d.Task)
	}
	if transportErr == nil && r.Error == "" {
		if op.QueryReply != "" && r.ReplyDigest != "" {
			if r.ReplyDigest != replyDigest(*d.Pending) {
				r.Error = "reply receipt conflict"
			} else {
				op = *d.Pending
			}
		}
		r.ReplyDigest = ""
		if r.Error == "" {
			r.Error = d.snapshotError(op.Action, r)
		}
	}
	d.Issue = r.Error
	if transportErr != nil {
		d.Issue = "SSH unavailable; last confirmed snapshot only"
		d.Connection = "offline"
	} else {
		d.Connection = "online"
		if r.Error != "" && op.Action == "reply" {
			// A rejected reply must not silently start later when polling status.
			d.Pending = nil
		}
		if r.Error == "" {
			if op.Action == "reply" && op.Mode == "develop" && op.Base != "" && r.Mode == "develop" && r.Base == op.Base {
				d.DevelopBase = op.Base
			}
			d.record(r)
			if r.Status != "missing" && (d.Pending == nil || d.Pending.Action == "submit" || op.Action == "reply" || d.Pending.Action == "stop" &&
				r.Intent == d.Pending.Intent && (r.Stopped || r.Status == "stopped")) {
				d.Pending = nil
			}
		}
	}
	if err := writeJSON(path, d); err != nil {
		return err
	}
	if transportErr == nil && r.Error == "" {
		switch action {
		case "collect":
			return collect(dir, s, d)
		case "confirm":
			return confirm(dir, s, d, a[2])
		}
	}
	if printResult {
		pending := ""
		if d.Pending != nil {
			pending = d.Pending.Action + " " + d.Pending.Intent
		}
		same := d.Connection == "online" && r.Error == "" && d.Last.Status == "finished" && d.Last.Head == d.Task.Base && !d.Last.Dirty && d.Pending == nil
		if err := emit(map[string]any{
			"id": id, "host": d.Host, "base": d.Task.Base, "same_candidate": same,
			"connection": d.Connection, "pending": strings.TrimSpace(pending), "last": d.Last, "error": r.Error,
		}); err != nil {
			return err
		}
	}
	if transportErr != nil {
		return transportErr
	}
	if r.Error != "" {
		return errors.New(r.Error)
	}
	if !printResult && d.Pending != nil && d.Pending.Action == "stop" {
		return errors.New("remote stop pending confirmation: " + id)
	}
	return nil
}

func stopIntent(s string) bool { return s == "pause" || s == "cancel" || s == "abandon" }

func taskOptions(q *remoteRequest, args []string) ([]string, error) {
	f := flags("remote")
	var paths []string
	f.StringVar(&q.Mode, "mode", "", "")
	f.StringVar(&q.Check, "check", "", "")
	if q.Action == "submit" {
		f.Func("attach", "", func(p string) error { paths = append(paths, p); return nil })
	} else {
		f.StringVar(&q.Base, "base", "", "")
	}
	if err := f.Parse(args); err != nil {
		return nil, err
	}
	if len(f.Args()) != 0 || q.Action == "submit" && q.Mode == "" || q.Mode != "" && q.Mode != "develop" && q.Mode != "verify" || q.Check != "" && q.Mode != "verify" || q.Base != "" && !fullCommit.MatchString(q.Base) {
		return nil, errors.New("expected --mode develop|verify, optional --check NAME for verify")
	}
	return paths, nil
}
