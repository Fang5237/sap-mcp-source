# 贡献指南

请先搜索已有 Issue。报告问题时提供 Windows 与 SAP GUI 位数、客户端和服务版本、最小复现步骤、期望与实际结果。使用虚构数据和隔离配置，删除用户目录、系统标识、业务字段和截图中的敏感内容。安全问题请走[私密渠道](SECURITY.md)。

从 main 创建分支，每个 PR 聚焦一个改动。说明影响的客户端、兼容性和回退方式。新增行为需补充测试，更新工具说明并核对清单。只提交有权按 Apache-2.0 授权的内容，保留第三方许可。

在 Windows 上按 [README](README.md) 构建。涉及发布流程时串行运行以下离线检查。

~~~powershell
python -X utf8 scripts/check_publish.py
python -X utf8 scripts/check_candidate.py
~~~

不要提交构建产物、签名材料、真实配置和企业验收记录。公开分支由维护者从脱敏副本快进同步，维护者会将通过审查的贡献先纳入开发库再同步。
