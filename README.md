# SAP MCP for Windows

[English](README.en.md) · [安装与帮助](https://fang5237.github.io/sap-mcp/) · [下载正式版](https://github.com/Fang5237/sap-mcp/releases/latest) · [更新记录](CHANGELOG.md)

通过 MCP 客户端操作本机已登录的 SAP GUI for Windows。可以读取界面和表格、设置查询条件、执行报表并导出 Excel。服务依赖 SAP GUI Scripting，操作受当前 SAP 用户权限约束。项目独立维护，与 SAP 官方无隶属关系。

## 首次使用

### 让 AI 帮你安装

把下面这段话发给你正在使用的 AI。它会自动核对安装文件，你无需查找或输入 SHA-256。V2.1.2 起，旧安装记录完整、WorkBuddy 配置已丢失时，可以自动恢复当前客户端。

~~~text
请帮我在 Windows 上安装 SAP MCP，只安装到当前客户端。请阅读并按以下说明操作。
https://raw.githubusercontent.com/Fang5237/sap-mcp-source/main/site/install.md
自动检查安装状态，从 GitHub 正式版获取并核对安装包的 SHA-256。
如果以前安装过但 WorkBuddy 配置已丢失，在安装程序严格核验通过后自动恢复并安装最新版。
已经正常安装时避免重复安装。真实配置冲突或安全校验失败时保留现场，并告诉我具体原因。
完成后告诉我如何重启和验证。如果不能运行本地程序，请指导我手动安装。不要索取 SAP 密码。
~~~

### 手动安装

1. 确认组织允许使用 SAP GUI Scripting，按[脚本启用指南](docs/SAP脚本启用指南.txt)准备环境。
2. 从[安装中心](https://fang5237.github.io/sap-mcp/)下载 SAP-MCP-Setup.exe。在下载目录打开 PowerShell，运行 `(Get-FileHash -Algorithm SHA256 ./SAP-MCP-Setup.exe).Hash`，确认结果与页面上的引导程序 SHA-256 一致后再运行。选择与 SAP GUI 位数匹配的 386 或 amd64 服务。
3. 选择 Codex、Claude Code、Claude Desktop 或 WorkBuddy，安装后重启客户端。先查看工具权限，用 sap_health_check 检查服务，再连接获准的测试会话。

[工具清单](docs/工具清单.txt) · [常见问题与恢复](docs/常见问题与恢复.txt) · [安全反馈](SECURITY.md)

> 按键、菜单和按钮可能触发业务提交。先在测试环境验证权限，避免向模型传送敏感业务数据。源码主分支包含尚未发布的变更，正式功能以下载页为准。

## 升级与授权

### 让 AI 帮你升级并核对权限

在已安装 SAP MCP 的客户端中发送以下提示词。升级时请在本机确认窗口中自行选择是否继续。

~~~text
请只检查当前客户端的 SAP MCP。先调用 sap_update_status 和 sap_check_update，
告诉我运行版本、最新版本和更新内容。已是最新版时跳过安装。
如有新版，请调用 sap_install_update 发起升级，等我在本机确认。不要替我确认或重启客户端。
如果旧版没有这些工具，请指导我用管理中心检查当前客户端的安装，不要重复安装。
请帮我核对工具权限，特别是可能触发保存或过账的按键、菜单和按钮。
无法读取权限时请告诉我在哪里查看。只给出建议，不要修改权限或执行 SAP 业务操作。
~~~

升级后，保存工作并重启当前客户端，再发送这句话。

~~~text
请调用 sap_update_status 和 sap_check_update，确认当前运行的 SAP MCP 是否已是最新版。
~~~

### 升级注意事项

Excel 表头优先使用 SAP 当前界面的原始标题，保留重复列名。标题缺失、仅含空白或超出 Excel 长度限制时，使用技术列名。MCP 选列和读取数据仍使用技术列名。已有文件保持原样，依赖旧表头的自动处理脚本请先检查列映射。

V2.1.0 统一提供 48 项工具，忽略旧版只读标记。原先隐藏的 21 项工具也会提供给客户端。安装后重启客户端并核对原生权限。按键、菜单和按钮可能提交数据，建议设为询问。客户端可能按会话策略直接执行。需要限制工具时，先预览[智能体权限设置](docs/智能体权限设置.txt)中的严格只读方案并确认客户端已应用。

管理中心的手动「安装 / 修复」会替换所选客户端的同名注册，并移除可识别的异名旧注册。外部脚本、解释器、其他客户端和用户文件保留。失败自动恢复，意外中断后重新打开管理中心。成功后清理未被引用的受管旧程序。

## 项目结构

- cmd 收录服务、管理中心、安装程序和离线探测入口。
- internal 包含 SAP 操作、进程管理、安装和客户端权限配置。
- docs 包含随包交付的离线说明和工具清单。
- scripts 包含构建、签名和隔离测试。员工无需安装 Go 或 Python。

## 从源码构建

在全新的 Windows 克隆中安装 Go 1.26、PowerShell 7 和 Python 3.11 以上版本。普通安装用户无需开发环境。

~~~powershell
git clone https://github.com/Fang5237/sap-mcp-source.git
Set-Location sap-mcp-source
python -m pip install pywin32 Pillow cryptography
go mod verify
pwsh -NoProfile -File scripts/build.ps1
~~~

构建脚本运行双架构测试和 MCP 探测，生成 dist 下的管理中心。历史升级验收需另备对应版本，详见[发布与验收](RELEASING.md)。

## V2.1.2 安装恢复与在线更新

[V2.1.2](https://github.com/Fang5237/sap-mcp/releases/tag/v2.1.2) 已发布。请从[下载页](https://github.com/Fang5237/sap-mcp/releases/latest)获取最新正式版。引导程序先检查当前客户端的安装记录、程序和配置，再下载完整管理中心。WorkBuddy 的配置文件不存在、为空或仅缺少 SAP 条目，且记录中的旧程序核验通过时，安装请求会自动恢复配置并安装新版，保留上一版用于回退。同名自定义配置、已修改的 SAP 条目、损坏的 JSON、异常记录或程序会停止自动安装，并返回具体原因。不要手动删除安装记录来跳过检查。

引导程序下载后还要下载完整管理中心。完整包下载在 6 分钟总预算内最多尝试 3 次，连续 30 秒无传输进度会结束当前尝试。签名或哈希校验失败、文件超过预期大小、磁盘写入失败时停止。JSON 会保留安装阶段、错误代码和是否适合重试，便于 AI 给出准确说明。

管理中心的在线操作一次只选一个客户端。注册参数为 `serve <client>`，客户端标识为 `workbuddy`、`codex`、`claude` 或 `claude-desktop`。旧注册可继续使用原有业务工具，需用管理中心安装或修复后才能识别发起更新的客户端。正常安装的旧版本继续通过原有确认流程升级，最新版跳过重复安装。在线升级保留前一版，普通手动安装与修复按原规则清理。

三个 MCP 工具均不接受参数。使用 `sap_check_update` 查看版本与说明，`sap_install_update` 在发现新版本后请求本机确认，`sap_update_status` 查看运行版本和进度。后台检查成功后缓存 24 小时。已发布的 V2.1.0 随成功的业务响应提示新版。手动请求升级时使用“是／否”确认框。升级至 V2.1.1 并重启客户端后，下次有新版时可使用三按钮提醒。支持三按钮提醒的服务会等待当前请求和导出结束再弹窗。选择“查看详情”可阅读更新说明，选择“稍后提醒”或关闭窗口后，当前客户端将在 24 小时内暂停对同一版本的自动提醒。只有点击“立即升级”才会升级当前客户端。更新后保存工作并重启对应客户端，检查运行版本。

管理中心命令行支持 `status`、`check-update`、`update`、`rollback` 和 `install`。传入 `--client <client> --json`，首次安装可指定 `--arch 386` 或 `--arch amd64`。升级先查版本，用户确认后才传 `--confirm <版本号>`，版本发生变化时需再次确认。内部命令 `install-new` 和 `apply-update` 仅供已验证的引导和升级流程使用。回退前由调用方确认，成功后需重启。检查进程退出码和 JSON 中的 ok、client、installed_version、arch 与 restart_required。

## 参与开发

请阅读[贡献指南](CONTRIBUTING.md)。公开历史按开发顺序整理，省略内部记录和截图，提交标识与原始开发库不同。源码与[正式分发仓库](https://github.com/Fang5237/sap-mcp)分开维护。

自研源码采用 [Apache-2.0](LICENSE)。第三方依赖保留各自许可，构建时汇总至 THIRD-PARTY.txt。SAP GUI、客户端软件和商标归各自权利人所有。
