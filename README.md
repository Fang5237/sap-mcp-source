# SAP 智能助手

Windows 桌面 MCP 服务，通过标准 stdio 接入 Codex、WorkBuddy 和 Claude Code。员工完整解压交付包，先打开[首次使用指南](docs/第一次使用请看这里.html)，再运行管理中心。

## 升级与授权

V2.0.3 统一提供 45 项工具，忽略旧版只读标记。原先隐藏的 21 项工具也会提供给客户端。安装后重启客户端并核对原生权限。按键、菜单和按钮可能提交数据，建议设为询问。客户端可能按会话策略直接执行。需要限制工具时，先预览[智能体权限设置](docs/智能体权限设置.txt)中的严格只读方案并确认客户端已应用。

## 项目结构

- cmd 收录服务、管理中心、安装程序和离线探测入口。
- internal 包含 SAP 操作、进程管理、安装和客户端权限配置。
- docs 包含随包交付的离线说明、工具清单和截图。
- scripts 包含构建、签名和隔离测试。员工无需安装 Go 或 Python。

## 开发与验证

Windows 开发机需安装 Go 1.26、PowerShell 7 和 Python 3。界面检查需要 pywin32 和 Pillow。请在独立源码副本中构建，避免覆盖正在使用的解压目录。

~~~powershell
go test -p 1 ./...
pwsh -NoProfile -File scripts/build.ps1
python -X utf8 scripts/check_center.py
~~~

构建脚本生成 Windows 资源，执行双架构静态检查、测试、离线 MCP 探测和隔离安装验证，输出到 dist。升级与回滚验证需用 -Baseline 指定前版 ZIP，旁边需有同名 .zip.sha256 文件。安装类测试须串行运行。调试构建不签名，内部试用签名使用 scripts/local_pilot.py 和已有本地证书。
