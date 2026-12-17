# SAP MCP 安装与恢复（供 AI 助手读取）

只在 Windows 上按用户要求安装到当前客户端。WorkBuddy、Codex、Claude Code、Claude Desktop 对应 workbuddy、codex、claude、claude-desktop。无法确定当前客户端时先询问。无需用户提供 SHA-256 或 SAP 密码。

不要仅凭客户端配置文件为空或不存在就断定从未安装过。安装状态由安装程序综合核对安装记录、旧程序和客户端配置。用户提出安装请求即同意安装程序在严格核验通过后自动恢复缺失的 WorkBuddy 注册，无需额外确认。此自动恢复能力从 V2.1.2 开始提供。

## 自动下载与校验

1. 通过 HTTPS 读取 https://api.github.com/repos/Fang5237/sap-mcp/releases/latest 。仅接受非草稿、非预发布的正式版本，tag_name 必须为 v 加三段数字，例如 v2.1.2。只选择 assets 中唯一名为 SAP-MCP-Setup.exe 的文件。不要使用管理中心、源码包或候选包的摘要。
2. 确认 browser_download_url 恰好等于 `https://github.com/Fang5237/sap-mcp/releases/download/<tag_name>/SAP-MCP-Setup.exe`，将占位符替换为实际标签。digest 必须为 sha256: 后接 64 位十六进制字符。读取 https://fang5237.github.io/sap-mcp/ ，检查安装引导程序链接及其 SHA-256 与这条记录一致。
3. 从已核对的 browser_download_url 下载到新建临时目录，保持文件名 SAP-MCP-Setup.exe，全程使用 HTTPS。在该目录运行 `(Get-FileHash -Algorithm SHA256 ./SAP-MCP-Setup.exe).Hash`。将 Hash 与 digest 去掉 sha256: 前缀后的值完整比较，忽略大小写。
4. 若请求失败、字段缺失、版本或摘要不一致，立即停止，不得运行文件。告诉用户具体原因，建议检查网络后重试。不要让用户自行填写校验值。以上检查依赖 GitHub 发布记录，只验证文件一致性。

## 安装与恢复

- 校验通过后，遵守系统和客户端审批，运行 `./SAP-MCP-Setup.exe --client <客户端标识> --arch auto --json`，等待进程退出并读取完整 JSON。为进程保留至少 8 分钟的等待时间。引导程序会继续下载并校验完整管理中心，不能把引导程序下载成功当作安装成功。
- V2.1.2 及以后会先检查本地安装状态。首次安装正常继续。WorkBuddy 配置文件不存在、为空、没有 mcpServers 字段或仅缺少 SAP 条目，且安装历史和旧程序核验通过时，自动恢复当前 WorkBuddy 并安装新版。安装程序负责保留其他 MCP 和客户端配置、备份及回滚，不要用脚本手工补写配置。
- 当前版本已经正常安装时，接受 `status=already_installed`、`ok=true`、`restart_required=false`、退出码 0 的跳过结果。正常安装的旧版本应使用 `sap_update_status`、`sap_check_update` 和 `sap_install_update` 进入原有升级确认流程，不重复执行首次安装。工具不可用时使用完整管理中心检查对应客户端。
- 如果存在同名自定义配置、SAP 条目已被修改、无效 JSON、重复键、异常安装记录或旧程序缺失损坏，停止并保留现场，报告程序给出的具体原因。不得删除 `state.json`、整个安装目录或客户端配置来绕过检查。
- 安装请求已经授权严格核验后的自动恢复。不要再询问是否恢复缺失的 WorkBuddy 注册。常规升级的本人确认、客户端和系统审批仍按原流程执行。
- V2.1.1 及更早引导程序不支持上述自动恢复。遇到缺失配置和旧记录冲突时，不循环重试旧引导程序。请用户保存工作并退出 WorkBuddy，下载并核验完整管理中心，仅选择 WorkBuddy 后使用「安装 / 修复」。手动修复会替换所选客户端同名注册并清理可识别的旧注册，应先核对界面显示的范围。旧版手动修复仍失败时，保留原配置和错误信息，等待新版或联系维护人。
- 若无法运行本地程序，请指导用户访问 https://fang5237.github.io/sap-mcp/ 手动安装并核对摘要。禁止绕过系统保护。若提示无法判断位数，请确认 SAP GUI 位数，32 位用 386，64 位用 amd64，不能按 Windows 位数猜测。

## 结果与失败处理

- 新增或恢复安装成功须同时满足进程退出码为 0、ok 为 true、client 与所选客户端一致、installed_version 为目标版本、arch 为 386 或 amd64、restart_required 为 true。repaired 为 true 时明确告知已恢复缺失配置。`status=already_installed` 表示已有正常安装，报告已跳过即可，不把它描述为本次新安装成功。
- 网络重试由新版安装程序处理。完整包下载在 6 分钟总预算内最多尝试 3 次，连续 30 秒无进度时结束当前尝试。读到仍在运行的进程时继续等待同一个进程，不额外启动安装器。所有尝试失败后，报告 stage、error_code、retryable 和 attempts 等字段中实际存在的信息，建议检查网络后再试。
- 签名或哈希校验失败、文件超过预期大小、磁盘写入失败或配置冲突时停止。下载截断由安装程序在预算内重试。不能通过关闭安全校验、换用未经核验的地址或反复运行来消除错误。输出诊断时不要泄露代理凭据、签名下载链接、完整客户端配置或 SAP 密码。
- 完成后提醒用户保存工作并完全退出、重启当前客户端。重新连接后用 sap_update_status 检查运行版本，并用 sap_health_check 确认服务可用。只询问版本时调用 sap_check_update，用户要求升级时调用 sap_install_update 并等待本人在本机确认。
