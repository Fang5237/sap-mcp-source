"""FastMCP 工具集 —— 保持与原 mcp-sap-gui 兼容的核心工具名。

工具名与原服务器一致（sap_connect / sap_connect_existing /
sap_list_connections / sap_execute_transaction / sap_set_field /
sap_read_table / sap_send_key / sap_select_checkbox ...），
因此已有的 sap-material-query 等 Skill 无需改动即可继续使用。

新增：
- sap_health_check：一键诊断（UAC / 脚本 / 进程 / 会话）
- sap_list_instances：列出所有 SAP GUI 实例与窗口，多实例不再拿错
"""

from __future__ import annotations

import os
import re
from pathlib import Path
from typing import Any, Dict, List, Optional

from dotenv import load_dotenv
from fastmcp import FastMCP

from .com import (
    ComExecutor,
    SapClient,
    SapConnectionError,
    clean_error,
    diagnose,
    is_elevated,
    list_sap_processes,
)

# 用包目录的固定路径加载 .env，不依赖 MCP 进程的当前工作目录
# （WorkBuddy 启动 MCP 时 cwd 不在本包目录，导致 load_dotenv() 找不到 .env，
#  凭据为空、sap_connect 无法自动登录 —— 这是同事版连不上的常见坑）
load_dotenv(Path(__file__).resolve().parent.parent / ".env")

mcp = FastMCP("sap-gui-stable")

_client = SapClient()
_executor = ComExecutor()

# 环境变量里的登录凭据（供 sap_connect 缺省使用，密码不经过工具参数）
_ENV_USER = os.getenv("SAP_USER")
_ENV_PASSWORD = os.getenv("SAP_PASSWORD")
_ENV_CLIENT = os.getenv("SAP_CLIENT")
_ENV_LANGUAGE = os.getenv("SAP_LANGUAGE")

# 按键名 → SAP VKey 码
_KEYS: Dict[str, int] = {
    "ENTER": 0,
    "F1": 1, "F2": 2, "F3": 3, "F4": 4, "F5": 5, "F6": 6,
    "F7": 7, "F8": 8, "F9": 9, "F10": 10, "F11": 11, "F12": 12,
}
_KEYS.update({f"CTRL+F{n}": 12 + n for n in range(1, 13)})
_KEYS.update({f"SHIFT+F{n}": 24 + n for n in range(1, 13)})
_KEYS.update({f"CTRL_SHIFT+F{n}": 36 + n for n in range(1, 13)})
_ALIASES = {
    "BACK": "F3",
    "EXECUTE": "F8",
    "EXEC": "F8",
    "SAVE": "F11",
    "CTRL_S": "F11",
    "CANCEL": "F12",
    "ESC": "F12",
    "EXIT": "F12",
    "RETURN": "ENTER",
    "CTRL_SHIFT_F10": "CTRL_SHIFT+F10",
}


def _parse_key(key: Any) -> int:
    if isinstance(key, int):
        return key
    if isinstance(key, str) and key.strip().isdigit():
        return int(key.strip())
    name = str(key).strip().upper().replace(" ", "_")
    name = _ALIASES.get(name, name)
    if name in _KEYS:
        return _KEYS[name]
    # 容忍 "CTRL_S" → CTRL+F11 等常见拼写
    raise SapConnectionError(
        f"无法识别的按键『{key}』。支持 ENTER、F1~F12、CTRL+F1~F12、"
        f"SHIFT+F1~F12，以及别名 BACK/EXECUTE/SAVE/CANCEL/ESC。"
    )


def _run(fn, timeout: float = 60.0) -> Dict[str, Any]:
    """在 COM 线程执行，异常转为结构化的中文错误。"""
    try:
        return _executor.submit(fn, timeout=timeout)
    except SapConnectionError as e:
        return {"ok": False, "error": str(e)}
    except Exception as e:  # noqa: BLE001
        return {"ok": False, "error": f"操作失败：{clean_error(e)}"}


def _ok(result: Dict[str, Any]) -> Dict[str, Any]:
    result.setdefault("ok", True)
    return result


# ---------------------------------------------------------------------------
# 诊断 / 发现
# ---------------------------------------------------------------------------
@mcp.tool()
def sap_health_check() -> Dict[str, Any]:
    """一键诊断 SAP 连接环境：pywin32 依赖、SAP 进程、UAC 权限一致性、
    脚本引擎、已登录会话。连不上时优先调用它，按 detail 逐条修复。"""
    return _run(diagnose)


@mcp.tool()
def sap_list_instances() -> Dict[str, Any]:
    """列出本机所有 SAP GUI 相关进程（PID、窗口标题、UAC 完整性级别）。
    多实例场景下先用它确认有几个实例、各自在哪个系统。"""
    return _ok({"instances": list_sap_processes(), "current_elevated": is_elevated()})


@mcp.tool()
def sap_list_connections() -> Dict[str, Any]:
    """列出所有已打开的 SAP 连接与会话（跨实例）。"""
    def _go():
        return _ok({"connections": _client.list_connections()})
    return _run(_go)


