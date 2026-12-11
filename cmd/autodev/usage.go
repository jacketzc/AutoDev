package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

type tokenCounts struct {
	Input     *uint64 `json:"input_tokens"`
	Cached    *uint64 `json:"cached_input_tokens"`
	Output    *uint64 `json:"output_tokens"`
	Reasoning *uint64 `json:"reasoning_output_tokens"`
	Total     *uint64 `json:"total_tokens"`
}
type tokenUsage struct {
	tokenCounts
	Uncached *uint64  `json:"uncached_input_tokens"`
	HitRate  *float64 `json:"cache_hit_rate"`
}

func (c tokenCounts) usage() tokenUsage {
	u := tokenUsage{tokenCounts: c}
	if c.Cached != nil {
		n := *c.Input - *c.Cached
		u.Uncached = &n
		if *c.Input > 0 {
			rate := float64(*c.Cached) / float64(*c.Input)
			u.HitRate = &rate
		}
	}
	return u
}

// Codex reports reasoning as a subset of output. Validate native totals when present.
func (c *tokenCounts) validate() bool {
	if c.Input == nil || c.Output == nil || *c.Input > math.MaxUint64-*c.Output ||
		c.Cached != nil && *c.Cached > *c.Input || c.Reasoning != nil && *c.Reasoning > *c.Output {
		return false
	}
	total := *c.Input + *c.Output
	if c.Total != nil && *c.Total != total {
		return false
	}
	c.Total = &total
	return true
}

func addTokens(a, b *uint64) *uint64 {
	if a == nil || b == nil || *a > math.MaxUint64-*b {
		return nil
	}
	n := *a + *b
	return &n
}

func (c tokenCounts) add(b tokenCounts) tokenCounts {
	if c.Total == nil {
		return b
	}
	return tokenCounts{addTokens(c.Input, b.Input), addTokens(c.Cached, b.Cached),
		addTokens(c.Output, b.Output), addTokens(c.Reasoning, b.Reasoning), addTokens(c.Total, b.Total)}
}

type usageSettings struct {
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
}

