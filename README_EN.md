# AutoDev

[简体中文](README.md) · English

**Local multi-agent development with Codex and DeepSeek Harness.**

![Platform: Linux amd64](https://img.shields.io/badge/platform-Linux_amd64-blue)
[![License MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)
![Go 1.23+](https://img.shields.io/badge/Go-1.23%2B-00ADD8)
![Codex CLI 0.174.0 verified](https://img.shields.io/badge/Codex_CLI-0.174.0_verified-555)
[![Release v0.2.0 Pre-release](https://img.shields.io/badge/release-v0.2.0_Pre--release-orange)](https://github.com/jacketzc/AutoDev/releases/tag/v0.2.0)
[![CI](https://github.com/jacketzc/AutoDev/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/jacketzc/AutoDev/actions/workflows/ci.yml)

Download **v0.2.0 Pre-release** and read the release notes on GitHub. [GitHub Release](https://github.com/jacketzc/AutoDev/releases/tag/v0.2.0)

## Core goals

- **Tackle multiple tasks in one session.** Submit requests across different features together. The Proxy coordinates the work so each agent can focus on its own task.
- **Deliver working software sooner.** Shorten the time it takes to ship correct, usable software.
- **Reduce manual intervention.** Develop, review, revise, and verify changes autonomously wherever possible.

## Core features

- **Native agent sessions** preserve each backend's authentication, sandboxing, and approvals. Codex remains the default. Resume the same session by ID.
- **Development in dependency order** lets the Proxy handle small, low-risk changes directly or delegate based on workload, risk, parallelism, and handoff cost.
- **Independent review and bounded fixes** use read-only Reviewers on pinned commits. Fix limits apply per task, so independent work can continue when one task pauses.
- **Local previews and human acceptance** use the project's own commands to launch CLI, web, or desktop candidates, with feedback in the same session.

## Quick start

### Requirements

- Linux kernel 5.3 or newer with access to pidfd and `/proc`. The prerelease package targets Linux x86-64 (amd64).
- Git on `PATH`. The target repository needs at least one commit and its own build and test tooling. For the default Codex backend, also put an authenticated Codex CLI on `PATH`. For DeepSeek, see the requirements below.
- Go 1.23 or newer for source builds, as declared in `go.mod`. Go 1.23.12, the toolchain configured for CI, passed a local build and isolated smoke verification. Verification with live Codex used Linux x86-64, kernel 7.0.0-44-generic, Codex CLI 0.174.0, Git 2.53.0, and Go 1.27.5. Other Codex versions are unverified. [Source verification](docs/SOURCE_VERIFICATION.md) · [Live verification record](docs/VERIFICATION.md)

### Install the prerelease binary

Download `autodev-linux-amd64.tar.gz` and `SHA256SUMS` for the desired version from [GitHub Releases](https://github.com/jacketzc/AutoDev/releases) into the same directory, then run the following commands.

```bash
sha256sum -c SHA256SUMS &&
  tar -xzf autodev-linux-amd64.tar.gz &&
  install -Dm755 ./autodev ~/.local/bin/autodev &&
  ~/.local/bin/autodev --version
```

Add `~/.local/bin` to `PATH` to run `autodev` directly.

### Install from source

These commands build the repository's current default branch.

```bash
git clone https://github.com/jacketzc/AutoDev.git
cd AutoDev
mkdir -p dist
CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags='-s -w' -o dist/autodev ./cmd/autodev
install -Dm755 dist/autodev ~/.local/bin/autodev
~/.local/bin/autodev --version
```

From the source directory, run `scripts/package-linux-amd64.sh v0.2.0` to build the Linux amd64 archive. [Packaging script](scripts/package-linux-amd64.sh)

### Work in a project

```bash
cd /path/to/your/project
autodev
```

Describe the goal in the native agent terminal or ask the Proxy to read an existing Markdown brief.

> Add search to this project and follow its development conventions. Coordinate implementation, review, and testing, then start the candidate so I can try it.

On normal terminal exit, AutoDev prints a resume command with the session ID. You can also run `autodev status` to find a session and `autodev resume [id]` to reopen it.

AutoDev can also start in an ordinary non-Git directory. The Proxy can attach one or more Git repositories as needed. These sessions have no `primary` repository. Managed Git development requires an attached repository with a valid commit.

The Proxy can attach another Git repository with `autodev repo add PATH` and list repository IDs and integration worktrees with `autodev repo list`. In a session with no initial repository or with multiple repositories, pass `--repo ID_OR_PATH` when creating a Worker, starting a standalone review or preview, or recording a commit whose repository cannot be inferred from a task or run. Use `--repo primary` for the initial repository. DSH uses the native `autodev_managed` tool for these operations.

### DeepSeek Harness

```sh
autodev --agent deepseek /path/to/project
```

Codex is the default. Select a backend for a new session with `--agent` or `default_agent`. Resume keeps that session’s recorded backend. DeepSeek support uses authenticated DSH `0.2.2-rc.5`, `@deepseek-harness-tui/dsh-tui@0.20.2`, and Node.js 24. The Linux x86-64 Headless roles also require Landlock, libseccomp, and `/usr/bin/python3`.

The DSH Proxy coordinates through `autodev_managed` and native approvals. Worker and Reviewer use the official `dsh headless` interface. Set `executable`, `tui_modules`, and the native store path `credentials` in the trusted user configuration when needed. The defaults look for `node_modules` beside the launcher and `~/.dsh/.credentials.yaml`. The AutoDev binary, DSH launcher, TUI modules, and session state directory must be outside `/tmp`, the system temporary directory (which can be set by `TMPDIR`), and the integration worktree. Git metadata must also be outside `/tmp`. Automatic approval, visual review, desktop automation, MCP, and subagents are unavailable with this backend. [Example configuration](config.example.toml)

## Demo

![AutoDev live development demo](docs/assets/demo.gif)

In a disposable Python project, the Proxy coordinates two independent Workers and two read-only reviews, then integrates and tests after the shared slots become available. [Demo notes and reproduction](docs/DEMO.md)

## Architecture

The diagram shows the default Codex path. DSH uses the same integration worktree, Runner, Git and acceptance flow.

```mermaid
flowchart TD
    Human["Developer"] <-->|Requests and feedback| Proxy["Proxy · native Codex TUI"]
    Proxy <-->|CLI and JSON| CLI["AutoDev · Go CLI"]
    CLI -->|Get and save thread ID| App["Short-lived Codex app-server"]
    CLI -->|Create and integrate| Integration["Git integration worktree"]
    CLI -->|Start on demand| Runner["AutoDev Runner"]
    CLI -->|Record| State["Local XDG state and logs"]
    Runner -->|codex exec| Worker["Worker · separate Git worktree"]
    Worker -->|Delegate within configured limits| Subagent["Native Codex Sub Agent"]
    Runner -->|codex exec| Reviewer["Reviewer · exact Git revision, read-only"]
    Integration -->|Source or artifact| Candidate["Local CLI, web, or desktop candidate"]
    Runner -->|Manage process| Candidate
    Candidate -->|Try locally| Human
```

AutoDev obtains and persists the Proxy thread ID using `thread/start` and `thread/name/set`, then opens the native TUI with `codex resume`. Workers and Reviewers run via `codex exec` and report thread IDs through JSONL events. Workers can use native Codex subagents within the configured limit. Reviewers inspect a pinned base and target commit under read-only policy and return a JSON Schema report.

### Development and acceptance

```mermaid
flowchart TD
    Request["Developer requests a change in the Codex TUI"] --> Plan["Proxy chooses tasks and baselines"]
    Plan -->|Simple, low-risk work| Direct["Proxy edits in the integration tree"]
    Plan -->|Delegated work| Work["Worker implements and tests in a separate worktree"]
    Work --> Review["Reviewer checks the exact commit"]
    Review -->|Defect found| Budget{"Proxy checks whether a fix or remedy is available"}
    Budget -->|Yes| Fix["Resume the Worker to fix and verify"]
    Fix --> Work
    Budget -->|Exhausted| Takeover["Proxy repairs in the existing Worker tree"]
    Takeover --> Review
    Budget -->|Repair blocked| Pause["Proxy pauses this task and retains results"]
    Work -->|Persistent runtime failure| Pause
    Review -->|Persistent runtime failure| Pause
    Pause -->|Continue independent work| Plan
    Review -->|Pass or evidence-based disposition| Integrate["Proxy integrates the exact result"]
    Integrate --> Verify["Test the integration tree and start a local candidate"]
    Direct --> Verify
    Verify --> Human{"Developer reviews that candidate"}
    Human -->|Requests changes| Plan
    Human -->|Explicitly accepts| Record["Record the accepted scope and commit"]
    Record -->|Separate delivery authorization| Deliver["Proxy verifies the destination tip and accepted candidate before delivery"]
```

The integration worktree starts at the target project's HEAD, with uncommitted changes left in the original checkout. The Proxy schedules parallel work around dependencies and picks an appropriate integration baseline for dependent tasks. It typically resumes the original Worker for a fix and the original Reviewer to check the corrected commit. Integration uses Git cherry-pick and preserves Git's conflict state for resolution.

Worker repair limits apply per logical task. After a nonzero regular limit is exhausted, one automatic remedy is available with a new approach. A limit of `0` disables both automatic allowances. After closing the native Proxy, a maintainer can run `autodev session grant-remedy SESSION_ID --task NAME [--count N]` in their terminal to grant additional remedies. The count defaults to one, and grants can be repeated. The Proxy can take over the idle Worker tree without using Worker allowances. If an earlier candidate failed independent review, the repaired commit needs a fresh passing independent review. Independent tasks can still proceed when another task exhausts its allowance.

## Common commands

| Command | Purpose |
| --- | --- |
| `autodev [path]` | Start a session in the current or specified Git project. |
| `autodev --agent codex\|deepseek [path]` | Start a session with the selected backend. |
| `autodev --approve-for-me [path]` | Start with Codex's native automatic approval reviewer. |
| `autodev status [id]` | List sessions or inspect a specific session. |
| `autodev usage [SESSION_ID] [--json]` | Report observed session token usage and coverage gaps offline. |
| `autodev resume [id]` | Resume the original Proxy thread. |
| `autodev resume --recover [id]` | Open a replacement thread from retained context when native resume is unavailable. |
| `autodev stop [--cancel \| --abandon] [id]` | Pause, cancel, or abandon a session while retaining results. Running candidates can be stopped separately. |
| `autodev relocate ID PATH` | Reconnect a repository that has moved. |
| `autodev clean [--apply] [id]` | List Worker worktrees eligible for cleanup. Add `--apply` to remove them. |
| `autodev forceclean [id]` | Remove idle Worker worktrees immediately, including unintegrated ones. Discards local changes and untracked and ignored files. Keeps branches, commits, and session records. |
| `autodev config [--edit]` | Show effective settings or open the user configuration for editing. |
| `autodev tools` | List commands used by the Proxy. |

## Configuration and permissions

Defaults allow 3 concurrent Workers, 2 concurrent Reviewers, 0 native subagents per Worker (opt in with `max_subagents_per_worker`), and 2 regular review-fix rounds per task. Visual review is enabled and desktop authorization defaults to temporary. Settings load in order from built-in defaults, the user file, the project's optional `.autodev.toml`, and the file named by `AUTODEV_CONFIG_FILE`. Project and invocation settings can only tighten the per-user Worker and Reviewer concurrency limits. Configuration and session data follow XDG, with defaults at `~/.config/autodev/config.toml` and `~/.local/share/autodev/sessions/`. [Example configuration](config.example.toml)

The Codex backend uses Codex's existing authentication, native sandbox, approvals, and hook trust. The Proxy can choose Worker and Reviewer models and reasoning effort. Omitted settings use Codex defaults for new runs and inherit the corresponding earlier settings on resume. If a Worker cannot commit under native permissions, the Proxy can inspect its changes and request native approval to commit explicitly listed files.

The Proxy starts local candidates using the target project's own commands. Managed desktop automation follows project requirements and developer authorization, with one managed operation at a time per OS user. Screenshots provided to Codex may be sent to the model service. Acceptance of a specific scope and version is recorded separately from formal Git delivery authority. Remote operations and formal release require explicit authorization. [Behavior and implementation (中文)](docs/BEHAVIOR.md)

## Verification and documentation

Recorded live Codex exercises cover autonomous scheduling, parallel work, independent review, fixes in the original threads, and session recovery. Temporary projects also exercised a CLI, a loopback web service, a Tk window, and visual review of a synthetic window. Hands-on acceptance in a real project and recovery after a system reboot remain unverified. [Verification record (中文)](docs/VERIFICATION.md)

Run these checks from the AutoDev source directory. The smoke test uses a Codex fixture with real Git and Linux processes.

```bash
go test ./...
go vet ./...
mkdir -p dist
CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags='-s -w' -o dist/autodev ./cmd/autodev
python3 tests/smoke.py ./dist/autodev
```

- [CI workflow](.github/workflows/ci.yml)
- [Technical claims and source verification](docs/SOURCE_VERIFICATION.md)
- [Changelog](CHANGELOG.md)
