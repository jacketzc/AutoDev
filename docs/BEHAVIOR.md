# 使用与实现

## 委派时选择模型与思考强度

Proxy 为每次新委派分别选择 `--model` 和 `--effort`。用户指定的每一项都优先，未指定的部分由 Proxy 判断。Worker 看实现难度，Reviewer 看实际差异、潜在故障和验证缺口。简单低风险任务适合快速模型和低强度，常规开发与实质性审查通常用中等强度。并发、数据迁移、反复修复失败等情况适合更强的模型和更高强度。改动很小也可能需要高强度审查。

Codex Proxy 委派前可用 `agent models` 查询当前 Codex 的 `model/list`，获取可见模型、用途和支持的强度。查询不会创建新线程。DSH Proxy 根据配置的模型路由选择，支持的强度为 `off`、`low`、`high` 和 `max`。

Proxy 的 `agent start` 若漏传任一项，会在分配工作树和并发名额前返回提示。用户明确要求默认值或查询后仍无法确认可用选项时，可加 `--backend-defaults` 让省略项采用后端默认值。手动调用 Codex 的 `agent start` 仍可直接省略参数。`agent resume` 按项继承上次设置，返工和复审时可显式调整。用 `agent status RUN` 查看该次请求的 `Model` 和 `Effort`。

## Codex 与 Git

AutoDev 通过短时运行的官方 app-server 标准输入输出接口获取 `thread/start` 返回的准确 ID，并用 `thread/name/set` 使空白会话可持久化。随后关闭 app-server 客户端进程，以原生 `codex resume` 打开指定 ID，并在该次启动注入角色指令。每次恢复重新提供角色指令。目录发现、模型、已有登录及信任仍由 Codex 处理。配置原生 Hook 仍需遵守原生信任流程。

Worker 和 Reviewer 共享 `codex exec` 执行层。Worker 使用目标 Worktree 和 workspace-write。Reviewer 使用只读策略、禁用权限提升及原生子 Agent，审查实际的干净 Git 版本。项目测试若需要写文件，由 Worker 或 Proxy 在适用权限下执行，Reviewer 核查证据并如实说明缺失。允许视觉审查时可显式提供目标窗口图片，Codex 图像输入可能将图片发送给模型服务。结构化报告与 Proxy 的处置说明分开保存。

各个 Worker 有独立 Worktree，创建时绑定实际 Commit。Worker 完成但原生沙盒禁止写入 Git 元数据时，Proxy 可在检查文件后对一次 `agent capture RUN --commit-message MESSAGE -- PATHS` 申请原生权限。该命令只提交指定路径并记录准确版本，裸 `agent capture RUN` 仍可登记已完成的提交。复审修订版时，`agent resume REVIEWER_RUN --for CORRECTED_WORKER_RUN --prompt TEXT` 在原独立线程中检查新的精确目标。默认从最新集成 HEAD 开始，也可指定适用基线。集成选择记录的精确版本，按基线范围执行 Git cherry-pick。冲突保留原生状态，可在确认解决并重验后使用 `git integrate ... --resolved HEAD` 登记结果。若回到原 HEAD，显式 `--retry` 可重试先前的同一集成。集成记录仅反映本地成果。认可与正式交付权限用不同记录，目标变化与中断恢复由 Proxy 核对实际 Git 状态后决定。

Worker 用 `--fix` 启动常规返工，用 `--remedy REASON` 启动补救。常规额度非零且用完时可自动补救一次，之后使用维护者为该会话及任务授权的次数。原生 Proxy 退出后，维护者在终端运行 `autodev session grant-remedy SESSION_ID --task NAME [--count N]`，可重复追加授权。Runner 在原生进程启动后先保存启动凭据，再向进程传入 Worker 请求。未完成这次交接的轮次保留运行证据并释放额度。执行中断后可按原请求继续最近一次未完成的 Worker 运行。旧执行可依据保留的请求恢复，更早的记录使用原任务指示。可用 `autodev status SESSION_ID` 查看各任务的 `remedy_allowances`，其中 `Granted`、`Used`、`Remaining` 分别为人工授权、已消耗和剩余次数。已结束的初始任务若只有未提交草稿，可按原任务指示继续。变更指示或修复已提交成果须计入新的 Worker 轮次。

