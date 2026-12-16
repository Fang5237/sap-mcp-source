"""Exercise only the packaged management window under a disposable Windows profile."""

from release_version import VERSION, distribution_parser
import zipfile
import ctypes
import json
import tomllib
import os
import pathlib
import subprocess
import tempfile
import time

import win32con
import win32gui as gui
import win32process
import win32security
import win32api
import win32event
import ntsecuritycon
import win32ui
from PIL import Image

if not __debug__:
    raise RuntimeError("Run without -O")

if not ctypes.windll.user32.SetProcessDpiAwarenessContext(ctypes.c_void_p(-4)):
    ctypes.windll.user32.SetProcessDPIAware()
root = pathlib.Path(__file__).resolve().parents[1]
parser = distribution_parser()
parser.add_argument("--dev", action="store_true")
parser.add_argument(
    "--restore-after-cancel", action="store_true",
    help="minimize and restore the isolated center after each cancelled local check",
)
parser.add_argument(
    "--cancel-cycles", type=int, default=1,
    help="repeat compact-window cancellation, keyboard navigation and preview cancellation",
)
options = parser.parse_args()
if options.cancel_cycles < 1:
    parser.error("--cancel-cycles must be positive")
release = options.dist / f"SAP-GUI-Stable-v{VERSION}"


def owned(hwnd, arg):
    if win32process.GetWindowThreadProcessId(hwnd)[
        1
    ] == proc.pid and gui.IsWindowVisible(hwnd):
        arg.append(hwnd)


def wait_for(fn):
    until = time.monotonic() + 12
    while time.monotonic() < until:
        if proc.poll() is not None:
            raise RuntimeError(f"Management center exited unexpectedly: {proc.returncode}")
        result = fn()
        if result:
            return result
        time.sleep(0.1)
    raise RuntimeError(
        f"Management center timeout: exit={proc.poll()}, "
        f"windows={[gui.GetClassName(h) for h in windows()]}"
    )


def windows():
    result = []
    gui.EnumWindows(owned, result)
    return result


def check_unwritable_directory(directory, attempt):
    # Restrict new files only in this empty disposable directory, then restore its DACL.
    directory.mkdir()
    flags = win32security.DACL_SECURITY_INFORMATION
    original = win32security.GetFileSecurity(str(directory), flags)
    token = win32security.OpenProcessToken(
        win32api.GetCurrentProcess(), win32con.TOKEN_QUERY
    )
    try:
        sid = win32security.GetTokenInformation(token, win32security.TokenUser)[0]
    finally:
        token.Close()
    acl = win32security.ACL()
    acl.AddAccessDeniedAce(win32security.ACL_REVISION, ntsecuritycon.FILE_ADD_FILE, sid)
    acl.AddAccessAllowedAce(
        win32security.ACL_REVISION, ntsecuritycon.FILE_ALL_ACCESS, sid
    )
    sd = win32security.SECURITY_DESCRIPTOR()
    sd.SetSecurityDescriptorDacl(True, acl, False)
    try:
        win32security.SetFileSecurity(str(directory), flags, sd)
        try:
            (directory / "write-test").write_bytes(b"test")
        except PermissionError:
            pass
        else:
            raise AssertionError("Test directory unexpectedly writable")
        attempt()
        assert not list(directory.iterdir())
    finally:
        win32security.SetFileSecurity(str(directory), flags, original)


