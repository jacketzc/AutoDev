# AutoDev 开发约定

- AutoDev 是 Go/Linux CLI。优先复用 Git、Codex 及 Linux 原生能力，让 Proxy 决定工作顺序和实际验证。
- 保留原生沙盒、项目要求与 Hook 信任。只使用官方接口识别 Codex 会话，保留真实 Git、进程和测试证据。
- 目标项目默认零配置。保持 CLI、小型 Runner、状态文件和角色提示词简洁。
- 用 `go test ./...`、`go vet ./...` 和 `python3 tests/smoke.py ./dist/autodev` 校验改动。涉及 Codex 原生协议或权限时，补做真实临时项目验证并记录版本。
- 有实质风险的操作先说明具体影响并等待明确确认。日常操作使用 Codex 默认审批。发布和远程 Git 操作须单独获得授权。
