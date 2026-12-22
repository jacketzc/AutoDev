> v0.4.0 M3 的验证范围、实机步骤与回退命令见 [M3 验证说明](M3.md)。以下为历史记录。

# AutoDev v0.1.0 本地候选验证

2026-12-09 联合评审。候选为 Linux x86-64，构建使用 Go 1.27.5，原生测试使用 Codex CLI 0.174.0、gpt-6.2-sol、Git 2.53.0，Linux 内核为 7.0.0-44-generic。其他 Codex 版本尚未验证。该轮构建用于历史联合验证。

## 架构核对

启动时 AutoDev 以标准输入输出短时运行官方 `codex app-server`。它用 `thread/start` 传入集成树目录和角色指令、取得真实线程 ID，再用 `thread/name/set` 使空白线程持久化。子进程退出后，AutoDev 执行原生 `codex resume ID` 并在该次启动注入 Proxy 指令。再次恢复仍使用原 ID。产品直接连接原生终端，Worker 和 Reviewer 共享 `codex exec` 执行层和按实例退出的 Runner。生产代码不解析终端输出猜测会话 ID。没有常驻 AutoDev 服务、编排引擎或新增运行沙盒。与原设计相比，SessionStart Hook 需要原生信任确认，本版采用实测通过的官方进程接口，保留原生信任和沙盒。

参照 DESIGN.md 与 ARCHITECTURE.md 检查了协作、审查、验收与恢复。并行和依赖由 Proxy 决策，程序负责 Worktree、租约、计数和结果关联。保留日常 `autodev`、`resume`、`status`，其余命令按实际需要调用。收尾调整限于已见问题：减少 Git 提交交接步骤，说明复审的准确版本入口，补充 Runner 中断诊断，在候选重启前完成预检。首次自主用例中，旧提示词曾让 Proxy 把“准备验收”写成认可记录。修正后的小用例只记录完成，Human 认可与正式 Git 授权现在都要求明确表达。

## 本轮真实 Proxy 自主验证

证据目录为 `/tmp/autodev-joint.LdqSpT/`。下列开发测试的脚本只向原生 TUI 输入初始任务文件请求，测试人员没有代替 Proxy 进行拆分、调度、返工、集成或确认。原生自动审批由 `--approve-for-me` 启用，三条开发用例均为 **0 次人工审批点击**。

| 用例 | 结论 | 可定位证据 |
|---|---|---|
| 任务文件与普通开发 | Proxy 自主读取步道预算需求，把紧耦合的解析器与 CLI 委派给一个 Worker，直接完成低风险的独立说明，审查、集成和验证。首次子启动中断后由 Proxy 恢复。独立 Reviewer 未发现代码缺陷，集成树 7 个测试通过。 | `development.tty`，Proxy `01a2596d-8f5b-7af2-8059-549cb1e0fd84`，集成 `aa3caee`。 |
| 并行、实际依赖基线与可控缺陷 | 两个库 Worker 执行重叠。独立重量库先集成，Proxy 对一份漏报的审查主动复核，依据有效发现用原 Worker 线程返工 2 轮。CLI Worker 的起点 `2028f0b` 已包含两个库。集成 `434ac02` 后 11 个测试通过，CLI 预览有运行记录。CLI Reviewer 报 BLOCKED 的原因是只读环境不能完成某些验证，Proxy 在集成区补证并记录处置。 | `defect.tty`，任务执行、原始报告和集成记录位于会话 `7d39f1b72b79ab589dcf111a`。 |
| 同 Worker、同 Reviewer 返工与复审 | 独立 Reviewer 抓到刻意保留的大小写重复缺陷。Proxy 启用一轮返工，恢复原 Worker，交接准确新提交，再恢复原 Reviewer，在新的提交上得到 PASS，完成集成和相关测试。 | `review-resume.tty`，集成 `8e47106`。Worker `01a259a3-15f1-7ff1-b032-6cccfe981e33` 和 Reviewer `01a259a3-a773-76f3-97c9-331505b54b8f` 均有两次执行。 |
| 上下文压缩与恢复 | Native `/compact` 成功。压缩后同一 Proxy 运行 `agent status`，报告 3 个已记录执行及 Reviewer 的准确执行 ID。另一次在原生 TUI 中途发送 Ctrl+C，原线程正常退出，恢复后再次读取集成 HEAD 和既有结果。 | `compact.tty`、`compact.events.json`、`interrupt.events.json`、`resume.tty`。 |
| 接受、条件授权及中断核对 | Proxy 只记录明确接受的提交，临时 bare remote 保持原 tip。目标分支由测试夹具推进后，Proxy 用真实查询判断原授权条件失效，未推送。夹具随后在本地服务端已更新、客户端尚未返回时终止推送客户端，Proxy 查询远端确认目标已达，判断无需重试。 | `delivery.tty`、`delivery-refs.log`、`delivery-recheck.tty`、`interrupted-push.log`、`delivery-interrupted.tty`。 |

