# AutoDev v0.2.0 Pre-release

## 简体中文

新建 AutoDev 会话时可选择 Codex 或 DeepSeek Harness。各角色沿用同一后端，恢复时读取原选择。DeepSeek 使用原生 DSH TUI 和官方 Headless，复用独立工作树、只读审查、返工及精确 Git 集成。Codex 仍为默认后端，并保留原生终端输出及退出后的恢复指引。

二进制面向 Linux x86-64（amd64）。运行需要 Linux 5.3 或更新版本、pidfd、Git 和已登录的 Agent 后端。DSH 版本和本机依赖见 [使用说明](https://github.com/jacketzc/AutoDev/blob/v0.2.0/README.md#deepseek-harness)。从 GitHub Releases 下载归档及校验文件后，在同一目录运行下方命令。将 `~/.local/bin` 加入 `PATH` 后，可直接运行 `autodev`。

## English

Choose Codex or DeepSeek Harness when opening an AutoDev session. All roles and later resumes use the recorded backend. DeepSeek uses the native DSH TUI and official Headless roles with the existing worktree, read-only review, repair, and exact Git integration flow. Codex remains the default.

The binary targets Linux x86-64 (amd64). It requires Linux 5.3 or newer, pidfd support, Git, and an authenticated agent backend. See the [DSH setup](https://github.com/jacketzc/AutoDev/blob/v0.2.0/README_EN.md#deepseek-harness) for supported versions and dependencies. Download the archive and checksum from GitHub Releases, then run the commands below from the download directory. Add `~/.local/bin` to `PATH` to run `autodev` directly.

```sh
sha256sum -c SHA256SUMS &&
  tar -xzf autodev-linux-amd64.tar.gz &&
  install -Dm755 ./autodev ~/.local/bin/autodev &&
  ~/.local/bin/autodev --version
```

归档包含 MIT 项目许可和第三方声明。 The archive includes the MIT project license and third-party notices. [验证记录 / Verification](https://github.com/jacketzc/AutoDev/blob/main/docs/VERIFICATION.md)

<details>
<summary>打包与预发布 / Packaging and prerelease</summary>

使用 Go 1.23.12、GNU tar、gzip 和 sha256sum。将版本参数替换为已验收提交中的 CLI 版本。获明确授权后，确认远程同名标签指向该提交，再在该 ref 上手动运行 **Prerelease**，输入完整的 `candidate_sha` 和 `version`。

Use Go 1.23.12, GNU tar, gzip, and sha256sum. Match the version argument to the CLI version in the accepted commit. After explicit authorization, verify that the existing remote tag resolves to that commit and manually dispatch **Prerelease** on that ref with the full `candidate_sha` and `version`.

```sh
scripts/package-linux-amd64.sh v0.2.0
(cd dist && sha256sum -c SHA256SUMS)
```

</details>
