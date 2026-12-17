# SAP 智能助手

Windows 桌面 MCP 服务。员工只需保留 管理中心.exe，选择 SAP GUI 位数和客户端后安装。Claude Desktop 使用独立的安装与卸载按钮，和 Claude Code 分开维护。

## 升级与授权

Excel 表头优先使用 SAP 当前界面的原始标题，保留重复列名。标题缺失、仅含空白或超出 Excel 长度限制时，使用技术列名。MCP 选列和读取数据仍使用技术列名。已有文件保持原样，依赖旧表头的自动处理脚本请先检查列映射。

V2.1.0 统一提供 48 项工具，忽略旧版只读标记。原先隐藏的 21 项工具也会提供给客户端。安装后重启客户端并核对原生权限。按键、菜单和按钮可能提交数据，建议设为询问。客户端可能按会话策略直接执行。需要限制工具时，先预览[智能体权限设置](docs/智能体权限设置.txt)中的严格只读方案并确认客户端已应用。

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

构建会在 cmd/center/payload 暂存双架构服务、许可和文档。通过双架构测试、MCP 离线探测和单文件验证后，发布到 dist/SAP-GUI-Stable-v2.1.0/管理中心.exe。可选 -SigningThumbprint 会先签两个服务，再生成摘要并签管理中心。旧版 ZIP 工具只供历史版本内部维护。员工无需安装证书、Go 或 Python。

## V2.1.0 在线安装和更新

管理中心的在线操作一次只选一个客户端。注册参数为 `serve <client>`，客户端标识为 `workbuddy`、`codex`、`claude` 或 `claude-desktop`。旧注册可继续使用原有业务工具，需用管理中心安装或修复后才能识别发起更新的客户端。在线升级保留前一版，普通安装与修复按原规则清理。首次安装使用独立核验的引导程序，发现已有安装时停止。

三个 MCP 工具均不接受参数。使用 `sap_check_update` 查看版本与说明，`sap_install_update` 在发现新版本后请求本机确认，`sap_update_status` 查看运行版本和进度。后台检查成功后缓存 24 小时。已发布的 V2.1.0 随成功的业务响应提示新版。手动请求升级时使用“是／否”确认框。以下三按钮提醒属于后续版本，需先升级并重启客户端。支持三按钮提醒的服务会等待当前请求和导出结束再弹窗。选择“查看详情”可阅读更新说明，选择“稍后提醒”或关闭窗口后，当前客户端将在 24 小时内暂停对同一版本的自动提醒。只有点击“立即升级”才会升级当前客户端。更新后保存工作并重启对应客户端，检查运行版本。

管理中心命令行支持 `status`、`check-update`、`update`、`rollback` 和 `install`。传入 `--client <client> --json`，首次安装可指定 `--arch 386` 或 `--arch amd64`。升级先查版本，用户确认后才传 `--confirm <版本号>`，版本发生变化时需再次确认。内部命令 `install-new` 和 `apply-update` 仅供已验证的引导和升级流程使用。回退前由调用方确认，成功后需重启。检查进程退出码和 JSON 中的 ok、client、installed_version、arch 与 restart_required。

### 本地验收

先在干净的隔离副本按上文构建，另外设置环境变量 `SAP_TEST_V205` 指向原版 V2.0.5 管理中心。下列 PowerShell 命令中的 `$bundle` 指向本次构建的 build/bundle-* 目录，包含双架构服务、引导程序和许可。使用 Python 3.11 及以上版本并安装 pywin32、cryptography、Pillow。

~~~powershell
$version = python scripts/release_version.py
if ($LASTEXITCODE -or !$version) { throw '无法读取当前构建版本' }
$release = (Resolve-Path "./dist/SAP-GUI-Stable-v$version").Path
$center = Join-Path $release '管理中心.exe'
python -X utf8 scripts/check_distribution.py $center (Join-Path $bundle 'THIRD-PARTY.txt')
python -X utf8 scripts/check_online.py $center
python -X utf8 scripts/check_center.py --dist ./dist
python -X utf8 scripts/check_permission_center.py --release $release
foreach ($arch in '386','amd64') {
    foreach ($client in 'codex','claude','workbuddy') {
        python -X utf8 scripts/check_clients.py $client --arch $arch --dist ./dist
    }
}
~~~

逐项核对退出码。安装验收使用同一 Windows 会话的安装锁，请串行运行，避免与 Go 测试并发。分发演练使用一次性密钥、模拟网络及真实子进程。Claude Desktop 还需在独立 Windows 测试用户下启动，确认重启后实际发现 48 项工具、取消升级不改配置、升级及回退后版本正确。检查四客户端无相互覆盖。真实 SAP 连线仅在获准的测试系统验证。

本地预览可运行 `python -X utf8 scripts/stage_site.py --center <管理中心> --bootstrap <同批SAP-MCP-Setup.exe> --notices <同批THIRD-PARTY.txt> --out <尚不存在的预览目录>`。省略 `--signed` 时页面写入 `preview-only`，预览文件仅供本地检查。

