# AutoDev v0.1.0

AutoDev 是 Linux 上的本地 Codex 协同开发 CLI。在已有 Git 提交的项目中运行 `autodev`，用原生 Codex 界面提出需求。Proxy 使用独立集成 Worktree，按需启动 Worker 和 Reviewer，逐步集成并运行本机候选软件。工作树和会话记录存放在用户数据目录，目标项目无需新增配置文件。

## 安装与使用

需要 Linux（内核 5.3 或更新版本的 pidfd 支持）、Git 和已登录的 Codex CLI。真实端到端验证使用 Codex CLI 0.174.0 和 Git 2.53.0。其他 Codex 版本需要分别验证。

```sh
# 源码构建需要 Go 1.23 或更新版本
mkdir -p dist
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o dist/autodev ./cmd/autodev
install -Dm755 dist/autodev ~/.local/bin/autodev

cd /path/to/project
autodev
autodev status
autodev resume
```

从工作树子目录运行同样有效。多条历史会话可从 `resume` 中选择，或给出 `autodev resume ID`。可以在原生 TUI 里直接输入自然语言，或告诉 Proxy 去读取任务书、资源包和项目说明。

如果本机 Codex 工作区权限要求对 Git 元数据或嵌套 Codex 启动单独审批，请使用原生审批。可在本次启动前缀加 `autodev --approve-for-me`，由 Codex 原生审批审查器处理申请。Worker 无法提交时会保留修改，Proxy 检查改动后，用 `agent capture RUN --commit-message MESSAGE -- PATHS` 对明确文件一次完成获准的提交与版本登记。

`autodev config` 查看有效设置，`autodev tools` 查看 Proxy 命令。默认配置见 [config.example.toml](config.example.toml)；行为、权限和恢复见 [使用与实现](docs/BEHAVIOR.md)；测试和候选验收见 [验证记录](docs/VERIFICATION.md)。

## 最小人工验收

在本机任选一个可修改的 Git 测试项目，运行候选二进制，提出一条小改动和一条需要独立审查的需求。确认候选结果后退出，再用 `autodev resume` 提一条增量反馈。正式 Git 交付由 Human 另行明确授权。


### 在 Sqarvo 中试用

从现有 Sqarvo Git 项目运行以下命令。进入原生界面后，由 Human 给出一条明确的 Linux UI 需求及允许操作的范围。

```sh
cd /home/jack/Documents/opensource/Sqarvo
autodev --approve-for-me
# 退出后，回到同一目录继续原需求
autodev resume
```

如本机权限已足够，可直接运行 `autodev`。试用时请 Proxy 遵循 Sqarvo 自己的构建和测试说明，使用当前集成版本构建 GTK 候选并呈现在本机。请在候选窗口确认第一版，再在同一 Proxy 对话中提出小幅调整。Sqarvo 的 Linux UI 自动化使用项目规定的隔离入口，人工看候选窗口仍走正常本机桌面；这次试用的验证范围使用合成数据或未连接场景。
