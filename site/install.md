# SAP MCP 首次安装（供 AI 助手读取）

只在 Windows 上按用户要求安装到当前客户端。WorkBuddy、Codex、Claude Code、Claude Desktop 对应 workbuddy、codex、claude、claude-desktop。无法确定时先询问。已安装时停止，改为提示用户检查更新。无需用户提供 SHA-256 或 SAP 密码。

## 自动下载与校验

1. 通过 HTTPS 读取 https://api.github.com/repos/Fang5237/sap-mcp/releases/latest 。仅接受非草稿、非预发布的正式版本，tag_name 必须为 v 加三段数字，例如 v2.1.1。只选择 assets 中唯一名为 SAP-MCP-Setup.exe 的文件。不要使用管理中心、源码包或候选包的摘要。
2. 确认 browser_download_url 恰好等于 `https://github.com/Fang5237/sap-mcp/releases/download/<tag_name>/SAP-MCP-Setup.exe` （替换为实际标签）。digest 必须为 sha256: 后接 64 位十六进制字符。读取 https://fang5237.github.io/sap-mcp/ ，检查安装引导程序链接及其 SHA-256 与这条记录一致。
3. 从已核对的 browser_download_url 下载到新建临时目录，保持文件名 SAP-MCP-Setup.exe，全程使用 HTTPS。在该目录运行 `(Get-FileHash -Algorithm SHA256 ./SAP-MCP-Setup.exe).Hash`。将 Hash 与 digest 去掉 sha256: 前缀后的值完整比较，忽略大小写。
4. 若请求失败、字段缺失、版本或摘要不一致，立即停止，不得运行文件。告诉用户失败原因，建议稍后重试。不要让用户自行填写校验值。以上检查依赖 GitHub 发布记录，只验证文件一致性。

## 安装与验证

- 校验通过后，遵守系统和客户端审批，运行 `./SAP-MCP-Setup.exe --client <客户端标识> --arch auto --json`，等待退出并读取输出。若无法运行本地程序，请指导用户访问 https://fang5237.github.io/sap-mcp/ 手动安装并核对引导程序摘要。禁止绕过系统保护。
- 仅当退出码为 0、ok 为 true 且 client 与所选客户端一致时报告安装成功。若提示无法判断位数，请确认 SAP GUI 位数，32 位用 386，64 位用 amd64，不能按 Windows 位数猜测。
- 提醒用户保存工作并完全退出、重启当前客户端。重新连接后用 sap_update_status 检查运行版本。只询问版本时调用 sap_check_update，用户要求升级时调用 sap_install_update 并等待本人在本机确认。
