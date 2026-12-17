# Windows 发布与验收

## 本地验收

先在干净的隔离副本按 [构建说明](README.md) 构建，另外设置环境变量 `SAP_TEST_V205` 指向原版 V2.0.5 管理中心。下列 PowerShell 命令中的 `$bundle` 指向本次构建的 build/bundle-* 目录，包含双架构服务、引导程序和许可。使用 Python 3.11 及以上版本并安装 pywin32、cryptography、Pillow。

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

V2.1.2 的安装回归须覆盖 WorkBuddy 配置文件缺失、空文件、空对象、空 mcpServers 和仅缺少 SAP 条目的自动恢复。分别核对正常首次安装、重复安装、V2.1.0 与 V2.1.1 升级及回退、其他客户端和 MCP 保留、真实冲突拒绝、并发修改、程序或历史损坏、事务中断恢复。下载回归须区分网络超时、无进度、断流、HTTP 异常、长度和哈希不匹配、签名失败及本地写入错误，检查有限重试、取消、诊断字段和临时文件清理。除模拟协议测试外，还需记录真实 WorkBuddy 重启后的 48 项工具发现结果。

安装进程验收的等待上限至少 8 分钟，覆盖完整包 6 分钟下载预算和安装校验。所有安装与网络测试使用独立用户目录，不触碰维护机当前客户端配置。候选交付时分别列出已通过项目、未验证的真实客户端项目、资产摘要和回退方式；正式发布前取得所有者确认。V2.1.1 的标签、文件和下载地址保持原样。

本地预览可运行 `python -X utf8 scripts/stage_site.py --center <管理中心> --bootstrap <同批SAP-MCP-Setup.exe> --notices <同批THIRD-PARTY.txt> --out <尚不存在的预览目录>`。省略 `--signed` 时页面写入 `preview-only`，预览文件仅供本地检查。

## 发布前演练

在隔离环境设置 `SAP_TEST_V211` 指向已核验的 V2.1.1 正式版管理中心，分发演练会使用它验证 WorkBuddy 恢复和回退。对于非默认安装路径，使用 `python -X utf8 scripts/check_clients.py workbuddy --arch amd64 --dist ./dist --workbuddy-cli <已安装的codebuddy-lite-wb.mjs完整路径> --previous <V2.1.1管理中心> --recover`，并用 386 重复验收。脚本只移除临时测试配置，重新启动 WorkBuddy CLI 检查工具清单。

在维护机准备 PowerShell 7、Go、Python 3.11 以上、现有验收依赖及 GitHub CLI。保留 dist 内 V2.0.3 的 ZIP 与 V2.0.4、V2.0.5 的原版管理中心。先核对 Go 版本常量、同版本 releases 文本及站点模板中所有准备公开的内容。

- 本地演练用 `pwsh -NoProfile -File scripts/publish.ps1 -Version $version -DryRun`。构建副本保留在 build 下，执行双架构检查、旧版迁移及一次性密钥分发演练，不使用正式私钥或上传文件。用 `python -X utf8 scripts/check_publish.py` 模拟发布和回退。
- 目标版本高于 V2.1.0 时，可追加 `-PreviousV210 <正式版 SAP-MCP.exe 的本地路径>`，先核对正式 SHA-256，再运行四客户端、双架构的手动和自动提醒演练。旧版程序用于安装和版本核对，弹窗由带临时签名源的当前代码模拟，重启后验证新包注册的实际服务。演练与其他安装测试须串行运行。
- 切换后验收失败时脚本尝试恢复旧站点和最新版本标记。网络不可用、并发更新或进程强制终止时需人工核对远端提交、站点签名和最新版本。草稿或已上传的新版本可能留在仓库，禁止覆盖同名资产。
- 新版本测试可为 `scripts/check_clients.py` 指定 `--previous <旧版管理中心路径>`，要求旧版也有 48 项工具。测试使用临时配置，在安装、升级和回退后分别启动真实客户端。V2.1.0 到后续测试版的导出回归需将 `SAP_TEST_EXPORT_V210` 和 `SAP_TEST_EXPORT_NEXT` 设为两个管理中心的绝对路径，分别在 386 和 amd64 下运行 `go test -count=1 -v -run TestUpgradeDuringExport ./internal/sap`。

