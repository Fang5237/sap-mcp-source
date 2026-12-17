"""Exercise the native permission editor with a disposable profile and no SAP calls."""
import argparse
import ctypes
from ctypes import wintypes
import json
import os
from pathlib import Path
import subprocess
import tempfile
import time
import tomllib

import win32api
import win32con as con
import win32gui as gui
import win32process
import win32ui
from PIL import Image

ROOT = Path(__file__).resolve().parents[1]
parser = argparse.ArgumentParser()
parser.add_argument("--release", type=Path, required=True)
parser.add_argument("--exe", type=Path)
args = parser.parse_args()
if not __debug__:
    raise RuntimeError("Run without -O")
release = args.release.resolve()
executable = (args.exe or release / "管理中心.exe").resolve()
assert executable.is_file()
ctypes.windll.user32.SetProcessDpiAwarenessContext(ctypes.c_void_p(-4))


def windows():
    result = []
    gui.EnumWindows(
        lambda h, _: result.append(h)
        if win32process.GetWindowThreadProcessId(h)[1] == proc.pid and gui.IsWindowVisible(h)
        else None,
        None,
    )
    return result


def children(parent, visible=True):
    result = []
    gui.EnumChildWindows(
        parent, lambda h, _: result.append(h) if not visible or gui.IsWindowVisible(h) else None, None
    )
    return result


def wait(check, timeout=12):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if proc.poll() is not None:
            raise AssertionError(("center exited", proc.returncode))
        value = check()
        if value:
            return value
        time.sleep(0.06)
    raise AssertionError(("UI timeout", [gui.GetWindowText(h) for h in windows()]))


def window(title):
    return wait(lambda: next((h for h in windows() if title in gui.GetWindowText(h)), None))


def button(parent, text):
    return next(h for h in children(parent) if gui.GetClassName(h).lower() == "button" and gui.GetWindowText(h) == text)


def click(parent, text):
    h = button(parent, text)
    wait(lambda: gui.IsWindowEnabled(h) and gui.IsWindowEnabled(parent))
    gui.PostMessage(h, con.BM_CLICK, 0, 0)
    time.sleep(0.08)


def textedit(parent):
    return [h for h in children(parent) if gui.GetClassName(h).lower() == "edit"]


def text(h):
    n = gui.SendMessage(h, con.WM_GETTEXTLENGTH, 0, 0)
    buffer = ctypes.create_unicode_buffer(n + 1)
    ctypes.windll.user32.SendMessageW(h, con.WM_GETTEXT, n + 1, buffer)
    return buffer.value


def set_text(h, value):
    gui.SendMessage(h, con.WM_SETTEXT, 0, value)
    time.sleep(0.1)


def radios(parent):
    return [h for h in children(parent) if gui.GetClassName(h).lower() == "button" and gui.GetWindowLong(h, con.GWL_STYLE) & 15 == 9]


def select_tab(parent, index):
    tab = next(h for h in children(parent) if gui.GetClassName(h).lower() == "systabcontrol32" and gui.SendMessage(h, 0x1304, 0, 0) == 3)
    current = gui.SendMessage(tab, 0x130B, 0, 0)
    key = con.VK_RIGHT if index > current else con.VK_LEFT
    for _ in range(abs(index-current)):
        gui.SendMessage(tab, con.WM_KEYDOWN, key, 0)
        gui.SendMessage(tab, con.WM_KEYUP, key, 0)
    wait(lambda: gui.SendMessage(tab, 0x130B, 0, 0) == index)
    time.sleep(0.12)


def capture(h, name):
    left, top, right, bottom = gui.GetWindowRect(h)
    w, height = right-left, bottom-top
    dc = gui.GetWindowDC(h)
    source = win32ui.CreateDCFromHandle(dc)
    target = source.CreateCompatibleDC()
    bitmap = win32ui.CreateBitmap()
    bitmap.CreateCompatibleBitmap(source, w, height)
    old = target.SelectObject(bitmap)
    try:
        assert ctypes.windll.user32.PrintWindow(h, target.GetSafeHdc(), 2)
        Image.frombuffer("RGB", (w, height), bitmap.GetBitmapBits(True), "raw", "BGRX", 0, 1).save(ROOT / "build" / name)
    finally:
        target.SelectObject(old)
        gui.DeleteObject(bitmap.GetHandle())
        target.DeleteDC()
        source.DeleteDC()
        gui.ReleaseDC(h, dc)


def confirm_save(editor):
    click(editor, "保存并应用")
    preview = window("确认权限修改")
    assert "sap_health_check" in text(textedit(preview)[0])
    click(preview, "确认保存")
    wait(lambda: not gui.IsWindow(preview) and gui.IsWindowEnabled(editor))
    wait(lambda: any("配置已保存并回读核验" in text(h) for h in textedit(editor)))


def restore(editor):
    click(editor, "恢复上次配置")
    prompt = window("恢复上次配置")
    gui.PostMessage(gui.GetDlgItem(prompt, con.IDYES), con.BM_CLICK, 0, 0)
    wait(lambda: not gui.IsWindow(prompt) and gui.IsWindowEnabled(editor))
    wait(lambda: any("已恢复上一次权限配置" in text(h) for h in textedit(editor)))


