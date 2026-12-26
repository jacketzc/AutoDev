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

## 实测案例：青禾诊所预约挂号

两组都从仅含 [同一份提示词](docs/assets/qinghe/init.txt) 的提交 `21b8180` 开始，分别开发零第三方依赖的移动端预约网页。两版都跑通了同一条患者流程：预约最后一个名额，刷新后查看记录，确认时段已满，再取消预约并确认名额恢复。

| 从 Worker 启动到验证结束 | 10 个 Worker，Proxy 参与开发 | 1 个 Worker，1 个 Reviewer |
| --- | ---: | ---: |
| 耗时 | **9 分 47 秒** | 43 分 33 秒 |
| 总 Token（含缓存命中） | 4,317,196 | 13,248,430 |
| 未缓存输入 + 输出 | 239,747 | 328,497 |
| 独立审查 | 未安排 | 初审和复审共 7 分 44 秒 |

这次并行组少用 **33 分 46 秒**，总 Token 少 **67.4%**。两组使用的模型、Proxy 分工和测试范围不同，单 Worker 组还沿用了上一轮的 Proxy 对话。总 Token 差额的 83.5% 来自 Proxy。仅凭这两次运行，无法推算增加 Worker 数量能提速多少，也不能把 Token 降幅直接换算成费用降幅。

