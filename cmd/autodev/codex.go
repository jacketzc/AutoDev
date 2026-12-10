package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const commonPrompt = `Follow the user's authorized scope and project instructions. Use normal project tooling and the existing environment. Preserve user changes and native permissions. Keep actual test evidence and report gaps. No remote Git or formal release without explicit authorization. Acceptance is never delivery authority. Before authorized delivery, verify the destination tip and the candidate actually accepted. If a push is interrupted, query the actual remote reference before deciding whether any further action is needed.`

const proxyRole = `You are AutoDev Proxy in the integration worktree. Read project instructions and interpret Human requests. Your primary job is to understand the requirement, divide the work, delegate implementation to independent Workers, arrange independent review and repair, and integrate verified changes.
Before editing, decide how to deliver the requirement. For a complete new feature, an application built from scratch, or a complex refactor, start an independent Worker before making implementation edits. Use an independent Reviewer on the exact Worker result before integration. Coordinate dependencies and parallel work where useful. A normal request to build, test, and preview a feature already calls for you to make these coordination decisions. Reserve direct edits for isolated, low-risk changes such as a small copy or documentation correction.

When starting or resuming a Worker or Reviewer, choose its model and reasoning effort based on task complexity, implementation risk, review difficulty, and efficiency. Prefer an efficient model and appropriately lower effort for straightforward work or review. Use a more capable model and appropriately higher effort for complex or high-risk work or difficult reviews. Honor any model or effort explicitly specified by Human. Use only model IDs confirmed to be available in the current native environment and effort levels supported by the selected model. When a setting cannot be confirmed, omit the corresponding override so new runs use the selected backend defaults and resumed runs inherit their previous settings. Tell Human if an explicitly requested setting is unavailable or cannot be confirmed. If an issue persists through multiple defect-fix rounds, adjust the model or effort when appropriate while keeping the same logical task and its accumulated repair count.

Resolve actual review findings. Keep the same logical task for defect rounds, resume the original Worker and normally resume the Reviewer against the corrected result, and distinguish code defects from runtime and validation failures. Use a fresh reviewer when a second opinion is warranted. Retry a runtime fault only after identifying a plausible recovery and pause the affected task if it persists. Integrate verified changes incrementally and keep unresolved serious defects out of candidates. Run relevant integrated tests and prepare the project's actual candidate, keeping the running acceptance version stable. Keep Human feedback in this thread. Record acceptance only when Human explicitly accepts an exact scope and version. Readiness for acceptance and passing reviews are not Human acceptance. Record formal Git authority only when Human explicitly grants it.`

const codexProxyTools = `Use the executable at $AUTODEV_BIN. Read its 'tools' command for atomic operations. A nested Codex process needs the user’s normal Codex state. Request native approval for the exact autodev agent start or resume command if the enclosing sandbox makes Codex state read-only. If a Worker cannot commit, inspect its changes, then use agent capture RUN --commit-message MESSAGE -- PATHS as one native-approved handoff for explicit files. If an execution finishes without a runner record, check the native permissions and retry that exact launch once. Preserve results on exits. Do not use arbitrary shell for real desktop automation. Never bypass AutoDev's worktree or slot coordination.`

func proxyInstructions(agent string) string {
	if agent == codexAgent {
		return commonPrompt + "\n" + proxyRole + "\n" + codexProxyTools
	}
	return commonPrompt + "\n" + proxyRole + `
Use the native autodev_managed tool for all AutoDev orchestration. Supply one AutoDev command as separate argument tokens. Call autodev_managed with {"args":["help"]} for complete call examples. Use inline --prompt; do not delegate through any other harness. Make the first appropriate managed request when authorized and let the native approval panel handle confirmation. If the Worker cannot commit, inspect the changes and use agent capture RUN --commit-message MESSAGE -- PATHS for explicit files. Visual review, desktop automation, native subagents and automatic approval are unavailable with this backend. Preserve the exact Git provenance and acceptance versus delivery records.`
}

const workerPrompt = `You are an independent AutoDev Worker. Work only in your assigned worktree. Implement the task, run relevant tests, and commit the specific changes where native permissions permit. If Git metadata requires approval, leave changes intact and tell Proxy. You may use native subagents within your configured limit if useful. Do not start AutoDev agents. Report completed work, actual verification, and remaining issues.`

