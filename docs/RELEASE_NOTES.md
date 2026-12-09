# AutoDev v0.1.0

- 在原生 Codex 会话中启动和恢复 Proxy，由 Proxy 按需安排开发、独立审查和返工。
- 为 Worker 使用独立 Git Worktree，为 Reviewer 提供针对指定提交的只读审查。
- 管理本地 CLI、Web 和桌面候选实例，保留指定版本的审查与验收记录。
- 支持暂停、恢复、工作树重新关联与按需清理。

预发布包面向 Linux x86-64。运行环境需要 Linux 5.3 或更新版本及 pidfd 支持，以及可从 `PATH` 调用的 Git 和已登录的 Codex CLI。已有真实 Codex 验证及待验证范围见 [验证记录](VERIFICATION.md)。

下载 `autodev-linux-amd64.tar.gz` 和 `SHA256SUMS`，在两份文件所在目录核对并解包。归档包含 `autodev`、项目的 MIT 许可文件 `LICENSE` 和 `THIRD_PARTY_NOTICES.txt`。第三方声明收录依赖模块与 Go 工具链的许可和专利文本。

```sh
sha256sum -c SHA256SUMS
tar -xzf autodev-linux-amd64.tar.gz
./autodev --version
install -Dm755 ./autodev ~/.local/bin/autodev
```

<details>
<summary>维护者打包与预发布流程</summary>

在 Linux x86-64 上使用 Go 1.23.12、GNU tar、gzip 和 sha256sum，从候选源码生成 `dist/autodev-linux-amd64.tar.gz` 与 `dist/SHA256SUMS`。使用同一工具链和相同源码可复现归档和校验文件。第三方声明从固定版本的模块目录及实际构建所用的 Go 工具链读取完整原文，打包脚本核对归档内的声明内容。

```sh
scripts/package-linux-amd64.sh v0.1.0
(cd dist && sha256sum -c SHA256SUMS)
```

推送、创建远程标签与发布均须明确授权。获得授权后，从指向已验收提交的 ref 手动运行 **Prerelease**，提供完整的 `candidate_sha` 和与 CLI 版本一致的 `version`。目标仓库须已有同名标签，且标签须指向该提交。工作流校验候选 SHA、二进制版本和归档校验和，在发布前再次查询目标标签。若发布执行中断，先核对实际远程标签与 Release 状态，再决定是否重试。

</details>
