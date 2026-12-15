"""SAP GUI 连接层 —— 加固版。

针对原 mcp-sap-gui 连不上的核心问题做了四件事：

1. **多策略发现**：优先枚举 ROT 找到所有 SAPGUI 实例；失败则退回
   ``GetObject("SAPGUI")``，再退回 ``GetObject("SAPGUI.ScriptingEngine")``。
2. **UAC 完整性检测**：显式对比 WorkBuddy/MCP 进程与 SAP GUI 进程的
   完整性级别，级别不一致时给出精确的中文修复指引（COM ROT 跨 UAC
   隔离不可见，这是"同事连不上"的头号原因）。
3. **多实例枚举**：列出所有 sapgui.exe/saplogon.exe 进程 + 窗口标题 +
   完整性级别，并支持按实例序号连接，避免拿到僵尸实例。
4. **失效自动重连**：捕获 RPC_E_DISCONNECTED / RPC_S_SERVER_UNAVAILABLE
   等断连错误码，自动作废缓存的 COM 对象，下次调用重新发现。

所有 COM 调用被串行化到单条工作线程（SAP GUI COM 是套间线程模型，
并发访问会互相踩踏），并在该线程上 CoInitialize。
"""

from __future__ import annotations

import ctypes
import logging
import re
import threading
import time
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass, field
from typing import Any, Callable, Dict, List, Optional

logger = logging.getLogger("sap_gui_stable.com")

# ---------------------------------------------------------------------------
# 错误码
# ---------------------------------------------------------------------------
# 断连类（作废缓存后重连）
_DISCONNECT_HRESULTS = {
    0x80010108,  # RPC_E_DISCONNECTED
    0x800706BA,  # RPC_S_SERVER_UNAVAILABLE
    0x800706BE,  # RPC_S_CALL_FAILED
    0x800706BF,  # RPC_S_CALL_FAILED_DNE
}
# 瞬时类（等一会重试即可）
_TRANSIENT_HRESULTS = {
    0x80010001,  # RPC_E_CALL_REJECTED
    0x80010105,  # RPC_E_SERVERFAULT
    0x8001010F,  # RPC_E_SERVERCALL_RETRYLATER
    0x80004004,  # E_ABORT
}

# UAC 完整性级别 RID
_INTEGRITY_NAMES = {
    0x0000: "Untrusted",
    0x1000: "Low",
    0x2000: "Medium",
    0x3000: "High",
    0x4000: "System",
}

_SAP_PROCESS_NAMES = ("sapgui.exe", "saplogon.exe", "saplgpad.exe")


class SapConnectionError(Exception):
    """连接层错误，message 已经是面向用户的中文，可直接返回。"""


def _co_init() -> None:
    """在当前线程初始化 COM（STA）。重复调用安全。"""
    try:
        import pythoncom

        pythoncom.CoInitialize()
    except Exception:
        pass


def _hresult_of(exc: BaseException) -> Optional[int]:
    hr = getattr(exc, "hresult", None)
    if isinstance(hr, int):
        return hr
    if getattr(exc, "args", None) and isinstance(exc.args[0], int):
        return exc.args[0]
    return None


def clean_error(exc: BaseException) -> str:
    """把异常转成干净的中文可读信息，去掉 COM 原始噪声。

    pywin32 的 com_error 里，args[2] 是 (error_code, source, description,
    help_file, help_context, scode) 的 6 元组，真正有用的是 description。
    """
    try:
        import pywintypes

        if isinstance(exc, pywintypes.com_error):
            excepinfo = exc.args[2] if len(exc.args) > 2 else None
            if isinstance(excepinfo, tuple) and len(excepinfo) >= 3:
                desc = excepinfo[2]
                source = excepinfo[1] if len(excepinfo) >= 2 else ""
                if desc:
                    return f"{desc}" + (f"（来源：{source}）" if source else "")
    except Exception:
        pass
    msg = str(exc).strip()
    return msg if msg else "未知错误"


def _is_disconnect(exc: BaseException) -> bool:
    return _hresult_of(exc) in _DISCONNECT_HRESULTS


