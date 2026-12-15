"""Exercise only the packaged management window under a disposable Windows profile."""

from release_version import VERSION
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
with tempfile.TemporaryDirectory(prefix="sap-window-",dir=root / "build") as d:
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
        wait_for(lambda: gui.IsWindowEnabled(main))
        time.sleep(0.3)
        snapshot(main, "center-check.png")
        gui.SetWindowPos(
            main, 0, 0, 0, 690, 560, win32con.SWP_NOMOVE | win32con.SWP_NOZORDER
        )
        time.sleep(0.35)
        snapshot(main, "center-compact.png")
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
    finally:
        if proc.poll() is None:
            proc.kill()
            proc.wait()