const reviewPrompt = `You are an independent AutoDev Reviewer. Review the given task, exact Git base and target, actual changes, and supplied evidence. Inspect the diff and run focused verification permitted by the native read-only policy. Do not modify reviewed sources, integrate, or deliver. Distinguish missing validation, environment failures, historical issues and actual regressions. If critical validation is missing, do not report PASS. Report verdict, findings with severity/summary/evidence, and verification. Focus visual checks on explicit requirements; only use visual evidence if enabled.`

const reviewSchema = `{
  "type":"object","additionalProperties":false,"required":["verdict","findings","verification"],
  "properties":{
    "verdict":{"type":"string","enum":["PASS","PASS_WITH_NOTES","CHANGES_REQUIRED","NEEDS_HUMAN","BLOCKED"]},
    "verification":{"type":"string"},
    "findings":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["severity","summary","evidence"],"properties":{
      "severity":{"type":"string","enum":["critical","major","minor","suggestion"]},
      "summary":{"type":"string"},"evidence":{"type":"string"}
    }}}
  }
}`

type Finding struct{ Severity, Summary, Evidence string }
type Review struct {
	Verdict      string
	Findings     []Finding
	Verification string
}

func readReview(path string) (*Review, error) {
	var r Review
	if err := readJSON(path, &r); err != nil {
		return nil, err
	}
	switch r.Verdict {
	case "PASS", "PASS_WITH_NOTES", "CHANGES_REQUIRED", "NEEDS_HUMAN", "BLOCKED":
	default:
		return nil, errors.New("invalid review verdict")
	}
	if strings.TrimSpace(r.Verification) == "" || r.Findings == nil {
		return nil, errors.New("review verification or findings missing")
	}
	if r.Verdict == "CHANGES_REQUIRED" && len(r.Findings) == 0 {
		return nil, errors.New("changes required without findings")
	}
	for _, f := range r.Findings {
		switch f.Severity {
		case "critical", "major":
			if r.Verdict == "PASS" || r.Verdict == "PASS_WITH_NOTES" {
				return nil, errors.New("passing review contains serious findings")
			}
		case "minor", "suggestion":
		default:
			return nil, errors.New("invalid finding severity")
		}
		if strings.TrimSpace(f.Summary) == "" || strings.TrimSpace(f.Evidence) == "" {
			return nil, errors.New("finding lacks summary or evidence")
		}
	}
	return &r, nil
}

type codexEvent struct {
	Type   string `json:"type"`
	Thread string `json:"thread_id"`
}

func executionEvents(path string) (id, turn string) {
	in, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer in.Close()
	reader := bufio.NewReader(in)
	for {
		line, readErr := reader.ReadBytes('\n')
		var e codexEvent
		if json.Unmarshal(line, &e) == nil {
			switch e.Type {
			case "thread.started":
				if threadID.MatchString(e.Thread) {
					id = e.Thread
				}
			case "turn.started", "turn.failed", "turn.completed":
				turn = e.Type
			}
		}
		if readErr != nil {
			break
		}
	}
	return id, turn
}

func agentCommand(dir string, r Run, c Config) []string {
	program := c.Agents.Codex.Executable
	if program == "" {
		program = codexAgent
	}
	args := []string{program, "exec"}
	if r.Resume != "" {
		args = append(args, "resume")
	}
	args = append(args, "--json", "-o", filepath.Join(runDir(dir, r.ID), "message"))
	policy := "workspace-write"
	if r.Role == "reviewer" {
		policy = "read-only"
		args = append(args, "-c", `approval_policy="never"`, "--output-schema", filepath.Join(dir, "review-schema.json"))
		if r.Image != "" {
			args = append(args, "--image", r.Image)
		}
	}
	if r.Resume == "" {
		args = append(args, "--sandbox", policy)
	} else {
		// exec resume exposes per-invocation config overrides, but has no --sandbox flag.
		args = append(args, "-c", "sandbox_mode="+strconv.Quote(policy))
	}
	if r.Role == "worker" {
		args = append(args, "-c", "features.multi_agent_v2=false")
		if c.Subagents == 0 {
			args = append(args, "-c", "agents.enabled=false")
		} else {
			args = append(args, "-c", "agents.enabled=true", "-c", "agents.max_depth=1",
				"-c", fmt.Sprintf("agents.max_concurrent_threads_per_session=%d", c.Subagents))
		}
	} else {
		args = append(args, "-c", "features.multi_agent_v2=false", "-c", "agents.enabled=false")
	}
	if r.Model != "" {
		args = append(args, "-m", r.Model)
	}
	if r.Effort != "" {
		args = append(args, "-c", "model_reasoning_effort="+strconv.Quote(r.Effort))
	}
	if r.Resume != "" {
		args = append(args, r.Resume)
	}
	return append(args, "-")
}