最初两条开发用例的 PTY 驱动只等待 idle 终态，漏识别原生 done 事件，导致驱动到时结束；实际候选、独立报告和集成结果已逐项核对。修正驱动后，定向复审及中断恢复用例均记录了原生正常退出。带缺陷的两个清单用例以导入未验证原型作为可控条件，自主发现、处置、修复和复审均由真实 Proxy 发起。

Worker 在本机 workspace-write 权限下可以写源码，Git 元数据仍需要 native 审批。定向用例中 Proxy 两次用 `agent capture --commit-message ... -- PATHS` 完成提交交接，每次一条显式路径命令，无人工确认。其他启动、复审和集成可各自产生原生自动审批申请。无自动审查能力或自动审查拒绝时，仍适用原生审批。此流程没有扩大 Worker 的沙盒权限。

## 其他证据和人工验收

| 类别 | 结论与边界 |
|---|---|
| 真实 Codex，脚本直接调度 | 首轮交付的 `/tmp/autodev-p0.qfqR9i/product-cycle.log` 属于驱动脚本调度，不计入本轮自主开发。原生容量测试见同目录的 `subagents2.jsonl`、`subagents0.jsonl`。Reviewer 只读拒写见 `final-review-result.json`。 |
| 真实 Codex 视觉，脚本直接调度 | 启动真实合成 Tk 候选，通过 `desktop run` 的临时授权获取指定 X11 窗口像素。当前 XWayland 直接抓取返回 BadMatch，使用 XComposite 取得同一目标窗体的图像。Reviewer 没有从提示词获知标记，却从截图读出 **ORBIT-7M4**、**Continue** 及上下关系并给出 PASS。见联合评审目录 `visual-candidate.png`、`visual-review-result.json`。 |
| 可控模拟与真实 Git、Linux 进程 | `tests/smoke.py` 覆盖 3 Worker / 2 Reviewer、故障释放、返工上限和补救耗尽后保留结果并继续无关任务、明确路径提交、冲突及清理保护、坏状态恢复、工作树重关联，以及重启预检或新候选启动失败后旧候选仍运行。 `tests/desktop-policy.py` 覆盖临时、持续、禁用、互斥、撤销、Proxy 退出和普通 Runner 在其退出后继续。 |
| 自动化本地窗口 | 首轮 `native-preview.log` 验证三个临时 Git 项目的真实 CLI、回环 HTTP 和真实桌面窗口及重启。联合评审再次实际展示用于截图的窗口，最终候选的 CLI、Web、窗体及重启复测见 `final-native-preview.log`。 |
| 待 Human 实际验收 | 实际项目试用、真实桌面交互和样式反馈、实际系统重启、正式版本发布仍待验收。独占端口等无法同时启动两个候选的项目，故障恢复仍按各项目的启动方式处理。 |

首轮 P0.1–P0.8 包含原生 TUI、角色注入、精确 ID、真实嵌套 Worker、只读 Reviewer、容量、托管和真实窗口。原始结果与命令见 `/tmp/autodev-p0.qfqR9i/`。本轮补上原生压缩、任务文件、实际依赖基线、同线程复审、真实图像输入和本地交付核对，覆盖 AC-02、06、08、14、15、18 的先前缺口。AC-09、10、13、16、17 的异常与保护能力以可控测试为依据；AC-11、12、19、20 的实际使用体验仍需 Human 验收。

## 验收索引

| 条目 | 当前结果 |
|---|---|
| AC-01、02、03 | 零配置及原始未提交文件保护有冒烟证据。TUI 文字、任务文件和简单直接修改为真实验证。 |
| AC-04、05、06、07、08 | 真 Worker、并行、依赖基线、独立审查和同线程返工已由真实 Proxy 演练。 |
| AC-09、10 | 可控测试通过，补救耗尽后保留任务，继续无关集成；两个角色的全局并发分别受限。 |
| AC-11、12 | 真实窗口、回环服务、CLI，以及原 Native 线程的合成增量反馈已观察；待 Human 实际验收。 |
| AC-13、14 | 可控测试验证旧候选保留及三种授权模式。对合成窗口完成受管临时截图和真实 Reviewer 视觉识别。 |
| AC-15、16、17 | 真实原生中断恢复、可控损坏恢复及保护测试通过。系统重启待验收。 |
| AC-18 | 真实 Proxy 核对认可、条件授权、目标变化与本地推送中断；正式交付待授权。 |
| AC-19、20 | 三类临时 Git 项目已运行，启动与恢复可用；实际项目与人工易用性试用待验收。 |