[查看两版首页与审查发现](#青禾诊所的两版首页) · [完整 HTML 报告](docs/assets/qinghe/Qinghe-AutoDev.html)（下载后在浏览器中打开）

## 快速开始

### 让 Agent 帮你安装和配置

在目标项目中打开一个能执行终端命令的 Agent，把下面整段提示词发给它。Agent 会检查环境并安装缺失的依赖，需要选择后端或登录时会与你交互。

```text
请在当前环境中交互式地帮我安装并配置 AutoDev，实际执行可以直接完成的步骤。

1. 阅读 https://github.com/jacketzc/AutoDev 的 README。已有 AutoDev 源码或安装时，优先参考对应版本的 README 和 config.example.toml。检查当前系统和架构、当前目录是否是目标项目、已有的 AutoDev 配置以及可用的命令。根据情况一起询问尚未确定的目标路径、后端（默认 Codex）和是否要调整 Worker / Reviewer 并发上限（默认 3 / 2）。沿用已有设置。Windows 11 x64 Preview 只提供 Codex，DeepSeek Harness 只在支持的 Linux x86-64 环境配置。

2. 自动从官方来源下载并安装缺失的 AutoDev、Git 和所选后端的依赖，优先安装到用户可写的位置。AutoDev 使用对应平台的官方发布包，有校验文件时先核对；从源码构建时再准备 Go。Codex 使用官方 Codex CLI。选 DeepSeek Harness 时，先检查或安装 Node.js 24 和 npm，再按 README 的 DeepSeek Harness 小节在用户目录的独立安装前缀中安装固定版本的 @deepseek-ai/dsh 和 @deepseek-harness-tui/dsh-tui。即使已有 dsh 命令，也要核对它的来源和版本，并检查 TUI 是否已安装。检查 Headless 所需的 Landlock ABI、libseccomp 和 /usr/bin/python3。需要系统权限时说明具体操作并请求授权，再继续执行。

3. 保留原生登录流程。需要登录时引导我在 codex login 或 dsh web 打开的原生流程中完成，再继续配置。凭据保存在原生凭据库中。根据 README 的配置优先级检查用户配置、项目的 .autodev.toml 和 AUTODEV_CONFIG_FILE。只修改此次需要的设置，并保留已有字段。DeepSeek 的启动器和 TUI 模块路径写入用户级 [agents.deepseek]，使用可持久访问的绝对路径，遵循 README 对临时目录和工作树的限制。

4. 检查已安装命令的版本，从目标目录运行 autodev config 检查有效配置，并按所选后端验证命令、登录状态和运行依赖。

5. 配置并验证完成后，询问我是否要把 AutoDev 加入当前 Agent 的用户级规则，供以后在这台机器上的新对话使用。能识别规则位置时，告诉我具体路径和准备写入的内容。我同意后，使用当前 Agent 支持的、会在新对话中加载的用户级规则位置。例如 Codex 使用 $CODEX_HOME/AGENTS.md，默认是 ~/.codex/AGENTS.md。保留原有规则，新增或更新一段简短的 AutoDev 说明。写明用途、已验证的启动方式和文档地址，把凭据留在原生凭据库里。如果无法确定或写入用户级规则位置，把建议内容发给我。

6. 如果当前终端支持交互，询问我是否现在启动 AutoDev。最后告诉我安装了什么、配置文件和已写入的用户级规则在哪、验证结果，以及在新终端可直接执行的启动命令。若有步骤受阻，说明具体原因并完成其余可执行的步骤。
```

### 在网页对话或项目指令中介绍 AutoDev

把下面的提示词放进任意聊天助手的项目指令，也可以直接作为新对话的第一条消息。即使对话无法访问本机，也可以帮你准备交给 AutoDev 的任务说明。

```text
我的本机可以使用 AutoDev。它是由 Codex 或 DeepSeek Harness 驱动的本地多 Agent 开发工具，能够在目标项目中协调实现、独立审查和测试。用法见 https://github.com/jacketzc/AutoDev 。

当我希望通过 AutoDev 实现需求、修复问题或完成多步开发时，帮我把讨论整理成可以直接粘贴到 AutoDev 会话里的任务说明。包含目标、相关背景、改动范围、约束、需要运行的测试和验收标准。只有缺失的信息会影响实施或验收时，再向我提问。

如果你无法访问我的本机终端，请把任务说明发给我，并提供启动方式。我可以在目标项目目录运行 autodev，或者运行 autodev "<项目路径>"，再把任务说明贴进会话。后续根据我提供的输出或测试结果继续协作。如果你能访问本机终端，先确认目标目录和 AutoDev 是否可用，并按我授权的范围执行。只报告已实际执行并验证的操作。
```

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

在源码目录运行 `scripts/package-linux-amd64.sh v0.3.0.1 --windows` 可构建 Linux 和 Windows amd64 归档。将版本参数替换为当前源码的 CLI 版本。 [打包脚本](scripts/package-linux-amd64.sh)

### 在目标项目中使用

```bash
cd /path/to/your/project
autodev
```

在所选 Agent 的原生终端中描述目标，也可以请 Proxy 读取已有的 Markdown 任务书。

> 为当前项目增加搜索功能，遵循项目开发规范。安排开发、审查和测试，然后启动候选版本供我验收。

在终端运行 `autodev resume` 会显示当前目录或关联 Git 仓库的会话。输入 `a` 后按回车，可在当前路径和全局会话列表之间来回切换。输入列表中的序号或完整会话 ID 恢复会话，输入 `q` 退出。`autodev resume --all` 直接打开全局列表。正常退出后，AutoDev 会显示 `autodev resume ID`，用它可以从任意目录直接恢复该会话。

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

#### DSH 无人值守开发

1. 在项目目录运行 `autodev --agent deepseek`。
2. 在 DSH TUI 输入 `/permission danger-full-access`。如果已经进入聊天界面，也可以用 Shift+Tab 从默认模式经计划模式切到「完全权限」。
3. 提交任务书，说明工作范围和验证要求。Proxy 可以自主拆分任务、创建 Worker 和独立 Reviewer、返工、捕获、集成和运行预览，无需预登记任务或逐次点击批准。

**完全权限只适用于可信环境。** Proxy 的原生 Shell 可以在工作区外读写，预览命令会在宿主机执行。恢复会话时 DSH 可能保留完全权限，使用 `/permission status` 检查。输入 `/permission workspace-write` 可恢复默认逐次审批。

Worker 和 Reviewer 保留各自的沙盒与返工限制。强制清理、记录验收或交付需切回逐次审批并获得明确授权。远程 Git 和发布仍需单独授权。`--approve-for-me` 仅用于 Codex。[权限与审计](docs/BEHAVIOR.md#dsh-权限与审计)

## SSH 委派（仅 Codex）

两端安装本阶段构建的 AutoDev，让非交互 SSH 环境能找到 `autodev`、Git 和 Codex。沿用系统 SSH Host、主机密钥校验和原生审批。只使用已授权的主机和可信仓库。接收默认关闭。仅在受托用户的配置目录（与 `config.toml` 同级）创建 `receiver.json`。Linux 默认为 `~/.config/autodev/`，Windows 为 `%APPDATA%\autodev\`。例如 Windows 上允许搜索 D 盘的项目目录：

```json
{"Enabled":true,"Roots":["D:/src"]}
```

Linux 上也可以只允许一个明确的映射：

```json
{"Enabled":true,"Projects":{"github.com/jacketzc/AutoDev":"/home/dev/src/AutoDev"}}
```

`Roots` 只搜索直接子目录中的普通 Git 检出。重复匹配须用 `Projects` 指定唯一检出。两端的主仓库都须有相同的网络 origin 身份（主机、可选端口和区分大小写的路径，去掉用户信息和末尾的 `.git`）。无需修改项目配置，不会自动克隆、推送或同步全部引用。

在主控用户终端登记已有 SSH 别名。以 `win-dev` 为例：

```sh
autodev remote add win-dev
autodev remote list
autodev remote check win-dev
autodev --agent codex .
```

向主 Proxy 一次提出“请在本机和 win-dev 上验证当前提交，汇总同一候选的结果”。主 Proxy 可用以下命令。手动复验时在主控会话环境中执行，或用 `AUTODEV_SESSION` 指定主控会话 ID。示例使用 POSIX Shell，PowerShell 可用 `$base = git rev-parse HEAD` 取得提交。每项新需求使用受托机上唯一的 ID。

```sh
base=$(git rev-parse HEAD)
autodev remote submit win-dev check-42 "$base" "只读检查当前提交并报告平台和测试结果"
autodev remote status check-42
autodev remote result check-42
autodev remote reply check-42 followup-1 "在同一提交上补充检查 Git 版本"
autodev remote stop check-42 pause
```

- 协议 v1 通过 `ssh -T -- HOST autodev _receive` 的标准输入输出传 JSON。check 探测版本、平台、Git 与 Codex 可执行性、CPU 数和并发上限。登录、模型额度及沙盒权限以实际执行为准。默认文本模式要求受托仓库已有指定提交。
- 主控会话下的 `delegations/ID/state.json` 保存任务、待处理操作和最近回执。受托机在用户数据目录的 `received/` 保存去重记录，执行证据在受托会话的 `runs/RUN/`。同一 ID 重试须保持内容一致。失去启动回执时先查原 ID，只有确认缺失后显式重试原提交才会再次发起。每次新回复也需独立的回复 ID。
- 查看 `connection`、`pending` 和 `last.Status`。离线时 `last` 是缓存。只有在线、无待处理操作、执行完成且远端工作树干净并停在指定提交时，`same_candidate` 才为真。还须核对本机候选、`last.Message` 和实际验证证据。受托 Proxy 无权再委派、追加额度、验收或交付。若原生权限不足，保留现场并检查 `last.Issue` 和受托机对应运行日志。
- 普通退出不停止任务。`remote stop ID` 默认暂停，确认停止后用新回复恢复原线程。`cancel`、`abandon` 终止本项委派并保留现场。主控 `autodev stop [--cancel|--abandon] SESSION_ID` 也转发意图。失联后用 `remote status ID` 重连，优先补发停止，直到 pending 清空且 Stopped 为真。已经结束的回合可保留 finished 状态。完成后可在会话外运行 `autodev remote remove win-dev`，移除登记不删除既有任务。

### 并行开发和统一验证（M2）

两端使用同一版本。在主控指定共享接口的唯一负责人、两端范围和验收命令。可直接告诉主 Proxy “本机负责共享接口和 Linux 实现，win-dev 只改 Windows 适配层。并行开发、独立审查、回收后，在两端对最终提交执行 unit，报告差异和未通过项”。每个平台优先复用一个委派。普通文本委派保留 M1 行为，跨仓库传输需显式选择模式。

受托用户可以在自己的 `receiver.json` 中按仓库授权固定验证命令。例如：

```json
{
  "Enabled": true,
  "Projects": {"github.com/jacketzc/AutoDev": "D:/src/AutoDev"},
  "Checks": {"github.com/jacketzc/AutoDev": {"unit": ["go", "test", "./..."]}}
}
```

仅对可信来源启用。命令在受托用户权限下执行，测试可能执行候选代码。主控只能选名称，不能传入命令参数。指定 `--check unit` 时直接用 Runner，未知名称会被拒绝。省略 `--check` 的复杂验证使用 Headless Proxy。

以下为主控集成工作树中的分步示例。每次选择新的委派 ID，将附件换成已授权的普通文件。示例假设本机独立任务也已启动，且受托端提出了问题。

```sh
base=$(git rev-parse HEAD)
autodev remote submit win-dev win42 "$base" "只改 Windows 适配层，保持接口不变，审查并测试" --mode develop --attach docs/BEHAVIOR.md
autodev agent wait --any --timeout 5m "$local_worker" remote:win42
autodev remote result win42
autodev remote reply win42 answer1 "保持原有退出码"
autodev agent wait remote:win42
autodev remote collect win42
# 本机成果按原流程审查并集成，再合入受托成果
autodev git integrate --remote win42
D=$(git rev-parse HEAD)
autodev remote reply win42 verify1 "验证集成候选" --mode verify --base "$D" --check unit
local_run=$(autodev git verify -- go test ./... | python3 -c 'import json,sys;print(json.load(sys.stdin)["id"])')
autodev agent wait "$local_run" remote:win42
autodev remote confirm win42 "$local_run"
```

- `--attach` 可重复，输入为当前目录下的相对路径。只选非敏感文件，拒绝链接、越界路径和同名附件。最多 64 个，总计 32 MiB。受托端校验长度和 SHA-256 后写入新会话的 `materials/`，不写入项目。模式、检查名、附件名、大小和内容摘要参与去重。
- 控制 JSON 上限仍为 1 MiB，二进制内容按长度紧随其后。已有提交跳过 Bundle，缺失时从确认的共同祖先增量传输，单包上限 256 MiB。接收端先核对授权和 origin，再验证 Bundle、唯一任务引用、目标及祖先关系。缺共同历史、遇到 LFS 指针或子模块时停止并报告。原分支和原工作树保持不动。
- `Status=finished` 表示回合结束。检查 `Outcome` 的 `question`、`blocked`、`failed`、`turn` 或 `done`。恢复时用 `autodev status SESSION_ID` 查看 `remote_attention` 和委派列表，随后查询原 ID。超时不取消任务。用新回复 ID 补充信息，单独传 `--base COMMIT` 可提供开发参考版本。
- Develop 使用同名 Worker 任务。回收核对基线、Commit、Tree 和独立审查，保留失败证据。冲突时检查 Git 现场，回到原 HEAD 可用 `--retry`。解决后用 `agent start reviewer --base 先前集成提交 --head HEAD` 补审，再用 `git integrate --remote win42 --resolved HEAD --review 审查运行ID`。差异改变也须补审。
- Verify 允许 Git 忽略的构建产物，其余输出请写到树外。修改源码、索引、HEAD 或留下未跟踪文件都会使核验失败。仅在已有 Develop 授权时，才可用新回复 ID 和 `--mode develop --base "$D"` 追加修复。沿用原任务、线程和返工额度，保留旧分支。纯验证委派不能升级。
- `same_candidate` 仍对照初始基线。确认最终候选用 `remote confirm`，它核对当前本机 HEAD、两端执行结果、Commit 和 Tree。检查实际测试范围与日志。主控会话的 `delegations/ID/product-*.json` 和 `verified-*.json` 分别保存回收和验证证据。验证通过不代表已获交付授权。

**真机复验**　在两台已授权的 Linux 和 Windows 机器上分别配置接收与对方的 SSH 别名。使用两边已有的测试提交，按上例提交一个持续约一分钟的只读任务。确认收到启动回执后退出主控并断开测试连接，重连后查原 ID，核对 Session、Run 和 Thread，重复同一提交应保留原 Run。回复应产生新 Run 并沿用 Thread。另起长任务，在断网时取消，重连查到 stopped 后核对受托会话状态及子进程退出。交换两机角色重复。若 Windows 断线中止 Runner，保留该 Run 的日志与进程证据。普通委派无需常驻服务。

### 主控收尾和受管桌面验证（M3）

在主控用 `autodev status SESSION_ID` 离线查看 `report`。加 `--refresh` 并行对账。每项委派列出节点、连接、最近回执、待答问题、待确认操作和证据缺口。恢复时优先处理待停止操作。查询和恢复都不会自动重新提交开发或回复。已确认的暂停成果可继续回收、集成、核验。若原回复始终没有回执，先检查目标机，再显式重试原 ID、原内容。用 `autodev usage SESSION_ID --json` 看各节点最后可见的累计用量，缺失值为 null。仅受托用户在 receiver.json 启用 `"CleanWorkers":true` 后，主控才能清理已在两端集成的空闲 Worker 树。保留会话、分支、集成树和 Verify 证据。

需要真实桌面时，在受托用户的 receiver.json 增加 `DesktopChecks`，只登记已审核、非干扰式的功能检查。命令首项必须为绝对路径。例如在 Windows 目标机合并以下配置，按本机调整路径。

```json
{
  "Enabled": true,
  "Projects": {"github.com/jacketzc/AutoDev":"D:/src/AutoDev"},
  "DesktopChecks": {"github.com/jacketzc/AutoDev":{"ui":["C:/Python312/python.exe","-I","D:/src/AutoDev/tests/desktop-functional.py"]}}
}
```

1. 已登录的目标用户在本机图形终端运行 `autodev serve --desktop`。启动、登录 SSH 和允许开发都不会授权桌面操作。
2. 在主控集成树执行以下命令。将 `ui42` 换成新 ID。通知用户在目标机接收终端输入 `grant ui42 PROXY_RUN COMMIT ui`，其中 PROXY_RUN 和 COMMIT 取活动回执的 Run 和 Base。受托 Proxy 只可观察检查结果。确认授权后再执行第三条命令。

```sh
autodev remote submit win-dev ui42 "$(git rev-parse HEAD)" "调用 desktop wait ui，报告功能证据和缺口" --mode verify
autodev remote status ui42
autodev remote desktop ui42 ui request1
autodev agent wait remote:ui42
autodev remote confirm ui42 "$local_run"
```

3. 目标终端输入 `revoke` 撤权，`quit` 退出。`temporary` 一次有效，重发相同请求 ID 不会再次启动。`session` 限本次 Proxy 进程、候选和检查范围。桌面不可用、失联或授权不足时查看 PENDING 原因，先继续无关工作。禁止抢焦点或解锁。视觉样式由用户验收。

恢复使用 `autodev resume SESSION_ID`。先 `autodev clean SESSION_ID` 预览，确认后才用 `autodev clean --apply SESSION_ID`。回退时先 `autodev stop SESSION_ID` 并核实所有节点已停止，再退出接收端、恢复旧 PATH 和用户策略。[两端命令、证据边界及真机验收](docs/M3.md)

## 演示

### 青禾诊所的两版首页

| 并行组完成版 | 单 Worker 组首版 | 单 Worker 组完成版 |
| --- | --- | --- |
| ![并行组首页](docs/assets/qinghe/parallel.png) | ![首版主图被裁切](docs/assets/qinghe/single-first.png) | ![返工后插画完整，两个门诊入口同屏可见](docs/assets/qinghe/single-final.png) |

截图来自宽 390 CSS 像素的无头 Edge。两版均在本机通过局域网地址访问，未用实体手机验证。

并行组通过了 5 项 Node.js 测试和浏览器全流程验证。单 Worker 组的独立审查发现了跨标签页争抢最后一个名额和取消后状态同步的问题。修复后通过了 5 项 Edge 测试，复审仍提示一处限制：写入完成前切到「我的预约」，列表可能暂时显示旧状态，重新进入即可更新。

### 命令行协作演示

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
| `autodev status [--refresh] [id]` | 查看会话列表或指定会话的详情。 |
| `autodev usage [SESSION_ID] [--json]` | 离线查看会话的可观测用量与统计覆盖缺口。 |
| `autodev resume [--all] [id]` | 从当前目录或全局列表恢复原 Proxy 线程。 |
| `autodev resume --recover [--all] [id]` | 原生线程无法恢复时，利用留存信息创建替代线程。 |
| `autodev stop [--cancel \| --abandon] [id]` | 暂停、取消或放弃开发会话，并保留成果。运行中的候选应用可单独停止。 |
| `autodev relocate ID PATH` | 重新关联已移动的 Git 仓库。 |
| `autodev clean [--apply] [id]` | 查看可清理的 Worker 工作树。添加 `--apply` 执行清理。 |
| `autodev forceclean [id]` | 直接删除空闲的 Worker 工作树，丢弃其中未提交、未跟踪及 ignored 内容，也可删除尚未集成的工作树。保留分支、提交和会话记录。 |
| `autodev config [--edit]` | 显示有效配置，或打开用户配置文件编辑。 |
| `autodev tools` | 查看供 Proxy 使用的命令。 |

## 配置与权限

内置默认值为 3 个并行 Worker、2 个并行 Reviewer、每个 Worker 0 个原生子 Agent（可显式配置启用）、每个任务 2 轮常规返工，默认允许视觉审查并采用临时桌面授权。配置依次由内置默认值、用户文件、项目根目录的 `.autodev.toml` 和 `AUTODEV_CONFIG_FILE` 指定的文件覆盖。项目和单次调用只能收紧用户级 Worker、Reviewer 并发上限。Linux 配置及数据使用 XDG 目录，默认路径为 `~/.config/autodev/config.toml` 和 `~/.local/share/autodev/sessions/`。 [配置示例](config.example.toml)

Codex 后端沿用 Codex 的登录状态、原生沙盒、审批和 Hook 信任。Proxy 根据实现难度为 Worker 选择模型和思考强度，并根据实际改动和回归风险为 Reviewer 单独选择。你指定的模型或强度优先，未指定的部分由 Proxy 判断。恢复时沿用仍合适的设置，返工和复审时重新评估。Worker 因原生权限无法提交时，Proxy 可检查后通过原生审批提交明确列出的文件。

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