def check_first_install(main, controls, click, edit_text, home, release):
    state = home / "SAPGUIStable/state.json"
    config = home / "config.toml"
    peers = (home / ".workbuddy/mcp.json", home / ".claude.json")
    clients = ("Codex", "WorkBuddy", "Claude")
    combo = next(h for h in controls if gui.GetClassName(h).lower() == "combobox")
    detected = gui.SendMessage(combo, win32con.CB_GETCURSEL, 0, 0)
    assert detected in (0, 1, 2)
    status = next(
        h
        for h in controls
        if gui.GetClassName(h).lower() == "edit" and "选择客户端后，点「本机自检」检查配置和连接。" in edit_text(h)
    )

    def expect(text):
        try:
            wait_for(lambda: text in edit_text(status) and gui.IsWindowEnabled(main))
        except RuntimeError:
            raise AssertionError((text, edit_text(status)[:120]))

    def select(names, index):
        for name in clients:
            h = next(h for h in controls if gui.GetWindowText(h) == name)
            if bool(gui.SendMessage(h, win32con.BM_GETCHECK, 0, 0)) != (name in names):
                click(name)
                wait_for(
                    lambda: (
                        bool(gui.SendMessage(h, win32con.BM_GETCHECK, 0, 0))
                        == (name in names)
                    )
                )
        selected = gui.SendMessage(combo, win32con.CB_SETCURSEL, index, 0)
        assert selected == index
        gui.SendMessage(
            gui.GetParent(combo),
            win32con.WM_COMMAND,
            (gui.GetDlgCtrlID(combo) & 65535) | (win32con.CBN_SELCHANGE << 16),
            combo,
        )

    def answer(button, expected, yes=True):
        click(button)
        dialog = wait_for(
            lambda: next(
                (h for h in windows() if gui.GetClassName(h) == "#32770"), None
            )
        )
        children = []
        gui.EnumChildWindows(dialog, owned, children)
        message = " ".join(edit_text(h) for h in children)
        assert expected in message and "辅助查询" in message, message
        if button == "安装 / 修复":
            chosen = gui.SendMessage(combo, win32con.CB_GETCURSEL, 0, 0)
            assert chosen in (1, 2)
            assert ("32 位（386）" if chosen == 1 else "64 位（amd64）") in message
            assert ("与所选位数不同" in message) == (detected != 0 and chosen != detected)
        decision = win32con.IDYES if yes else win32con.IDNO
        gui.PostMessage(gui.GetDlgItem(dialog, decision), win32con.BM_CLICK, 0, 0)
        wait_for(lambda: not gui.IsWindow(dialog))

    def installed_program():
        assert all(not p.exists() for p in peers)
        history = json.loads(state.read_bytes())
        assert set(history) == {"codex"}
        command = tomllib.loads(config.read_text("utf8"))["mcp_servers"][
            "sap-gui-stable"
        ]["command"]
        assert command == history["codex"][-1]
        exe = pathlib.Path(command)
        assert exe.is_relative_to(home) and exe.is_file()
        return exe

    expect("选择客户端后，点「本机自检」检查配置和连接")
    select([], 0)
    click("本机自检")
    expect("请先选择客户端")
    click("安装 / 修复")
    expect("请先选择客户端")
    select(["Codex"], 0)
    click("本机自检")
    expect("Codex 未检查：尚未安装")
    assert "握手通过" not in edit_text(status)
    click("安装 / 修复")
    expect("请先确认 SAP GUI 位数")
    expect("64 位 Windows 也能运行 32 位 SAP GUI")
    select(["Codex"], 1)
    answer("安装 / 修复", "386", False)
    assert not state.exists() and not config.exists()
    source = release / "bin/windows-386/sap-gui-stable.exe"
    assert source.is_relative_to(home)
    program = source.read_bytes()
    source.unlink()
    answer("安装 / 修复", "386")
    expect("重新完整解压")
    assert not state.exists() and not config.exists()
    source.write_bytes(program)
    # Hold the same session-wide setup mutex without starting a second installer.
    mutex = win32event.CreateMutex(None, False, r"Local\SAPGUIStable.Setup")
    try:
        if win32api.GetLastError() == 183:
            raise RuntimeError("Another installer is already running")
        answer("安装 / 修复", "386")
        expect("安装程序正在运行")
        assert not state.exists() and not config.exists()
    finally:
        mutex.Close()
    print("PASS concurrent installation refused before writes")
    answer("安装 / 修复", "386")
    expect("31 项工具")
    first = installed_program()
    assert first.read_bytes() == program
    saved = state.read_bytes()
    saved_config = config.read_bytes()
    try:
        for broken in (None, b"", b"{"):
            if broken is None:
                state.unlink()
            else:
                state.write_bytes(broken)
            click("本机自检")
            expect("保留配置并联系 IT")
            for action in ("安装 / 修复", "回退上一版", "卸载"):
                click(action)
                expect("维护已停止")
                assert "安装 / 修复" not in edit_text(status)
                assert config.read_bytes() == saved_config
                assert (state.read_bytes() if state.exists() else None) == broken
                assert first.read_bytes() == program
                click("本机自检")
                wait_for(lambda: "维护已停止" not in edit_text(status))
                expect("未检查" if broken is None else "安装记录异常")
    finally:
        state.write_bytes(saved)
    print("PASS missing, empty and corrupt state prevent maintenance")
    answer("回退上一版", "新版保护")
    expect("没有上一版本")
    select(["Codex"], 2)
    answer("安装 / 修复", "amd64")
    expect("31 项工具")
    second = installed_program()
    assert first != second and first.exists()
    answer("回退上一版", "新版保护")
    expect("回退完成")
    assert installed_program() == first and not second.exists()
    sample = home / "示例导出.xlsx"
    sample.write_bytes(b"local export sentinel")
    answer("卸载", "保留本地导出", False)
    assert installed_program() == first
    answer("卸载", "保留本地导出")
    expect("卸载完成")
    assert not first.exists() and json.loads(state.read_bytes()) == {}
    assert sample.read_bytes() == b"local export sentinel"
    assert not tomllib.loads(config.read_text("utf8")).get("mcp_servers")
    print(
        "PASS clean manager install, missing source, cancel, upgrade, rollback and uninstall"
    )
    select(clients, 2)
    before = (state.read_bytes(), config.read_bytes())

    def attempt():
        answer("安装 / 修复", "codex、workbuddy、claude")
        expect("目录权限")
        assert before == (state.read_bytes(), config.read_bytes())
        assert not peers[1].exists()
        assert not list((home / "SAPGUIStable/versions").rglob("*.exe"))
        assert not list(home.rglob(".sap-new-*"))

    check_unwritable_directory(peers[0].parent, attempt)
    print(
        "PASS denied config directory, intact peer and state, no staging files, retained export sentinel"
    )
    answer("安装 / 修复", "codex、workbuddy、claude")
    expect("31 项工具")
    assert all(p.is_file() for p in peers)
    expect("Codex、WorkBuddy、Claude Code 配置和程序完整。MCP 本机握手通过")
    expect("本机自检无法确认客户端已连接")
    command = json.loads(state.read_bytes())["workbuddy"][-1]
    assert command in edit_text(status) and edit_text(status).count("握手通过") == 1
    original = peers[0].read_bytes()
    try:
        damaged = json.loads(original)
        damaged["mcpServers"]["sap-gui-stable"]["args"] = ["invalid"]
        peers[0].write_text(json.dumps(damaged), encoding="utf8")
        click("本机自检")
        expect("WorkBuddy 未检查：配置或程序异常")
        expect("Codex、Claude Code 配置和程序完整。MCP 本机握手通过")
        assert command not in edit_text(status)
        assert json.loads(peers[0].read_bytes()) == damaged
    finally:
        peers[0].write_bytes(original)
    print("PASS mixed client configuration, shared handshake and local trust path")
    untouched = [p.read_bytes() for p in (config, peers[1], state)]
    removed = json.loads(original)
    del removed["mcpServers"]["sap-gui-stable"]
    peers[0].write_text(json.dumps(removed), encoding="utf8")
    select(["WorkBuddy"], 2)
    click("本机自检")
    expect("仅勾选 WorkBuddy")
    missing_bytes = peers[0].read_bytes()
    answer("安装 / 修复", "workbuddy", yes=False)
    assert peers[0].read_bytes() == missing_bytes
    assert [p.read_bytes() for p in (config, peers[1], state)] == untouched
    answer("安装 / 修复", "workbuddy")
    expect("WorkBuddy 配置和程序完整。MCP 本机握手通过")
    assert json.loads(peers[0].read_bytes()) == json.loads(original)
    assert [p.read_bytes() for p in (config, peers[1], state)] == untouched
    select(clients, 2)
    print("PASS WorkBuddy removed in client, cancel and restore only selected client")