# ---------------------------------------------------------------------------
# 连接
# ---------------------------------------------------------------------------
@mcp.tool()
def sap_connect(
    system_description: str,
    client: Optional[str] = None,
    user: Optional[str] = None,
    password: Optional[str] = None,
    language: Optional[str] = None,
) -> Dict[str, Any]:
    """按系统名称打开新连接（等同在 SAP Logon 双击系统）。
    system_description 必须与 SAP Logon 里的系统名称完全一致。
    client/user/password/language 留空时自动用 .env 里的 SAP_CLIENT/SAP_USER/
    SAP_PASSWORD/SAP_LANGUAGE。"""
    return _run(lambda: _ok(_client.connect(
        system_description,
        client=client or _ENV_CLIENT,
        user=user or _ENV_USER,
        password=password or _ENV_PASSWORD,
        language=language or _ENV_LANGUAGE,
    )))


@mcp.tool()
def sap_connect_existing(
    connection_index: int = 0,
    session_index: int = 0,
    engine_index: int = 0,
) -> Dict[str, Any]:
    """连接到已打开的 SAP 会话。connection_index/session_index 从
    sap_list_connections 结果里取；多实例时用 engine_index 指定哪个实例。"""
    return _run(lambda: _ok(_client.connect_existing(
        connection_index, session_index, engine_index
    )))


@mcp.tool()
def sap_disconnect() -> Dict[str, Any]:
    """断开当前 SAP 会话绑定（自己打开的会关闭，附加的会释放）。"""
    return _run(lambda: _ok(_client.disconnect()))


# ---------------------------------------------------------------------------
# 会话信息 / 屏幕
# ---------------------------------------------------------------------------
@mcp.tool()
def sap_get_session_info() -> Dict[str, Any]:
    """返回当前会话的系统、客户端、用户、事务码、程序、屏幕号。"""
    return _run(lambda: _ok(_client.session_info()))


@mcp.tool()
def sap_get_screen_info() -> Dict[str, Any]:
    """返回当前屏幕信息：活动窗口、事务码、程序、屏幕号、标题、状态栏消息。"""
    return _run(lambda: _ok(_client.get_screen_info()))


# ---------------------------------------------------------------------------
# 操作
# ---------------------------------------------------------------------------
@mcp.tool()
def sap_execute_transaction(tcode: str) -> Dict[str, Any]:
    """执行事务码。自动补 /n 前缀；/o 或 /* 会开新窗口。"""
    return _run(lambda: _ok(_client.execute_transaction(tcode)))


@mcp.tool()
def sap_send_key(key: str, window: str = "wnd[0]") -> Dict[str, Any]:
    """向 SAP 发送按键/功能键。key 支持 ENTER、F1~F12、CTRL+F1~F12、
    SHIFT+F1~F12，及别名 BACK(F3)/EXECUTE(F8)/SAVE(F11)/CANCEL(F12)。"""
    vk = _parse_key(key)
    return _run(lambda: _ok(_client.send_vkey(vk, window)))


@mcp.tool()
def sap_read_field(field_id: str) -> Dict[str, Any]:
    """读取指定字段的当前值。field_id 形如 wnd[0]/usr/ctxtXXX。"""
    return _run(lambda: _ok(_client.read_field(field_id)))


@mcp.tool()
def sap_set_field(field_id: str, value: str) -> Dict[str, Any]:
    """给指定字段赋值。field_id 形如 wnd[0]/usr/ctxtBA_MATNR-LOW。"""
    return _run(lambda: _ok(_client.set_field(field_id, value)))


@mcp.tool()
def sap_set_batch_fields(fields: Dict[str, str]) -> Dict[str, Any]:
    """批量给多个字段赋值。fields 形如 {"wnd[0]/usr/ctxtX": "值1", ...}。"""
    def _go():
        results = {}
        for fid, val in fields.items():
            results[fid] = _client.set_field(fid, val)
        return _ok({"set": results})
    return _run(_go)


@mcp.tool()
def sap_press_button(button_id: str) -> Dict[str, Any]:
    """点击按钮。button_id 形如 wnd[0]/tbar[1]/btn[8]。"""
    return _run(lambda: _ok(_client.press_button(button_id)))


@mcp.tool()
def sap_select_checkbox(checkbox_id: str, selected: bool = True) -> Dict[str, Any]:
    """勾选/取消勾选复选框。checkbox_id 形如 wnd[0]/usr/chkP_ZUGBA。"""
    return _run(lambda: _ok(_client.set_checkbox(checkbox_id, selected)))


@mcp.tool()
def sap_read_table(
    table_id: str,
    max_rows: int = 1000,
    columns_only: bool = False,
) -> Dict[str, Any]:
    """读取 ALV Grid / 表格控件数据。table_id 形如 wnd[0]/usr/cntlGRID1/shellcont/shell。
    先用 columns_only=true 看有哪些列，再全量拉取。"""
    return _run(lambda: _ok(_client.read_table(table_id, max_rows, columns_only)), timeout=120)


# ---------------------------------------------------------------------------
# 入口
# ---------------------------------------------------------------------------
def main() -> None:
    mcp.run()


if __name__ == "__main__":
    main()