## 手动审批流程

1. 从公开 main 全新克隆，核对提交、递增版本号、更新说明和模板。完成演练及密钥恢复验证。旧的本地直接发布入口已关闭。
2. 仅在获准的 Windows 签名机上断网执行 `python -X utf8 scripts/candidate.py seal <同批bundle目录> <新候选.zip>`。核对输出的提交、版本与 ZIP SHA-256。签名不会自动证明构建来源，请独立核对构建记录。
3. 经授权后将候选 ZIP 放在临时 HTTPS 下载地址。地址、摘要和日志均可公开，禁止使用含凭据的 URL。签名私钥保留在本地。
4. 所有者在 Actions 的 Approved Windows release 选择 main，输入不带 v 的版本、URL 和小写 SHA-256。只读任务核对文件、两份签名、提交、版本、线上清单和分发树。审批前独立复核运行提交、工作流和摘要，任何不符都拒绝。
5. production 限 main，由所有者审批，允许本人审批，关闭管理员绕过。环境变量 PUBLISHER_CLIENT_ID 和环境机密 PUBLISHER_APP_PRIVATE_KEY 只供审批后的任务使用。私有 App 只安装到分发仓库，Contents 读写，Metadata 只读。新运行器重复验签后申请短期令牌，核对草稿摘要、下载和页面字节后切换 Latest。保留 .nojekyll。
6. 失败后核对提交和回退结果，勿重复上传同名资产。用本机验签后的候选重建验收目录，解至空目录后运行 scripts/stage_site.py，--signed 指向解包目录，--center、--bootstrap 和 --notices 指向同包对应文件，--out 指定新目录。验收后清除临时下载副本。

## 公网发布后验收

用本机已核验签名并生成的暂存目录执行 `python -X utf8 scripts/check_public_release.py <暂存目录> <本地V2.0.5管理中心路径>`。脚本逐字节核对公开页面、签名清单和资产，在隔离配置中按正式文件名启动引导程序，检查四客户端双架构安装、管理中心在线升级与回退。该步骤会多次下载完整安装包。若文件不一致，暂停分发，先检查部署记录、缓存和实际下载摘要。正式发布后优先使用新版本号修正问题，避免旧下载缓存与新摘要冲突。

### 发布密钥与公开边界

- 原始 Ed25519 私钥由发布人 Windows 用户的 DPAPI 保护。首次建钥只用于无公钥的新工程。丢失私钥时禁止重新初始化覆盖信任关系。
- 发布人用交互式终端运行 `python scripts/publisher_recovery.py backup <离线介质路径>`，输入独立强口令，口令与备份分别保管。用 `verify` 校验。另一受控用户在相同公钥的干净工程用 `restore` 恢复，确认挑战签名及 DPAPI 重读通过。已有密钥会拒绝覆盖。不要将口令放入命令行或对话。
- 计划轮换时发布由旧密钥签名的过渡版，内置新公钥，使用独立内部渠道下发新版引导摘要。当前单一静态清单不支持旧客户端跨过过渡版。切换后未迁移者用独立核验的新管理中心修复。若旧密钥可能泄露，停止在线更新，直接使用独立渠道重新建立信任。
- V2.1.0 已发布，保留现有标签、下载地址和资产。后续正式发布须完成全部验收及正式密钥恢复验证，使用经批准的递增版本号。通过手动审批流程生成签名清单和站点，确保 `releases/<新版本号>.txt` 与同批管理中心、引导程序及许可文件匹配。
- 首次安装由 AI 核对 GitHub 最新正式版的引导程序 digest、安装页链接与摘要、实际下载文件。发布后确认三者一致，用户无需提供校验值。网站和下载同由 GitHub 托管，摘要不能独立证明发布者身份。密钥轮换或泄露时仍按上面的独立渠道流程处理。
- 仅在明确授权后向 Fang5237/sap-mcp 的新标签 `v<新版本号>` 上传 assets 内的三个文件，再发布 pages 内的六个文件。签名按原始字节验证，禁止换行转换。排除源码、工作树、内部摘要文件、密钥、日志和截图。复核实际 HTTPS 下载、签名、摘要、首次安装与回退。清单或资源异常时停止推广并恢复上一组已验证清单及签名，已升级客户端在管理中心单独回退。
