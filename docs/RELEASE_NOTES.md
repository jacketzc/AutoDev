# AutoDev v0.2.1 Pre-release

## 简体中文

AutoDev 现在支持从普通非 Git 目录启动原生 Proxy，再按需关联一个或多个具有有效提交的 Git 仓库。从普通目录启动的会话没有 `primary`，可从原启动目录或关联仓库查找，也可按会话 ID 恢复。

本版还支持会话级多仓库、离线 Codex 用量查询和空闲 Worker 工作树清理，并改进了 Worker 中断恢复及返工交接。

二进制面向 Linux x86-64（amd64）。运行需要 Linux 5.3 或更新版本、pidfd、Git 和已登录的 Agent 后端。DSH 版本和本机依赖见 [使用说明](https://github.com/jacketzc/AutoDev/blob/v0.2.1/README.md#deepseek-harness)。从 GitHub Releases 下载归档及校验文件后，在同一目录运行下方命令。将 `~/.local/bin` 加入 `PATH` 后，可直接运行 `autodev`。

## English

AutoDev can now start a native Proxy from an ordinary non-Git directory and attach one or more Git repositories with valid commits as needed. These sessions have no `primary` repository. Find them from the launch directory or an associated repository, or resume by session ID.

This release also adds session-scoped repositories, offline Codex usage reporting, and cleanup for idle Worker worktrees. It improves interrupted Worker recovery and repair handoffs.

The binary targets Linux x86-64 (amd64). It requires Linux 5.3 or newer, pidfd support, Git, and an authenticated agent backend. See the [DSH setup](https://github.com/jacketzc/AutoDev/blob/v0.2.1/README_EN.md#deepseek-harness) for supported versions and dependencies. Download the archive and checksum from GitHub Releases, then run the commands below from the download directory. Add `~/.local/bin` to `PATH` to run `autodev` directly.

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
scripts/package-linux-amd64.sh v0.2.1
(cd dist && sha256sum -c SHA256SUMS)
```

</details>