def _is_transient(exc: BaseException) -> bool:
    return _hresult_of(exc) in _TRANSIENT_HRESULTS


# ---------------------------------------------------------------------------
# UAC 完整性检测
# ---------------------------------------------------------------------------
def is_elevated() -> bool:
    """当前进程是否以管理员权限运行。"""
    try:
        return bool(ctypes.windll.shell32.IsUserAnAdmin())
    except Exception:
        return False


def _process_integrity(pid: int) -> str:
    """返回指定 PID 的完整性级别名（Medium/High/...）。失败返回 '?'。"""
    try:
        PROCESS_QUERY_LIMITED_INFORMATION = 0x1000
        TOKEN_QUERY = 0x0008
        TokenIntegrityLevel = 25
        import struct

        kernel32 = ctypes.windll.kernel32
        advapi32 = ctypes.windll.advapi32

        h = kernel32.OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, False, pid)
        if not h:
            return "?"
        tok = ctypes.wintypes.HANDLE()
        if not advapi32.OpenProcessToken(h, TOKEN_QUERY, ctypes.byref(tok)):
            kernel32.CloseHandle(h)
            return "?"
        size = ctypes.wintypes.DWORD()
        advapi32.GetTokenInformation(tok, TokenIntegrityLevel, None, 0, ctypes.byref(size))
        buf = ctypes.create_string_buffer(size.value)
        advapi32.GetTokenInformation(tok, TokenIntegrityLevel, buf, size, ctypes.byref(size))
        rid = struct.unpack("<I", buf.raw[size.value - 4:size.value])[0]
        kernel32.CloseHandle(tok)
        kernel32.CloseHandle(h)
        return _INTEGRITY_NAMES.get(rid, hex(rid))
    except Exception:
        return "?"


def list_sap_processes() -> List[Dict[str, Any]]:
    """枚举 SAP GUI 相关进程（PID、窗口标题、完整性级别）。

    只返回 sapgui/saplogon/saplgpad 进程本身，不混入其他窗口。
    """
    # 1. 先拿到所有 SAP 进程 PID → 进程名
    sap_pids: Dict[int, str] = {}
    try:
        import subprocess

        out = subprocess.check_output("tasklist /FO CSV /NH", shell=True).decode("gbk", "ignore")
        for line in out.splitlines():
            parts = [p.strip('"') for p in line.split('","')]
            if len(parts) >= 2 and parts[0].lower() in _SAP_PROCESS_NAMES:
                try:
                    sap_pids[int(parts[1])] = parts[0]
                except ValueError:
                    continue
    except Exception:
        pass

    if not sap_pids:
        return []

    # 2. 只收集这些 PID 的可见窗口标题
    titles: Dict[int, List[str]] = {}
    try:
        import win32gui
        import win32process

        def _cb(hwnd: int, _extra: Any) -> None:
            try:
                if not win32gui.IsWindowVisible(hwnd):
                    return
                _, pid = win32process.GetWindowThreadProcessId(hwnd)
                if pid in sap_pids:
                    titles.setdefault(pid, []).append(win32gui.GetWindowText(hwnd))
            except Exception:
                pass

        win32gui.EnumWindows(_cb, None)
    except Exception as e:
        logger.debug("EnumWindows failed: %s", e)

    result: List[Dict[str, Any]] = []
    for pid, name in sap_pids.items():
        wins = titles.get(pid, [])
        if wins:
            for w in wins:
                result.append(
                    {"pid": pid, "name": name, "window": w, "integrity": _process_integrity(pid)}
                )
        else:
            result.append(
                {"pid": pid, "name": name, "window": "", "integrity": _process_integrity(pid)}
            )
    return result


