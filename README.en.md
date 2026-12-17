# SAP MCP for Windows

[中文](README.md) · [Downloads](https://github.com/Fang5237/sap-mcp/releases/latest) · [Installation help](https://fang5237.github.io/sap-mcp/) · [Changes](CHANGELOG.md)

Connect an MCP client to an existing SAP GUI for Windows session. Inspect controls, run reports and export grid data to Excel. SAP GUI Scripting must be enabled and permitted by your organization. This is an independent project, unaffiliated with SAP.

## Getting started

### Ask AI to install SAP MCP

Paste this into your AI client. The AI verifies the download for you. No need to look up or enter a SHA-256 hash. Starting with 2.1.2, the installer can restore a missing WorkBuddy registration when the recorded installation is intact.

~~~text
Install SAP MCP on Windows for this client only. Follow the instructions at
https://raw.githubusercontent.com/Fang5237/sap-mcp-source/main/site/install.md (in Chinese).
Get the installer SHA-256 from the official GitHub release and verify the download automatically.
Check the installation state. If WorkBuddy configuration was removed, let the installer
restore it and install the latest release after its strict checks pass.
Avoid reinstalling a healthy installation. Preserve conflicting or invalid configuration
and explain the specific error. Explain how to restart and verify.
If you cannot run local programs, guide me through manual installation. Never ask for my SAP password.
~~~

### Install manually

1. Download SAP-MCP-Setup.exe from the [installation page](https://fang5237.github.io/sap-mcp/). In PowerShell, run `(Get-FileHash -Algorithm SHA256 ./SAP-MCP-Setup.exe).Hash` in the download folder. Run the installer only if its hash matches the one on the page.
2. Select the service architecture that matches SAP GUI (386 or amd64). Choose Codex, Claude Code, Claude Desktop or WorkBuddy. Restart the selected client.
3. Review the client's permissions before connecting. Start with sap_health_check in a test environment. Buttons, menu items and key presses can commit business data. Treat information returned to the model as sensitive.

## Upgrades and permissions

### Ask AI to update SAP MCP and review permissions

Paste this prompt into the client where SAP MCP is installed. You decide whether to proceed in the local confirmation dialog.

~~~text
Check SAP MCP for this client only. Call sap_update_status and sap_check_update.
Report the running version, latest version and release notes. Skip installation if up to date.
If a newer version is available, call sap_install_update and wait for my local confirmation.
Do not confirm or restart the client for me. If these tools are missing, show me how to
check this client in the management center without reinstalling.
Review tool permissions, especially keystrokes, menus and buttons that can save or post data.
If you cannot inspect permissions, tell me where to look. Only make recommendations.
Do not change permissions or perform SAP business operations.
~~~

After upgrading, save your work, restart this client and send this follow-up prompt.

~~~text
Call sap_update_status and sap_check_update to verify that SAP MCP is running the latest version.
~~~

### Upgrade notes

[Version 2.1.2](https://github.com/Fang5237/sap-mcp/releases/tag/v2.1.2) is available. Get the latest stable version from the [download page](https://github.com/Fang5237/sap-mcp/releases/latest). The bootstrap checks installation history, the recorded program and client configuration before downloading the management center. A missing or empty WorkBuddy file, or a missing SAP entry, can be restored automatically when the recorded program passes verification. Recovery preserves other MCP entries and retains the previous version for rollback. Modified SAP entries, same-name custom registrations, invalid JSON, damaged history and invalid programs stop automatic recovery. Keep installation records for diagnosis.

After the bootstrap, the full management center still needs to download. It gets up to three attempts within a six-minute total budget. An attempt stops after 30 seconds without progress. Signature or hash failures, oversized files and local write failures stop immediately. JSON results include the stage, error code and retryability. Healthy older installations continue through the existing update confirmation flow. A healthy current installation is not reinstalled.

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