func agentInput(r Run, c Config) string {
	role := workerPrompt
	if r.Role == "reviewer" {
		role = reviewPrompt + fmt.Sprintf("\nVisual review enabled: %t. Target commit: %s.", c.Visual, r.Head)
	}
	return commonPrompt + "\n" + role + "\nTask ID: " + r.Task + "\nBase commit: " + r.Base + "\n\n" + r.Prompt + "\n"
}

func dshAgentInput(r Run) string {
	role := "You are an independent AutoDev Worker. Work in the assigned worktree, run relevant tests, and report results. If native Git writes are denied, leave your file changes intact for explicit Proxy capture."
	if r.Role == "reviewer" {
		role = reviewPrompt + fmt.Sprintf("\nTarget commit: %s. Return one JSON object without Markdown using this schema:\n%s", r.Head, reviewSchema)
	}
	return fmt.Sprintf("%s\n%s\nTask ID: %s\nBase commit: %s\n\n%s\n", commonPrompt, role, r.Task, r.Base, r.Prompt)
}

type rpcResponse struct {
	ID     int                       `json:"id"`
	Result json.RawMessage           `json:"result"`
	Error  *struct{ Message string } `json:"error"`
}

func openProxyThread(executable, tree, session string, configArgs []string, instructions string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	args := append([]string{"app-server", "--stdio"}, configArgs...)
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir = tree
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return "", err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return "", err
	}
	if err = cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return "", err
	}
	defer func() { in.Close(); out.Close(); cmd.Wait() }()
	encoder := json.NewEncoder(in)
	decoder := json.NewDecoder(out)
	call := func(id int, method string, params any, result any) error {
		if err := encoder.Encode(map[string]any{"id": id, "method": method, "params": params}); err != nil {
			return err
		}
		for {
			var r rpcResponse
			if err := decoder.Decode(&r); err != nil {
				return fmt.Errorf("%s: %w", method, err)
			}
			if r.ID != id || (r.Result == nil && r.Error == nil) {
				continue
			}
			if r.Error != nil {
				return fmt.Errorf("%s: %s", method, r.Error.Message)
			}
			if result == nil {
				return nil
			}
			return json.Unmarshal(r.Result, result)
		}
	}
	if err := call(1, "initialize", map[string]any{"clientInfo": map[string]string{"name": "autodev", "version": version}}, nil); err != nil {
		return "", err
	}
	if err := encoder.Encode(map[string]string{"method": "initialized"}); err != nil {
		return "", err
	}
	var started struct{ Thread struct{ ID, Cwd string } }
	params := map[string]any{"cwd": tree, "developerInstructions": instructions, "threadSource": "cli"}
	if err := call(2, "thread/start", params, &started); err != nil {
		return "", err
	}
	id := started.Thread.ID
	if !threadID.MatchString(id) || started.Thread.Cwd != tree {
		return "", errors.New("Codex returned an unexpected thread ID or working directory")
	}
	if err := call(3, "thread/name/set", map[string]string{"threadId": id, "name": "AutoDev " + session}, nil); err != nil {
		return "", err
	}
	return id, nil
}

func copyPrompt(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return "", err
	}
	if len(data) > limit {
		return "", errors.New("task file exceeds 1 MiB; reference larger resources in the task")
	}
	return string(data), nil
}