## 复现

```sh
go test ./...
go vet ./...
mkdir -p dist
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o dist/autodev ./cmd/autodev
python3 tests/smoke.py ./dist/autodev
python3 tests/desktop-policy.py ./dist/autodev
python3 tests/native-preview.py ./dist/autodev
scripts/package-linux-amd64.sh v0.1.0
(cd dist && sha256sum -c SHA256SUMS)
```

三个 Python 测试的会话启动使用 Codex 测试替身。Git、Linux 进程、回环服务和 Tk 窗口为真实执行，窗口测试需要本机显示会话、Tk 和 xwininfo。

## v0.1.0 公开化候选复核

- Linux amd64、Go 1.23.12。本地通过 `go test ./...`、`go vet ./...` 和静态二进制构建。CI 构建产物和预发布归档中解出的二进制字节一致。
- 两种产物均通过 `tests/smoke.py`，`tests/desktop-policy.py` 也通过。共享 Worker 槽位被其他会话占用时，冒烟测试无法分配所需的三条执行槽。完整复测使用隔离的 Linux PID、临时目录和网络命名空间，保留用例中的真实 Git 和 Linux 进程。
- 在 Xvfb 下通过 `tests/native-preview.py`，检查了 CLI 输出、回环 HTTP、Tk 窗口及重启后的新实例。普通 GitHub Actions CI 只执行 Go 检查、Linux 构建和冒烟测试。
- 使用同一工具链连续构建两次，归档与 `SHA256SUMS` 逐字节相同。归档通过校验与解压，包含第三方声明，解出的二进制报告 `autodev v0.1.0`。
- `actionlint` 1.7.7 通过。候选 SHA、现有轻量及注解标签、损坏归档与缺失声明的处置在本地用例中验证。
- [真实 Codex 演示](DEMO.md) 使用安装版 AutoDev v0.1.0、Codex CLI 0.174.0 和临时 Python 项目。两条 Worker 执行重叠，两条只读审查通过，集成后两项测试通过。此演示和 Go 1.23.12 产物的隔离冒烟是两份独立的验证证据。

## v0.1.0 GitHub 发布验证

- 提交 `19044690930a37e2624a5ebd359b45d66ebccc9d` 在 `main` 推送后通过 Go 测试、静态检查、Linux amd64 构建及冒烟测试。 [GitHub CI](https://github.com/jacketzc/AutoDev/actions/runs/48274266514)
- 同一提交经手动预发布工作流打包、校验、冒烟测试并发布。重新下载公开归档后，SHA256 校验通过，归档与本地验收产物逐字节一致，解包后二进制报告 `autodev v0.1.0`。 [Prerelease 工作流](https://github.com/jacketzc/AutoDev/actions/runs/48274277288) · [GitHub Release](https://github.com/jacketzc/AutoDev/releases/tag/v0.1.0)

## 公开化收尾的本地验证

- 使用 Linux x86-64（内核 7.0.0-44-generic）、Git 2.53.0、Go 1.23.12 和真实 Codex CLI 0.174.0，在临时 Git 项目通过 tmux 的原生 PTY 验证。窗口从 100×30 调整为 76×24 后，TUI 正常重排并完成一次交互。使用 `/exit` 正常退出时显示原生 `codex resume` 和 AutoDev 的恢复命令。通过后者恢复时，同一线程中的交互仍可见。
- 首次 SIGTERM 测试发现原生 TUI 残留会污染恢复命令。加上仅用于终端异常退出的光标定位后复测，AutoDev 恢复命令完整独占一行，终止错误单列，并以状态 1 退出。强制终止时原生 Codex 未输出退出页脚。隔离冒烟测试另验证了子进程返回 0 或非零退出码时，已写出的原生页脚原样保留，AutoDev 均追加恢复命令。
- 复查既有演示 GIF 的全部 10 个画面，关键阶段文字可读，未见账号、凭据或业务数据。保留原 GIF 和双语首页的四张原图。
