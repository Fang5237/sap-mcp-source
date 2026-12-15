"""sap-gui-stable — 加固版 SAP GUI MCP 服务器。

针对原 mcp-sap-gui 连接不稳定的问题，本包的核心是 com.py 里的连接层：
多策略发现、UAC 完整性检测、多实例枚举、失效对象自动重连。
"""

__version__ = "0.1.0"
