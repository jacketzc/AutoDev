package main

import (
	"bufio"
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

func lessTokenCount(a, b *uint64) bool { return a != nil && b != nil && *a < *b }

func (c tokenCounts) lessThan(b tokenCounts) bool {
	return lessTokenCount(c.Input, b.Input) || lessTokenCount(c.Output, b.Output) ||
		lessTokenCount(c.Cached, b.Cached) || lessTokenCount(c.Reasoning, b.Reasoning)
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
	dir, s, err := chooseSession(ids, false)
	if err != nil {
		return err
	}
	report := sessionUsage(dir, s)
	if asJSON {
		return emit(report)
	}
	fmt.Printf("AutoDev session %s (%s), coverage %s\n", s.ID, s.Agent, report.Coverage)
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

func sessionUsage(dir string, s Session) usageReport {
	report := usageReport{Session: s.ID, Backend: s.Agent, Coverage: "unknown"}
	if s.Agent != codexAgent {
		report.Limits = []string{"Native DeepSeek token accounting is unverified."}
		return report
	}
	report.Limits = []string{
		"Only recorded AutoDev threads are included. Native subagent coverage and overlap are unknown.",
		"Actual request counts and per-run token deltas are unavailable.",
	}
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
	runs, err := os.ReadDir(filepath.Join(dir, "runs"))
	if err != nil {
		report.Limits = append(report.Limits, "Run metadata directory is unavailable.")
	}
	for _, entry := range runs {
		id := entry.Name()
		if !entry.IsDir() || !identifier.MatchString(id) {
			continue
		}
		r, err := loadRun(dir, id)
		if err != nil {
			report.Runs = append(report.Runs, usageRun{ID: id, Issue: "Run metadata is unavailable."})
			continue
		}
		if r.Role != "worker" && r.Role != "reviewer" {
			continue
		}
		ru := usageRun{ID: id, Role: r.Role, Requested: settings(r.Model, r.Effort)}
		if identifier.MatchString(r.Task) {
			ru.Task = r.Task
		} else if r.Task == "" && r.Role == "reviewer" && r.From != "" {
			if worker, err := loadRun(dir, r.From); err == nil && worker.Role == "worker" && identifier.MatchString(worker.Task) {
				ru.Task = worker.Task
			}
		}
		ru.Thread, ru.Issue = runUsageThread(runDir(dir, id), r.Resume)
		if ru.Thread != "" {
			tree := integration(dir)
			if ru.Task != "" {
				tree = workerTree(dir, ru.Task)
			}
			if r.Role == "reviewer" {
				// Standalone reviews can have a task label while running in
				// integration. Older reviews may have only a worktree.
				if r.Tree == integration(dir) || ru.Task == "" && filepath.Dir(r.Tree) == filepath.Join(dir, "trees") {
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
	root, err := os.Open(home)
	if err == nil {
		defer root.Close()
	}
	var total tokenCounts
	roles := map[string]tokenCounts{}
	for _, t := range report.Threads {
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
			next, role := total.add(c), roles[t.Role].add(c)
			if next.Total == nil {
				report.Limits = append(report.Limits, "Observed token totals exceed the supported range. Session totals are unavailable.")
				return report
			}
			total, roles[t.Role] = next, role
		}
	}
	report.Observed = total.usage()
	if total.Total != nil {
		report.Coverage = "partial"
	}
	report.Roles = make(map[string]tokenUsage)
	for _, t := range report.Threads {
		report.Roles[t.Role] = roles[t.Role].usage()
	}
	for _, r := range report.Runs {
		if r.Role != "" {
			report.Roles[r.Role] = roles[r.Role].usage()
		}
	}
	return report
}

func runUsageThread(dir, resume string) (string, string) {
	var result struct{ Thread string }
	_ = readJSON(filepath.Join(dir, "result.json"), &result)
	var started codexEvent
	// Verified native exec streams start with thread.started, even on resume.
	if f, err := os.Open(filepath.Join(dir, "stdout")); err == nil {
		line, err := bufio.NewReader(f).ReadSlice('\n')
		if err == nil {
			_ = json.Unmarshal(line, &started)
		}
		f.Close()
	}
	if started.Type != "thread.started" {
		started.Thread = ""
	}
	var id string
	for _, candidate := range []string{resume, result.Thread, started.Thread} {
		if candidate == "" {
			continue
		}
		if !threadID.MatchString(candidate) || id != "" && !strings.EqualFold(id, candidate) {
			return "", "Native thread bindings conflict or are invalid."
		}
		id = strings.ToLower(candidate)
	}
	if id == "" {
		return "", "Native thread binding is unavailable."
	}
	return id, ""
}

// UUIDv7 carries the creation date. Check neighboring dates for local timezone
// differences. Older IDs use known launch dates, plus the flat archive.
func (t *usageThread) rolloutPaths(home string) []string {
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
	for dir := range dirs {
		for _, match := range rolloutNames(filepath.Join(home, dir), t.ID) {
			paths = append(paths, filepath.Join(dir, match))
		}
	}
	sort.Strings(paths)
	return paths
}

func rolloutNames(dir, id string) []string {
	entries, _ := os.ReadDir(dir)
	var names []string
	for _, e := range entries {
		name := e.Name()
		const prefix = "rollout-"
		suffix := "-" + id + ".jsonl"
		if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, suffix) || !e.Type().IsRegular() {
			continue
		}
		stamp := strings.TrimSuffix(strings.TrimPrefix(name, prefix), suffix)
		if _, err := time.Parse("2006-01-02T15-04-05", stamp); err == nil {
			names = append(names, name)
		}
	}
	return names
}

func (t *usageThread) readRollout(root *os.File) {
	paths := t.rolloutPaths(root.Name())
	switch len(paths) {
	case 0:
		t.Issues = append(t.Issues, "Matching native rollout is unavailable in the scoped lookup.")
		return
	case 1:
	default:
		t.Issues = append(t.Issues, "Multiple native rollouts may overlap. Usage excluded.")
		return
	}
	fd, err := unix.Openat2(int(root.Fd()), paths[0], &unix.OpenHow{
		Flags: unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NONBLOCK, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS,
	})
	if err != nil {
		t.Issues = append(t.Issues, "Matching native rollout is unreadable.")
		return
	}
	f := os.NewFile(uintptr(fd), paths[0])
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		t.Issues = append(t.Issues, "Matching native rollout is unreadable.")
		return
	}
	t.scanRollout(io.LimitReader(f, info.Size()), paths[0])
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

	var last, pending tokenCounts
	var pendingLine int
	var maxCached, maxReasoning uint64
	var open, incomplete, malformed, invalid, divergent, reset bool
	seen := map[usageSettings]bool{}
scan:
	for line := 2; scanner.Scan(); line++ {
		var record event
		if json.Unmarshal(scanner.Bytes(), &record) != nil {
			malformed = true
			continue
		}
		switch record.Type {
		case "token_usage_record":
			var native struct {
				Thread string      `json:"thread_id"`
				Turn   string      `json:"turn_id"`
				Root   string      `json:"root_turn_id"`
				Total  tokenCounts `json:"thread_token_usage"`
			}
			if json.Unmarshal(record.Payload, &native) != nil || !strings.EqualFold(native.Thread, t.ID) ||
				!threadID.MatchString(native.Turn) || native.Root != native.Turn || !native.Total.validate() {
				divergent = true
				continue
			}
			if native.Total.lessThan(pending) || native.Total.lessThan(last) {
				divergent = true
			}
			pending, pendingLine = native.Total, line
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
					continue
				}
				// These sources overlap. Only use the secondary counter for
				// a trailing snapshot when earlier comparisons agree.
				if pending.Total != nil {
					divergent = divergent || pending.lessThan(c) || c.lessThan(pending)
					pending = tokenCounts{}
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
				last, t.Line = c, line
			}
		}
	}
	switch {
	case reset:
		t.Issues = append(t.Issues, "Cumulative counters decreased. Usage after the decrease is excluded.")
	case !divergent && pending.Total != nil:
		last, t.Line = pending, pendingLine
	}
	if divergent {
		t.Issues = append(t.Issues, "Native counters have differing coverage. Only token-count events are included.")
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