with tempfile.TemporaryDirectory(prefix="sap-client-", dir=ROOT / "build") as temp:
    profile = Path(temp)
    env = dict(os.environ, USERPROFILE=temp, HOME=temp, LOCALAPPDATA=temp, APPDATA=temp, CODEX_HOME=str(profile / "codex"), CLAUDE_CONFIG_DIR=str(profile / "claude"))
    from center_install import install
    install(executable,profile,"all","amd64",split=True)
    files = {"workbuddy": profile / ".workbuddy/settings.json", "claude": profile / "claude/settings.json", "codex": profile / "codex/config.toml"}
    for client in ("workbuddy", "claude"):
        files[client].write_text(json.dumps({"unrelated": 73, "permissions": {"allow": ["mcp__other__read"]}}), encoding="utf8")
    original = {k: p.read_bytes() for k,p in files.items()}
    proc = subprocess.Popen([executable], env=env, cwd=temp)
    try:
        main = window("管理中心")
        # The native window can appear before the initial status refresh completes.
        wait(lambda: any("选择客户端后" in text(h) for h in textedit(main)))
        click(main, "智能体权限设置")
        editor = window("· 智能体权限设置")
        wait(lambda: len(radios(editor)) == 48 * 4)
        time.sleep(0.5)
        bounds = gui.GetWindowRect(editor)
        assert bounds[2]-bounds[0] >= 900 and bounds[3]-bounds[1] >= 700, bounds
        assert {k:p.read_bytes() for k,p in files.items()} == original
        capture(editor, "permission-center.png")
        def check_visible_controls():
            left, top, right, bottom = gui.GetWindowRect(editor)
            for h in (radios(editor)[0], button(editor, "保存并应用"), button(editor, "关闭")):
                x, y, r, b = gui.GetWindowRect(h)
                assert left <= x < r <= right and top <= y < b <= bottom, (x, y, r, b)
        check_visible_controls()
        x, y, r, b = bounds
        gui.MoveWindow(editor, x, y, r-x, min(720, b-y), True)
        time.sleep(0.4)
        check_visible_controls()
        assert gui.GetWindowRect(editor)[3] - gui.GetWindowRect(editor)[1] <= 720
        capture(editor, "permission-compact.png")
        gui.MoveWindow(editor, x, y, r-x, b-y, True)
        time.sleep(0.4)
        edits = textedit(editor)
        search = next(h for h in edits if not gui.GetWindowLong(h, con.GWL_STYLE) & con.ES_READONLY)
        set_text(search, "sap_health_check")
        wait(lambda: len(radios(editor)) == 4)
        click(editor, "允许")
        assert {k:p.read_bytes() for k,p in files.items()} == original
        select_tab(editor, 1)
        assert gui.SendMessage(button(editor, "跟随默认"), con.BM_GETCHECK, 0, 0) == 1
        select_tab(editor, 0)
        assert gui.SendMessage(button(editor, "允许"), con.BM_GETCHECK, 0, 0) == 1
        click(editor, "查看修改详情")
        preview = window("权限修改详情")
        assert "sap_health_check" in text(textedit(preview)[0])
        click(preview, "取消")
        wait(lambda: not gui.IsWindow(preview))
        confirm_save(editor)
        assert "mcp__sap-gui-stable__sap_health_check" in json.loads(files["workbuddy"].read_text())["permissions"]["allow"]
        restore(editor)
        assert files["workbuddy"].read_bytes() == original["workbuddy"]
        print("PASS 48 tools, search, draft retention, preview, native save and restore")
        click(editor, "询问")
        click(editor, "同步至其他客户端")
        click(editor, "Codex")
        click(editor, "Claude Code")
        confirm_save(editor)
        for client in ("workbuddy", "claude"):
            obj = json.loads(files[client].read_text())
            assert obj["unrelated"] == 73
            assert obj["permissions"]["allow"] == ["mcp__other__read"]
            assert "mcp__sap-gui-stable__sap_health_check" in obj["permissions"]["ask"]
        assert tomllib.loads(files["codex"].read_text())["mcp_servers"]["sap-gui-stable"]["tools"]["sap_health_check"]["approval_mode"] == "prompt"
        click(editor, "同步至其他客户端")
        for i, client in enumerate(("workbuddy", "codex", "claude")):
            select_tab(editor, i)
            restore(editor)
            assert files[client].read_bytes() == original[client]
        print("PASS three-client native permission synchronization and exact restoration")
        select_tab(editor, 0)
        click(editor, "拒绝")
        external = json.loads(files["workbuddy"].read_text())
        external["externalEdit"] = 19
        files["workbuddy"].write_text(json.dumps(external), encoding="utf8")
        changed = files["workbuddy"].read_bytes()
        click(editor, "保存并应用")
        preview = window("确认权限修改")
        click(preview, "确认保存")
        wait(lambda: any("保存未完成" in text(h) for h in textedit(editor)))
        assert files["workbuddy"].read_bytes() == changed
        print("PASS external configuration edits rejected without overwriting")
        for answer in (con.IDNO, con.IDYES):
            click(editor, "关闭")
            prompt = window("尚未保存")
            gui.PostMessage(gui.GetDlgItem(prompt, answer), con.BM_CLICK, 0, 0)
            wait(lambda: not gui.IsWindow(prompt))
            if answer == con.IDNO:
                assert gui.IsWindow(editor)
        wait(lambda: not gui.IsWindow(editor))
        assert files["workbuddy"].read_bytes() == changed
        print("PASS compact layout, cancel closing, discard unsaved draft")
    finally:
        if proc.poll() is None:
            proc.kill()
            proc.wait()
