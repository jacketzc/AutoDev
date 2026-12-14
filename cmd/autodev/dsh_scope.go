package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// A launch grant belongs to one Proxy generation, never to project config
// or the resumable session. An empty task list always means native approval.
type dshScope struct {
	Tasks    []string
	Previews [][]string
}

func (scope *dshScope) flags(f *flag.FlagSet) {
	f.Func("unattended-task", "", func(task string) error {
		if !identifier.MatchString(task) || task == "integration" {
			return errors.New("provide a logical Worker task ID")
		}
		scope.Tasks = append(scope.Tasks, task)
		return nil
	})
	f.Func("unattended-preview", "", func(value string) error {
		var values []any
		if json.Unmarshal([]byte(value), &values) != nil || len(values) == 0 {
			return errors.New("provide a JSON array of command arguments")
		}
		argv := make([]string, len(values))
		for i, item := range values {
			// encoding/json accepts null into a string and replaces malformed
			// UTF-8 or surrogate escapes with U+FFFD. Neither may grant argv.
			arg, ok := item.(string)
			if !ok || i == 0 && arg == "" || strings.ContainsAny(arg, "\x00\uFFFD") {
				return errors.New("expected a nonempty command and string arguments without NUL or U+FFFD")
			}
			argv[i] = arg
		}
		scope.Previews = append(scope.Previews, argv)
		return nil
	})
}

func (scope dshScope) validate(agent string, project Project) error {
	if agent == dshAgent && os.Getenv("AUTODEV_NATIVE_AUTO_REVIEW") == "1" {
		return errors.New("--approve-for-me is only supported for Codex. For DeepSeek use --unattended-task NAME")
	}
	if len(scope.Tasks) == 0 {
		if len(scope.Previews) != 0 {
			return errors.New("--unattended-preview requires --unattended-task NAME")
		}
		return nil
	}
	if agent != dshAgent || project.Common == "" {
		return errors.New("--unattended-task requires DeepSeek and an initial Git repository")
	}
	return nil
}

func (scope dshScope) instructions() string {
	if len(scope.Tasks) == 0 {
		return ""
	}
	data, _ := json.Marshal(scope)
	return "\nFor this launch only, the Human preauthorized these primary repository task IDs and exact source preview argument lists: " + string(data) +
		". Use only for the corresponding requested work. Start or resume Workers and their --for reviews, capture explicit files, integrate with --from RUN --review REVIEW or --reason EVIDENCE, then preview start --source -- COMMAND ARGS at the integrated revision. Other mutations still require native approval."
}

type scopedOperation struct {
	task, run, head string
	agent           *agentOptions
	preview         []string
}

// Both checks run behind the normal one-time admission. A preflight has
// no authority to dispatch. Re-resolve on execution using the same argv.
func dispatchScoped(dir string, s Session, ticket dshAdmission) error {
	var grant struct {
		SessionID, Generation string
		Scope                 dshScope
	}
	if err := readJSON(filepath.Join(dir, "dsh-proxy", "grant.json"), &grant); err != nil {
		return err
	}
	if grant.SessionID != s.ID || grant.Generation != ticket.Generation || s.Project.Common == "" {
		return errors.New("DeepSeek launch scope changed")
	}
	args := ticket.Args
	op := grant.Scope.resolve(dir, args)
	if ticket.ScopeMode == "check" {
		if op.task == "" {
			fmt.Println("ask")
		} else {
			fmt.Println("scoped")
		}
		return nil
	}
	if ticket.ScopeMode != "run" || op.task == "" {
		return errors.New("operation outside the DeepSeek launch scope")
	}
	// Keep an audit record without duplicating prompts or command secrets.
	data, _ := json.Marshal(args)
	if err := note(dir, Note{Kind: "unattended_admission", Task: op.task, Run: op.run, Commit: op.head,
		Text: fmt.Sprintf("%s %s %s sha256=%x", grant.Generation, args[0], args[1], sha256.Sum256(data))}); err != nil {
		return err
	}
	if op.agent != nil {
		return startAgent(dir, s, args[1], args[2], *op.agent)
	}
	if op.preview != nil {
		return launchPreview(dir, s, Run{Task: op.task, From: op.run, Head: op.head, Args: op.preview, WorkspaceSource: true}, false)
	}
	return managedCommand(dir, s, args)
}

