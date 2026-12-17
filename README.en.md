# SAP MCP for Windows

[中文](README.md) · [Downloads](https://github.com/Fang5237/sap-mcp/releases/latest) · [Installation help](https://fang5237.github.io/sap-mcp/) · [Changes](CHANGELOG.md)

Connect an MCP client to an existing SAP GUI for Windows session. Inspect controls, run reports and export grid data to Excel. SAP GUI Scripting must be enabled and permitted by your organization. This is an independent project, unaffiliated with SAP.

## Getting started

1. Download SAP-MCP-Setup.exe or SAP-MCP.exe from the distribution repository. Verify the digest through an independent trusted channel.
2. Select the service architecture that matches SAP GUI (386 or amd64). Choose Codex, Claude Code, Claude Desktop or WorkBuddy. Restart the selected client.
3. Review the client's permissions before connecting. Start with sap_health_check in a test environment. Buttons, menu items and key presses can commit business data. Treat information returned to the model as sensitive.

Version 2.1.1 adds update prompts after active requests and exports finish. Review the release notes, defer for 24 hours or update the current client. Restart after upgrading from 2.1.0 to enable these prompts for future versions. The service exposes 48 tools. Check permissions after upgrading. Use sap_check_update to inspect the available version, sap_install_update to request a confirmed update and sap_update_status to check progress. Restart the affected client after an upgrade or rollback. Development builds may contain features absent from the latest release.

## Build on Windows

Use a fresh checkout, Go 1.26, PowerShell 7 and Python 3.11 or later.

~~~powershell
python -m pip install pywin32 Pillow cryptography
go mod verify
pwsh -NoProfile -File scripts/build.ps1
~~~

The script tests both architectures, probes MCP and packages the management center under dist. Historical upgrade tests require separate release fixtures. See [release checks](RELEASING.md), [contributing](CONTRIBUTING.md) and [security reporting](SECURITY.md).

Original code is licensed under [Apache-2.0](LICENSE). Dependencies retain their own licenses. The public history omits internal records and screenshots. Official downloads are maintained in [sap-mcp](https://github.com/Fang5237/sap-mcp).
