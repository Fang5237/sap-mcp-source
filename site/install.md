# SAP MCP 安装说明

仅在 Windows 上按员工要求安装。先确认当前客户端是 WorkBuddy、Codex、Claude Code 或 Claude Desktop，对应参数分别为 workbuddy、codex、claude、claude-desktop。无法判断时询问员工。只处理当前客户端。

1. 从 {{BOOT_URL}} 下载安装引导程序到新建的本地临时目录，保存为 SAP-MCP-Setup.exe。请让员工提供公司内部独立发出的引导程序 SHA-256，用 Get-FileHash -Algorithm SHA256 核对。缺少校验值或不一致时停止。不要以本页面的值作为唯一信任依据。
2. 有本地执行权限时运行已核验的程序，参数为 --client 当前客户端参数 --arch auto --json。使用等待进程结束并捕获输出的方式。遵守系统与客户端审批，禁止关闭安全保护。无法运行时请员工在浏览器访问安装首页并手动下载核验。
3. 仅在退出码为 0 且返回 ok 为 true 时报告安装通过。位数不明确时请员工确认 SAP GUI 位数，32 位传 386，64 位传 amd64。不要根据操作系统猜测。
4. 提示员工保存工作并重启客户端。重新连接后调用 sap_update_status 验证运行版本。无需 SAP 密码。

后续用户主动要求升级时调用 sap_install_update。只询问版本时调用 sap_check_update。
