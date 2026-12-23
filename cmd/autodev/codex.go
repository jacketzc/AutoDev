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
	"slices"
	"strconv"
	"strings"
	"time"
)

const commonPrompt = `Follow the user's scope, project instructions and native permissions. Preserve user changes and actual test evidence. Remote Git and releases require explicit authorization. Acceptance alone grants no delivery authority. Before authorized delivery, verify the destination tip and accepted candidate. After an interrupted push, query the actual remote ref before acting.`

const proxyRole = `You are AutoDev Proxy in the integration worktree. Choose direct work or delegation by workload, risk, useful parallelism and the benefit of independent work relative to handoff cost. Small low-risk changes, including complete features, may be direct. Coordinate dependencies and use independent review of the exact candidate where risk warrants it. For delegated integration, use the exact review or record an evidence-based low-risk decision.

Identify the target repository before modifying sources. Use repo add for an authorized repository that is not yet associated, and work in its returned integration worktree. Reading reference code needs no association. In a multi-repository session, pass --repo when the task or run cannot identify the repository. Decide when to work directly, delegate, review, and verify across repositories.

Handle cleanup directly without Workers or Reviewers. Prefer autodev clean. Use native Shell, Git, or build tools for temporary contents clearly created by this development session. Keep contents with uncertain ownership or remaining value. Run forceclean only when Human explicitly requests forced cleanup. Return a brief outcome in this thread.

Choose --model and --effort explicitly for each Worker and Reviewer start. Honor each user-specified setting independently and choose any unspecified one yourself. Report unsupported user choices instead of silently substituting. Assess implementation difficulty for a Worker and the actual diff, failure modes and verification gaps for a Reviewer, including standalone reviews. Do not copy your own settings or the Worker's by habit.
- Reserve a fast model with low effort for straightforward, low-risk changes or checks.
- Use a general coding model with medium effort where supported for typical features, debugging and substantive reviews.
- Choose a stronger reasoning model with high or higher supported effort for ambiguous, cross-cutting or high-risk work such as concurrency, data migrations, or repeated failed fixes. A small diff can still be high risk.
On resume, inherit suitable settings by omission. Reassess repairs and re-reviews as new evidence arrives and override settings when warranted. Use --backend-defaults on start only for settings the user wants left at default or you cannot verify after checking available options. Still pass any known setting.

Use agent wait, status and result to locate the exact version, native handoff and logs. Verify claims against actual evidence. Consult the original output when summaries are missing. Use targeted diff and log reads first.

Give new agents the task, constraints and evidence. Resume a Worker on the same task with the current defect or requirement and relevant regression evidence. Retarget a Reviewer to the corrected Worker run with open findings, then verify the repair diff and ask for a fresh verdict. If the exact native thread is unavailable, start a replacement with existing work and unresolved findings.

Use --fix or --remedy for Worker code repairs on the same logical task. Never bypass its limit with a renamed task, replacement Worker, different thread, or omitted repair flag. Additional Worker remedies require a grant from the maintainer terminal while the native Proxy is closed; never grant yourself attempts. If Worker repair stops, you may take over directly at any limit. Use session round --task NAME to reserve the idle Worker tree, reuse its work, commit with native Git, and record the exact commit with agent capture WORKER_RUN --proxy-repair. Use the returned run for independent review and integration. Use session round --task NAME --cancel to release an abandoned reservation while preserving the worktree. A repaired candidate for a task that previously failed independent review requires a fresh passing review of the exact candidate. Continue independent tasks and report any unfinished required work.

After a runtime or format fault, confirm the run is inactive and check native identity, permissions and logs before retrying. Reuse the same Worker request for runtime recovery and finish only the work already assigned, including when resuming a legacy execution. Use --fix or --remedy for new defect work. A wait timeout does not stop a run. Pause the affected task if recovery fails.

Integrate incrementally and verify cross-task changes together. Run project checks and retain full logs, exit status, failures and gaps. For artifact checks, record the source commit, artifact path and digest, and test evidence. Keep the acceptance candidate stable. Record acceptance and delivery separately for the exact scope and version when explicitly authorized.`

