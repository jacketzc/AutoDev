# Changelog / 更新记录

## Unreleased / 未发布

- Added Codex SSH delegation for parallel development, reviewed Git bundle collection, integration and verification of one commit on both hosts.
- 新增 Codex SSH 跨平台并行开发、经审查的增量成果回收、统一集成和双端同提交验证。

- Fixed Proxy startup and resume on Codex CLI 0.178.0 (#6). Existing sessions can resume with their original thread ID.
- 修复 Codex CLI 0.178.0 下 Proxy 新建和恢复时因 `--add-dir` 检查失败而退出的问题（#6）。已有会话可继续使用原线程。

## v0.3.0.1

- `autodev resume` lets you choose sessions for the current directory or repository, or pick any saved AutoDev session with `--all`.
- `autodev resume` 支持选择当前目录或仓库的会话，也可以用 `--all` 从全局列表选择会话。

## v0.3.0-preview (unreleased / 未发布)

- DSH follows the live TUI permission preset. Full access lets the Proxy coordinate Workers, reviews, integration and previews without routine approval prompts.
- DSH 跟随 TUI 当前权限预设。选择完全权限后，Proxy 可自主安排 Worker、审查、集成和预览，无需逐次批准。
- Added a Windows x64 Codex preview with native process and file ownership, Windows CI and a portable ZIP. DSH remains Linux-only.
- 新增 Windows x64 原生 Codex 预览支持、进程树管理、文件锁、Windows CI 和便携 ZIP。DSH 仍仅支持 Linux。

## v0.2.1.2

- DSH 后端可选择模型提供方路由：`[agents.deepseek]` 新增 `provider`、`model`、`base_url`，Proxy 与 Headless 均按同一路由启动。设置 `provider = "deepseek-official"` 与 `base_url` 后走 Messages 兼容端点（如公司网关），不再要求订阅账号登录；默认仍为 `deepseek-account`。
- The DSH backend can select its model provider route: `[agents.deepseek]` gains `provider`, `model`, and `base_url`, applied to both the Proxy and Headless launches. `provider = "deepseek-official"` with a `base_url` uses a Messages-compatible endpoint (for example an internal gateway) without a subscription sign-in; `deepseek-account` remains the default.

## v0.2.1.1

- 首次从终端新建会话时可配置默认 Agent、共享并发上限和受支持的高级选项。向导检查 Agent 依赖，并在用户确认后原子创建用户配置。
- Added first-run terminal setup for the default agent, shared concurrency limits, and supported advanced options. The wizard checks agent dependencies and atomically creates the user configuration after confirmation.
- Updated DeepSeek installation instructions and added support for four-component versions in local packaging.

## v0.2.1 Pre-release / 预发布

- Start a Proxy in an ordinary directory and attach committed Git repositories as needed. Sessions started without a repository have no primary repository.
- Support session-scoped repositories and cleanup of idle Worker worktrees. Improve Worker recovery and repair handoffs.

- 支持从普通目录启动 Proxy，再按需关联已有有效提交的 Git 仓库。从普通目录启动的会话没有主仓库。
- 支持会话级多仓库和空闲 Worker 工作树清理，改进 Worker 恢复和返工交接。

- Add offline `autodev usage [SESSION_ID] [--json]` reporting for observed native token usage. Reports identify partial coverage and exclude conflicting startup identities.
- Shorten Worker handoffs and same-thread repair and review requests. Selected run queries report native recovery evidence when a terminal event is missing.

- 新增离线 `autodev usage [SESSION_ID] [--json]`，报告可观测的原生用量，标明覆盖缺口并排除冲突的启动身份。
- 精简 Worker 交接和同线程返工与复审请求。查询指定 Run 时可查看缺失终态的原生恢复证据。

## v0.2.0

- Select Codex or DeepSeek Harness when creating a session. Resume retains the selected backend and reads existing Codex sessions.
- Use the DSH TUI for Proxy and official Headless Worker and Reviewer while keeping the existing worktree, review, repair, and integration flow.
- Clarified when Proxy delegates substantial work and added read-only help for native DSH managed operations.
- Preserved native Codex terminal output and displayed a clean resume command after an abnormal Codex exit.

- 新建会话可选 Codex 或 DeepSeek Harness，恢复时沿用会话后端并读取旧 Codex 状态。
- DSH Proxy 使用原生 TUI，Worker 和 Reviewer 使用官方 Headless，沿用原工作树、审查、返工与集成流程。
- 明确复杂任务的默认委派边界，并为 DSH 受管调用提供只读帮助。
- 保留 Codex 原生终端输出，异常退出时显示完整的恢复命令。

## v0.1.0 Pre-release / 预发布

- Adopted the MIT license and included it in the Linux amd64 archive.
- 采用 MIT 许可证，并随 Linux amd64 归档分发。

- Recorded a live Codex demo with parallel Workers, independent review, integration, and a tested local candidate.
- Added Push and Pull Request CI plus reproducible Linux amd64 packaging and a manual prerelease workflow.
- 录制真实 Codex 演示，展示并行 Worker、独立审查、集成及本地候选测试。
- 新增 Push 与 Pull Request CI、可重复的 Linux amd64 打包及手动预发布工作流。

- Added English and Simplified Chinese GitHub documentation covering setup, architecture, the review and acceptance workflow, and verified compatibility.
- Added a source verification record, GitHub metadata suggestions, and a licensing audit for the maintainer.
- 新增英文与简体中文 GitHub 文档，涵盖安装、架构、审查与验收流程以及已验证的兼容性。
- 新增源码核对记录、GitHub 元数据建议和供维护者决策的许可审计。

## v0.1.0 local candidate / 本地候选

- Start and resume the original native Codex Proxy thread. After a normal exit, AutoDev prints `autodev resume ID`.
- Develop in independent Worker worktrees, review pinned commits with read-only Reviewers, and integrate incrementally with native Git conflict handling. The Proxy can set the model and reasoning effort per Worker or Reviewer. An explicit-path capture can commit and record a Worker result in one approved operation.
- Manage local CLI, web, and desktop candidates. Record the exact accepted commit and scope separately from delivery authorization. Validate a candidate's restart command and worktree before stopping the existing instance.
- Pause or cancel sessions, recover saved context and backed-up state, reconnect a moved repository, and check for safe Worker worktree cleanup.

- 启动并恢复原生 Codex Proxy 线程，正常退出时显示 `autodev resume ID`。
- 使用独立 Worker 工作树开发，由只读 Reviewer 审查指定提交，渐进集成并保留 Git 冲突状态。Proxy 可按 Agent 指定模型和思考强度。经原生审批，可一次提交指定文件并登记 Worker 成果。
- 托管本地 CLI、Web 和桌面候选，分别记录具体版本与范围的验收认可和交付授权。重启时先检查命令与工作树，再停止原候选。
- 支持暂停或取消会话、从保留的上下文和备份恢复、重新关联移动后的仓库并检查可安全清理的 Worker 工作树。

The candidate review exercised autonomous Proxy workflows, native context compaction, visual review of a single test window, and recovery decisions after an interrupted push to a local test repository. [Verification record / 验证记录](docs/VERIFICATION.md)
