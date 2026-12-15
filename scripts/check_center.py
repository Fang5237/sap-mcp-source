"""Exercise only the packaged management window under a disposable Windows profile."""

from release_version import VERSION
import zipfile
import ctypes
import os
import pathlib
import subprocess
import sys
import tempfile
import time

import win32con
import win32gui as gui
import win32process
import win32ui
from PIL import Image

if not ctypes.windll.user32.SetProcessDpiAwarenessContext(ctypes.c_void_p(-4)):
    ctypes.windll.user32.SetProcessDPIAware()
root = pathlib.Path(__file__).resolve().parents[1]
release = root / f"dist/SAP-GUI-Stable-v{VERSION}"


def owned(hwnd, arg):
    if win32process.GetWindowThreadProcessId(hwnd)[
        1
    ] == proc.pid and gui.IsWindowVisible(hwnd):
        arg.append(hwnd)


def wait_for(fn):
    until = time.monotonic() + 12
    while time.monotonic() < until:
        result = fn()
        if result:
            return result
        time.sleep(0.1)
    raise RuntimeError("Management center did not reach expected state")


def windows():
    result = []
    gui.EnumWindows(owned, result)
    return result


def check_navigation(main, controls):
    # Post only to the isolated management window. Never inject system-wide input.
    from ctypes import wintypes

    class ThreadInfo(ctypes.Structure):
        _fields_ = [
            ("size", wintypes.DWORD),
            ("flags", wintypes.DWORD),
            ("active", wintypes.HWND),
            ("focus", wintypes.HWND),
            ("other", wintypes.HWND * 4),
            ("caret", wintypes.RECT),
        ]

    thread, pid = win32process.GetWindowThreadProcessId(main)
    assert pid == proc.pid
    info = ThreadInfo()
    info.size = ctypes.sizeof(info)

    def focus():
        assert ctypes.windll.user32.GetGUIThreadInfo(thread, ctypes.byref(info))
        return info.focus

    viewport = next(h for h in controls if "ScrollView" in gui.GetClassName(h))
    expected = {
        h
        for h in controls
        if gui.IsWindowVisible(h)
        and gui.IsWindowEnabled(h)
        and gui.GetWindowLong(h, win32con.GWL_STYLE) & win32con.WS_TABSTOP
    }
    assert len(expected) == 16, len(expected)
    assert {
        "Codex",
        "WorkBuddy",
        "Claude",
        "安装 / 修复",
        "回退上一版",
        "卸载",
        "切换权限",
        "选择导出位置",
        "本机自检",
        "检查 SAP",
        "导出目录",
        "操作记录",
        "诊断包",
        "离线手册",
    } <= {gui.GetWindowText(h) for h in expected}
    dpi = ctypes.windll.user32.GetDpiForWindow(ctypes.c_void_p(main))
    for width, height in [(683, 330), (490, 300), (490, 270), (785, 690)]:
        gui.SetWindowPos(
            main,
            0,
            0,
            0,
            width * dpi // 96,
            height * dpi // 96,
            win32con.SWP_NOMOVE | win32con.SWP_NOZORDER,
        )
        time.sleep(0.35)
        actual = gui.GetWindowRect(main)
        assert (
            abs(actual[2] - actual[0] - width * dpi // 96) <= 1
            and abs(actual[3] - actual[1] - height * dpi // 96) <= 1
        ), actual
        assert not gui.GetWindowLong(viewport, win32con.GWL_STYLE) & win32con.WS_HSCROLL
        seen = set()
        for _ in range(len(expected) + 3):
            current = focus()
            assert current in controls, (current, expected)
            gui.PostMessage(current, win32con.WM_KEYDOWN, win32con.VK_TAB, 1)
            wait_for(lambda: focus() != current)
            time.sleep(0.05)
            now = focus()
            assert now in controls
            seen.add(now)
            x, y = gui.ClientToScreen(viewport, (0, 0))
            _, _, w, h = gui.GetClientRect(viewport)
            x_left, t, r, b = gui.GetWindowRect(now)
            assert x <= x_left < r <= x + w and y <= t < b <= y + h, (
                gui.GetClassName(now),
                gui.GetWindowText(now)[:14],
                (x_left, t, r, b),
                (x, y, w, h),
            )
            if gui.GetWindowText(now) == "离线手册":
                snapshot(main, f"center-tab-{width}.png")
            if expected <= seen:
                break
        assert expected <= seen, [gui.GetClassName(h) for h in expected - seen]
        print(
            "PASS Tab",
            len(expected),
            "controls",
            width,
            height,
            "logical pixels, DPI",
            dpi,
        )
        if height == 270:
            probe = next(h for h in expected if gui.GetWindowText(h) == "本机自检")
            gui.PostMessage(probe, win32con.BM_CLICK, 0, 0)
            deadline = time.monotonic() + 3
            while time.monotonic() < deadline:
                button = focus()
                if (
                    button
                    and gui.IsChild(main, button)
                    and gui.GetWindowText(button) == "取消检测"
                ):
                    x, y = gui.ClientToScreen(viewport, (0, 0))
                    _, _, w, h = gui.GetClientRect(viewport)
                    x_left, t, r, b = gui.GetWindowRect(button)
                    if x <= x_left < r <= x + w and y <= t < b <= y + h:
                        gui.PostMessage(button, win32con.BM_CLICK, 0, 0)
                        break
                time.sleep(0.005)
            else:
                raise AssertionError("cancel button did not receive visible focus")
            wait_for(
                lambda: (
                    focus() in expected and gui.GetClassName(focus()).lower() == "edit"
                )
            )
            assert "检测已取消" in edit_text(focus())
            print("PASS cancel local check and return focus to status")


def snapshot(hwnd, name):
    left, top, right, bottom = gui.GetWindowRect(hwnd)
    width, height = right - left, bottom - top
    dc = gui.GetWindowDC(hwnd)
    source = win32ui.CreateDCFromHandle(dc)
    target = source.CreateCompatibleDC()
    bitmap = win32ui.CreateBitmap()
    bitmap.CreateCompatibleBitmap(source, width, height)
    old = target.SelectObject(bitmap)
    try:
        if not ctypes.windll.user32.PrintWindow(hwnd, target.GetSafeHdc(), 2):
            raise RuntimeError("PrintWindow failed")
        image = Image.frombuffer(
            "RGB", (width, height), bitmap.GetBitmapBits(True), "raw", "BGRX", 0, 1
        )
        image.thumbnail((840, 720))
        image.save(root / "build" / name)
    finally:
        target.SelectObject(old)
        gui.DeleteObject(bitmap.GetHandle())
        target.DeleteDC()
        source.DeleteDC()
        gui.ReleaseDC(hwnd, dc)


(root / "build").mkdir(exist_ok=True)
with tempfile.TemporaryDirectory(prefix="sap-window-", dir=root / "build") as d:
    if "--dev" not in sys.argv:
        archive_path = pathlib.Path(str(release) + ".zip")
        release = pathlib.Path(d) / "解压 测试"
        with zipfile.ZipFile(archive_path) as z:
            z.extractall(release)
    env = dict(
        os.environ,
        USERPROFILE=d,
        HOME=d,
        LOCALAPPDATA=d,
        APPDATA=d,
        CODEX_HOME=d,
        CLAUDE_CONFIG_DIR=d,
    )
    (root / "build").mkdir(exist_ok=True)
    subprocess.run(
        [release / "安装程序.exe", "install", "-clients", "all", "-arch", "amd64"],
        env=env,
        cwd=d,
        check=True,
        stdout=subprocess.DEVNULL,
    )
    (pathlib.Path(d) / "SAPGUIStable/export-dir").write_text(d, encoding="utf8")
    proc = subprocess.Popen(
        [
            root / "build/checkcenter.exe"
            if "--dev" in sys.argv
            else release / "管理中心.exe"
        ],
        env=env,
        cwd=d,
    )
    try:
        main = wait_for(
            lambda: next(
                (h for h in windows() if "管理中心" in gui.GetWindowText(h)), None
            )
        )
        time.sleep(0.5)
        from win32api import GetMonitorInfo, MonitorFromWindow

        left, top, right, bottom = GetMonitorInfo(MonitorFromWindow(main, 2))["Work"]
        x_left, t, r, b = gui.GetWindowRect(main)
        assert left <= x_left < r <= right and top <= t < b <= bottom, (x_left, t, r, b)
        print(
            "PASS initial window",
            (x_left, t, r, b),
            "work area",
            (left, top, right, bottom),
        )
        snapshot(main, "center.png")
        controls = []
        gui.EnumChildWindows(main, owned, controls)

        def click(text):
            button = next(h for h in controls if gui.GetWindowText(h) == text)
            gui.PostMessage(button, win32con.BM_CLICK, 0, 0)

        click("切换权限")
        modal = wait_for(
            lambda: next(
                (h for h in windows() if gui.GetClassName(h) == "#32770"), None
            )
        )
        gui.PostMessage(gui.GetDlgItem(modal, win32con.IDYES), win32con.BM_CLICK, 0, 0)
        wait_for(lambda: (pathlib.Path(d) / "SAPGUIStable/readonly").exists())
        click("本机自检")
        time.sleep(0.3)

        def edit_text(h):
            length = gui.SendMessage(h, win32con.WM_GETTEXTLENGTH, 0, 0)
            buf = ctypes.create_unicode_buffer(length + 1)
            ctypes.windll.user32.SendMessageW(
                ctypes.c_void_p(h), win32con.WM_GETTEXT, length + 1, buf
            )
            return buf.value

        wait_for(
            lambda: any(
                "21 项工具" in edit_text(h)
                for h in controls
                if gui.GetClassName(h).lower() == "edit"
            )
        )
        time.sleep(0.3)
        snapshot(main, "center-check.png")
        if "--dev" not in sys.argv:
            click("安装 / 修复")
            modal = wait_for(
                lambda: next(
                    (h for h in windows() if gui.GetClassName(h) == "#32770"), None
                )
            )
            children = []
            gui.EnumChildWindows(modal, owned, children)
            msg = " ".join(edit_text(h) for h in children)
            assert "只读" in msg and "安装或修复" in msg
            gui.PostMessage(
                gui.GetDlgItem(modal, win32con.IDYES), win32con.BM_CLICK, 0, 0
            )

            def installed():
                return any(
                    "配置已更新" in edit_text(h) and "21 项工具" in edit_text(h)
                    for h in controls
                    if gui.GetClassName(h).lower() == "edit"
                )

            wait_for(installed)
            print("PASS isolated packaged manager install and automatic handshake")
        gui.SetWindowPos(
            main, 0, 0, 0, 690, 560, win32con.SWP_NOMOVE | win32con.SWP_NOZORDER
        )
        time.sleep(0.35)
        snapshot(main, "center-compact.png")
        check_navigation(main, controls)
        reports = pathlib.Path(d) / "SAPGUIStable/diagnostics"
        for answer in (win32con.IDNO, win32con.IDYES):
            click("诊断包")
            modal = wait_for(
                lambda: next(
                    (h for h in windows() if gui.GetClassName(h) == "#32770"), None
                )
            )
            gui.PostMessage(gui.GetDlgItem(modal, answer), win32con.BM_CLICK, 0, 0)
            wait_for(lambda: not gui.IsWindow(modal) and gui.IsWindowEnabled(main))
            if answer == win32con.IDNO:
                assert not list(reports.glob("*.zip"))
        report = wait_for(lambda: next(reports.glob("*.zip"), None))
        with zipfile.ZipFile(report) as archive:
            assert archive.namelist() == ["summary.txt"]
            content = archive.read("summary.txt").decode()
            assert "预期 21 项工具" in content and d not in content
        click("切换权限")
        modal = wait_for(
            lambda: next(
                (h for h in windows() if gui.GetClassName(h) == "#32770"), None
            )
        )
        gui.PostMessage(gui.GetDlgItem(modal, win32con.IDNO), win32con.BM_CLICK, 0, 0)
        wait_for(lambda: gui.IsWindowEnabled(main))
        assert (pathlib.Path(d) / "SAPGUIStable/readonly").exists()
        gui.PostMessage(main, win32con.WM_CLOSE, 0, 0)
        assert proc.wait(5) == 0
        print("PASS read-only, diagnosis preview, cancel and save")
    finally:
        if proc.poll() is None:
            proc.kill()
            proc.wait()