### 统一发布入口

在维护机准备 PowerShell 7、Go、Python 3.11 以上、现有验收依赖及 GitHub CLI。保留 dist 内 V2.0.3 的 ZIP 与 V2.0.4、V2.0.5 的原版管理中心。先核对 Go 版本常量、同版本 releases 文本及站点模板中所有准备公开的内容。

- 本地演练用 `pwsh -NoProfile -File scripts/publish.ps1 -Version 2.1.0 -DryRun`。构建副本保留在 build 下，执行双架构检查、旧版迁移及一次性密钥分发演练，不使用正式私钥或上传文件。用 `python -X utf8 scripts/check_publish.py` 模拟发布和回退。
- 目标版本高于 V2.1.0 时，可追加 `-PreviousV210 <正式版 SAP-MCP.exe 的本地路径>`，先核对正式 SHA-256，再运行四客户端、双架构的手动和自动提醒演练。旧版程序用于安装和版本核对，弹窗由带临时签名源的当前代码模拟，重启后验证新包注册的实际服务。演练与其他安装测试须串行运行。
- 仅对已批准的新版本执行 `pwsh -NoProfile -File scripts/publish.ps1 -Version <新版本号>`。正式发布前按下文完成密钥恢复验证。脚本拒绝重复或降级发布，先创建草稿核对三个资产，公开后回读下载内容，再按原 main 提交一次切换六个站点文件。站点回读通过才标记最新版本。仅单独发送内部校验通知，禁止上传整个构建目录。
- 切换后验收失败时脚本尝试恢复旧站点和最新版本标记。网络不可用、并发更新或进程强制终止时需人工核对远端提交、站点签名和最新版本。草稿或已上传的新版本可能留在仓库，禁止覆盖同名资产。
- 新版本测试可为 `scripts/check_clients.py` 指定 `--previous <旧版管理中心路径>`，要求旧版也有 48 项工具。测试使用临时配置，在安装、升级和回退后分别启动真实客户端。V2.1.0 到本地测试版 V2.1.1 的导出回归需将 `SAP_TEST_EXPORT_V210` 和 `SAP_TEST_EXPORT_NEXT` 设为两个管理中心的绝对路径，分别在 386 和 amd64 下运行 `go test -count=1 -v -run TestUpgradeDuringExport ./internal/sap`。

### 公网发布后验收

用本机已核验签名并生成的暂存目录执行 `python -X utf8 scripts/check_public_release.py <暂存目录> <本地V2.0.5管理中心路径>`。脚本逐字节核对公开页面、签名清单和资产，在隔离配置中按正式文件名启动引导程序，检查四客户端双架构安装、管理中心在线升级与回退。该步骤会多次下载完整安装包。若文件不一致，暂停分发，先检查部署记录、缓存和实际下载摘要。正式发布后优先使用新版本号修正问题，避免旧下载缓存与新摘要冲突。

### 发布密钥与公开边界

- 原始 Ed25519 私钥由发布人 Windows 用户的 DPAPI 保护。首次建钥只用于无公钥的新工程。丢失私钥时禁止重新初始化覆盖信任关系。
- 发布人用交互式终端运行 `python scripts/publisher_recovery.py backup <离线介质路径>`，输入独立强口令，口令与备份分别保管。用 `verify` 校验。另一受控用户在相同公钥的干净工程用 `restore` 恢复，确认挑战签名及 DPAPI 重读通过。已有密钥会拒绝覆盖。不要将口令放入命令行或对话。
- 计划轮换时发布由旧密钥签名的过渡版，内置新公钥，使用独立内部渠道下发新版引导摘要。当前单一静态清单不支持旧客户端跨过过渡版。切换后未迁移者用独立核验的新管理中心修复。若旧密钥可能泄露，停止在线更新，直接使用独立渠道重新建立信任。
- V2.1.0 已发布，保留现有标签、下载地址和资产。后续正式发布须完成全部验收及正式密钥恢复验证，使用经批准的递增版本号。通过上面的统一发布入口生成签名清单和站点，确保 `releases/<新版本号>.txt` 与同批管理中心、引导程序及许可文件匹配。
- 独立内部分发版本、文件名和两个 SHA-256。首次运行前先核对该渠道给出的对应摘要。网站与下载文件来自同一渠道，页面摘要不能独立建立信任。
- 仅在明确授权后向 Fang5237/sap-mcp 的新标签 `v<新版本号>` 上传 assets 内的三个文件，再发布 pages 内的六个文件。签名按原始字节验证，禁止换行转换。排除源码、工作树、内部摘要文件、密钥、日志和截图。复核实际 HTTPS 下载、签名、摘要、首次安装与回退。清单或资源异常时停止推广并恢复上一组已验证清单及签名，已升级客户端在管理中心单独回退。