def check_uac_mismatch() -> Optional[str]:
    """返回 UAC 不一致的中文说明，一致则返回 None。"""
    me_high = is_elevated()
    sap_high: Optional[bool] = None
    for p in list_sap_processes():
        if p["integrity"] in ("High", "System"):
            sap_high = True
            break
        if p["integrity"] in ("Medium", "Low"):
            sap_high = False
    if sap_high is None:
        return None
    if me_high != sap_high:
        my_level = "管理员(High)" if me_high else "普通(Medium)"
        sap_level = "管理员(High)" if sap_high else "普通(Medium)"
        return (
            f"检测到 UAC 权限不一致：当前 WorkBuddy/MCP 进程是【{my_level}】权限，"
            f"而 SAP GUI 是【{sap_level}】权限。Windows 的 COM 运行对象表(ROT)跨 "
            f"UAC 完整性级别不可见，因此拿不到 SAP GUI 对象。\n"
            f"解决办法（二选一）：\n"
            f"  ① 用与 SAP GUI 相同的权限重启 WorkBuddy：若 SAP 是普通权限，就以普通权限 "
            f"运行 WorkBuddy（不要右键'以管理员身份运行'）；\n"
            f"  ② 用与 WorkBuddy 相同的权限重启 SAP GUI：关掉 SAP Logon 后，右键"
            f"'以管理员身份运行'（若 WorkBuddy 是管理员）。\n"
            f"两边权限统一后即可连接。"
        )
    return None


# ---------------------------------------------------------------------------
# SAPGUI 对象发现
# ---------------------------------------------------------------------------
def _enum_rot_sapgui() -> List[Any]:
    """尽力枚举 ROT 里所有 SAPGUI 脚本引擎对象。"""
    engines: List[Any] = []
    try:
        import pythoncom
        from win32com.client import Dispatch

        rot = pythoncom.GetRunningObjectTable()
        enum = rot.EnumRunning()
        while True:
            monikers = enum.Next(16)
            if not monikers:
                break
            for mk in monikers:
                try:
                    dn = mk.GetDisplayName(None, None)
                except Exception:
                    continue
                if not dn or "sapgui" not in str(dn).lower():
                    continue
                try:
                    obj = rot.GetObject(mk)
                    if obj is not None:
                        engines.append(obj)
                except Exception:
                    continue
    except Exception as e:
        logger.debug("ROT enumeration unavailable: %s", e)
    return engines


def _getobject_fallbacks() -> List[Any]:
    """顺序尝试几种 GetObject 名字。"""
    import win32com.client

    candidates: List[Any] = []
    for name in ("SAPGUI", "SAPGUI.ScriptingEngine"):
        try:
            obj = win32com.client.GetObject(name)
            if obj is not None:
                candidates.append(obj)
        except Exception:
            continue
    return candidates


def discover_sapgui_objects() -> List[Any]:
    """返回所有可用的 SAPGUI 自动化对象（去重）。"""
    _co_init()
    found: List[Any] = []
    ids: set[int] = set()

    def _add(o: Any) -> None:
        try:
            oid = id(o)
            if oid in ids:
                return
            ids.add(oid)
            found.append(o)
        except Exception:
            pass

    for o in _enum_rot_sapgui():
        _add(o)
    for o in _getobject_fallbacks():
        _add(o)
    return found


# ---------------------------------------------------------------------------
# 会话绑定
# ---------------------------------------------------------------------------
@dataclass
class SapBinding:
    """一条已绑定 SAP 会话的连接信息。"""

    engine: Any = None
    application: Any = None
    connection: Any = None
    session: Any = None
    owns_session: bool = False
    engine_index: int = 0
    connected_at: float = field(default_factory=time.monotonic)

    @property
    def is_connected(self) -> bool:
        return self.session is not None


