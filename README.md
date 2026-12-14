# AutoDev

简体中文 · [English](README_EN.md)

**Local multi-agent development with Codex and DeepSeek Harness.**

![Linux amd64 / Windows x64 Preview](https://img.shields.io/badge/platform-Linux_amd64_%7C_Windows_x64_Preview-blue)
[![License MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)
![Go 1.23+](https://img.shields.io/badge/Go-1.23%2B-00ADD8)
![Codex CLI 0.174.0 verified](https://img.shields.io/badge/Linux_Codex_CLI-0.174.0_verified-555)
[![CI](https://github.com/jacketzc/AutoDev/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/jacketzc/AutoDev/actions/workflows/ci.yml)

下载与更新说明见发布页。 [GitHub Release](https://github.com/jacketzc/AutoDev/releases)

## 核心目标

- **在一次开发中推进多个任务**。可以一次提出涉及不同功能的需求，由 Proxy 协调分工，让各 Agent 专注于各自的任务。
- **加速实际研发交付**。尽快交付正确、可用的软件。
- **减少人工干预**。尽可能自主完成开发、审查、返工和验证。

## 核心功能

- **原生 Agent 会话**。默认使用 Codex，可选择 DeepSeek Harness。沿用所选后端的原生登录、沙盒和审批，退出后按会话 ID 恢复。
- **按依赖关系协调开发**。Proxy 权衡工作量、风险、可并行程度和交接成本，可直接完成小型低风险功能，也可委派 Worker 在独立 Git 工作树中开发。
- **独立审查与有上限的返工**。只读 Reviewer 审查指定提交，Proxy 按任务累计返工轮次，并可在某项任务暂停后继续处理无关工作。
- **本地候选与人工验收**。使用项目自己的命令启动 CLI、Web 或桌面候选，通过同一会话反馈。

## 快速开始

### Windows 11 x64 Preview

安装 Git for Windows 和 Windows 原生 Codex CLI。确认 `git --version` 和 `codex --version` 可用，运行 `codex login` 登录。解压 `autodev-windows-amd64.zip`，将所在目录加入用户 `PATH`。也可以从源码运行 `go build -o autodev.exe ./cmd/autodev`。无需 WSL、管理员权限或后台服务。

在 PowerShell、CMD 或 Windows Terminal 中使用以下命令。恢复会话前先退出 Proxy。

```powershell
autodev --version
autodev "C:\Projects\My App"
autodev status
autodev resume
```

首次配置向导只提供 Codex，DSH 仅支持 Linux。配置文件为 `%APPDATA%\autodev\config.toml`，会话目录为 `%LOCALAPPDATA%\autodev\sessions\`。标准 npm 启动入口会解析到随包提供的原生程序。其他包装脚本请在用户配置的 `[agents.codex]` 下指定 `executable = 'C:\Tools\codex.exe'`，并保留 Codex 安装目录中的配套资源。候选程序请使用原生可执行命令。

Windows CI 使用 Server Runner、真实 Git、模拟 Codex 工作流和单独的官方 Codex 无认证协议检查。各项结果见 [CI 记录](https://github.com/jacketzc/AutoDev/actions/workflows/ci.yml)。Windows 11 真实登录、交互式 TUI、模型调用、原生沙盒与 Job Object 组合行为、桌面验收仍待验证。此预览不支持 Windows ARM64 或跨系统迁移会话。

### Linux 环境要求

- Linux 内核 5.3 或更新版本，运行环境需允许使用 pidfd 并可读取 `/proc`。预发布包面向 Linux x86-64（amd64）。
- Git 可从 `PATH` 调用。目标项目至少包含一个提交，并具备自己的构建和测试环境。使用默认 Codex 后端时，还需让已登录的 Codex CLI 可从 `PATH` 调用。DeepSeek 的环境要求见下方章节。
- 从源码构建需要 Go 1.23 或更新版本，按 `go.mod` 声明。CI 配置使用的 Go 1.23.12 已完成本地构建和隔离冒烟验证。真实 Codex 验证环境为 Linux x86-64、内核 7.0.0-44-generic、Codex CLI 0.174.0、Git 2.53.0 和 Go 1.27.5。其他 Codex 版本尚未验证。 [源码核对](docs/SOURCE_VERIFICATION.md) · [真实验证记录](docs/VERIFICATION.md)

### 安装预发布二进制

从 [GitHub Releases](https://github.com/jacketzc/AutoDev/releases) 下载与所需版本对应的 `autodev-linux-amd64.tar.gz` 和 `SHA256SUMS` 到同一目录，然后运行：

```bash
grep autodev-linux-amd64.tar.gz SHA256SUMS | sha256sum -c - &&
  tar -xzf autodev-linux-amd64.tar.gz &&
  install -Dm755 ./autodev ~/.local/bin/autodev &&
  ~/.local/bin/autodev --version
```

将 `~/.local/bin` 加入 `PATH`，即可直接运行 `autodev`。

### 从源码安装

以下命令构建 GitHub 仓库当前默认分支。

```bash
git clone https://github.com/jacketzc/AutoDev.git
cd AutoDev
mkdir -p dist
CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags='-s -w' -o dist/autodev ./cmd/autodev
install -Dm755 dist/autodev ~/.local/bin/autodev
~/.local/bin/autodev --version
```

在源码目录运行 `scripts/package-linux-amd64.sh v0.3.0-preview --windows` 可构建 Linux 和 Windows amd64 归档。将版本参数替换为当前源码的 CLI 版本。 [打包脚本](scripts/package-linux-amd64.sh)

### 在目标项目中使用

```bash
cd /path/to/your/project
autodev
```

在所选 Agent 的原生终端中描述目标，也可以请 Proxy 读取已有的 Markdown 任务书。

> 为当前项目增加搜索功能，遵循项目开发规范。安排开发、审查和测试，然后启动候选版本供我验收。

正常退出后，AutoDev 会显示带会话 ID 的恢复命令。也可以在目标项目中执行 `autodev status` 查找会话，再用 `autodev resume [id]` 恢复。

也可以从普通非 Git 目录启动。Proxy 可按需关联一个或多个 Git 仓库。这类会话没有 `primary`，受管 Git 开发需要先关联具有有效提交的仓库。

同一会话可由 Proxy 用 `autodev repo add PATH` 关联其他 Git 仓库，用 `autodev repo list` 查看仓库 ID 和各自的集成工作树。无初始仓库或有关联仓库时，如果任务或运行记录无法确定仓库，请在新建 Worker、独立审查、启动候选或记录提交时指定 `--repo ID_OR_PATH`。初始仓库用 `--repo primary`。DSH 通过原生 `autodev_managed` 工具使用这些操作。

### 首次启动配置

首次从终端新建会话且用户配置不存在时，AutoDev 会询问默认 Agent（Codex）、Worker 和 Reviewer 并发上限（3 和 2），以及是否配置所选 Agent 支持的高级选项。两个并发上限由当前操作系统用户下的所有 AutoDev 会话共享。在 Linux 上确认后，向导将配置保存到 `~/.config/autodev/config.toml`。如果 `XDG_CONFIG_HOME` 是绝对路径，则保存到 `$XDG_CONFIG_HOME/autodev/config.toml`，然后启动会话。

Git 仓库和普通目录均支持此向导。已有配置按正常流程加载，格式错误会报错。非交互式调用、恢复会话和管理命令均跳过向导。依赖缺失时，可改选 Agent，或保存配置后退出且不创建会话。如果本次会话使用的 Agent 已就绪，也可以保留所选默认值并启动本次会话。之后可用 `autodev config --edit` 修改配置。`--agent` 只选择当前新建会话的后端，恢复时沿用会话绑定的后端。

### DeepSeek Harness

AutoDev 需要同时安装 [DeepSeek 官方 Harness（DSH）](https://github.com/deepseek-ai/deepseek-harness) 和独立的 [DeepSeek Harness TUI](https://github.com/ccch1mneyyy/dsh-TUI)。官方 DSH 提供 Headless CLI，交互式 Proxy 还需要 TUI 包。

以下安装命令已在 Linux x86-64、Node.js 24.11.1 和 npm 11.6.2 上验证。执行前将 Node.js 24 加入 `PATH`。

```sh
dsh_dir="$HOME/.local/share/autodev-dsh"
npm install --prefix "$dsh_dir" --force --save-exact \
  @deepseek-ai/dsh@0.2.2-rc.5 @deepseek-harness-tui/dsh-tui@0.20.2
export PATH="$dsh_dir/node_modules/.bin:$PATH"
node --version
dsh --version
npm ls --prefix "$dsh_dir" --depth=0
```

请为这组固定版本使用独立的安装目录。npm 默认解析会报告 peer dependency 冲突。已验证的命令仅在此目录使用 `--force`，安装时仍会输出 peer dependency 警告。

如需登录，运行 `dsh web`，在原生界面中完成登录。AutoDev 默认读取 `~/.dsh/.credentials.yaml`，也可通过配置指定原生凭据文件的绝对路径。Headless Worker 和 Reviewer 需要 Linux x86-64、Landlock ABI 6 或更高版本、`libseccomp.so.2`，以及 Python 3.11 或更高版本的 `/usr/bin/python3`。

首次启动时，在向导里选择 DeepSeek Harness，并按提示输入 `$dsh_dir/node_modules` 对应的绝对路径。已有配置时，运行 `autodev config --edit`，将该路径写入 `[agents.deepseek]` 下的 `tui_modules`。若启动器不在 `PATH` 中，可通过 `executable` 指定其绝对路径。然后运行 `autodev --agent deepseek /path/to/project`。

默认走 DeepSeek 订阅账号路由。使用 Messages 兼容端点（例如公司网关）时，在同一节设置 `provider = "deepseek-official"`、`model` 与 `base_url`：Proxy 与 Headless 都会启用该提供方并停用账号路由，凭据仍从 `credentials` 指向的 DSH 凭据库读取 `DEEPSEEK_API_KEY`。配置项见[示例配置](config.example.toml)。

DSH Proxy 通过 `autodev_managed` 和原生审批协调开发。Worker 和 Reviewer 使用官方 `dsh headless`。AutoDev 二进制、DSH 启动器、TUI 模块和会话状态目录须位于 `/tmp`、系统临时目录（可由 `TMPDIR` 指定）及集成工作树之外，Git 元数据也须位于 `/tmp` 之外。该后端不支持视觉审查、桌面自动化、MCP 或子 Agent。 [示例配置](config.example.toml)

#### DSH 无人值守任务

保持 `/permission workspace-write`。**完全权限不适用于 AutoDev DSH**。它把审批策略切到 `never`，DSH 会直接拒绝需要询问的操作。若用 Shift+Tab 误切，请在 TUI 输入 `/permission workspace-write` 后重试。若恢复时因策略不符无法绑定，使用 `autodev resume --recover ID` 打开替代线程。

默认每次变更都要审批。`--approve-for-me` 仅用于 Codex。要提前授权本次 DSH 启动中的指定任务，在命令行列出主仓库的 Worker 任务 ID，并在需求中使用同一 ID。

```sh
autodev --agent deepseek --unattended-task issue4 --unattended-task issue5 \
  --unattended-preview '["go","test","./..."]' ./project
autodev resume --unattended-task issue4 SESSION_ID
```

授权覆盖这些任务的 Worker 与关联审查、捕获和集成。预览需另行指定完整参数，示例仅允许在这些任务刚集成的版本上执行 `preview start --source -- go test ./...`。预览在宿主机执行，可能运行项目代码。仅为可信项目指定命令，参数会提供给 Proxy，请勿包含密钥。

授权只匹配任务 ID 和运行记录，无法判断提示词是否符合工单意图。恢复时需重新指定授权。其他任务、跨仓库变更、清理、验收和交付记录仍需审批。详见[授权范围和审计记录](docs/BEHAVIOR.md#dsh-任务授权)。

## 演示

![AutoDev 真实开发演示](docs/assets/demo.gif)

在临时 Python 项目中，Proxy 协调两个独立 Worker 和两次只读审查，处理并发槽位占满后继续集成和测试。 [演示说明与复现步骤](docs/DEMO.md)

## 架构

下图展示默认的 Codex 路线。DSH 复用集成工作树、Runner、Git 和验收流程。

```mermaid
flowchart TD
    Human["开发者"] <-->|需求与反馈| Proxy["Proxy · 原生 Codex TUI"]
    Proxy <-->|CLI 与 JSON| CLI["AutoDev · Go CLI"]
    CLI -->|获取并保存线程 ID| App["短时运行的 Codex app-server"]
    CLI -->|创建与集成| Integration["Git 集成工作树"]
    CLI -->|按需启动| Runner["AutoDev Runner"]
    CLI -->|记录| State["XDG 本地状态与日志"]
    Runner -->|codex exec| Worker["Worker · 独立 Git 工作树"]
    Worker -->|按配置委派| Subagent["原生 Codex Sub Agent"]
    Runner -->|codex exec| Reviewer["Reviewer · 指定 Git 版本，只读"]
    Integration -->|源码或产物| Candidate["本地 CLI、Web 或桌面候选"]
    Runner -->|托管| Candidate
    Candidate -->|本地验收| Human
```

AutoDev 通过 `thread/start` 和 `thread/name/set` 获取并持久化 Proxy 线程 ID，再用 `codex resume` 打开原生 TUI。Worker 和 Reviewer 通过 `codex exec` 运行，线程 ID 来自 JSONL 事件。Worker 可按配置使用 Codex 原生子 Agent。Reviewer 对指定的基线与目标提交进行只读审查，并按 JSON Schema 返回报告。

### 开发与验收流程

```mermaid
flowchart TD
    Request["开发者在 Codex TUI 中提出需求"] --> Plan["Proxy 选择任务与基线"]
    Plan -->|简单、低风险| Direct["Proxy 在集成树直接修改"]
    Plan -->|委派| Work["Worker 在独立工作树实现并验证"]
    Work --> Review["Reviewer 审查指定提交"]
    Review -->|发现实际缺陷| Budget{"Proxy 判断该任务还能返工或补救？"}
    Budget -->|有| Fix["恢复 Worker 修复并验证"]
    Fix --> Work
    Budget -->|用尽| Takeover["Proxy 接管并修复原工作树"]
    Takeover --> Review
    Budget -->|暂无法修复| Pause["Proxy 暂停该任务并保留成果与证据"]
    Work -->|运行故障持续| Pause
    Review -->|运行故障持续| Pause
    Pause -->|继续无关工作| Plan
    Review -->|通过或基于证据完成处置| Integrate["Proxy 集成指定成果"]
    Integrate --> Verify["验证集成树并启动本地候选"]
    Direct --> Verify
    Verify --> Human{"开发者验收该版本"}
    Human -->|反馈修改| Plan
    Human -->|明确认可| Record["记录认可的范围和提交"]
    Record -->|另有明确交付授权| Deliver["Proxy 核对目标分支最新提交与已认可版本后按授权交付"]
```

集成工作树从目标项目的 HEAD 建立，原工作树里的未提交改动留在原处。Proxy 根据依赖关系安排并行工作，为下游任务选择适用的集成基线。通常恢复原 Worker 线程返工，再让原 Reviewer 审查修订后的准确提交。集成使用 Git cherry-pick，发生冲突时保留 Git 状态供处理。

Worker 返工上限按逻辑任务累计。非零常规轮次用完后，可用新方案自动补救一次。上限为 `0` 时关闭两种自动额度。原生 Proxy 退出后，维护者可在终端运行 `autodev session grant-remedy SESSION_ID --task NAME [--count N]`，默认授权一次，可重复授权。Proxy 可接管空闲的 Worker 工作树直接修复，接管不消耗 Worker 额度。此前独立审查未通过的任务须取得修复提交的独立复审通过结果。额度耗尽的任务可以暂停，无关任务仍可继续验证和集成。

## 常用命令

| 命令 | 用途 |
| --- | --- |
| `autodev [path]` | 在当前或指定 Git 项目启动会话。 |
| `autodev --agent codex\|deepseek [path]` | 新建会话并显式选择后端。 |
| `autodev --approve-for-me [path]` | 以 Codex 原生自动审批审查器启动。 |
| `autodev status [id]` | 查看会话列表或指定会话的详情。 |
| `autodev usage [SESSION_ID] [--json]` | 离线查看会话的可观测用量与统计覆盖缺口。 |
| `autodev resume [id]` | 恢复原 Proxy 线程。 |
| `autodev resume --recover [id]` | 原生线程无法恢复时，利用留存信息创建替代线程。 |
| `autodev stop [--cancel \| --abandon] [id]` | 暂停、取消或放弃开发会话，并保留成果。运行中的候选应用可单独停止。 |
| `autodev relocate ID PATH` | 重新关联已移动的 Git 仓库。 |
| `autodev clean [--apply] [id]` | 查看可清理的 Worker 工作树。添加 `--apply` 执行清理。 |
| `autodev forceclean [id]` | 直接删除空闲的 Worker 工作树，丢弃其中未提交、未跟踪及 ignored 内容，也可删除尚未集成的工作树。保留分支、提交和会话记录。 |
| `autodev config [--edit]` | 显示有效配置，或打开用户配置文件编辑。 |
| `autodev tools` | 查看供 Proxy 使用的命令。 |

## 配置与权限

内置默认值为 3 个并行 Worker、2 个并行 Reviewer、每个 Worker 0 个原生子 Agent（可显式配置启用）、每个任务 2 轮常规返工，默认允许视觉审查并采用临时桌面授权。配置依次由内置默认值、用户文件、项目根目录的 `.autodev.toml` 和 `AUTODEV_CONFIG_FILE` 指定的文件覆盖。项目和单次调用只能收紧用户级 Worker、Reviewer 并发上限。Linux 配置及数据使用 XDG 目录，默认路径为 `~/.config/autodev/config.toml` 和 `~/.local/share/autodev/sessions/`。 [配置示例](config.example.toml)

Codex 后端沿用 Codex 的登录状态、原生沙盒、审批和 Hook 信任。Proxy 可为 Worker 和 Reviewer 指定模型及思考强度，新任务在省略参数时使用 Codex 默认值，恢复时沿用对应的先前设置。Worker 因原生权限无法提交时，Proxy 可检查后通过原生审批提交明确列出的文件。

Proxy 使用目标项目自己的命令启动本地候选。桌面自动化遵循项目要求和开发者授权，并在同一系统用户下互斥。提供给 Codex 的截图可能发送给模型服务。开发者对具体范围和版本的认可以及正式 Git 交付授权分别记录，远程操作和正式发布需要明确授权。 [使用与实现](docs/BEHAVIOR.md)

## 验证与文档

已记录的真实 Codex 演练覆盖自主调度、并行工作、独立审查、同线程返工和会话恢复。临时项目还验证了 CLI、回环 Web 服务、Tk 窗口和针对合成窗口的视觉审查。实际项目的人工验收及系统重启后的恢复仍待验证。 [验证记录](docs/VERIFICATION.md)

在 AutoDev 源码目录执行以下检查。冒烟测试使用 Codex 测试替身以及真实 Git 和 Linux 进程。

```bash
go test ./...
go vet ./...
mkdir -p dist
CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags='-s -w' -o dist/autodev ./cmd/autodev
python3 tests/smoke.py ./dist/autodev
```

- [CI 工作流](.github/workflows/ci.yml)
- [技术说明与源码核对](docs/SOURCE_VERIFICATION.md)
- [更新记录](CHANGELOG.md)