Proxy 使用 `session round --task NAME` 接管空闲的 Worker 工作树。接管期间同一工作树暂停启动 Worker、Reviewer、集成和清理。若放弃接管，可用 `session round --task NAME --cancel` 释放工作树，已有改动仍保留。Proxy 用原生 Git 提交修复，再用 `agent capture WORKER_RUN --proxy-repair` 登记准确提交。该命令返回新的成果 ID，可用于 `agent resume REVIEWER_RUN --for ID` 或发起新的独立复审。已有运行、提交、审查与授权历史保留。此前独立审查失败的任务在集成修复版时需要提供修复提交的有效通过审查。

## 会话级多仓库

AutoDev 支持从普通非 Git 目录启动。Proxy 可按需关联一个或多个 Git 仓库。无初始仓库的会话没有 `primary`，受管 Git 开发需要关联具有有效提交的仓库。

`repo add PATH` 按 Git 共享元数据识别仓库，各仓库有独立集成工作树。同一仓库重复关联会复用已记录的基线和工作树。关联仅在本会话中有效。用 `repo list` 查找仓库 ID，`primary` 指初始仓库。

只有初始仓库的会话可省略 `--repo`。无初始仓库或多仓库的会话中，新建 Worker、独立审查、启动候选和带 `--commit` 的记录，若无法从已有 Task 或 Run 确定归属，就必须指定 `--repo ID_OR_PATH`。返工、复审、捕获、集成及候选重启沿用任务或运行的归属。无版本的会话级记录可省略仓库。Codex 用量仍按核实了工作树归属的原生线程汇总。

## DeepSeek Harness

`--agent deepseek` 选择固定版本的 DSH TUI，通过小型 Cordis 插件绑定原生 Agent、Session、集成目录和本次启动。变更类受管工具默认先走原生审批，再用一次性调用凭据进入相同的 AutoDev 操作。切换到其他原生角色或失效的绑定不能发起受管调用。已经接纳的独立 Runner 继续使用 AutoDev 的槽位、日志和停止机制。

### DSH 权限与审计

默认 `workspace-write` 对受管变更逐次询问。用户在 TUI 选择 `/permission danger-full-access` 后，Proxy 根据任务书自行选择任务 ID、启动和恢复 Worker 与 Reviewer、捕获结果、集成并执行宿主机预览。完全权限也允许 Proxy 的原生 Shell 在工作区外读写。仅在信任项目及运行环境时使用。

AutoDev 在绑定和调用时读取原生会话。仅当有效预设与沙盒均为 `danger-full-access` 且审批策略为 `never` 时才免去 AutoDev 的例行询问。单独设置 `never` 会导致 DSH 拒绝询问，因此不匹配的组合会报错。其他原生策略的询问、拒绝或取消仍然生效。若会话无法绑定，可用 `autodev resume --recover ID` 打开替代线程。

恢复时以 DSH 当前预设为准。用 `/permission status` 查看，用 `/permission workspace-write` 恢复逐次审批。审批与执行之间权限发生变化时需重试。已启动的 Runner 继续运行。强制清理、记录验收或交付仍需显式授权并切回逐次审批。完全权限不授予远程 Git 或发布权限。

每次受管操作保留原生身份、工作树、启动标识和一次性凭据校验。无人值守变更在分派前向会话 `notes/` 写入 `unattended_admission`，包含启动标识、权限预设、操作和参数摘要。接纳记录不代表操作成功，请查看运行日志和 Git 结果。

### DSH 执行与恢复

Worker 和 Reviewer 通过官方 `dsh headless` 运行，分别使用原生 workspace-write 和 read-only，在模型连接之外限制 Shell。Worker 使用自己的工作树与私有临时目录。Reviewer 的工具禁止网络连接，审查使用准确的 Base/Head 和既有 JSON Schema。退出码、原生 Session 与完整终止事件共同决定是否完成。可在同一个 Reviewer Session 内自动补救一次格式错误，独立保存日志，不占逻辑缺陷返工次数。

只有用户级 `config.toml` 接受 `[agents.codex]` 和 `[agents.deepseek]` 的程序设置。`default_agent` 沿用原配置层级，新建时还可用 `--agent` 覆盖。恢复使用记录的后端，旧 Codex 会话兼容读取。Codex Worker 的原生子 Agent 默认关闭，可显式设置 `max_subagents_per_worker` 启用。

