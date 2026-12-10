# AutoDev

**Local multi-agent development with Codex and DeepSeek Harness.**

AutoDev 是一个面向 Linux 的本地多 Agent 协同开发工具。它以原生终端为交互入口，由 Proxy 按需组织任务拆分、并行开发、独立审查、返工、集成和本地验收。

在已有提交的 Git 项目中运行 `autodev`，即可在所选 Agent 的原生终端界面中提出需求和反馈。默认使用 Codex。

`Go` · `Linux` · `Codex CLI` · `Git Worktree`

> v0.2.0 本地开发候选。

## 为什么选择 AutoDev？

复杂需求往往涉及多个开发任务、审查和测试。AutoDev 让 Proxy 在同一个原生会话中协调这些工作。

- **原生交互**沿用所选后端的原生 TUI、登录和模型能力。
- **按需协同**让 Proxy 直接完成简单任务，按依赖关系委派复杂任务。
- **独立开发与审查**通过独立的 Worker 工作树和针对指定提交的只读审查实现。
- **审查返工**由 Proxy 根据审查意见安排修复与复审，其间可继续处理无关任务。
- **本地验收**使用项目的桌面应用、Web 服务或 CLI 候选版本，可在原会话中反馈。
- **会话恢复**保留开发成果和运行记录，退出后可继续原任务。
- **零配置起步**沿用已有 Git 项目的开发规范和工具。

## 快速开始

### 环境要求

- Linux，内核 5.3 或更新版本，并具备 pidfd 支持。
- Git 及已登录的 Agent 后端。默认后端需要 `PATH` 上的 Codex CLI。
- 源码构建需要 Go 1.23 或更新版本。
- 目标 Git 项目至少包含一个提交，并具备自身的构建及测试环境。

真实 Codex 验证使用 Linux x86-64、Codex CLI 0.174.0 和 Git 2.53.0。

### 安装

```bash
git clone https://github.com/jacketzc/AutoDev.git
cd AutoDev

mkdir -p dist
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o dist/autodev ./cmd/autodev
install -Dm755 dist/autodev ~/.local/bin/autodev

autodev --version
```

如果终端找不到 `autodev`，请确保 `~/.local/bin` 已加入 `PATH`。

### 开始开发

```bash
cd /path/to/your/project
autodev
autodev --agent codex
autodev --agent deepseek /path/to/project
```

进入原生界面后，可以直接提出这样的需求。

> 为当前项目增加搜索功能，遵循已有开发规范。自行安排开发、审查和测试，完成后启动候选软件供我验收。

也可以让 Proxy 读取已有的 Markdown 任务书或设计资源包。若对结果不满意，直接在当前会话中提出修改意见，无需重新创建整个开发任务。

退出后，可以继续此前的开发：

```bash
autodev status
autodev resume
```

### DeepSeek Harness

本地接入使用官方 DSH `0.2.2-rc.5`、`@deepseek-harness-tui/dsh-tui@0.20.2` 和 Node.js 24。Headless 角色需要 Linux x86-64、原生 Landlock 支持和 `/usr/bin/python3`。将兼容的 Node 加入 `PATH`，通过官方界面登录后启动 AutoDev。可以在 AutoDev 用户配置中设置安装位置。

```toml
default_agent = "codex"

[agents.deepseek]
executable = "dsh"
tui_modules = "/absolute/path/to/verified/node_modules"
# credentials = "/absolute/path/to/native/.credentials.yaml"
```

默认使用 DSH 启动器旁的 `node_modules` 和 `~/.dsh/.credentials.yaml`。单独安装 TUI 时，`tui_modules` 指向包含已验证 TUI 和 DSH 包的安装目录。凭证路径由原生组件读取。会话工作树、受管状态和 Git 元数据应放在 `/tmp` 之外，避免暴露在 Linux 原生 workspace-write 的共享临时写入范围内。

CLI 的 `--agent` 覆盖配置中的 `default_agent`。Proxy、Worker 和 Reviewer 使用同一个会话后端，恢复时沿用已记录的后端。DSH Proxy 通过原生 `autodev_managed` 工具编排，变更操作请求原生单次审批。DSH 受管角色当前只提供经过隔离的本地 Shell 工具，暂不提供自动审批、视觉审查、桌面自动化、MCP 和子 Agent。详见 [使用与实现](docs/BEHAVIOR.md)。

## 架构

```mermaid
flowchart TD
    H["Human · 开发者"] <-->|需求与反馈| P["Proxy<br/>原生 TUI · 任务调度"]
    P <-->|CLI / JSON| A["AutoDev · Go CLI<br/>进程 · Git · 并发 · 会话"]

    subgraph Agents ["按需启动的同一后端 Agent"]
        direction LR
        W["Worker × N<br/>独立 Worktree"]
        R["Reviewer × N<br/>只读审查"]
        S["原生 Sub Agent"]
        W -->|按需委派| S
    end

    A <-->|codex exec| W
    A <-->|codex exec| R
    A -->|集成有效成果| G["集成 Worktree"]
    A --> D["本地状态与日志<br/>JSON / XDG"]
    G -->|"构建与启动"| V["本地候选软件"]
    A -->|"托管候选进程"| V
    V -->|实际验收| H
```

| 角色 | 职责 |
| --- | --- |
| Human | 提出需求、反馈实际效果、决定验收与正式交付。 |
| Proxy | 分析需求、拆分任务、选择模型及思考强度、协调开发与审查、集成成果。 |
| Worker | 在独立工作树中实现功能、运行测试并交付代码，按需使用原生子 Agent。 |
| Reviewer | 对明确的代码版本独立审查，提供缺陷、验证证据及结构化结论。 |
| AutoDev | 提供进程管理、并发控制、Git Worktree、结果记录与会话恢复等确定性工具。 |