def check_mode_label(controls, assisted):
    from ctypes import wintypes

    expected = (
        "辅助查询 · 工具授权由智能体管理"
        if assisted else "只读 · 已禁用业务操作"
    )
    # Walk wraps each native STATIC in a container with the same caption.
    label, = [h for h in controls if gui.GetClassName(h).lower() == "static"
              and gui.GetWindowText(h) == expected]
    assert gui.IsWindowVisible(label)
    # GDI font handles belong to the other process. Recreate the form's 9pt font.
    dpi = ctypes.windll.user32.GetDpiForWindow(wintypes.HWND(label))
    font = win32ui.CreateFont({"name": "Microsoft YaHei UI", "height": -round(9 * dpi / 72),
                               "weight": win32con.FW_NORMAL, "charset": win32con.DEFAULT_CHARSET})
    dc = gui.GetDC(0)
    try:
        old = gui.SelectObject(dc, font.GetSafeHandle())
        assert old
        try:
            size = wintypes.RECT()
            assert ctypes.windll.user32.DrawTextW(
                wintypes.HDC(dc), expected, -1, ctypes.byref(size),
                win32con.DT_CALCRECT | win32con.DT_SINGLELINE | win32con.DT_NOPREFIX,
            )
            width, height = size.right, size.bottom
        finally:
            gui.SelectObject(dc, old)
    finally:
        gui.ReleaseDC(0, dc)
    _, _, available, line = gui.GetClientRect(label)
    assert width <= available and height <= line, (expected, width, height, available, line)