`agent status` 显示活跃运行及每个任务、角色最近一次结束的摘要。若最近一次无法恢复，`ResumeRun` 提供此前最近可恢复的运行 ID。可在 `autodev status SESSION_ID` 的 `executions` 查找更早的 ID，并用 `agent status RUN` 或 `agent result RUN` 查看详情。同一任务、Base 和 Head 上后续有效审查可覆盖之前的纯运行或格式故障，仍需处理原始审查证据中的发现及工作树异常。

## 用量

`autodev usage` 离线读取本地记录。一次原生线程可被多次恢复，因此按已核实归属的线程累计一次，再汇总到角色和会话。日志访问校验、线程与工作树校验以及计数核对分别约束可读取、可归属和可累加的数据。Codex 压缩响应须用对应版本的原生响应计数和累计快照相互验证。数据不可靠时仅保留已观测的下界或报告未知。当前无法验证 DSH 用量及 Codex 原生子 Agent 的覆盖范围。

## 进程和恢复

每个非交互实例由同一可执行文件的按需 Runner 托管。Runner 与执行进程继承已经获准的权限和资源租约。进程归属结合 Linux boot ID、进程启动时间、进程会话及 pidfd；有 PID 复用或身份不清楚时会保留状态供检查。待启动或运行实例占用槽位，其余记录不占用。项目级生效上限收紧本项目的占用，用户级上限覆盖不同项目。没有常驻进程。候选项目命令应以前台方式运行。自行脱离 Linux 进程会话的外部程序超出 Runner 的管理范围。

- 退出 Proxy 保留工作树和已启动的普通任务。再次打开同一会话会核对原生 ID。
- `autodev stop [ID]` 暂停，`autodev stop --cancel [ID]` 取消相关 Worker、Reviewer 和桌面自动化。`--abandon` 记录放弃，已有成果仍保留。运行中的候选应用可用 `preview stop` 单独停止。已取消的开发任务由显式新需求或人工处置后继续。
- 会话 JSON 使用原子替换和备份。原生会话无法恢复时，`autodev resume --recover [ID]` 以任务、实际 Git 状态和已保存记录在原后端开启新原生会话。
- 移动仓库后，用 `autodev relocate ID PATH` 将已有会话重新关联到含其原 Worktree 注册信息的仓库。
- `autodev clean` 检查可清理的 Worker Worktree，`--apply` 才执行删除。有运行实例、未集成结果、未提交或 ignored 文件的 Worktree 保留。可达分支和结果引用保留。
- `autodev forceclean [id]` 复用 `clean` 的会话定位，直接删除目标会话中空闲的 Worker Worktree，包括尚未集成的工作树及其中未提交、未跟踪和 ignored 内容。保留正在使用、被 Git 锁定或归属校验失败的工作树，以及已有分支、提交、会话记录和报告。Proxy 仅在 Human 明确要求时使用 `forceclean`，并遵循 Backend 原生权限。

## 候选软件、桌面与配置

`preview start --source -- COMMAND` 复用项目正常命令并持有集成树租约。验收源码直跑或热更新版本时，Proxy 应暂停直接修改该树，独立 Worker 可以继续。对构建结果及依赖均稳定的候选产物，可以使用显式 `--artifact` 继续集成。独立产物可先用 `preview start` 启动新实例，验证健康后再关闭旧实例。 `preview restart` 先检查原命令和工作树，再停止原实例。必须独占端口或运行资源的项目仍需按项目方式处理失败后的恢复。

真实桌面自动化由活动 Proxy 记录获准范围。默认 `temporary` 授权一次受管运行，`session` 允许该 Proxy 会话内重复使用授权，`disabled` 禁用。受管桌面操作在用户级互斥，撤销、配置失效或退出会停止该自动化。任意 Shell、外部窗口和 Human 输入由原生权限及系统工具管理。项目要求使用特定方式时，遵循项目方式。启动可由 Human 操作的应用窗口使用 `preview`。

配置顺序为内置默认、`$XDG_CONFIG_HOME/autodev/config.toml`、项目根目录可选 `.autodev.toml`、`AUTODEV_CONFIG_FILE` 指定的本次 TOML。项目和本次设置不能提高用户级并发。XDG 默认目录是 `~/.config` 和 `~/.local/share`。会话在 `$XDG_DATA_HOME/autodev/sessions/ID`，其中包含 Worktree、任务、简报、原始日志和版本记录。任意 Shell 的自主操作、处理业务依赖、故障重试、审查争议、最终推送授权均由 Proxy 结合原生权限及 Human 要求决定。
