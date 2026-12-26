# AutoDev

[简体中文](README.md) · English

**Local multi-agent development with Codex and DeepSeek Harness.**

![Linux amd64 / Windows x64 Preview](https://img.shields.io/badge/platform-Linux_amd64_%7C_Windows_x64_Preview-blue)
[![License MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)
![Go 1.23+](https://img.shields.io/badge/Go-1.23%2B-00ADD8)
![Codex CLI 0.174.0 verified](https://img.shields.io/badge/Linux_Codex_CLI-0.174.0_verified-555)
[![CI](https://github.com/jacketzc/AutoDev/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/jacketzc/AutoDev/actions/workflows/ci.yml)

Downloads and release notes are available on the releases page. [GitHub Release](https://github.com/jacketzc/AutoDev/releases)

## Core goals

- **Tackle multiple tasks in one session.** Submit requests across different features together. The Proxy coordinates the work so each agent can focus on its own task.
- **Deliver working software sooner.** Shorten the time it takes to ship correct, usable software.
- **Reduce manual intervention.** Develop, review, revise, and verify changes autonomously wherever possible.

## Core features

- **Native agent sessions** preserve each backend's authentication, sandboxing, and approvals. Codex remains the default. Resume the same session by ID.
- **Development in dependency order** lets the Proxy handle small, low-risk changes directly or delegate based on workload, risk, parallelism, and handoff cost.
- **Independent review and bounded fixes** use read-only Reviewers on pinned commits. Fix limits apply per task, so independent work can continue when one task pauses.
- **Local previews and human acceptance** use the project's own commands to launch CLI, web, or desktop candidates, with feedback in the same session.

## Case study — Qinghe Clinic appointment booking

Both runs started at commit `21b8180`, which contained only the [original prompt in Chinese](docs/assets/qinghe/init.txt). Each produced a mobile-first web app with zero third-party dependencies. Both passed the same patient journey. A patient booked the last slot, refreshed the page, found the booking, confirmed the slot was full, then cancelled and verified that the slot reopened.

| From Worker launch to end of verification | 10 Workers with the Proxy contributing code | 1 Worker and 1 Reviewer |
| --- | ---: | ---: |
| Elapsed time | **9m 47s** | 43m 33s |
| Total tokens including cached input | 4,317,196 | 13,248,430 |
| Uncached input + output | 239,747 | 328,497 |
| Independent review | None | 7m 44s across two reviews |

The parallel run took **33m 46s less** and used **67.4% fewer total tokens**. The models, Proxy responsibilities and test coverage differed. The single-Worker run also reused the prior Proxy conversation. The Proxy accounted for 83.5% of the token difference. These two runs cannot isolate the effect of Worker count or establish proportional cost savings.

[Compare screenshots and review findings](#qinghe-clinic-homepages) · [Full HTML report in Chinese](docs/assets/qinghe/Qinghe-AutoDev.html) (download and open in a browser)

## Quick start

### Set up AutoDev with an agent

Open an agent with terminal access in your target project and paste the entire prompt below. The agent checks your environment and installs missing dependencies. It asks for input when you need to choose a backend or sign in.

```text
Help me install and configure AutoDev interactively in the current environment. Use the terminal to carry out the steps you can complete directly.

1. Read the README at https://github.com/jacketzc/AutoDev. If AutoDev source or an installation is already present, prefer the README and config.example.toml for that version. Check the OS and architecture, whether the current directory is the target project, the existing AutoDev settings, and the available commands. Ask together about any unresolved choices for the project path, backend (Codex by default), and Worker and Reviewer limits (3 and 2 by default). Reuse existing settings. Offer only Codex on Windows 11 x64 Preview, and set up DeepSeek Harness only on supported Linux x86-64 hosts.

2. Automatically download and install missing AutoDev, Git, and selected backend dependencies from official sources, using user-writable locations where possible. Use the official AutoDev release archive for the platform and verify it against the published checksum when available. Install Go if building from source. For Codex, use the official Codex CLI. For DeepSeek Harness, check for or install Node.js 24 and npm, then follow the README's DeepSeek Harness section to install the pinned @deepseek-ai/dsh and @deepseek-harness-tui/dsh-tui versions in an isolated user-owned prefix. If a dsh command already exists, check its origin and version and verify that the TUI is installed. Check the Headless prerequisites for Landlock ABI, libseccomp, and /usr/bin/python3. If system privileges are required, explain the specific operation and request approval before proceeding.

3. Use native authentication. When sign-in is needed, let me complete it in the native flow opened by codex login or dsh web, then resume setup. Keep credentials in their native store. Check user configuration, the project's .autodev.toml, and AUTODEV_CONFIG_FILE using the precedence documented in the README. Update only the settings needed for this setup and preserve existing fields. Set the DeepSeek launcher and TUI module paths under [agents.deepseek] in the user configuration. Use persistent absolute paths that meet the README's restrictions on temporary directories and worktrees.

4. Check the versions of installed commands, run autodev config from the target directory to check effective settings, and verify the selected backend's commands, sign-in status, and runtime dependencies.

5. Once setup and verification are complete, ask whether I want to add AutoDev to this agent's user-level instructions so new conversations on this machine know about it. If you can identify where those instructions live, show me the path and proposed text. With my approval, use the agent's supported user-level instructions location that it loads in new conversations. For example, Codex uses $CODEX_HOME/AGENTS.md, which defaults to ~/.codex/AGENTS.md. Preserve the existing instructions and add or update a short AutoDev entry with its purpose, the verified launch command, and the documentation URL. Keep credentials in their native store. If you cannot identify or write to the user-level instructions location, give me the proposed text.

6. If the terminal supports interaction, ask whether I want to start AutoDev now. Finish with what you installed, the configuration path and any user-level instructions path you updated, the verification results, and a launch command that works in a new terminal. If any step is blocked, report the specific issue and complete the remaining steps you can run.
```

### Introduce AutoDev in a web chat or project instructions

Paste this prompt into your chat assistant's project instructions or use it as the first message in a new conversation. A chat without local terminal access can still help you prepare a task for AutoDev.

```text
I can use AutoDev on my machine. It is a local multi-agent development tool powered by Codex or DeepSeek Harness that coordinates implementation, independent review, and testing in a target project. The docs are at https://github.com/jacketzc/AutoDev

When I want to use AutoDev to implement a feature, fix a bug, or tackle a multi-step development task, turn our discussion into a task brief I can paste into an AutoDev session. Include the goal, relevant context, scope, constraints, tests to run, and acceptance criteria. Ask me about missing information only when it affects implementation or acceptance.

If you cannot access my local terminal, give me the brief and the launch command. I can run autodev from the target project directory, or run autodev "<project path>", and paste the brief into the session. Continue from the output or test results I share. If you can access my local terminal, first verify the target directory and that AutoDev is available, then act within the scope I authorize. Report only what you actually ran and verified.
```

### Windows 11 x64 Preview

Install Git for Windows and the native Codex CLI. Check `git --version` and `codex --version`, then sign in with `codex login`. Extract `autodev-windows-amd64.zip` and add its directory to your user `PATH`. Alternatively build from source with `go build -o autodev.exe ./cmd/autodev`. No WSL, administrator privileges or background service are required.

In PowerShell or CMD, including Windows Terminal, run the following commands. Exit the Proxy before resuming.

```powershell
autodev --version
autodev "C:\Projects\My App"
autodev status
autodev resume
```

The first-run wizard offers Codex only. DSH remains Linux-only. Settings live in `%APPDATA%\autodev\config.toml` and sessions in `%LOCALAPPDATA%\autodev\sessions\`. The standard npm shim resolves to the bundled executable. For other wrappers, set `executable = 'C:\Tools\codex.exe'` under `[agents.codex]` in your user configuration. Keep the Codex resources beside the installation. Use native executable commands for previews.

Windows CI uses a Server runner, real Git, a simulated Codex workflow and a separate unauthenticated Codex protocol check. See [CI results](https://github.com/jacketzc/AutoDev/actions/workflows/ci.yml) for individual outcomes. Windows 11 sign-in, interactive TUI, model turns, sandbox coexistence with Job Objects and desktop acceptance remain pending. Windows ARM64 and migrating sessions between operating systems are outside this preview.

### Linux requirements

- Linux kernel 5.3 or newer with access to pidfd and `/proc`. The prerelease package targets Linux x86-64 (amd64).
- Git on `PATH`. The target repository needs at least one commit and its own build and test tooling. For the default Codex backend, also put an authenticated Codex CLI on `PATH`. For DeepSeek, see the requirements below.
- Go 1.23 or newer for source builds, as declared in `go.mod`. Go 1.23.12, the toolchain configured for CI, passed a local build and isolated smoke verification. Verification with live Codex used Linux x86-64, kernel 7.0.0-44-generic, Codex CLI 0.174.0, Git 2.53.0, and Go 1.27.5. Other Codex versions are unverified. [Source verification](docs/SOURCE_VERIFICATION.md) · [Live verification record](docs/VERIFICATION.md)

### Install the prerelease binary

Download `autodev-linux-amd64.tar.gz` and `SHA256SUMS` for the desired version from [GitHub Releases](https://github.com/jacketzc/AutoDev/releases) into the same directory, then run the following commands.

```bash
grep autodev-linux-amd64.tar.gz SHA256SUMS | sha256sum -c - &&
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

From the source directory, run `scripts/package-linux-amd64.sh v0.3.0.1 --windows` to build the Linux and Windows amd64 archives. Use the CLI version defined in the source. [Packaging script](scripts/package-linux-amd64.sh)

### Work in a project

```bash
cd /path/to/your/project
autodev
```

Describe the goal in the native agent terminal or ask the Proxy to read an existing Markdown brief.

> Add search to this project and follow its development conventions. Coordinate implementation, review, and testing, then start the candidate so I can try it.

Run `autodev resume` in a terminal to see sessions for the current directory or associated Git repository. Type `a` and press Enter to switch between the current and global lists. Enter the number or full session ID shown in the list to resume a session, or type `q` to cancel. Run `autodev resume --all` to open the global list directly. On normal exit, AutoDev prints `autodev resume ID`, which reopens that session from any directory.

AutoDev can also start in an ordinary non-Git directory. The Proxy can attach one or more Git repositories as needed. These sessions have no `primary` repository. Managed Git development requires an attached repository with a valid commit.

The Proxy can attach another Git repository with `autodev repo add PATH` and list repository IDs and integration worktrees with `autodev repo list`. In a session with no initial repository or with multiple repositories, pass `--repo ID_OR_PATH` when creating a Worker, starting a standalone review or preview, or recording a commit whose repository cannot be inferred from a task or run. Use `--repo primary` for the initial repository. DSH uses the native `autodev_managed` tool for these operations.

### First-run setup

When you start a new session from a terminal with no user configuration, AutoDev asks for a default Agent (Codex), shared Worker and Reviewer limits (3 and 2), and optional advanced settings supported by the selected Agent. Those two limits apply across all AutoDev sessions for the current OS user. On Linux, AutoDev saves confirmed settings to `~/.config/autodev/config.toml` or `$XDG_CONFIG_HOME/autodev/config.toml` when `XDG_CONFIG_HOME` is absolute, then starts the session.

This works from Git repositories and ordinary directories. Existing configuration is loaded as usual, including reporting invalid TOML. Non-interactive launches, resume, and management commands skip setup. If an Agent dependency is unavailable, you can choose another Agent or save and exit without creating a session. If the backend for this launch is ready, you can also keep the selected default and start this session. Use `autodev config --edit` for later edits. `--agent` selects the backend for the new session only. Resume uses the recorded backend.

### DeepSeek Harness

AutoDev needs both [official DeepSeek Harness (DSH)](https://github.com/deepseek-ai/deepseek-harness) and the separate [DeepSeek Harness TUI project](https://github.com/ccch1mneyyy/dsh-TUI). The DSH package alone supplies the Headless CLI. AutoDev also needs the TUI package for its interactive Proxy.

The following installation was verified on Linux x86-64 with Node.js 24.11.1 and npm 11.6.2. Put Node.js 24 on `PATH` before running it.

```sh
dsh_dir="$HOME/.local/share/autodev-dsh"
npm install --prefix "$dsh_dir" --force --save-exact \
  @deepseek-ai/dsh@0.2.2-rc.5 @deepseek-harness-tui/dsh-tui@0.20.2
export PATH="$dsh_dir/node_modules/.bin:$PATH"
node --version
dsh --version
npm ls --prefix "$dsh_dir" --depth=0
```

Use this isolated prefix for the pinned combination. npm reports peer dependency conflicts for these versions with its default resolver. The verified install uses `--force` for this prefix and emits peer dependency warnings.

If you need to sign in, open the native login UI with `dsh web` and complete sign-in there. AutoDev expects the native store at `~/.dsh/.credentials.yaml` unless you configure a different absolute path. Headless Worker and Reviewer roles require Linux x86-64, Landlock ABI 6 or later, `libseccomp.so.2`, and `/usr/bin/python3` with Python 3.11 or later.

At first launch, choose DeepSeek Harness in the wizard and enter the absolute `$dsh_dir/node_modules` path when asked for the TUI modules. With an existing config, run `autodev config --edit` and set `tui_modules` to that absolute path under `[agents.deepseek]`. If the launcher is outside `PATH`, set `executable` to its absolute path. Then run `autodev --agent deepseek /path/to/project`.

The subscription account route is the default. To use a Messages-compatible endpoint such as an internal gateway, set `provider = "deepseek-official"` together with `model` and `base_url` in the same section: both the Proxy and Headless launches enable that provider and disable the account route, while credentials still come from the `DEEPSEEK_API_KEY` reference in the DSH store named by `credentials`. See the [example config](config.example.toml).

The DSH Proxy coordinates through `autodev_managed` and native approvals. Worker and Reviewer use official `dsh headless`. Keep the AutoDev binary, DSH launcher, TUI modules, and session state outside `/tmp`, the system temporary directory (which can be set by `TMPDIR`), and the integration worktree. Keep Git metadata outside `/tmp`. Visual review, desktop automation, MCP, and subagents are unavailable with this backend. [Example configuration](config.example.toml)

#### Unattended DSH development

1. Run `autodev --agent deepseek` in the project directory.
2. In the DSH TUI, enter `/permission danger-full-access`. Once in the chat view, you can also use Shift+Tab to cycle from default through plan mode to full access.
3. Provide the task brief, scope and verification requirements. The Proxy can choose task IDs, start Workers and independent Reviewers, manage repairs, capture changes, integrate and run previews without preregistering tasks or requesting approval for each step.

**Use full access only in trusted environments.** The native Proxy shell can read and write outside the workspace. Previews run on the host. DSH may retain full access on resume. Check with `/permission status` and switch back to `/permission workspace-write` to restore the default per-operation approvals.

Worker and Reviewer sandboxes and repair limits remain in effect. Switch back to per-operation approval for forced cleanup and for acceptance or delivery records. These operations, remote Git and releases still require explicit authorization. `--approve-for-me` is Codex-only.

## Cross-platform work over SSH (Codex only)

Install this build on both trusted hosts. On the receiver, enable only approved checkouts in `receiver.json` beside the **user** configuration file. Both repositories need matching network origins and shared history. Fixed checks run as the receiving user and may execute code from the transferred commit. Only approve trusted code and commands.

```json
{"Enabled":true,"Projects":{"github.com/jacketzc/AutoDev":"D:/src/AutoDev"},"Checks":{"github.com/jacketzc/AutoDev":{"unit":["go","test","./..."]}}}
```

Register the SSH alias with `autodev remote add win-dev`, run `autodev remote check win-dev` and start a Codex session. Assign each shared interface to one owner. Ask the controller to run independent work in parallel and verify the integrated commit on both hosts. See the [command walkthrough](README.md#并行开发和统一验证m2) and `autodev tools`.

- Use `remote submit HOST ID COMMIT TEXT --mode develop` with optional repeated `--attach FILE`. Select ordinary files below the working directory, up to 64 files and 32 MiB total. Attachments go into session materials. The fixed SSH entry point accepts a 1 MiB control header followed by bounded binary data. Only missing commits travel in incremental bundles up to 256 MiB. LFS pointers and submodules require separate handling.
- Use `agent wait --any RUN remote:ID` and inspect `remote result ID`. Check Outcome even after a finished turn. Reply with a unique reply ID and keep the original content on retries. Check `remote_attention` after recovery. A pause requires a fresh explicit reply. Cancellation and abandonment are terminal.
- Use `remote collect ID` and `git integrate --remote ID`. A changed diff or conflict resolution needs a new standalone review against the pre-integration HEAD. Keep the same Worker and repair budget when explicitly authorizing a development increment on a newer base.
- For final commit D, use `remote reply ID REPLY_ID TEXT --mode verify --base D --check unit` and `git verify -- go test ./...`. A named check takes no controller-supplied arguments and uses no model. Omit the check name for complex Proxy verification. Keep outputs ignored or outside the tree. After both finish, `remote confirm ID LOCAL_VERIFY_RUN` checks commit, tree and results. Inspect the actual test coverage. Verify-only tasks cannot switch to development.

### Session closeout and optional desktop checks (M3)

Use `autodev status SESSION_ID` offline or `autodev status --refresh SESSION_ID` to reconcile hosts concurrently. Inspect `report.Nodes` for the last response, questions, pending stops and gaps, and `report.Checks` for commit, tree, outcome and evidence. `autodev resume SESSION_ID` reconciles before opening the controller. Neither status nor resume replays development. Retry an unconfirmed reply explicitly with its original ID and content only after checking the receiver. `autodev usage SESSION_ID --json` shows cumulative snapshots per host. Missing counters are null.

For functional UI checks only, merge this entry into the receiving user's receiver.json, adjusting paths for a trusted nonintrusive check. Keep the executable path absolute. Start `autodev serve --desktop` from a local terminal on the unlocked target desktop. This grants no permissions.

```json
{"DesktopChecks":{"github.com/jacketzc/AutoDev":{"ui":["C:/Python312/python.exe","-I","D:/src/AutoDev/tests/desktop-functional.py"]}}}
```

Run the following in the controller's integration tree. Use a new delegation ID. After the second command, the user types `grant ui42 PROXY_RUN COMMIT ui` at the target receiver prompt using the active Verify response's Run and Base. The delegated Proxy may only observe the check. Use a local verify run for the same commit.

```sh
autodev remote submit win-dev ui42 "$(git rev-parse HEAD)" "Use desktop wait ui and report evidence or blockers" --mode verify
autodev remote status ui42
autodev remote desktop ui42 ui request1
autodev agent wait remote:ui42
autodev remote confirm ui42 "$local_run"
```

Type `revoke` or `quit` at the receiver. Temporary grants cover one execution. Session grants end with the active Proxy and remain bound to its check and candidate. A duplicate request cannot start a second execution. Continue independent work on PENDING. Never unlock, take focus or automate visual acceptance.

Preview `autodev clean SESSION_ID` before `autodev clean --apply SESSION_ID`. Remote removal requires `"CleanWorkers":true` in receiver.json and an idle, unchanged Worker integrated at both ends. To roll back, run `autodev stop SESSION_ID`, confirm every stop, quit the receiver and restore the previous PATH and policy. See the [native acceptance procedure](docs/M3.md).

## Demo

### Qinghe Clinic homepages

| Parallel, final | Single Worker, first draft | Single Worker, final |
| --- | --- | --- |
| ![Parallel homepage](docs/assets/qinghe/parallel.png) | ![Cropped illustration in the first draft](docs/assets/qinghe/single-first.png) | ![Full illustration and both clinic options visible together](docs/assets/qinghe/single-final.png) |

Screenshots were taken in headless Edge at 390 CSS pixels wide. Both previews were reachable via the LAN address from the host machine. Neither was tested on a physical phone.

The parallel build passed five Node.js tests and the end-to-end browser flow. Independent review of the single-Worker build found issues when two tabs competed for the last slot and when one tab cancelled a booking in another. After fixes, the build passed five Edge tests. The second review flagged one remaining issue. Opening “My appointments” while a write is pending may show stale data until the patient reopens the list.

### CLI demo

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
| `autodev status [--refresh] [id]` | List sessions or inspect a specific session. |
| `autodev usage [SESSION_ID] [--json]` | Report observed session token usage and coverage gaps offline. |
| `autodev resume [--all] [id]` | Resume the original Proxy thread from the current directory or the global list. |
| `autodev resume --recover [--all] [id]` | Open a replacement thread from retained context when native resume is unavailable. |
| `autodev stop [--cancel \| --abandon] [id]` | Pause, cancel, or abandon a session while retaining results. Running candidates can be stopped separately. |
| `autodev relocate ID PATH` | Reconnect a repository that has moved. |
| `autodev clean [--apply] [id]` | List Worker worktrees eligible for cleanup. Add `--apply` to remove them. |
| `autodev forceclean [id]` | Remove idle Worker worktrees immediately, including unintegrated ones. Discards local changes and untracked and ignored files. Keeps branches, commits, and session records. |
| `autodev config [--edit]` | Show effective settings or open the user configuration for editing. |
| `autodev tools` | List commands used by the Proxy. |

## Configuration and permissions

Defaults allow 3 concurrent Workers, 2 concurrent Reviewers, 0 native subagents per Worker (opt in with `max_subagents_per_worker`), and 2 regular review-fix rounds per task. Visual review is enabled and desktop authorization defaults to temporary. Settings load in order from built-in defaults, the user file, the project's optional `.autodev.toml`, and the file named by `AUTODEV_CONFIG_FILE`. Project and invocation settings can only tighten the per-user Worker and Reviewer concurrency limits. On Linux, configuration and session data follow XDG, with defaults at `~/.config/autodev/config.toml` and `~/.local/share/autodev/sessions/`. [Example configuration](config.example.toml)

The Codex backend uses Codex's existing authentication, native sandbox, approvals, and hook trust. The Proxy chooses a model and reasoning effort for each Worker based on implementation difficulty and for each Reviewer based on the diff and regression risk. It honors either or both settings you specify and chooses the rest. Resumed runs inherit omitted settings. The Proxy reassesses them for repairs and follow-up reviews. If a Worker cannot commit under native permissions, the Proxy can inspect its changes and request native approval to commit explicitly listed files.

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