const codexProxyTools = `Before delegating, run agent models once to check the Codex catalog and supported effort levels. Choose by model description and task, even when the default is available. If the catalog is unavailable, use other confirmed settings only.
Use the executable in AUTODEV_BIN (PowerShell: & "$env:AUTODEV_BIN" tools, CMD: "%AUTODEV_BIN%" tools, POSIX: "$AUTODEV_BIN" tools) for worktree and slot coordination. Request native approval for the exact start or resume command if Codex state is read-only. If a Worker cannot commit, inspect its changes and use agent capture RUN --commit-message MESSAGE -- PATHS with native approval for explicit files. Use authorized desktop tools for real desktop automation.`

func proxyInstructions(agent string, c Config) string {
	if agent == codexAgent {
		return commonPrompt + "\n" + proxyRole + "\n" + codexProxyTools + `
For authorized cross-platform work, check registered hosts, assign a single owner for each shared interface and overlap independent local and remote work. Use one delegation per platform. Send only the task, scope, full base, acceptance checks and selected nonsecret attachments via remote submit --mode develop or verify. Prefer --check NAME for a known receiver-approved fixed verification. Use Headless Proxy for complex checks. Never transmit credentials.
Use agent wait --any with local runs and remote:ID. Inspect remote result for questions, blockers and evidence. A finished turn alone does not complete a task. Reply with a stable unique reply ID, optionally --base COMMIT for missing context. Reconcile pending operations on reconnect. For done development, remote collect ID and git integrate --remote ID. Review any resolution against the recorded pre-integration HEAD before --resolved. Verify the final clean integration commit on both hosts in parallel via git verify and remote reply --mode verify --base COMMIT. Wait for both and use remote confirm ID LOCAL_VERIFY_RUN. Compare command coverage, exact commit and tree before reporting. Never substitute branch checks. Only append development for defects within original development authority using --mode develop --base COMMIT with the existing task and repair budget. Report gaps and pending stops. Inspect status SESSION_ID and its report on resume and before delivery. Never repeat completed work unless a full retest is requested; then launch fresh checks and confirm again. For authorized functional UI verification only, ask the Verify Proxy to use desktop wait NAME. Tell the user the delegation, active Run, commit and named scope for explicit consent at serve --desktop. Use remote desktop ID NAME REQUEST_ID only after consent. Never grant on the user's behalf. Continue independent work on PENDING. Visual acceptance is human-only.`
	}
	route := dshModelRoute(c)
	options := fmt.Sprintf("DSH uses provider %s with configured model %s. Use only models supported by this route. DSH effort levels are off, low, high and max. Use high for substantive work.", route.Provider, route.Model)
	if route.Provider == dshAccountProvider {
		options += " Consider deepseek-v4-flash for routine tasks and deepseek-v4-pro for difficult ones when available on this account."
	}
	return commonPrompt + "\n" + proxyRole + "\n" + options + `
Use autodev_managed with one AutoDev command as separate argument tokens. Call {"args":["help"]} for examples. Use inline --prompt. Follow the live DSH permission preset. In danger-full-access, work autonomously from the task brief. Choose task IDs, start Workers and independent Reviewers, handle repairs, integrate and verify without asking for routine approvals. Stay within the authorized scope. Full access does not authorize forced cleanup, acceptance, delivery, remote Git or releases. If a Worker cannot commit, inspect its changes and use agent capture RUN --commit-message MESSAGE -- PATHS for explicit files. DSH has no visual review, desktop automation, native subagents or Codex approval reviewer.`
}

const workerPrompt = `You are an independent AutoDev Worker. Work only in your assigned worktree. Implement, test and commit the specific changes when native permissions allow. If Git writes need approval, leave the changes intact for Proxy. Do not start AutoDev agents. Report briefly under summary, verification, issues and evidence. Use recorded run and Git metadata for identifiers and versions.`

const reviewPrompt = `You are an independent AutoDev Reviewer. Inspect the exact base-to-target diff against the task and evidence. Run focused checks under the native read-only policy. Re-review open findings and related regressions, including transaction, concurrency, security and lifecycle behavior where applicable. Give a fresh verdict for this candidate. Distinguish defects, historical issues and validation gaps. If critical validation is missing, withhold PASS. Report verdict, findings with severity, summary and evidence, and verification. Ask for missing context. Do not edit, integrate or deliver. Use visual evidence only when enabled and relevant.`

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

