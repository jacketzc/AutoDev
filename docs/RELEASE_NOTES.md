# AutoDev v0.2.1.1 Pre-release

## 简体中文

首次交互式新建会话时，如果用户配置尚不存在，AutoDev 会询问默认 Agent、共享并发上限和可选高级设置。配置保存在 `~/.config/autodev/config.toml`，或绝对 `XDG_CONFIG_HOME` 下的 `autodev/config.toml`。

二进制面向 Linux x86-64（amd64）。运行需要 Linux 5.3 或更新版本、pidfd、Git 和已登录的 Agent 后端。DSH 版本和本机依赖见 [使用说明](https://github.com/jacketzc/AutoDev/blob/v0.2.1.1/README.md#deepseek-harness)。从 GitHub Releases 下载归档及校验文件后，在同一目录运行下方命令。将 `~/.local/bin` 加入 `PATH` 后，可直接运行 `autodev`。

## English

On the first interactive launch of a new session, AutoDev offers to configure the default agent, shared concurrency limits, and optional advanced settings. It writes to `~/.config/autodev/config.toml` or `autodev/config.toml` under an absolute `XDG_CONFIG_HOME`.

The binary targets Linux x86-64 (amd64). It requires Linux 5.3 or newer, pidfd support, Git, and an authenticated agent backend. See the [DSH setup](https://github.com/jacketzc/AutoDev/blob/v0.2.1.1/README_EN.md#deepseek-harness) for supported versions and dependencies. Download the archive and checksum from GitHub Releases, then run the commands below from the download directory. Add `~/.local/bin` to `PATH` to run `autodev` directly.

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
scripts/package-linux-amd64.sh v0.2.1.1
(cd dist && sha256sum -c SHA256SUMS)
```

</details>