class SapClient:
    """封装一条 SAP GUI 会话绑定，带失效自动重连。"""

    def __init__(self) -> None:
        self._binding: Optional[SapBinding] = None
        self._lock = threading.RLock()

    # -- 底层 ---------------------------------------------------------------
    def _invalidate(self) -> None:
        """作废缓存对象，下次调用重新发现。"""
        self._binding = None

    def _require_binding(self) -> SapBinding:
        if self._binding is None:
            raise SapConnectionError(
                "尚未连接 SAP。请先调用 sap_connect 或 sap_connect_existing。"
            )
        return self._binding

    def _call(self, fn: Callable[[], Any]) -> Any:
        """执行一次 COM 操作，带瞬时重试与断连自动恢复。"""
        last: Optional[BaseException] = None
        for attempt in range(4):
            try:
                return fn()
            except Exception as e:  # noqa: BLE001
                if _is_transient(e) and attempt < 3:
                    time.sleep(0.25 * (2**attempt))
                    last = e
                    continue
                if _is_disconnect(e):
                    logger.warning("SAP 会话断开，作废缓存后需重连：%s", e)
                    self._invalidate()
                raise
        if last is not None:
            raise last
        raise RuntimeError("unreachable")

    # -- 连接 ---------------------------------------------------------------
    def connect(
        self,
        system_description: str,
        client: Optional[str] = None,
        user: Optional[str] = None,
        password: Optional[str] = None,
        language: Optional[str] = None,
    ) -> Dict[str, Any]:
        _co_init()
        mismatch = check_uac_mismatch()
        if mismatch:
            raise SapConnectionError(mismatch)

        apps = self._get_applications()
        if not apps:
            raise SapConnectionError(self._no_sap_gui_message())

        last_err: Optional[Exception] = None
        for app in apps:
            try:
                conn = app.OpenConnection(system_description, True)
                if conn is None:
                    continue
                sess = conn.Children(0)
                if sess is None:
                    continue
                self._binding = SapBinding(
                    engine=None, application=app, connection=conn, session=sess, owns_session=True
                )
                if client:
                    self._safe_set("wnd[0]/usr/txtRSYST-MANDT", str(client))
                if user:
                    self._safe_set("wnd[0]/usr/txtRSYST-BNAME", user)
                if password:
                    self._safe_set("wnd[0]/usr/pwdRSYST-BCODE", password)
                if language:
                    self._safe_set("wnd[0]/usr/txtRSYST-LANGU", language)
                if password is not None:
                    self.send_vkey(0)  # Enter
                return self.session_info()
            except Exception as e:  # noqa: BLE001
                last_err = e
                self._binding = None
                continue

        detail = f"：{last_err}" if last_err else ""
        raise SapConnectionError(
            f"打开系统连接失败，请确认 SAP Logon 里系统名称为『{system_description}』且已配置好。{detail}"
        )

    def connect_existing(
        self, connection_index: int = 0, session_index: int = 0, engine_index: int = 0
    ) -> Dict[str, Any]:
        _co_init()
        mismatch = check_uac_mismatch()
        if mismatch:
            raise SapConnectionError(mismatch)

        apps = self._get_applications()
        if not apps:
            raise SapConnectionError(self._no_sap_gui_message())
        if engine_index >= len(apps):
            raise SapConnectionError(
                f"实例序号 {engine_index} 超出范围（共 {len(apps)} 个 SAPGUI 实例，从 0 开始）。"
            )
        app = apps[engine_index]
        try:
            if app.Children.Count == 0:
                raise SapConnectionError(
                    "当前没有已打开的 SAP 会话。请先在 SAP Logon 里双击系统登录并停留在一个会话界面。"
                )
            if connection_index >= app.Children.Count:
                raise SapConnectionError(
                    f"连接序号 {connection_index} 超出范围（当前有 {app.Children.Count} 个连接）。"
                )
            conn = app.Children(connection_index)
            if session_index >= conn.Children.Count:
                raise SapConnectionError(
                    f"会话序号 {session_index} 超出范围（该连接有 {conn.Children.Count} 个会话）。"
                )
            sess = conn.Children(session_index)
            self._binding = SapBinding(
                engine=None, application=app, connection=conn, session=sess, owns_session=False,
                engine_index=engine_index,
            )
            return self.session_info()
        except SapConnectionError:
            raise
        except Exception as e:  # noqa: BLE001
            raise SapConnectionError(f"连接已有会话失败：{e}")

    def disconnect(self) -> Dict[str, Any]:
        b = self._binding
        if b is None:
            return {"disconnected": False, "reason": "没有活动连接"}
        try:
            if b.owns_session and b.connection is not None and b.session is not None:
                try:
                    b.connection.CloseSession(b.session.Id)
                except Exception:
                    pass
        finally:
            self._binding = None
        return {"disconnected": True}

    # -- 发现辅助 -----------------------------------------------------------
    def _get_applications(self) -> List[Any]:
        """返回所有可用 GuiApplication（GetScriptingEngine）。"""
        apps: List[Any] = []
        for obj in discover_sapgui_objects():
            try:
                eng = obj.GetScriptingEngine
                if eng is not None and eng not in apps:
                    apps.append(eng)
            except Exception:
                continue
        return apps

    @staticmethod
    def _no_sap_gui_message() -> str:
        return (
            "找不到 SAP GUI 脚本引擎。请依次检查：\n"
            "① SAP Logon 是否已启动并至少登录了一个会话；\n"
            "② 脚本是否已开启：SAP GUI 会话内 Alt+F12 → 选项 → 可访问性与脚本 → 脚本 "
            "→ 勾选『启用脚本』（服务端还需 Basis 开启参数 sapgui/user_scripting=TRUE）；\n"
            "③ UAC 权限是否一致（用 sap_health_check 可一键诊断）。"
        )

    # -- 会话信息 -----------------------------------------------------------
    def session_info(self) -> Dict[str, Any]:
        b = self._require_binding()

        def _go():
            info = b.session.Info
            return {
                "system": info.SystemName,
                "system_number": str(info.SystemNumber),
                "client": info.Client,
                "user": info.User,
                "language": info.Language,
                "transaction": info.Transaction,
                "program": info.Program,
                "screen_number": info.ScreenNumber,
                "session_number": info.SessionNumber,
            }

        return self._call(_go)

    def list_connections(self) -> List[Dict[str, Any]]:
        _co_init()
        apps = self._get_applications()
        if not apps:
            return []
        result: List[Dict[str, Any]] = []
        for ei, app in enumerate(apps):
            try:
                for ci in range(app.Children.Count):
                    conn = app.Children(ci)
                    desc = ""
                    try:
                        desc = conn.Description
                    except Exception:
                        try:
                            desc = conn.ConnectionString
                        except Exception:
                            desc = f"连接 {ci}"
                    sessions = []
                    for si in range(conn.Children.Count):
                        try:
                            sess = conn.Children(si)
                            info = sess.Info
                            sessions.append(
                                {
                                    "index": si,
                                    "id": getattr(sess, "Id", ""),
                                    "user": info.User,
                                    "transaction": info.Transaction,
                                    "system": info.SystemName,
                                    "client": info.Client,
                                }
                            )
                        except Exception:
                            sessions.append({"index": si, "error": "无法读取会话"})
                    result.append(
                        {
                            "engine_index": ei,
                            "connection_index": ci,
                            "description": desc,
                            "session_count": conn.Children.Count,
                            "sessions": sessions,
                        }
                    )
            except Exception:
                continue
        return result

    # -- 基本操作 -----------------------------------------------------------
    def get_screen_info(self) -> Dict[str, Any]:
        b = self._require_binding()

        def _go():
            info = b.session.Info
            active_wnd = "wnd[0]"
            try:
                aw = b.session.ActiveWindow
                if aw is not None:
                    raw = aw.Id
                    m = re.search(r"(wnd\[\d+\].*)$", str(raw))
                    active_wnd = m.group(1) if m else "wnd[0]"
            except Exception:
                pass
            title = ""
            try:
                title = b.session.findById(active_wnd).Text
            except Exception:
                pass
            status = {}
            for wnd in (active_wnd, "wnd[0]"):
                try:
                    sbar = b.session.findById(f"{wnd}/sbar")
                    status["text"] = sbar.Text
                    for attr, key in (
                        ("MessageType", "message_type"),
                        ("MessageId", "message_id"),
                        ("MessageNumber", "message_number"),
                    ):
                        try:
                            status[key] = getattr(sbar, attr)
                        except Exception:
                            status[key] = ""
                    break
                except Exception:
                    continue
            return {
                "active_window": active_wnd,
                "transaction": info.Transaction,
                "program": info.Program,
                "screen_number": info.ScreenNumber,
                "title": title,
                "message": status.get("text"),
                "message_type": status.get("message_type", ""),
                "message_id": status.get("message_id", ""),
                "message_number": status.get("message_number", ""),
            }

        return self._call(_go)

    def execute_transaction(self, tcode: str) -> Dict[str, Any]:
        b = self._require_binding()
        tcode = tcode.strip()
        if not tcode:
            raise SapConnectionError("事务码不能为空。")

        def _go():
            plain = tcode
            upper = tcode.upper()
            opens_new = upper.startswith("/O") or upper.startswith("/*")
            prev_id = getattr(b.session, "Id", "")
            prev_count = None
            if opens_new and b.connection is not None:
                try:
                    prev_count = b.connection.Children.Count
                except Exception:
                    prev_count = None
            if opens_new:
                b.session.findById("wnd[0]/tbar[0]/okcd").text = tcode
                b.session.findById("wnd[0]").sendVKey(0)
                self._rebind_new_session(prev_id, prev_count)
            else:
                if plain.upper().startswith("/N"):
                    plain = plain[2:]
                try:
                    b.session.StartTransaction(plain)
                except Exception:
                    b.session.findById("wnd[0]/tbar[0]/okcd").text = tcode
                    b.session.findById("wnd[0]").sendVKey(0)
            return self.get_screen_info()

        return self._call(_go)

    def _rebind_new_session(self, prev_id: str, prev_count: Optional[int]) -> None:
        b = self._binding
        if b is None:
            return
        try:
            active = b.application.ActiveSession
            aid = getattr(active, "Id", None)
            if aid and aid != prev_id:
                for ci in range(b.application.Children.Count):
                    conn = b.application.Children(ci)
                    for si in range(conn.Children.Count):
                        sess = conn.Children(si)
                        if getattr(sess, "Id", "") == aid:
                            b.connection = conn
                            b.session = sess
                            return
        except Exception:
            pass
        if b.connection is not None and prev_count is not None:
            try:
                if b.connection.Children.Count > prev_count:
                    b.session = b.connection.Children(b.connection.Children.Count - 1)
            except Exception:
                pass

    def send_vkey(self, key: int, window: str = "wnd[0]") -> Dict[str, Any]:
        b = self._require_binding()

        def _go():
            b.session.findById(window).sendVKey(key)
            return self.get_screen_info()

        return self._call(_go)

    def set_field(self, field_id: str, value: str) -> Dict[str, Any]:
        b = self._require_binding()

        def _go():
            b.session.findById(field_id).text = value
            return {"field_id": field_id, "set": True}

        return self._call(_go)

    def read_field(self, field_id: str) -> Dict[str, Any]:
        b = self._require_binding()

        def _go():
            val = b.session.findById(field_id).text
            return {"field_id": field_id, "value": val}

        return self._call(_go)

    def press_button(self, button_id: str) -> Dict[str, Any]:
        b = self._require_binding()

        def _go():
            b.session.findById(button_id).press()
            return self.get_screen_info()

        return self._call(_go)

    def set_checkbox(self, checkbox_id: str, selected: bool = True) -> Dict[str, Any]:
        b = self._require_binding()

        def _go():
            b.session.findById(checkbox_id).selected = selected
            return {"checkbox_id": checkbox_id, "selected": selected}

        return self._call(_go)

    def read_table(
        self,
        table_id: str,
        max_rows: int = 1000,
        columns_only: bool = False,
    ) -> Dict[str, Any]:
        """读取 ALV Grid (GuiGridView) 或经典表格控件 (GuiTableControl)。

        自动识别类型；ALV 会滚动 firstVisibleRow 逐屏渲染，避免屏外行
        取到占位符；表格控件从首行单元格取字段名、从 Columns 取标题。
        """
        b = self._require_binding()

        def _go():
            grid = b.session.findById(table_id)
            is_tc = getattr(grid, "Type", "") == "GuiTableControl"
            if is_tc:
                return self._read_table_control(grid, table_id, max_rows, columns_only)
            return self._read_alv_grid(grid, table_id, max_rows, columns_only)

        return self._call(_go)

    @staticmethod
    def _read_cell_value(cell: Any) -> Any:
        """按控件类型读取单元格值。"""
        try:
            ctype = getattr(cell, "Type", "")
            if ctype == "GuiCheckBox":
                return bool(cell.Selected)
            if ctype == "GuiComboBox":
                return getattr(cell, "Key", cell.Text)
            return cell.Text
        except Exception:
            return None

    def _read_alv_grid(self, grid: Any, table_id: str, max_rows: int, columns_only: bool) -> Dict[str, Any]:
        result: Dict[str, Any] = {"table_id": table_id, "table_type": "GuiGridView"}
        # 列名与标题
        columns: List[str] = []
        column_info: List[Dict[str, Any]] = []
        try:
            for i in range(grid.ColumnCount):
                col = grid.ColumnOrder(i)
                columns.append(col)
                try:
                    title = grid.GetDisplayedColumnTitle(col)
                except Exception:
                    title = col
                column_info.append({"name": col, "title": title})
        except Exception:
            pass
        result["columns"] = columns
        result["column_info"] = column_info
        try:
            result["total_rows"] = grid.RowCount
        except Exception:
            result["total_rows"] = 0
        if columns_only:
            return result
        # 逐屏渲染读取
        try:
            visible = int(grid.VisibleRowCount)
        except Exception:
            visible = 0
        if visible < 1:
            visible = 1
        data: List[Dict[str, Any]] = []
        row = 0
        end_row = min(max_rows, result["total_rows"])
        while row < end_row:
            try:
                grid.firstVisibleRow = row
            except Exception:
                pass
            window_end = min(row + visible, end_row)
            for r in range(row, window_end):
                row_data: Dict[str, Any] = {}
                for col in columns:
                    try:
                        row_data[col] = grid.GetCellValue(r, col)
                    except Exception:
                        row_data[col] = None
                row_data["_absolute_row_index"] = r
                data.append(row_data)
            row = window_end
        result["rows_returned"] = len(data)
        result["data"] = data
        return result

    def _read_table_control(self, table: Any, table_id: str, max_rows: int, columns_only: bool) -> Dict[str, Any]:
        result: Dict[str, Any] = {"table_id": table_id, "table_type": "GuiTableControl"}
        try:
            col_count = table.Columns.Count
        except Exception:
            col_count = 0
        # 首行单元格字段名
        cell_names: List[Optional[str]] = []
        for i in range(col_count):
            name = None
            try:
                cell = table.GetCell(0, i)
                name = getattr(cell, "Name", None)
            except Exception:
                pass
            cell_names.append(name)
        column_info: List[Dict[str, Any]] = []
        for i in range(col_count):
            info: Dict[str, Any] = {"index": i}
            try:
                col = table.Columns(i)
                try:
                    info["title"] = col.Title
                except Exception:
                    info["title"] = ""
            except Exception:
                info["title"] = ""
            info["name"] = cell_names[i] or info.get("title") or f"col_{i}"
            column_info.append(info)
        result["columns"] = [c["name"] for c in column_info]
        result["column_info"] = column_info
        try:
            result["total_rows"] = table.RowCount
        except Exception:
            result["total_rows"] = 0
        if columns_only:
            return result
        data: List[Dict[str, Any]] = []
        for r in range(min(max_rows, result["total_rows"])):
            row_data: Dict[str, Any] = {}
            for c in range(col_count):
                try:
                    row_data[column_info[c]["name"]] = self._read_cell_value(table.GetCell(r, c))
                except Exception:
                    row_data[column_info[c]["name"]] = None
            # 全空行提前终止（表格控件常有填充行）
            if all(v in (None, "", False) for v in row_data.values()):
                break
            row_data["_absolute_row_index"] = r
            data.append(row_data)
        result["rows_returned"] = len(data)
        result["data"] = data
        return result

    # -- 内部 ---------------------------------------------------------------
    def _safe_set(self, field_id: str, value: str) -> bool:
        try:
            self._binding.session.findById(field_id).text = value
            return True
        except Exception:
            return False