var usageSetting = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,79}$`)

func settings(model, effort string) usageSettings {
	if !usageSetting.MatchString(model) {
		model = ""
	}
	if !usageSetting.MatchString(effort) {
		effort = ""
	}
	return usageSettings{model, effort}
}

type usageRun struct {
	ID        string        `json:"run_id"`
	Role      string        `json:"role"`
	Task      string        `json:"task,omitempty"`
	Thread    string        `json:"thread_id,omitempty"`
	Requested usageSettings `json:"requested_settings"`
	Issue     string        `json:"issue,omitempty"`
}

type usageThread struct {
	ID       string          `json:"thread_id"`
	Role     string          `json:"role"`
	Task     string          `json:"task,omitempty"`
	Observed tokenUsage      `json:"observed"`
	Settings []usageSettings `json:"native_turn_settings,omitempty"`
	Source   string          `json:"rollout,omitempty"`
	Line     int             `json:"snapshot_line,omitempty"`
	Issues   []string        `json:"issues,omitempty"`

	tree       string
	started    time.Time
	conflicted bool
}

type usageReport struct {
	Session  string                `json:"session_id"`
	Backend  string                `json:"backend"`
	Coverage string                `json:"coverage"`
	Observed tokenUsage            `json:"observed"`
	Roles    map[string]tokenUsage `json:"roles,omitempty"`
	Threads  []*usageThread        `json:"threads,omitempty"`
	Runs     []usageRun            `json:"runs,omitempty"`
	Limits   []string              `json:"limits"`
}

func usageCommand(args []string) error {
	var ids []string
	asJSON := false
	for _, arg := range args {
		switch {
		case arg == "--json" && !asJSON:
			asJSON = true
		case identifier.MatchString(arg):
			ids = append(ids, arg)
		default:
			return errors.New("usage: autodev usage [SESSION_ID] [--json]")
		}
	}
	if bound := os.Getenv("AUTODEV_SESSION"); bound != "" || os.Getenv("AUTODEV_ROLE") != "" {
		if bound == "" || len(ids) == 1 && ids[0] != bound {
			return errors.New("usage is restricted to the current AutoDev session")
		}
	}
	report, err := selectUsage(ids)
	if err != nil {
		return err
	}
	if asJSON {
		return emit(report)
	}
	fmt.Printf("AutoDev session %s (%s), coverage %s\n", report.Session, report.Backend, report.Coverage)
	printTokenUsage("Session", report.Observed)
	for _, role := range []string{"proxy", "worker", "reviewer"} {
		if u, ok := report.Roles[role]; ok {
			printTokenUsage(role, u)
		}
	}
	for _, t := range report.Threads {
		for _, issue := range t.Issues {
			fmt.Printf("  %s %s: %s\n", t.Role, t.ID, issue)
		}
	}
	for _, r := range report.Runs {
		if r.Issue != "" {
			fmt.Printf("  Run %s: %s\n", r.ID, r.Issue)
		}
	}
	for _, limit := range report.Limits {
		fmt.Println("  " + limit)
	}
	return nil
}

func selectUsage(ids []string) (usageReport, error) {
	store := storage()
	root, err := openUsageRoot(store)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return usageReport{}, errors.New("session storage is unreadable")
	}
	if root != nil {
		defer root.Close()
	}
	var session *os.File
	defer func() {
		if session != nil {
			session.Close()
		}
	}()
	lookup := func(id string) (string, Session, error) {
		if !identifier.MatchString(id) {
			return "", Session{}, errors.New("invalid session ID")
		}
		if session != nil {
			session.Close()
			session = nil
		}
		if root != nil {
			session, _ = openUsagePath(root, id, true)
		}
		if session == nil {
			return "", Session{}, fmt.Errorf("session %s: state and backup unavailable", id)
		}
		s, err := loadSessionWith(id, func(name string, s *Session) error {
			return readUsageJSON(session, name, s)
		}, func(name string) {
			fmt.Fprintf(os.Stderr, "Session %s: %s is unreadable or malformed.\n", id, name)
		})
		return filepath.Join(store, id), s, err
	}
	find := func() ([]Session, error) {
		return matchingWith(lookup, func() ([]string, error) {
			if root == nil {
				return nil, nil
			}
			names, err := root.Readdirnames(-1)
			sort.Strings(names)
			return names, err
		})
	}
	dir, s, err := chooseSessionWith(ids, false, lookup, find)
	if err != nil {
		return usageReport{}, err
	}
	return sessionUsage(dir, s, session), nil
}

func printTokenUsage(label string, u tokenUsage) {
	format := func(n *uint64) string {
		if n == nil {
			return "unknown"
		}
		return strconv.FormatUint(*n, 10)
	}
	hit := "unknown"
	if u.HitRate != nil {
		hit = fmt.Sprintf("%.2f%%", *u.HitRate*100)
	}
	fmt.Printf("%s: %s total, %s input (%s cached, %s uncached, %s hit rate), %s output (%s reasoning)\n",
		label, format(u.Total), format(u.Input), format(u.Cached), format(u.Uncached), hit, format(u.Output), format(u.Reasoning))
}

func sessionUsage(dir string, s Session, session *os.File) usageReport {
	report := usageReport{Session: s.ID, Backend: s.Agent, Coverage: "unknown"}
	if s.Agent != codexAgent {
		report.Limits = []string{"Native DeepSeek token accounting is unverified."}
		return report
	}
	report.Limits = []string{
		"Only recorded AutoDev threads are included. Native subagent coverage and overlap are unknown.",
		"Actual request counts and per-run token deltas are unavailable.",
	}
	// Resume can bind several runs to one native thread. Count its cumulative
	// rollout once, and exclude it entirely if the run owners disagree.
	threads := map[string]*usageThread{}
	addThread := func(id, role, task, tree string, started time.Time) {
		if t, ok := threads[id]; ok {
			if t.Role != role || t.tree != tree || t.Task != "" && task != "" && t.Task != task {
				t.conflicted = true
			} else if t.Task == "" {
				t.Task = task
			}
			if !started.IsZero() && (t.started.IsZero() || started.Before(t.started)) {
				t.started = started
			}
			return
		}
		t := &usageThread{ID: id, Role: role, Task: task, tree: tree, started: started}
		threads[id] = t
		report.Threads = append(report.Threads, t)
	}
	for _, id := range append(append([]string(nil), s.Previous...), s.Proxy) {
		if threadID.MatchString(id) {
			addThread(strings.ToLower(id), "proxy", "", integration(dir), s.Created)
		} else {
			report.Limits = append(report.Limits, "A Proxy thread binding is missing or invalid.")
		}
	}
	runs, err := openUsagePath(session, "runs", true)
	var entries []string
	if err == nil {
		defer runs.Close()
		entries, err = runs.Readdirnames(-1)
		sort.Strings(entries)
	}
	if err != nil {
		report.Limits = append(report.Limits, "Run metadata directory is unavailable.")
	}
	for _, id := range entries {
		if !identifier.MatchString(id) {
			continue
		}
		run, err := openUsagePath(runs, id, true)
		if err != nil {
			report.Runs = append(report.Runs, usageRun{ID: id, Issue: "Run metadata is unavailable."})
			continue
		}
		r, err := readUsageRun(run, id)
		if err != nil {
			run.Close()
			report.Runs = append(report.Runs, usageRun{ID: id, Issue: "Run metadata is unavailable."})
			continue
		}
		switch r.Role {
		case "preview", "desktop":
			run.Close()
			continue
		case "worker", "reviewer":
		default:
			run.Close()
			report.Runs = append(report.Runs, usageRun{ID: id, Issue: "Run role is missing or unrecognized. Usage excluded."})
			continue
		}
		ru := usageRun{ID: id, Role: r.Role, Requested: settings(r.Model, r.Effort)}
		if _, err := s.repository(r.Repo); err != nil {
			run.Close()
			ru.Issue = "Run repository is unknown. Usage excluded."
			report.Runs = append(report.Runs, ru)
			continue
		}
		if identifier.MatchString(r.Task) {
			ru.Task = r.Task
		} else if r.Task == "" && r.Role == "reviewer" && identifier.MatchString(r.From) {
			if from, err := openUsagePath(runs, r.From, true); err == nil {
				worker, err := readUsageRun(from, r.From)
				from.Close()
				if err == nil && worker.Role == "worker" && identifier.MatchString(worker.Task) {
					ru.Task = worker.Task
				}
			}
		}
		ru.Thread, ru.Issue = runUsageThread(run, r.Resume)
		run.Close()
		if ru.Thread != "" {
			tree := repoTree(dir, r.Repo)
			if ru.Task != "" {
				tree = workerTree(dir, ru.Task)
			}
			if r.Role == "reviewer" {
				// Standalone reviews can have a task label while running in
				// integration. Older reviews may have only a worktree.
				if r.Tree == repoTree(dir, r.Repo) || ru.Task == "" && filepath.Dir(r.Tree) == filepath.Join(dir, "trees") {
					tree = r.Tree
				}
			}
			addThread(ru.Thread, r.Role, ru.Task, tree, r.Started)
		}
		report.Runs = append(report.Runs, ru)
	}

	home := os.Getenv("CODEX_HOME")
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err == nil {
			home = filepath.Join(userHome, ".codex")
		}
	}
	root, err := openUsageRoot(home)
	if err == nil {
		defer root.Close()
	}
	var total tokenCounts
	roles := map[string]tokenCounts{}
	for _, r := range report.Runs {
		if r.Role != "" {
			roles[r.Role] = tokenCounts{}
		}
	}
	for _, t := range report.Threads {
		role := roles[t.Role]
		roles[t.Role] = role
		if t.conflicted {
			t.Issues = append(t.Issues, "Conflicting thread attribution. Usage excluded.")
			continue
		}
		if root == nil {
			t.Issues = append(t.Issues, "Codex home is unavailable.")
			continue
		}
		t.readRollout(root)
		if c := t.Observed.tokenCounts; c.Total != nil {
			next := total.add(c)
			if next.Total == nil {
				report.Limits = append(report.Limits, "Observed token totals exceed the supported range. Session totals are unavailable.")
				return report
			}
			total, roles[t.Role] = next, role.add(c)
		}
	}
	report.Observed = total.usage()
	if total.Total != nil {
		report.Coverage = "partial"
	}
	report.Roles = make(map[string]tokenUsage, len(roles))
	for role, counts := range roles {
		report.Roles[role] = counts.usage()
	}
	return report
}

const usageOpenFlags = unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK

func openUsageRoot(path string) (*os.File, error) {
	fd, err := unix.Open(path, usageOpenFlags|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

// Descend from an already opened directory, with no symlinks in any component.
// openat is available on all supported Linux versions.
func openUsagePath(root *os.File, path string, directory bool) (*os.File, error) {
	parts := strings.Split(path, string(filepath.Separator))
	parent := root
	for i, part := range parts {
		if part == "" || part == "." || part == ".." {
			if parent != root {
				parent.Close()
			}
			return nil, os.ErrInvalid
		}
		flags := usageOpenFlags
		if directory || i < len(parts)-1 {
			flags |= unix.O_DIRECTORY
		}
		fd, err := unix.Openat(int(parent.Fd()), part, flags, 0)
		if parent != root {
			parent.Close()
		}
		if err != nil {
			return nil, err
		}
		parent = os.NewFile(uintptr(fd), part)
	}
	if !directory {
		info, err := parent.Stat()
		if err != nil || !info.Mode().IsRegular() {
			parent.Close()
			return nil, os.ErrInvalid
		}
	}
	return parent, nil
}

func readUsageJSON(dir *os.File, name string, out any) error {
	const limit = 1 << 20
	f, err := openUsagePath(dir, name, false)
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return err
	}
	if len(data) > limit {
		return os.ErrInvalid
	}
	return json.Unmarshal(data, out)
}

type usageRunMetadata struct {
	ID, Role, Task, Tree, Resume, From, Model, Effort, Repo string
	Started                                                 time.Time
}

func readUsageRun(dir *os.File, id string) (usageRunMetadata, error) {
	var r usageRunMetadata
	err := readUsageJSON(dir, "run.json", &r)
	if err == nil && r.ID != id {
		err = os.ErrInvalid
	}
	return r, err
}

var errUsageStartConflict = errors.New("conflicting native stdout startup IDs")
var errUsageTornTail = errors.New("incomplete non-startup stdout event")

// An interrupted writer can leave a trailing fragment. Recover only from a
// fragment whose native event type is already known to carry no startup ID.
func tornUsageTail(line []byte) bool {
	if !utf8.Valid(line) {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(line))
	start, _ := decoder.Token()
	if start != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	ordinary := false
	for decoder.More() {
		token, err := decoder.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			return false
		}
		folded := strings.ToLower(key)
		if key != folded && (folded == "type" || folded == "thread_id") {
			return false
		}
		key = folded
		if seen[key] || key == "thread_id" {
			return false
		}
		seen[key] = true
		if key == "type" {
			var kind string
			if decoder.Decode(&kind) != nil {
				return false
			}
			switch kind {
			case "turn.started", "turn.completed", "turn.failed", "item.started", "item.updated", "item.completed", "error":
				ordinary = true
			}
			continue
		}
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			return ordinary && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF))
		}
	}
	_, err := decoder.Token()
	return ordinary && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF))
}

func usageEvent(line []byte) (event codexEvent, err error) {
	fields, err := dshJSONObject(line)
	if err != nil {
		return event, err
	}
	for key := range fields {
		folded := strings.ToLower(key)
		if key != folded && (folded == "type" || folded == "thread_id") {
			return event, os.ErrInvalid
		}
	}
	if bytes.Equal(fields["thread_id"], []byte("null")) {
		return event, os.ErrInvalid
	}
	if err := json.Unmarshal(line, &event); err != nil || event.Type == "" {
		return event, os.ErrInvalid
	}
	return event, nil
}

func readUsageStart(dir *os.File) (string, error) {
	f, err := openUsagePath(dir, "stdout", false)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	// Inspect a fixed snapshot. Keep the first record bounded separately from
	// later native events, which can carry substantial tool output.
	reader := bufio.NewReaderSize(io.LimitReader(f, info.Size()), 4096)
	line, err := reader.ReadSlice('\n')
	if err == io.EOF && len(line) == 0 {
		return "", nil
	}
	started, parseErr := usageEvent(line)
	id := started.Thread
	if err != nil || parseErr != nil || started.Type != "thread.started" || !threadID.MatchString(id) {
		return "", os.ErrInvalid
	}
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), 16*1024*1024)
	var unterminated bool
	scanner.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		unterminated = atEOF && bytes.IndexByte(data, '\n') < 0
		return bufio.ScanLines(data, atEOF)
	})
	for scanner.Scan() {
		event, err := usageEvent(scanner.Bytes())
		if err != nil {
			if unterminated && tornUsageTail(scanner.Bytes()) {
				return id, errUsageTornTail
			}
			return "", os.ErrInvalid
		}
		if event.Type == "thread.started" && !strings.EqualFold(event.Thread, id) {
			return "", errUsageStartConflict
		}
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	return id, nil
}

func runUsageThread(dir *os.File, resume string) (string, string) {
	var result *struct{ Thread string }
	candidates := []string{resume}
	var issues []string
	if err := readUsageJSON(dir, "result.json", &result); err == nil && result != nil {
		candidates = append(candidates, result.Thread)
	} else if !errors.Is(err, os.ErrNotExist) {
		issues = append(issues, "Native result binding is unreadable or malformed.")
	}
	if started, err := readUsageStart(dir); err == nil {
		candidates = append(candidates, started)
	} else if errors.Is(err, errUsageTornTail) {
		candidates = append(candidates, started)
		issues = append(issues, "Native stdout ends with an incomplete non-startup event. Valid startup binding retained.")
	} else if errors.Is(err, errUsageStartConflict) {
		issues = append(issues, "Native stdout startup IDs conflict. This source is excluded from usage attribution.")
	} else if !errors.Is(err, os.ErrNotExist) {
		issues = append(issues, "Native stdout binding is unreadable or malformed.")
	}
	var id string
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		if !threadID.MatchString(candidate) || id != "" && !strings.EqualFold(id, candidate) {
			issues = append(issues, "Native thread bindings conflict or are invalid.")
			return "", strings.Join(issues, " ")
		}
		id = strings.ToLower(candidate)
	}
	if id == "" {
		issues = append(issues, "Native thread binding is unavailable.")
	}
	return id, strings.Join(issues, " ")
}

// UUIDv7 carries the creation date. Check neighboring dates for local timezone
// differences. Older IDs use known launch dates, plus the flat archive.
func (t *usageThread) rolloutPaths(root *os.File) ([]string, bool) {
	days := []time.Time{t.started}
	if t.ID[14] == '7' {
		if ms, err := strconv.ParseInt(strings.ReplaceAll(t.ID[:13], "-", ""), 16, 64); err == nil {
			days = append(days, time.UnixMilli(ms).UTC())
		}
	}
	dirs := map[string]bool{"archived_sessions": true}
	for _, day := range days {
		if !day.IsZero() {
			for delta := -1; delta <= 1; delta++ {
				dirs[filepath.Join("sessions", day.AddDate(0, 0, delta).Format("2006/01/02"))] = true
			}
		}
	}
	var paths []string
	var unavailable bool
	for path := range dirs {
		dir, err := openUsagePath(root, path, true)
		if err == nil {
			var entries []string
			entries, err = dir.Readdirnames(-1)
			dir.Close()
			suffix := "-" + t.ID + ".jsonl"
			for _, name := range entries {
				if stamp, ok := strings.CutPrefix(name, "rollout-"); ok && strings.HasSuffix(stamp, suffix) {
					if _, err := time.Parse("2006-01-02T15-04-05", strings.TrimSuffix(stamp, suffix)); err == nil {
						paths = append(paths, filepath.Join(path, name))
					}
				}
			}
		}
		unavailable = unavailable || err != nil && !errors.Is(err, os.ErrNotExist)
	}
	return paths, unavailable
}

func (t *usageThread) readRollout(root *os.File) {
	paths, unavailable := t.rolloutPaths(root)
	if unavailable {
		t.Issues = append(t.Issues, "A scoped native rollout directory is unreadable.")
	}
	switch len(paths) {
	case 0:
		t.Issues = append(t.Issues, "Matching native rollout is unavailable in the scoped lookup.")
		return
	case 1:
	default:
		t.Issues = append(t.Issues, "Multiple native rollouts may overlap. Usage excluded.")
		return
	}
	f, err := openUsagePath(root, paths[0], false)
	if err != nil {
		t.Issues = append(t.Issues, "Matching native rollout is unreadable.")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		t.Issues = append(t.Issues, "Matching native rollout is unreadable.")
		return
	}
	t.scanRollout(io.LimitReader(f, info.Size()), paths[0])
}

// Codex 0.174.0 records response usage before its token-count event.
// Compaction responses have an immediately following compacted record and
// appear in thread_token_usage while the token-count events omit them.
type codexResponseUsage struct {
	seen                             map[string]bool
	total, omitted, last, checkpoint tokenCounts
	line, compaction, checkpointLine int
	found, confirmed, invalid        bool
}

func (c tokenCounts) sameFull(b tokenCounts) bool {
	return c.Input != nil && b.Input != nil && *c.Input == *b.Input &&
		c.Cached != nil && b.Cached != nil && *c.Cached == *b.Cached &&
		c.Output != nil && b.Output != nil && *c.Output == *b.Output &&
		c.Reasoning != nil && b.Reasoning != nil && *c.Reasoning == *b.Reasoning
}

func (r *codexResponseUsage) record(payload json.RawMessage, thread string, line int) {
	r.found = true
	if r.invalid {
		return
	}
	var native struct {
		Thread   string      `json:"thread_id"`
		Turn     string      `json:"turn_id"`
		Root     string      `json:"root_turn_id"`
		Response string      `json:"response_id"`
		Usage    tokenCounts `json:"usage"`
		Total    tokenCounts `json:"thread_token_usage"`
	}
	if json.Unmarshal(payload, &native) != nil || !strings.EqualFold(native.Thread, thread) ||
		!threadID.MatchString(native.Turn) || native.Root != native.Turn || native.Response == "" ||
		len(native.Response) > 128 || r.seen[native.Response] || !native.Usage.validate() || !native.Total.validate() {
		r.invalid = true
		return
	}
	sum := r.total.add(native.Usage)
	if sum.Total == nil || !sum.sameFull(native.Total) {
		r.invalid = true
		return
	}
	r.seen[native.Response] = true
	r.total, r.last, r.line = sum, native.Usage, line
}

func (r *codexResponseUsage) compact(line int) {
	if !r.invalid && r.line == line-1 {
		r.compaction = line
		r.omitted = r.omitted.add(r.last)
	}
}

func (r *codexResponseUsage) corroborate(primary tokenCounts) {
	if r.invalid {
		return
	}
	if r.total.Total == nil {
		r.invalid = *primary.Total != 0
		return
	}
	// In the verified CLI version, compaction responses can be absent from
	// token_count. Require the adjusted snapshot to match all native counters.
	r.invalid = !r.omitted.add(primary).sameFull(r.total)
	r.confirmed = !r.invalid
	if r.confirmed && r.compaction != 0 {
		r.checkpoint, r.checkpointLine = r.total, r.line
	}
}

func (t *usageThread) scanRollout(in io.Reader, path string) {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	type event struct {
		Type    string
		Payload json.RawMessage
	}
	var first event
	var meta struct {
		ID, Cwd                string
		Source                 string
		Version                string `json:"cli_version"`
		ForkedFromID           string `json:"forked_from_id"`
		ForkedFromThreadID     string `json:"forked_from_thread_id"`
		ParentThreadID         string `json:"parent_thread_id"`
		AttachedThreadParentID string `json:"attached_thread_parent_id"`
	}
	if !scanner.Scan() || json.Unmarshal(scanner.Bytes(), &first) != nil || first.Type != "session_meta" ||
		json.Unmarshal(first.Payload, &meta) != nil || !strings.EqualFold(meta.ID, t.ID) || meta.Cwd != t.tree {
		t.Issues = append(t.Issues, "Native rollout metadata does not verify the thread and its worktree.")
		return
	}
	t.Source = path
	switch meta.Source {
	case "cli", "vscode", "exec":
	default:
		t.Issues = append(t.Issues, "Native thread origin is unknown. Usage excluded.")
		return
	}
	if meta.ForkedFromID != "" || meta.ForkedFromThreadID != "" || meta.ParentThreadID != "" || meta.AttachedThreadParentID != "" {
		t.Issues = append(t.Issues, "Native thread may inherit earlier usage. Usage excluded.")
		return
	}

	var last tokenCounts
	responses := codexResponseUsage{
		seen:    make(map[string]bool),
		invalid: meta.Version != "0.174.0",
	}
	var maxCached, maxReasoning uint64
	var open, incomplete, malformed, invalid, reset bool
	seen := map[usageSettings]bool{}
scan:
	for line := 2; scanner.Scan(); line++ {
		var record event
		if json.Unmarshal(scanner.Bytes(), &record) != nil {
			malformed = true
			responses.invalid = true
			continue
		}
		switch record.Type {
		case "token_usage_record":
			responses.record(record.Payload, t.ID, line)
		case "compacted":
			responses.compact(line)
		case "turn_context":
			var context usageSettings
			if json.Unmarshal(record.Payload, &context) == nil {
				config := settings(context.Model, context.Effort)
				if config != (usageSettings{}) && !seen[config] {
					seen[config] = true
					t.Settings = append(t.Settings, config)
				}
			}
		case "event_msg":
			var msg struct {
				Type string
				Info *struct {
					Total tokenCounts `json:"total_token_usage"`
				}
			}
			if json.Unmarshal(record.Payload, &msg) != nil {
				invalid = true
				responses.invalid = true
				continue
			}
			switch msg.Type {
			case "task_started":
				incomplete = incomplete || open
				open = true
			case "task_complete":
				open = false
			case "turn_aborted":
				incomplete, open = true, false
			case "token_count":
				if msg.Info == nil {
					// Native rate-limit updates can have no token snapshot.
					continue
				}
				c := msg.Info.Total
				if !c.validate() {
					invalid = true
					responses.invalid = true
					continue
				}
				if last.Total != nil && (*c.Input < *last.Input || *c.Output < *last.Output ||
					c.Cached != nil && *c.Cached < maxCached || c.Reasoning != nil && *c.Reasoning < maxReasoning) {
					reset = true
					break scan
				}
				if c.Cached != nil {
					maxCached = *c.Cached
				}
				if c.Reasoning != nil {
					maxReasoning = *c.Reasoning
				}
				responses.corroborate(c)
				last, t.Line = c, line
			}
		}
	}
	if reset {
		t.Issues = append(t.Issues, "Cumulative counters decreased. Usage after the decrease is excluded.")
	}
	if responses.found {
		switch {
		case responses.confirmed && !responses.invalid && responses.compaction < t.Line && !reset && scanner.Err() == nil:
			last, t.Line = responses.total, responses.line
		case responses.checkpointLine != 0 && (last.Total == nil || *responses.checkpoint.Total > *last.Total):
			last, t.Line = responses.checkpoint, responses.checkpointLine
			t.Issues = append(t.Issues, "Native response coverage is incomplete. Last corroborated compaction-adjusted snapshot retained.")
		default:
			t.Issues = append(t.Issues, "Native response coverage is incomplete. Only token-count events are included.")
		}
	}
	t.Observed = last.usage()
	if malformed || scanner.Err() != nil {
		t.Issues = append(t.Issues, "Native rollout has an incomplete or unreadable record.")
	}
	if invalid || last.Total == nil {
		t.Issues = append(t.Issues, "Native token counters have missing or unrecognized data.")
	}
	if last.Total != nil && (last.Cached == nil || last.Reasoning == nil) {
		t.Issues = append(t.Issues, "Native cache or reasoning counters are unavailable.")
	}
	if open || incomplete {
		t.Issues = append(t.Issues, "At least one turn was interrupted or has no terminal event. Recorded usage is retained.")
	}
}
