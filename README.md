# SAP 智能助手

Windows 桌面 MCP 服务。员工只需保留 管理中心.exe，选择 SAP GUI 位数和客户端后安装。Claude Desktop 使用独立的安装与卸载按钮，和 Claude Code 分开维护。

## 升级与授权

Excel 表头优先使用 SAP 当前界面的原始标题，保留重复列名。标题缺失、仅含空白或超出 Excel 长度限制时，使用技术列名。MCP 选列和读取数据仍使用技术列名。已有文件保持原样，依赖旧表头的自动处理脚本请先检查列映射。

V2.0.5 统一提供 45 项工具，忽略旧版只读标记。原先隐藏的 21 项工具也会提供给客户端。安装后重启客户端并核对原生权限。按键、菜单和按钮可能提交数据，建议设为询问。客户端可能按会话策略直接执行。需要限制工具时，先预览[智能体权限设置](docs/智能体权限设置.txt)中的严格只读方案并确认客户端已应用。

安装会替换所选客户端的同名注册，并移除可识别的异名旧注册。外部脚本、解释器、其他客户端和用户文件保留。失败自动恢复，意外中断后重新打开管理中心。成功后清理未被引用的受管旧程序。

## 项目结构

- cmd 收录服务、管理中心、安装程序和离线探测入口。
- internal 包含 SAP 操作、进程管理、安装和客户端权限配置。
- docs 包含随包交付的离线说明、工具清单和截图。
- scripts 包含构建、签名和隔离测试。员工无需安装 Go 或 Python。

## 开发与验证

Windows 开发机需安装 Go 1.26、PowerShell 7 和 Python 3。界面检查需要 pywin32 和 Pillow。请在独立源码副本中构建，避免覆盖正在使用的解压目录。

~~~powershell
go test -p 1 ./...
$env:SAP_TEST_PREVIOUS_CENTER = (Resolve-Path '.\dist\SAP-GUI-Stable-v2.0.4\管理中心.exe').Path
pwsh -NoProfile -File scripts/build.ps1 -Baseline .\dist\SAP-GUI-Stable-v2.0.3.zip
~~~

构建会在 cmd/center/payload 暂存双架构服务、许可和文档。通过双架构测试、MCP 离线探测和单文件验证后，发布到 dist/SAP-GUI-Stable-v2.0.5/管理中心.exe。可选 -SigningThumbprint 会先签两个服务，再生成摘要并签管理中心。旧版 ZIP 工具只供历史版本内部维护。员工无需安装证书、Go 或 Python。
