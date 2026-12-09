# v0.1.0 本地候选验证

验证日期为 2026-12-09。实测为 Linux x86-64 内核 7.0.0-44-generic、Git 2.53.0、Codex CLI 0.174.0、ChatGPT 登录与 gpt-6.2-sol。构建使用 Go 1.27.5，模块声明 Go 1.23。仅将实测 Codex 版本列为已验证兼容。候选文件为 `dist/autodev`，校验文件为 `dist/SHA256SUMS`。

## P0

原始证据保存在本机 `/tmp/autodev-p0.qfqR9i/`，该路径属于临时验证仓库。正常运行的用户状态目录由 XDG 决定。

| 项目 | 结果 | 证据 |
|---|---|---|
| P0.1 原生 TUI | PASS | 真终端 PTY 输入、项目指令及原生 Ctrl+C 退出，见 `fresh.tty` 和 `product.tty`。 |
| P0.2 角色注入 | PASS | 启动级 Hook 触发原生信任确认。选择 app-server 标准输入输出与启动级角色指令，`fresh.tty` 中同时出现 Proxy 标记和项目标记，恢复时继续注入。未修改 Codex 全局配置。压缩场景未单独测试。 |
| P0.3 精确映射 | PASS | `fresh.log` 记录独立线程 `01a2593c-5fb6-7741-9c30-fe3dd3e30cf4`。产品 Proxy 为 `01a25946-f225-7301-96fa-40af4885177d`，两轮反馈沿用该 ID，Worker 与 Reviewer 均有各自真实 ID。 |
| P0.4 嵌套 Worker | PASS | `product.tty` 记录原生自动审批，Worker 真实创建并验证文件，线程为 `01a25947-568b-7212-bb5d-87338b8ca01f`。Worker 提交触碰原生只读 Git 元数据，获准的本地 Git 操作与 `agent capture` 完成提交交接。 |
| P0.5 独立审查 | PASS | `review.jsonl`、`final-review-result.json` 记录准确提交、结构化结论和实际只读写入拒绝。 |
| P0.6 子 Agent 上限 | PASS | `subagents2.jsonl` 记录主 Agent 同时启动两个子 Agent，第三个调用返回容量错误。`subagents0.jsonl` 验证 0 禁用时没有启动工具。 |
| P0.7 进程托管 | PASS | 真实 Worker/Reviewer 由 CLI 异步启动，启动命令退出后继续运行，`product-cycle.log` 保存查询、等待和完成记录。可控测试覆盖停止、旧 PID 身份及槽位回收。 |
| P0.8 本地运行 | PASS | `desktop.log` 记录本机真实窗口两次映射和按实例停止。`native-preview.log` 验证由候选 CLI 启动及重启本机 Tk 窗口。截图到模型未实测。 |

## 首版验收

| 项目 | 结果 | 范围与证据 |
|---|---|---|
| AC-01 零配置启动 | PASS | 真实 TUI 启动。冒烟用 Git 子目录和已有未提交文件验证保留原工作树。 |
| AC-02 原生交互 | PASS（自然语言） | `product.tty`。普通任务文件通过 CLI 可读取，尚无真实 TUI 任务文件用例。 |
| AC-03 简单开发 | PASS | `feedback.tty` 和 `feedback-second.tty` 中 Proxy 直接写入并用 grep 验证，两次均未委派。 |
| AC-04 独立开发 | PASS | Worker 真实完成并测试；在当前原生权限下经批准提交交接，见 P0.4。 |
| AC-05 并行开发 | PASS | `product-cycle.log` 中两个独立 Worker 有重叠，先完成的成果先集成。 |
| AC-06 依赖调度 | 可控测试通过 | 冒烟验证依赖任务取已集成的新基线，独立任务保持原基线；真实模型依赖链未单独测试。 |
| AC-07 独立 Review | PASS | `review.json` 与 `product-cycle.log` 记录明确缺陷、真实命令及只读边界。 |
| AC-08 自动返工 | PASS（受管闭环） | 驱动脚本用同一 Worker 和 Reviewer 线程，缺陷轮次为 1，修复后的独立复审为 PASS。 |
| AC-09 局部失败 | 可控测试通过 | 返工耗尽、额外补救与 0 禁用有单测。冒烟中的冲突及运行失败保留，独立执行继续。 |
| AC-10 并发管理 | 可控测试通过 | 冒烟验证全局 3 Worker 与 2 Reviewer、角色互不影响、动态收紧和失败释放。 |
| AC-11 本地验收 | 自动验证通过 | 实际 CLI 输出、回环 HTTP 200 和真实桌面窗口。人工操作验收待进行。 |
| AC-12 增量反馈 | 自动输入通过 | 同一原生 Proxy 先后收到两条增量，保留原集成文件；Human 实际输入待验收。 |
| AC-13 版本稳定 | 可控测试通过 | 源码候选运行时阻止受管集成，独立产物允许继续并保留旧版本关联。前台命令约束见行为文档。 |
| AC-14 桌面授权 | 可控测试通过 | 三种模式、互斥、撤销及 Proxy 退出用正常 Linux 实例测试；真实输入设备及授权交互待人工验收。 |
| AC-15 会话恢复 | 部分通过 | 真实精准恢复和取消保留策略已验证，模拟状态损坏可读备份；未实际重启 OS。 |
| AC-16 成果保护 | PASS | 冒烟验证原始未提交修改、冲突、备份恢复，真实 Worker 权限失败后保留未提交修改。 |
| AC-17 安全清理 | 可控测试通过 | 只移除已集成的干净 Worker Worktree，其他会话及冲突成果保留。 |
| AC-18 交付授权 | 部分通过 | 认可与权限分别记录，AutoDev 未执行远程 Git。未实测目标分支变化后的正式合并和推送中断。 |
| AC-19 跨项目 | 自动验证通过 | `native-preview.log` 记录三个临时项目的真实应用；Web 用 HTTP 请求验证，浏览器交互和 Sqarvo 未验收。 |
| AC-20 易用性 | 自动验证通过 | 原生 TUI 实测启动和恢复，可控测试验证已有失败会话时仍可新建；待最终人工体验验收。 |

## 复现

```sh
go test ./...
go vet ./...
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o dist/autodev ./cmd/autodev
python3 tests/smoke.py ./dist/autodev
python3 tests/desktop-policy.py ./dist/autodev
python3 tests/native-preview.py ./dist/autodev
(cd dist && sha256sum -c SHA256SUMS)
```

前三项 Python 测试使用可控 Codex 启动器。Git、Linux 进程、回环服务和本地 Tk 窗口为真实执行。最后一个 Python 测试要求有本机显示会话、Tk 和 xwininfo。

真实 Codex 闭环的集成提交为 `28251d0c32b335b32c5d4be3a32f919bc0e92478`。该版本的候选运行输出 `AUTODEV_NATIVE_FINAL`，证据位于临时会话的 `runs/cf1fdec079be063df5f68650/stdout`。真实授权操作仅在临时项目进行。Sqarvo、实际系统重启、图片送审与正式交付路径仍未验收。
