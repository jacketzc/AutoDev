# AutoDev v0.3.0-preview Pre-release

## 简体中文

Windows 11 x64 预览版需要 Git for Windows 和已登录的原生 Codex CLI。校验 SHA256SUMS 中对应的摘要后解压 `autodev-windows-amd64.zip`，将目录加入 PATH，运行 `autodev --version`。DSH 仅支持 Linux。真实 Windows 模型、沙盒及桌面验收待完成。

Linux 上首次交互式新建会话时，如果用户配置尚不存在，AutoDev 会询问默认 Agent、共享并发上限和可选高级设置。配置保存在 `~/.config/autodev/config.toml`，或绝对 `XDG_CONFIG_HOME` 下的 `autodev/config.toml`。

Linux 归档面向 Linux x86-64（amd64）。运行需要 Linux 5.3 或更新版本、pidfd、Git 和已登录的 Agent 后端。DSH 版本和本机依赖见 [使用说明](https://github.com/jacketzc/AutoDev/blob/v0.3.0-preview/README.md#deepseek-harness)。从 GitHub Releases 下载归档及校验文件后，在同一目录运行下方命令。将 `~/.local/bin` 加入 `PATH` 后，可直接运行 `autodev`。

## English

The Windows 11 x64 preview requires Git for Windows and a signed-in native Codex CLI. Verify the matching SHA256SUMS entry, extract `autodev-windows-amd64.zip`, add the directory to PATH and run `autodev --version`. DSH is Linux-only. Live Windows model, sandbox and desktop acceptance remain pending.

On Linux, on the first interactive launch of a new session, AutoDev offers to configure the default agent, shared concurrency limits, and optional advanced settings. It writes to `~/.config/autodev/config.toml` or `autodev/config.toml` under an absolute `XDG_CONFIG_HOME`.

The Linux archive targets Linux x86-64 (amd64). It requires Linux 5.3 or newer, pidfd support, Git, and an authenticated agent backend. See the [DSH setup](https://github.com/jacketzc/AutoDev/blob/v0.3.0-preview/README_EN.md#deepseek-harness) for supported versions and dependencies. Download the archive and checksum from GitHub Releases, then run the commands below from the download directory. Add `~/.local/bin` to `PATH` to run `autodev` directly.

```sh
grep autodev-linux-amd64.tar.gz SHA256SUMS | sha256sum -c - &&
  tar -xzf autodev-linux-amd64.tar.gz &&
  install -Dm755 ./autodev ~/.local/bin/autodev &&
  ~/.local/bin/autodev --version
```

归档包含 MIT 项目许可和第三方声明。 The archive includes the MIT project license and third-party notices. [验证记录 / Verification](https://github.com/jacketzc/AutoDev/blob/main/docs/VERIFICATION.md)

<details>
<summary>打包与预发布 / Packaging and prerelease</summary>

使用 Go 1.23.12、GNU tar、zip、unzip、gzip 和 sha256sum。将版本参数替换为已验收提交中的 CLI 版本。获明确授权后，确认远程同名标签指向该提交，再在该 ref 上手动运行 **Prerelease**，输入完整的 `candidate_sha` 和 `version`。

Use Go 1.23.12, GNU tar, zip, unzip, gzip, and sha256sum. Match the version argument to the CLI version in the accepted commit. After explicit authorization, verify that the existing remote tag resolves to that commit and manually dispatch **Prerelease** on that ref with the full `candidate_sha` and `version`.

```sh
scripts/package-linux-amd64.sh v0.3.0-preview --windows
(cd dist && sha256sum -c SHA256SUMS)
```

</details>