Proxy 根据任务依赖和验证结果决定工作顺序，AutoDev 提供相应的 Git、进程和状态操作。

## 实现原理

### 原生 Codex 会话

AutoDev 通过短时运行的官方 `codex app-server` 获取并持久化准确的线程 ID，随后使用 `codex resume` 打开原生 TUI，并注入 Proxy 角色指令。Worker 和 Reviewer 复用 `codex exec` 执行层，从 JSONL 事件读取线程 ID 和运行状态。Reviewer 以只读权限执行，并按 JSON Schema 输出审查报告。

Proxy 可根据任务复杂度、风险及效率选择 Worker、Reviewer 的模型和思考强度；未显式指定时，使用 Codex 默认设置。恢复 Agent 时优先复用此前显式指定的参数，也允许覆盖。模型调用、认证及原生权限仍由 Codex 处理。

### Git Worktree 与审查闭环

每个开发会话从目标项目的 HEAD 提交创建独立的集成 Worktree，原工作树的未提交改动留在原处。Worker 从选定的基线提交创建自己的 Worktree。Reviewer 审查指定基线与成果提交之间的改动。发现缺陷时，Proxy 可恢复原 Worker 和 Reviewer 线程，针对修订提交复审。

通过审查的成果按需要逐步集成，相关依赖任务可以从新的集成基线继续开发。集成采用 Git cherry-pick 等原生能力；发生冲突时保留 Git 冲突状态，供 Proxy 处理和验证。

### 进程与状态恢复

非交互式执行实例由同一 AutoDev 二进制中的轻量 Runner 按需托管，使用 Linux 原生进程管理能力协调并发、停止和回收。运行记录、任务、成果引用和日志保存在用户数据目录中。

恢复时重新核对 Codex 线程、Git 状态和操作系统进程。

## 常用命令

| 命令 | 用途 |
| --- | --- |
| `autodev [path]` | 在当前或指定 Git 项目启动新的开发会话。 |
| `autodev --approve-for-me` | 使用 Codex 原生自动审批审查器启动。 |
| `autodev resume [id]` | 恢复指定或选中的已有开发会话。 |
| `autodev resume --recover [id]` | 原生会话不可恢复时，利用保留信息创建替代会话。 |
| `autodev status [id]` | 查看会话列表或指定会话详情。 |
| `autodev stop [id]` | 暂停开发会话，中断 Proxy、Worker、Reviewer 和受管桌面操作。 |
| `autodev config [--edit]` | 查看当前有效配置，或用 `--edit` 编辑用户配置。 |
| `autodev clean [id]` | 检查可安全释放的 Worker 工作树。 |
| `autodev clean --apply [id]` | 移除经检查符合清理条件的 Worker 工作树。 |
| `autodev tools` | 查看供 Proxy 使用的内部工具。 |

Worker 因原生权限无法提交时，Proxy 可先检查改动，再经原生审批提交指定文件。

## 配置

AutoDev 提供内置默认值，无需创建配置文件即可运行。

```toml
max_workers = 3
max_reviewers = 2
max_subagents_per_worker = 2
max_review_retries = 2
allow_visual_review = true
desktop_control = "temporary"
```

Worker 与 Reviewer 的并发上限按系统用户分别计算。返工次数按开发任务累计，即使更换 Agent 或模型也沿用已有次数。正常次数用完后，明确提出新方案才可再补救一次。`max_review_retries = 0` 关闭自动返工和额外补救。

桌面控制支持 `temporary`（临时授权）、`session`（活动 Proxy 会话期间授权）及 `disabled`（禁用）。`allow_visual_review` 控制 Reviewer 是否可以接收图像。真实桌面操作需要单独授权，并须遵循项目的测试要求。

配置按内置默认值、用户配置、项目根目录的可选 `.autodev.toml`、`AUTODEV_CONFIG_FILE` 指定的本次配置依次覆盖。项目和本次配置只能收紧用户级并发上限。用户配置和会话数据遵循 XDG 目录约定，默认路径分别为 `~/.config/autodev/config.toml` 和 `~/.local/share/autodev/sessions/`。

## 权限与设计边界

AutoDev 依赖 Codex 原生沙盒和审批。Git Worktree 隔离各任务的文件改动，进程访问权限由 Codex 和操作系统控制。构建和运行使用目标项目的工具，并遵循项目要求和开发者授权。

受管桌面操作按用户互斥。提供给 Codex 的截图可能发送到模型服务。候选版本由开发者验收，正式 Git 交付和远程推送需要开发者明确授权。

## 验证与文档

真实 Codex 验证覆盖 Proxy 自主调度、并行开发、独立审查、同线程返工和会话恢复。临时项目验证了 CLI、Web 服务和桌面窗口的候选运行，并用真实 Reviewer 审查了测试窗口截图。实际项目的人工验收和系统重启后的恢复仍待验证。

在源码目录运行以下检查。冒烟测试使用 Codex 测试替身和实际 Git、Linux 进程。

```bash
go test ./...
go vet ./...
mkdir -p dist
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o dist/autodev ./cmd/autodev
python3 tests/smoke.py ./dist/autodev
```

- [使用与实现](docs/BEHAVIOR.md)
- [验证记录](docs/VERIFICATION.md)
- [配置示例](config.example.toml)
- [更新记录](CHANGELOG.md)
