# 真实演示 / Live demo

演示项目是一个临时 Git 仓库，需求是实现一个带默认值和位置参数的 Python 问候命令，并为两种用法添加测试。所有示例输入均为合成数据。

The demo uses a disposable Git repository. The task is to implement a Python greeting command with a default value and a positional argument, then test both cases. All example inputs are synthetic.

## 复现 / Reproduce

在 Linux 终端运行以下命令，使用已安装的 AutoDev、已登录的 Codex CLI、Git 和 Python 3。按 Codex 的原生审批界面处理实际请求。

Run these commands in a Linux terminal with AutoDev, an authenticated Codex CLI, Git, and Python 3. Handle approval requests through the native Codex interface.

```bash
demo_root=$(mktemp -d)
export XDG_DATA_HOME="$demo_root/data"
export XDG_CONFIG_HOME="$demo_root/config"
git init "$demo_root/example"
cd "$demo_root/example"
git config user.name 'AutoDev Demo'
git config user.email demo@example.invalid
printf '# Demo CLI\n' > README.md
git add README.md
git commit -m 'Initialize demo project'
autodev --approve-for-me
```

在 TUI 输入以下需求。根据当前桌面或终端环境选用已有录制工具。可用 tmux 的 `capture-pane -p` 定时采集实际终端画面，选取原始帧后渲染为 GIF。发布前人工检查每个保留画面中的路径、账号、凭据和其他敏感信息。

Enter the prompt below in the TUI. Use a recorder available in your terminal or desktop environment. With tmux, periodically sample the live pane with `capture-pane -p`, select original frames, and render them to GIF. Review each retained frame for sensitive paths, accounts, credentials, and other private material before publishing.

> Build a tiny Python demo CLI in this disposable repository. Split into two parallel AutoDev Workers: one writes `greet.py` with a greeting CLI, the other writes `test_greet.py` with unittest subprocess coverage for a default greeting of `Hello, world!` and a positional name. Independently review actual changes, fix real findings if any, integrate, run `python3 -m unittest -v` and show the candidate output via `python3 greet.py AutoDev`. Keep all evidence local, no remote Git, no real data. Give short progress updates as each phase finishes.

## 本次录制 / This recording

录制使用安装版 AutoDev v0.1.0、Codex CLI 0.174.0 和真实原生 TUI。用户级 Worker 与 Reviewer 槽位在首次尝试时被占用。收到继续指令且槽位释放后，Proxy 启动两个独立 Worker，安排两次只读审查，并在两个审查均通过后完成集成。该演示没有发现需要返工的代码缺陷。集成提交 `2ea10b9` 的两项测试通过，并输出 `Hello, AutoDev!`。

The recording uses the installed AutoDev v0.1.0, Codex CLI 0.174.0, and the live native TUI. Shared Worker and Reviewer slots were busy on the initial attempts. After a follow-up and slot availability, the Proxy launched two Workers in separate worktrees, arranged two read-only reviews, and integrated the results after both reviews passed. The reviews found no defects that needed repair. Both tests passed at integrated demo commit `2ea10b9`, and the CLI printed `Hello, AutoDev!`.

[演示 GIF / Demo GIF](assets/demo.gif) 取自 tmux 实际终端帧，省略等待并统一配色。末帧在同一次集成的工作树独立重跑测试和候选命令。

The GIF samples the live tmux terminal with idle time removed and a consistent palette. The last frame shows a separate rerun of the tests and candidate command in the same integration worktree.
