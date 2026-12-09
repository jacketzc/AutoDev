# AutoDev v0.1.0 Pre-release

## 简体中文

在原生 Codex TUI 中协调本地 Git 项目的并行 Worker、独立只读审查和候选验收。支持原会话恢复，并可运行本地 CLI、Web 和桌面候选。

二进制面向 Linux x86-64（amd64）。运行需要 Linux 5.3 或更新版本、pidfd、Git 和已登录的 Codex CLI。从 GitHub Releases 下载归档及校验文件后，在同一目录运行下方命令。将 `~/.local/bin` 加入 `PATH` 后，可直接运行 `autodev`。

## English

Coordinate parallel Workers, independent read-only reviews, and local acceptance for Git projects in the native Codex TUI. Resume the original session and run local CLI, web, or desktop candidates.

The binary targets Linux x86-64 (amd64). It requires Linux 5.3 or newer, pidfd support, Git, and an authenticated Codex CLI. Download the archive and checksum from GitHub Releases, then run the commands below from the download directory. Add `~/.local/bin` to `PATH` to run `autodev` directly.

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
scripts/package-linux-amd64.sh v0.1.0
(cd dist && sha256sum -c SHA256SUMS)
```

</details>
