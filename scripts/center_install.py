"""Drive only a child center with a disposable profile, never the active user."""
import ctypes
import json
import os
from pathlib import Path
import subprocess
import time
import win32con as wc
import win32gui as gui
import win32process
from release_version import VERSION


def install(exe, home, client, arch, *, desktop=False, keep_desktop=False, rollback=False, online_upgrade=False, split=False, tool_count=48):
    home = Path(home).resolve()
    if not __debug__ or not home.is_dir() or home == Path.home() or not home.name.startswith('sap-client-'):
        raise ValueError('Expected disposable sap-client profile')
    env = os.environ.copy()
    for key in ('USERPROFILE', 'HOME', 'LOCALAPPDATA', 'APPDATA', 'CODEX_HOME', 'CLAUDE_CONFIG_DIR', 'TEMP', 'TMP'):
        env[key] = str(home)
    if split:
        env.update(CODEX_HOME=str(home / "codex"), CLAUDE_CONFIG_DIR=str(home / "claude"))
    proc = subprocess.Popen([exe], cwd=home, env=env)

    def controls(parent=None):
        result = []
        def collect(h, _):
            if win32process.GetWindowThreadProcessId(h)[1] == proc.pid and gui.IsWindowVisible(h):
                result.append(h)
        if parent:
            gui.EnumChildWindows(parent, collect, None)
        else:
            gui.EnumWindows(collect, None)
        return result

    def wait(fn, timeout=35):
        until = time.monotonic() + timeout
        while time.monotonic() < until and proc.poll() is None:
            value = fn()
            if value:
                return value
            time.sleep(.1)
        raise RuntimeError(f'Center timed out at line {fn.__code__.co_firstlineno}, exit {proc.poll()}')

    def text(h):
        buf = ctypes.create_unicode_buffer(4096)
        ctypes.windll.user32.SendMessageW(ctypes.c_void_p(h), wc.WM_GETTEXT, len(buf), buf)
        return buf.value

    try:
        main = wait(lambda: next((h for h in controls() if '管理中心' in gui.GetWindowText(h)), None))
        items = wait(lambda: controls(main))
        status = wait(lambda: next((h for h in items if gui.GetClassName(h).lower() == 'edit' and '选择客户端后' in text(h)), None))
        labels = {gui.GetWindowText(h): h for h in items}
        assert '回退上一版' not in labels
        combo = next(h for h in items if gui.GetClassName(h).lower() == 'combobox' and gui.SendMessage(h,wc.CB_GETCOUNT,0,0)==3)
        if rollback or online_upgrade:
            assert not (rollback and online_upgrade)
            selector = next(h for h in items if gui.GetClassName(h).lower() == 'combobox' and gui.SendMessage(h,wc.CB_GETCOUNT,0,0)==4)
            index = ('workbuddy','codex','claude','claude-desktop').index(client)
            gui.SendMessage(selector,wc.CB_SETCURSEL,index,0)
            gui.SendMessage(gui.GetParent(selector),wc.WM_COMMAND,(gui.GetDlgCtrlID(selector)&65535)|(wc.CBN_SELCHANGE<<16),selector)
            state = home / ('SAPGUIStable/desktop/state.json' if client=='claude-desktop' else 'SAPGUIStable/state.json')
            before = state.read_bytes()
            for choice in (wc.IDNO,wc.IDYES):
                button = labels['检查更新' if online_upgrade else '回退版本']
                wait(lambda: gui.IsWindowEnabled(button))
                gui.PostMessage(button,wc.BM_CLICK,0,0)
                try:
                    dialog = wait(lambda: next((h for h in controls() if gui.GetClassName(h)=='#32770'),None))
                except RuntimeError as exc:
                    raise RuntimeError((choice, text(status), [text(h) for h in controls()])) from exc
                prompt = ' '.join(text(h) for h in controls(dialog))
                if online_upgrade:
                    assert client in prompt and '2.0.5' in prompt and VERSION in prompt, prompt
                else:
                    assert '仅回退 '+client+' ' in prompt
                gui.PostMessage(gui.GetDlgItem(dialog,choice),wc.BM_CLICK,0,0)
                wait(lambda: not gui.IsWindow(dialog))
                if choice==wc.IDNO:
                    assert state.read_bytes()==before
            expected = f' 已升级至 {VERSION}' if online_upgrade else ' 已回退至 2.0.5'
            wait(lambda: client+expected in text(status), 480 if online_upgrade else 35)
            gui.PostMessage(main,wc.WM_CLOSE,0,0)
            assert proc.wait(timeout=10)==0
            return
        for key, label in [('codex','Codex'),('workbuddy','WorkBuddy'),('claude','Claude Code')]:
            handle = labels[label]
            if bool(gui.SendMessage(handle, wc.BM_GETCHECK,0,0)) != (client in (key,"all")):
                gui.SendMessage(handle,wc.BM_CLICK,0,0)
        index = 1 if arch == '386' else 2
        gui.SendMessage(combo, wc.CB_SETCURSEL,index,0)
        gui.SendMessage(gui.GetParent(combo),wc.WM_COMMAND,(gui.GetDlgCtrlID(combo)&65535)|(wc.CBN_SELCHANGE<<16),combo)

        def action(button, expected):
            wait(lambda: gui.IsWindowEnabled(labels[button]))
            gui.PostMessage(labels[button],wc.BM_CLICK,0,0)
            dialog = wait(lambda: next((h for h in controls() if gui.GetClassName(h)=='#32770'),None))
            assert expected in ' '.join(text(h) for h in controls(dialog))
            gui.PostMessage(gui.GetDlgItem(dialog,wc.IDYES),wc.BM_CLICK,0,0)
            wait(lambda: not gui.IsWindow(dialog))
            wait(lambda: gui.IsWindowEnabled(labels[button]) and ('完成' in text(status) or f'{tool_count} 项工具验证通过' in text(status)))

        action('安装 / 修复','codex' if client=='all' else client)
        state = home / 'SAPGUIStable/state.json'
        assert set(json.loads(state.read_bytes())) == ({"codex","workbuddy","claude"} if client=="all" else {client})
        if desktop:
            original = state.read_bytes()
            action('安装 / 修复 Claude Desktop','claude-desktop')
            cfg = home / 'Claude/claude_desktop_config.json'
            assert 'sap-gui-stable' in json.loads(cfg.read_bytes())['mcpServers']
            if not keep_desktop:
                action('卸载 Desktop','claude-desktop')
                assert 'sap-gui-stable' not in json.loads(cfg.read_bytes())['mcpServers']
            assert original == state.read_bytes()
        gui.PostMessage(main,wc.WM_CLOSE,0,0)
        assert proc.wait(timeout=10) == 0
    finally:
        if proc.poll() is None:
            proc.terminate()
            proc.wait(timeout=10)