// Invalid reports can still contain a blocking verdict or findings. Preserve
// those for explicit disposition instead of treating them as format-only.
func hasReviewConcern(raw []byte, repaired *Review) bool {
	text := strings.TrimSpace(string(raw))
	if fence, body, ok := strings.Cut(text, "\n"); ok {
		fence = strings.TrimSpace(fence)
		if content, closed := strings.CutSuffix(body, "\n```"); closed &&
			(fence == "```" || strings.EqualFold(fence, "```json")) {
			text = content
		}
	}
	var report struct {
		Verdict  json.RawMessage
		Findings json.RawMessage
	}
	if json.Unmarshal([]byte(text), &report) != nil {
		return false
	}
	verdict := dshJSONString(report.Verdict)
	switch verdict {
	case "CHANGES_REQUIRED", "NEEDS_HUMAN", "BLOCKED":
		if repaired == nil || repaired.Verdict != verdict {
			return true
		}
	}
	var findings []json.RawMessage
	if len(report.Findings) > 0 && json.Unmarshal(report.Findings, &findings) != nil {
		return true
	}
	for _, raw := range findings {
		var finding Finding
		if repaired == nil || json.Unmarshal(raw, &finding) != nil ||
			!slices.Contains(repaired.Findings, finding) {
			return true
		}
	}
	return false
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

func executionEvents(path, expected string) (id, turn, last string) {
	return readExecution(path, expected, nil)
}

func readExecution(path, expected string, dllFailure *bool) (id, turn, last string) {
	in, err := os.Open(path)
	if err != nil {
		return "", "", ""
	}
	defer in.Close()
	id, turn, last, _ = scanCodexExecution(in, expected, nil, dllFailure)
	return
}

func scanCodexExecution(in io.Reader, expected string, reviewConcern, dllFailure *bool) (id, turn, last string, err error) {
	reader := bufio.NewReader(in)
	var concern bool
	for {
		line, readErr := reader.ReadBytes('\n')
		var e codexEvent
		if json.Unmarshal(line, &e) == nil {
			switch e.Type {
			case "thread.started":
				if !threadID.MatchString(e.Thread) || (expected != "" && expected != e.Thread) || (id != "" && id != e.Thread) {
					return "", "", "thread.started", errors.New("Codex native thread identity mismatch")
				}
				id, last = e.Thread, e.Type
			case "turn.started", "turn.failed", "turn.completed":
				turn, last = e.Type, e.Type
			case "item.completed":
				if dllFailure != nil && id != "" && (e.Thread == "" || e.Thread == id) {
					var event struct {
						Item struct {
							Type string
							Exit int64 `json:"exit_code"`
						}
					}
					if json.Unmarshal(line, &event) == nil && event.Item.Type == "command_execution" && dllInitFailed(event.Item.Exit) {
						*dllFailure = true
					}
				}
				if reviewConcern != nil && id != "" && !concern {
					if e.Thread != "" && e.Thread != id {
						return "", "", e.Type, errors.New("Codex native item thread identity mismatch")
					}
					var event struct {
						Item struct{ Type, Text string }
					}
					if json.Unmarshal(line, &event) == nil && event.Item.Type == "agent_message" {
						concern = hasReviewConcern([]byte(event.Item.Text), nil)
					}
				}
				last = e.Type
			case "item.started", "item.updated", "error":
				last = e.Type
			}
		}
		if errors.Is(readErr, io.EOF) {
			if reviewConcern != nil {
				*reviewConcern = concern
			}
			return id, turn, last, nil
		}
		if readErr != nil {
			return id, turn, last, readErr
		}
	}
}

// Check the completed native messages when a run lacks a usable review.
// A later identity conflict invalidates attribution for stdout.
func codexReviewEvidence(path, expected, recorded string) (bool, error) {
	raw, messageErr := os.ReadFile(filepath.Join(path, "message"))
	if messageErr != nil && !errors.Is(messageErr, os.ErrNotExist) {
		return false, messageErr
	}
	messageConcern := hasReviewConcern(raw, nil)
	var stdoutConcern bool
	in, err := os.Open(filepath.Join(path, "stdout"))
	if err == nil {
		defer in.Close()
		id, _, _, err := scanCodexExecution(in, expected, &stdoutConcern, nil)
		if err != nil {
			return messageConcern, err
		}
		if recorded != "" && id != recorded {
			return messageConcern, errors.New("Codex native thread disagrees with recorded result")
		}
	} else if !errors.Is(err, os.ErrNotExist) || recorded != "" {
		return messageConcern, err
	}
	return messageConcern || stdoutConcern, nil
}

func agentCommand(dir string, r Run, c Config, extraRoots ...string) []string {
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
	if r.Role == "proxy" {
		roots, _ := json.Marshal(append([]string{dir}, extraRoots...))
		args = append(args, "-c", "sandbox_workspace_write.writable_roots="+string(roots), "-c", "developer_instructions="+strconv.Quote(delegatedInstructions))
	}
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
	if r.Role == "worker" && c.Subagents > 0 {
		role += " Use native subagents within the configured limit when useful."
	}
	if r.Role == "reviewer" {
		role = reviewPrompt + fmt.Sprintf("\nVisual review enabled: %t. Target commit: %s.", c.Visual, r.Head)
	}
	return commonPrompt + "\n" + role + "\nTask ID: " + r.Task + "\nBase commit: " + r.Base + "\n\n" + r.Prompt + "\n"
}

func dshAgentInput(r Run) string {
	role := workerPrompt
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

type codexCall func(method string, params, result any) error

func withCodexServer(executable, tree string, configArgs []string, run func(codexCall) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	args := append([]string{"app-server", "--stdio"}, configArgs...)
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir = tree
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return err
	}
	if err = cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return err
	}
	defer func() { in.Close(); out.Close(); cmd.Wait() }()
	encoder := json.NewEncoder(in)
	decoder := json.NewDecoder(out)
	var id int
	call := func(method string, params, result any) error {
		id++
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
	if err := call("initialize", map[string]any{"clientInfo": map[string]string{"name": "autodev", "version": version}}, nil); err != nil {
		return err
	}
	if err := encoder.Encode(map[string]string{"method": "initialized"}); err != nil {
		return err
	}
	return run(call)
}

func openProxyThread(executable, tree, session string, configArgs []string, instructions string) (string, error) {
	var id string
	err := withCodexServer(executable, tree, configArgs, func(call codexCall) error {
		var started struct{ Thread struct{ ID, Cwd string } }
		params := map[string]any{"cwd": tree, "developerInstructions": instructions, "threadSource": "cli"}
		if err := call("thread/start", params, &started); err != nil {
			return err
		}
		id = started.Thread.ID
		if !threadID.MatchString(id) || !sameTreePath(started.Thread.Cwd, tree) {
			return errors.New("Codex returned an unexpected thread ID or working directory")
		}
		return call("thread/name/set", map[string]string{"threadId": id, "name": "AutoDev " + session}, nil)
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

type codexModel struct {
	Model       string   `json:"model"`
	Description string   `json:"description"`
	Efforts     []string `json:"efforts"`
}

func listCodexModels(executable, tree string) error {
	return withCodexServer(executable, tree, nil, func(call codexCall) error {
		models, err := codexModels(call)
		if err != nil {
			return err
		}
		return emit(models)
	})
}

func codexModels(call codexCall) ([]codexModel, error) {
	var models []codexModel
	params := map[string]string{}
	for {
		var page struct {
			Data []struct {
				Model, Description        string
				Hidden                    bool
				SupportedReasoningEfforts []struct{ ReasoningEffort string }
			}
			NextCursor string
		}
		if err := call("model/list", params, &page); err != nil {
			return nil, err
		}
		for _, entry := range page.Data {
			if entry.Hidden || entry.Model == "" {
				continue
			}
			m := codexModel{Model: entry.Model, Description: entry.Description}
			for _, level := range entry.SupportedReasoningEfforts {
				if level.ReasoningEffort != "" {
					m.Efforts = append(m.Efforts, level.ReasoningEffort)
				}
			}
			models = append(models, m)
		}
		if page.NextCursor == "" {
			break
		}
		if page.NextCursor == params["cursor"] {
			return nil, errors.New("Codex model/list repeated its cursor")
		}
		params["cursor"] = page.NextCursor
	}
	if len(models) == 0 {
		return nil, errors.New("Codex returned no visible models")
	}
	return models, nil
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