func (scope dshScope) resolve(dir string, args []string) scopedOperation {
	var none scopedOperation
	if len(args) < 3 || len(scope.Tasks) == 0 {
		return none
	}
	lookup := func(id string) Run {
		r, err := loadRun(dir, id)
		if err != nil || r.Repo != "" || !slices.Contains(scope.Tasks, r.Task) {
			return Run{}
		}
		repo, err := taskRepo(dir, r.Task)
		if err != nil || repo != "" {
			return Run{}
		}
		return r
	}
	switch {
	case args[0] == "agent" && (args[1] == "start" || args[1] == "resume"):
		// dispatchDSH has already rejected file prompts.
		o, err := agentFlags(args[3:])
		if err != nil || o.repo != "" && o.repo != "primary" || o.image != "" || o.head != "" || o.base != "" {
			return none
		}
		o.repo = "primary" // Pin even if another request binds a new task concurrently.
		if args[1] == "start" && args[2] == "worker" {
			repo, err := taskRepo(dir, o.task)
			if !slices.Contains(scope.Tasks, o.task) || o.from != "" || repo != "" || err != nil && !errors.Is(err, os.ErrNotExist) {
				return none
			}
			return scopedOperation{task: o.task, agent: &o}
		}
		var r Run
		if args[1] == "resume" {
			r = lookup(args[2])
			if r.Role != "worker" && (r.Role != "reviewer" || r.From == "") {
				return none
			}
		} else if args[2] != "reviewer" || o.from == "" {
			return none
		}
		if o.from != "" {
			w := lookup(o.from)
			if w.Role != "worker" || r.ID != "" && (r.Role != "reviewer" || r.Task != w.Task) {
				return none
			}
			r = w
		}
		if o.task != "" && o.task != r.Task {
			return none
		}
		return scopedOperation{task: r.Task, run: r.ID, agent: &o}
	case args[0] == "agent" && args[1] == "capture":
		r := lookup(args[2])
		if r.Role == "worker" && (len(args) == 3 || len(args) >= 7 && args[3] == "--commit-message" && args[5] == "--") {
			return scopedOperation{task: r.Task, run: r.ID}
		}
	case args[0] == "git" && args[1] == "integrate" && len(args) == 6 && args[2] == "--from":
		w := lookup(args[3])
		if w.Role != "worker" {
			return none
		}
		if args[4] == "--review" {
			r := lookup(args[5])
			if r.Role != "reviewer" || r.From != w.ID || r.Task != w.Task {
				return none
			}
		} else if args[4] != "--reason" || strings.TrimSpace(args[5]) == "" {
			return none
		}
		return scopedOperation{task: w.Task, run: w.ID}
	case args[0] == "preview" && args[1] == "start":
		rest := args[2:]
		if len(rest) >= 2 && rest[0] == "--repo" && rest[1] == "primary" {
			rest = rest[2:]
		}
		if len(rest) < 3 || rest[0] != "--source" || rest[1] != "--" || !slices.ContainsFunc(scope.Previews, func(argv []string) bool { return slices.Equal(rest[2:], argv) }) {
			return none
		}
		current, err := head(integration(dir))
		if err != nil {
			return none
		}
		for _, n := range integrations(dir) {
			if n.Kind == "integrated" && n.Repo == "" && n.Commit == current {
				w := lookup(n.Run)
				if w.Role == "worker" && w.Task == n.Task {
					return scopedOperation{task: w.Task, run: w.ID, head: current, preview: rest[2:]}
				}
			}
		}
	}
	return none
}