# ---------------------------------------------------------------------------
# COM 串行执行器（单线程，套间线程模型）
# ---------------------------------------------------------------------------
class ComExecutor:
    """所有 COM 调用串行化到单条工作线程。"""

    def __init__(self) -> None:
        self._executor = ThreadPoolExecutor(max_workers=1, thread_name_prefix="sap-com")
        self._ready = threading.Event()
        self._executor.submit(self._bootstrap)
        self._ready.wait(timeout=10)

    def _bootstrap(self) -> None:
        _co_init()
        self._ready.set()

    def submit(self, fn: Callable[[], Any], timeout: float = 60.0) -> Any:
        fut = self._executor.submit(fn)
        try:
            return fut.result(timeout=timeout)
        except TimeoutError:
            raise SapConnectionError(
                "SAP 操作超时（可能会话正忙或脚本未响应）。请检查 SAP 会话状态后重试。"
            )

    def shutdown(self) -> None:
        self._executor.shutdown(wait=False)


# ---------------------------------------------------------------------------
# 健康检查
# ---------------------------------------------------------------------------
def diagnose() -> Dict[str, Any]:
    """完整健康检查，返回结构化结果（供 sap_health_check 与 sap_diag.py 复用）。"""
    report: Dict[str, Any] = {"checks": [], "ok": True, "summary": ""}

    def add(name: str, ok: bool, detail: str) -> None:
        report["checks"].append({"item": name, "ok": ok, "detail": detail})
        if not ok:
            report["ok"] = False

    # 1. pywin32
    try:
        import win32com.client  # noqa: F401
        import pythoncom  # noqa: F401

        add("pywin32 依赖", True, "已安装")
    except Exception as e:
        add("pywin32 依赖", False, f"未安装或不可用：{e}")

    # 2. SAP 进程
    procs = list_sap_processes()
    if procs:
        pids = sorted({p["pid"] for p in procs})
        add("SAP GUI 进程", True, f"检测到 SAP 进程 PID={pids}（共 {len(procs)} 个窗口）")
    else:
        add("SAP GUI 进程", False, "未检测到 sapgui/saplogon 进程，请先启动 SAP Logon 并登录一个会话")
    report["sap_processes"] = procs

    # 3. UAC 一致性
    mismatch = check_uac_mismatch()
    if mismatch:
        add("UAC 权限一致性", False, mismatch)
    else:
        me = "管理员(High)" if is_elevated() else "普通(Medium)"
        add("UAC 权限一致性", True, f"当前进程权限：{me}；未检测到与 SAP 进程不一致")

    # 4. SAPGUI 对象发现
    try:
        objs = discover_sapgui_objects()
        if objs:
            add("SAPGUI 脚本引擎", True, f"找到 {len(objs)} 个脚本引擎对象")
        else:
            add(
                "SAPGUI 脚本引擎",
                False,
                "找不到 SAPGUI 对象。若进程已启动且权限一致，多半是脚本未开启："
                "SAP 会话内 Alt+F12 → 选项 → 脚本 → 勾选『启用脚本』；"
                "服务端还需 sapgui/user_scripting=TRUE（PRD 通常被禁用）。",
            )
    except Exception as e:
        add("SAPGUI 脚本引擎", False, f"发现失败：{e}")

    # 5. 会话数量
    try:
        apps = []
        for obj in discover_sapgui_objects():
            try:
                eng = obj.GetScriptingEngine
                if eng is not None:
                    apps.append(eng)
            except Exception:
                continue
        total = 0
        for app in apps:
            try:
                total += app.Children.Count
            except Exception:
                pass
        if total > 0:
            add("SAP 会话", True, f"共 {total} 个已打开的连接")
        else:
            add("SAP 会话", False, "SAP Logon 已启动但没有已登录会话，请双击系统登录")
    except Exception:
        add("SAP 会话", False, "无法枚举会话")

    if report["ok"]:
        report["summary"] = "全部检查通过，可正常连接 SAP。"
    else:
        report["summary"] = "存在未通过的检查项，请按上面的『detail』逐条修复。"
    return report