def check_navigation(main, controls, *, assisted=False):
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

    def focus_state():
        foreground = gui.GetForegroundWindow()
        return (
            f"size={width}x{height}, step={step}, active={info.active == main}, "
            f"foreground={foreground == main}, minimized={bool(gui.IsIconic(main))}, "
            f"focus={info.focus}"
        )

    def focused_control(previous=None, *, cancelled=False):
        # Focus may briefly be unset while Windows transfers it between children.
        def ready():
            h = focus()
            if h not in controls or h == previous or info.active != main:
                return None
            if cancelled and (
                h not in expected
                or gui.GetClassName(h).lower() != "edit"
                or "检测已取消" not in edit_text(h)
            ):
                return None
            return h

        try:
            return wait_for(ready)
        except RuntimeError as exc:
            if proc.poll() is not None:
                raise
            stage = "cancel status" if cancelled else "Tab transfer"
            if info.active != main and gui.GetForegroundWindow() != main:
                stage += " (window inactive at timeout)"
            raise AssertionError(f"{stage} failed: {focus_state()}, previous={previous}") from exc

    viewport = next(h for h in controls if "ScrollView" in gui.GetClassName(h))

    def restore_window():
        gui.PostMessage(main, win32con.WM_SYSCOMMAND, win32con.SC_MINIMIZE, 0)
        wait_for(lambda: gui.IsIconic(main))
        gui.PostMessage(main, win32con.WM_SYSCOMMAND, win32con.SC_RESTORE, 0)
        wait_for(lambda: not gui.IsIconic(main))

    def in_view(control):
        x, y = gui.ClientToScreen(viewport, (0, 0))
        _, _, w, h = gui.GetClientRect(viewport)
        left, top, right, bottom = gui.GetWindowRect(control)
        return x <= left < right <= x + w and y <= top < bottom <= y + h

    expected = {
        h
        for h in controls
        if gui.IsWindowVisible(h)
        and gui.IsWindowEnabled(h)
        and gui.GetWindowLong(h, win32con.GWL_STYLE) & win32con.WS_TABSTOP
    }
    assert len(expected) == 17, len(expected)
    assert {
        "Codex",
        "WorkBuddy",
        "Claude",
        "安装 / 修复",
        "回退上一版",
        "卸载",
        "切换模式",
        "报表查询规则",
        "选择导出位置",
        "本机自检",
        "检查 SAP",
        "最近导出",
        "操作记录",
        "诊断包",
        "离线手册",
    } <= {gui.GetWindowText(h) for h in expected}
    dpi = ctypes.windll.user32.GetDpiForWindow(ctypes.c_void_p(main))
    if assisted:
        sizes = [(490, 270), (683, 336), (785, 690)]
    else:
        sizes = [(683, 330), (490, 300)] + [(490, 270), (785, 690)] * options.cancel_cycles
    for step, (width, height) in enumerate(sizes, 1):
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
        check_mode_label(controls, assisted)
        seen = set()
        for _ in range(len(expected) + 3):
            current = focused_control()
            gui.PostMessage(current, win32con.WM_KEYDOWN, win32con.VK_TAB, 1)
            focused_control(current)
            time.sleep(0.05)
            now = focused_control(current)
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
                mode = "assisted" if assisted else "readonly"
                snapshot(main, f"center-tab-{mode}-{width}.png")
            if expected <= seen:
                break
        assert expected <= seen, [gui.GetClassName(h) for h in expected - seen]
        if assisted:
            print("PASS assisted mode label and Tab", width, height, "DPI", dpi)
            continue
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
                    if in_view(button):
                        gui.PostMessage(button, win32con.BM_CLICK, 0, 0)
                        break
                time.sleep(0.005)
            else:
                raise AssertionError(f"cancel button did not receive visible focus: {focus_state()}")
            status = focused_control(cancelled=True)
            print("PASS cancel local check and return focus to status")
            if options.restore_after_cancel:
                was_foreground = gui.GetForegroundWindow() == main
                restore_window()
                restored = focused_control(cancelled=True)
                assert restored == status, focus_state()
                time.sleep(0.35)  # let the restored layout finish scrolling
                assert focus() == status and in_view(status), focus_state()
                assert "检测已取消" in edit_text(status)
                gui.PostMessage(status, win32con.WM_KEYDOWN, win32con.VK_TAB, 1)
                focused_control(status)
                restore_window()
                time.sleep(0.35)
                assert focused_control() in expected and info.focus != status, focus_state()
                print("PASS restored visible status and respected Tab away",
                      f"was_foreground={was_foreground}")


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
    if not options.dev:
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
    if options.dev:
        subprocess.run(
            [release / "安装程序.exe", "install", "-clients", "all", "-arch", "amd64"],
            env=env,
            cwd=d,
            check=True,
            stdout=subprocess.DEVNULL,
        )
    else:
        (pathlib.Path(d) / "SAPGUIStable").mkdir()
    (pathlib.Path(d) / "SAPGUIStable/export-dir").write_text(d, encoding="utf8")
    proc = subprocess.Popen(
        [
            root / "build/checkcenter.exe"
            if options.dev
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

        labels = {gui.GetWindowText(h) for h in controls}
        assert {"客户端与安装", "连接与诊断", "本地管理中心"} <= labels

        def click(text):
            button = next(h for h in controls if gui.GetWindowText(h) == text)
            gui.PostMessage(button, win32con.BM_CLICK, 0, 0)

        def edit_text(h):
            length = gui.SendMessage(h, win32con.WM_GETTEXTLENGTH, 0, 0)
            buf = ctypes.create_unicode_buffer(length + 1)
            ctypes.windll.user32.SendMessageW(
                ctypes.c_void_p(h), win32con.WM_GETTEXT, length + 1, buf
            )
            return buf.value

        def check_report_rules():
            path = pathlib.Path(d) / "SAPGUIStable/query-reports.json"
            click("报表查询规则")
            dialog = wait_for(lambda: next((h for h in windows() if gui.GetWindowText(h) == "报表查询规则"), None))
            items = []
            gui.EnumChildWindows(dialog, owned, items)
            edits = sorted((h for h in items if gui.GetClassName(h).lower() == "edit"), key=lambda h: gui.GetWindowRect(h)[0])
            assert len(edits) == 3
            assert any(gui.GetWindowText(h) == "添加当前报表" for h in items)
            def press(name, confirm=False):
                button = wait_for(lambda: next((h for h in items if gui.GetWindowText(h) == name and gui.IsWindowEnabled(h)), None))
                gui.PostMessage(button, win32con.BM_CLICK, 0, 0)
                if confirm:
                    modal = wait_for(lambda: next((h for h in windows() if gui.GetWindowText(h) == "确认查询范围" and gui.GetClassName(h) == "#32770"), None))
                    gui.PostMessage(gui.GetDlgItem(modal, win32con.IDYES), win32con.BM_CLICK, 0, 0)
            for edit, value in zip(edits, ("zzz", "001", "z_test")):
                gui.SendMessage(edit, win32con.WM_SETTEXT, 0, value)
            press("手动添加", True)
            wait_for(path.exists)
            rule, = json.loads(path.read_bytes())
            assert (rule["System"], rule["Client"], rule["Code"], rule["Disabled"]) == ("ZZZ", "001", "Z_TEST", False)
            wait_for(lambda: any(gui.GetWindowText(h) == "停用" and gui.IsWindowEnabled(h) for h in items))
            time.sleep(0.35)
            box = next(h for h in items if gui.GetClassName(h).lower() == "listbox")
            assert gui.SendMessage(box, win32con.LB_GETCOUNT, 0, 0) == 1
            snapshot(dialog, "报表查询规则.png")
            snapshot(box, "rule-box.png")
            with Image.open(root / "build/rule-box.png") as img:
                width = img.width
                height = gui.SendMessage(box, win32con.LB_GETITEMHEIGHT, 0, 0)
                for a, b in [(4, width // 6), (width // 6 + 8, width // 2), (width * 2 // 3, width - 8)]:
                    bounds = (a, 4, b, min(height - 2, img.height - 4))
                    low, high = img.crop(bounds).convert("L").getextrema()
                    assert high - low > 45, ("blank report column", bounds)
            press("停用")
            wait_for(lambda: json.loads(path.read_bytes())[0]["Disabled"])
            press("启用", True)
            wait_for(lambda: not json.loads(path.read_bytes())[0]["Disabled"])
            press("删除", True)
            wait_for(lambda: json.loads(path.read_bytes()) == [])
            press("关闭")
            wait_for(lambda: not gui.IsWindow(dialog))
            print("PASS report rules add, disable, enable, delete")

        assert any("拒绝、询问和完全允许请在智能体中设置" in gui.GetWindowText(h) for h in controls)
        assert not any("业务操作逐次确认" in gui.GetWindowText(h) for h in controls)
        check_report_rules()
        jobs = pathlib.Path(d) / "SAPGUIStable/exports"
        jobs.mkdir(exist_ok=True)
        job_id = "SAP-" + "A" * 26
        (pathlib.Path(d) / (job_id + ".xlsx")).write_bytes(b"fixture")
        (jobs / (job_id + ".json")).write_text(json.dumps(dict(
            ID=job_id, File=job_id + ".xlsx", Directory=d, Rows=1662, Total=1662,
            Updated="2026-12-16T11:10:22+08:00", State="completed")), encoding="utf8")
        click("最近导出")
        history = wait_for(lambda: next((h for h in windows() if gui.GetWindowText(h) == "最近导出"), None))
        history_controls = []
        gui.EnumChildWindows(history, owned, history_controls)
        assert {"打开所选目录", "打开当前目录"} <= {gui.GetWindowText(h) for h in history_controls}
        history_list = next(h for h in history_controls if gui.GetClassName(h).lower()=="listbox")
        assert gui.SendMessage(history_list, win32con.LB_GETCOUNT, 0, 0)==1
        line = ctypes.create_unicode_buffer(512)
        send = ctypes.windll.user32.SendMessageW
        length = send(ctypes.c_void_p(history_list), win32con.LB_GETTEXTLEN, 0, 0)
        assert 0 < length < len(line)
        send(ctypes.c_void_p(history_list), win32con.LB_GETTEXT, 0, ctypes.byref(line))
        assert all(part in line.value for part in ("已导出", "1662 / 1662", job_id + ".xlsx")), line.value
        snapshot(history, "center-exports.png")
        gui.PostMessage(history, win32con.WM_CLOSE, 0, 0)
        wait_for(lambda: not gui.IsWindow(history))
        print("PASS recent export dialog")
        check_navigation(main, controls, assisted=True)
        if not options.dev:
            check_first_install(
                main, controls, click, edit_text, pathlib.Path(d), release
            )
        click("切换模式")
        modal = wait_for(
            lambda: next(
                (h for h in windows() if gui.GetClassName(h) == "#32770"), None
            )
        )
        gui.PostMessage(gui.GetDlgItem(modal, win32con.IDYES), win32con.BM_CLICK, 0, 0)
        wait_for(lambda: (pathlib.Path(d) / "SAPGUIStable/readonly").exists())
        click("本机自检")
        time.sleep(0.3)

        wait_for(
            lambda: any(
                "MCP 本机握手通过，22 项工具" in edit_text(h)
                and "本机自检无法确认客户端已连接" in edit_text(h)
                for h in controls
                if gui.GetClassName(h).lower() == "edit"
            )
        )
        time.sleep(0.3)
        snapshot(main, "center-check.png")
        if not options.dev:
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
                for h in controls:
                    if gui.GetClassName(h).lower() != "edit":
                        continue
                    text = edit_text(h)
                    if "未通过检查" in text:
                        raise AssertionError(text.split("\r\n\r\n")[0])
                    if "配置已更新" in text and "22 项工具" in text:
                        return True
                return False

            wait_for(installed)
            print("PASS isolated packaged manager install and automatic handshake")
        gui.SetWindowPos(
            main, 0, 0, 0, 690, 560, win32con.SWP_NOMOVE | win32con.SWP_NOZORDER
        )
        time.sleep(0.35)
        snapshot(main, "center-compact.png")
        check_navigation(main, controls)
        reports = pathlib.Path(d) / "SAPGUIStable/diagnostics"
        export_marker = reports.parent / "export-dir"
        missing = pathlib.Path(d) / "private-export-not-created"
        export_marker.write_text(str(missing), encoding="utf8")

        def preview_report(answer):
            # BM_CLICK sends mouse messages. Keep successive presses of the
            # same button outside the system double-click interval.
            time.sleep(ctypes.windll.user32.GetDoubleClickTime() / 1000 + 0.05)
            click("诊断包")
            modal = wait_for(
                lambda: next(
                    (h for h in windows() if gui.GetClassName(h) == "#32770"), None
                )
            )
            children = []
            gui.EnumChildWindows(modal, owned, children)
            message = next(
                edit_text(h) for h in children if "保存诊断包？" in edit_text(h)
            )
            prefix = "以下是诊断包的全部内容。仅保存到本机，不会上传。\r\n\r\n"
            suffix = "\r\n\r\n保存诊断包？"
            assert message.startswith(prefix) and message.endswith(suffix)
            content = message[len(prefix) : -len(suffix)]
            assert "如提示信任" not in content and ".exe" not in content.lower()
            assert (
                "预期 22 项工具" in content
                and d not in content
                and "尚未创建" in content
            )
            gui.PostMessage(gui.GetDlgItem(modal, answer), win32con.BM_CLICK, 0, 0)
            wait_for(lambda: not gui.IsWindow(modal) and gui.IsWindowEnabled(main))
            return content.encode("utf8")

        for _ in range(options.cancel_cycles):
            preview_report(win32con.IDNO)
            assert not reports.exists() and not missing.exists()
        print("PASS diagnostic preview cancellations without writes", options.cancel_cycles)

        def denied_report():
            preview_report(win32con.IDYES)
            wait_for(
                lambda: any(
                    "无法保存诊断包" in edit_text(h)
                    for h in controls
                    if gui.GetClassName(h).lower() == "edit"
                )
            )

        check_unwritable_directory(reports, denied_report)
        previous = {}
        for _ in range(2):
            expected = preview_report(win32con.IDYES)
            report = wait_for(
                lambda: next(
                    (p for p in reports.glob("*.zip") if p not in previous), None
                )
            )
            wait_for(
                lambda: any(
                    str(report) in edit_text(h)
                    for h in controls
                    if gui.GetClassName(h).lower() == "edit"
                )
            )
            with zipfile.ZipFile(report) as archive:
                assert archive.namelist() == ["summary.txt"]
                assert archive.read("summary.txt") == expected
            previous[report] = report.read_bytes()
            assert {p: p.read_bytes() for p in reports.iterdir()} == previous
            assert not missing.exists()
        print(
            "PASS exact preview bytes, no export writes, denied save, two distinct complete ZIPs"
        )
        click("切换模式")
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
