"""Windows UI stress runner. Only interact with processes launched under a temporary profile."""
import argparse
import hashlib
import struct
import win32api
import ctypes
import json
import os
from pathlib import Path
import subprocess
import tempfile
import time

import psutil
import win32con as con
import win32gui as gui
import win32process

root = Path(__file__).resolve().parents[1]
user = ctypes.windll.user32
clock = time.monotonic


def wait(check, limit=12):
    until = clock() + limit
    while clock() < until:
        value = check()
        if value:
            return value
        time.sleep(.01)
    raise TimeoutError(check.__name__)


def send(h, msg, w=0, l=0):
    result = ctypes.c_size_t()
    if not user.SendMessageTimeoutW(h, msg, w, l, 2, 3000, ctypes.byref(result)):
        raise TimeoutError(('message', msg))
    return result.value


def run(case, exe, env, soak, record):
    if case in ('C', 'E'):
        env['GODEBUG'] = 'asyncpreemptoff=1'
        env['SAP_CENTER_STRESS_PREEMPT'] = '1'
    else:
        env.pop('GODEBUG', None)
        env.pop('SAP_CENTER_STRESS_PREEMPT', None)
    peak = 0
    worst = 0
    metrics = dict(case=case, starts=0, refresh=0, preflight=0, rapid=0, resize=0, close_busy=0)
    raw = exe.read_bytes()
    machine, = struct.unpack_from('<H', raw, struct.unpack_from('<I', raw, 60)[0]+4)
    assert machine == (0x14c if case in 'ABC' else 0x8664)
    metrics.update(machine=hex(machine), sha256=hashlib.sha256(raw).hexdigest(),
                   GODEBUG=env.get('GODEBUG', 'default'), pids=[], dll_samples=0,
                   winhook_pids=[], started=time.time(), rss_peak=0, module_checks=[])
    del raw
    record.with_suffix('.stderr').write_bytes(b'')
    samples = []
    for cycle in range(1 if soak else 100):
        err = open(record.with_suffix('.stderr'), 'ab')
        proc = subprocess.Popen([exe], env=env, cwd=env['HOME'], stderr=err, stdout=err)
        err.close()
        child = psutil.Process(proc.pid)

        def window(label):
            found = []
            def visit(h, _):
                if win32process.GetWindowThreadProcessId(h)[1] == proc.pid and gui.IsWindowVisible(h) and label in gui.GetWindowText(h):
                    found.append(h)
            gui.EnumWindows(visit, None)
            return next(iter(found), None)

        def ping():
            nonlocal worst, peak
            start = clock()
            send(main, con.WM_NULL)
            worst = max(worst, round((clock()-start)*1000, 2))
            mem = child.memory_info()
            peak = max(peak, mem.rss)
            metrics['rss_peak'] = max(metrics['rss_peak'], mem.peak_wset)
            if user.IsHungAppWindow(main):
                raise TimeoutError('hung')

        try:
            main = wait(lambda: window('管理中心'))
            controls = []
            gui.EnumChildWindows(main, lambda h, _: controls.append(h), None)
            buttons = {gui.GetWindowText(h): h for h in controls if gui.GetClassName(h).lower() == 'button'}
            status = next(h for h in controls if gui.GetClassName(h).lower() == 'edit')
            def content():
                buf = ctypes.create_unicode_buffer(4096)
                send(status, con.WM_GETTEXT, len(buf), ctypes.byref(buf))
                return buf.value
            wait(lambda: '选择客户端后' in content())
            metrics['starts'] += 1
            ping()
            metrics['pids'].append(proc.pid)
            def modules():
                handle = win32api.OpenProcess(0x410, False, proc.pid)
                try:
                    loaded = [Path(win32process.GetModuleFileNameEx(int(handle), m)).name.lower()
                              for m in win32process.EnumProcessModulesEx(handle, 3)]
                    assert exe.name.lower() in loaded
                    metrics['dll_samples'] += 1
                    metrics['module_checks'].append(dict(pid=proc.pid, at=time.time(),
                                                        winhook='winhook.dll' in loaded,
                                                        count=len(loaded), handles=child.num_handles(),
                                                        rss=child.memory_info().rss))
                    if 'winhook.dll' in loaded and proc.pid not in metrics['winhook_pids']:
                        metrics['winhook_pids'].append(proc.pid)
                finally:
                    handle.Close()
            modules()
            for name in ('Codex', 'WorkBuddy', 'Claude'):
                if send(buttons[name], con.BM_GETCHECK):
                    send(buttons[name], con.BM_CLICK)
            def refresh():
                send(buttons['卸载'], con.BM_CLICK)
                wait(lambda: '请先选择客户端' in content() and '位置' in content())
                metrics['refresh'] += 1
                ping()
            if soak:
                start = clock()
                while clock()-start < soak:
                    refresh()
                    samples.append(child.memory_info().rss)
                    if len(samples) % 60 == 1:
                        modules()
                        metrics.update(elapsed=clock()-start, worst_ms=worst, peak=peak)
                        record.write_text(json.dumps(metrics), encoding='utf8')
                        print('sample', round(clock()-start), samples[-1], worst, flush=True)
                    time.sleep(min(1, max(0, soak-(clock()-start))))
                metrics.update(seconds=round(clock()-start,2), rss_first=samples[:60], rss_last=samples[-60:])
            else:
                for _ in range(5):
                    refresh()
                send(buttons['Codex'], con.BM_CLICK)
                combo = next(h for h in controls if gui.GetClassName(h).lower() == 'combobox')
                send(combo, con.CB_SETCURSEL, 1)
                for n in range(2):
                    for _ in range(3 if n == 0 else 1):
                        gui.PostMessage(buttons['安装 / 修复'], con.BM_CLICK, 0, 0)
                    if n == 0:
                        gui.SetWindowPos(main, 0, 90+cycle%10, 100, 780+cycle%20, 690, con.SWP_NOZORDER | con.SWP_NOACTIVATE | 0x4000)
                        metrics['resize'] += 1
                    prompt = wait(lambda: window('请确认'))
                    ping()
                    gui.PostMessage(prompt, con.WM_COMMAND, con.IDNO, 0)
                    wait(lambda: not gui.IsWindow(prompt) and gui.IsWindowEnabled(main))
                    metrics['preflight'] += 1
                if window('请确认'):
                    raise AssertionError('duplicate confirmation')
                metrics['rapid'] += 1
                modules()
                if cycle % 2 == 0:
                    send(buttons['本机自检'], con.BM_CLICK)
                    metrics['close_busy'] += 1
            gui.PostMessage(main, con.WM_CLOSE, 0, 0)
            if case=='A' and cycle%2==0:
                # V2.0.1 vetoes close during probes. Record it and retry after cancellation.
                until = clock()+15
                while proc.poll() is None and clock()<until:
                    try:
                        proc.wait(.5)
                    except subprocess.TimeoutExpired:
                        if gui.IsWindow(main):
                            ping()
                            metrics['veto'] = metrics.get('veto',0)+1
                            gui.PostMessage(main,con.WM_CLOSE,0,0)
            if proc.wait(15) != 0:
                raise RuntimeError(('abnormal exit',proc.returncode))
        finally:
            if proc.poll() is None:
                proc.kill()
                proc.wait()
            metrics.update(peak=peak, worst_ms=worst)
            record.write_text(json.dumps(metrics), encoding='utf8')
        if cycle % 10 == 0:
            print(case, cycle+1, peak, worst, flush=True)
    metrics.update(ended=time.time(), worst_ms=worst)
    if soak:
        assert metrics['seconds'] >= soak and metrics['refresh'] > 0
    else:
        assert [metrics[k] for k in ('starts','refresh','preflight','rapid','resize','close_busy')] == [100,500,200,100,100,50]
        assert metrics['dll_samples'] == 200
    return metrics


if __name__ == '__main__':
    if not __debug__:
        raise RuntimeError('Assertions are required for stress verification')
    parser = argparse.ArgumentParser()
    parser.add_argument('case', choices=list('ABCDE'))
    parser.add_argument('--release', type=Path, required=True)
    parser.add_argument('--soak', type=int, default=0)
    parser.add_argument('--packaged', action='store_true')
    parser.add_argument('--output', type=Path, default=root/'build')
    parser.add_argument('--control-exe', type=Path, help='Explicit same-source build for D/E only')
    args = parser.parse_args()
    if args.soak < 0 or (args.control_exe and (args.packaged or args.case not in 'DE')):
        parser.error('Invalid duration or control executable')
    args.output.mkdir(parents=True, exist_ok=True)
    release = args.release.resolve(strict=True)
    case = args.case
    exe = release / '管理中心.exe'
    if not args.packaged and case != 'A':
        exe = root / 'build' / ('center-386.exe' if case in 'BC' else 'center-amd64.exe')
    if args.control_exe:
        exe = args.control_exe.resolve(strict=True)
    tag = ('soak-' if args.soak else 'stress-') + case
    with tempfile.TemporaryDirectory(dir=root/'build') as d:
        env = dict(os.environ, **dict.fromkeys(('HOME','USERPROFILE','LOCALAPPDATA','APPDATA','CODEX_HOME','CLAUDE_CONFIG_DIR'),d))
        subprocess.run([release/'安装程序.exe','install','-clients','all','-arch','386'],env=env,cwd=d,check=True,stdout=subprocess.DEVNULL)
        state = Path(d)/'SAPGUIStable/state.json'
        before = state.read_bytes()
        record = args.output/(tag+'.json')
        metrics = run(case, exe, env, args.soak, record)
        assert before == state.read_bytes()
        lines = [l for f in state.parent.glob('logs/center-*.log') for l in f.read_text('utf8').splitlines()]
        metrics.update(success=sum('hash bytes=' in l and 'ok=true' in l for l in lines),
                       canceled=sum('hash canceled' in l for l in lines),
                       errors=sum('ok=false' in l or 'hang threshold=' in l for l in lines))
        record.with_suffix('.events').write_text('\n'.join(lines), 'utf8')
        record.write_text(json.dumps(metrics), encoding='utf8')
        if case != 'A':
            assert not any('hang threshold=' in l or 'ok=false' in l for l in lines)
            assert metrics['success'] >= (metrics['refresh'] if args.soak else 800)
            if not args.soak:
                starts = [line for line in lines if 'start version=' in line]
                assert len(starts) == 100
                runs = '\n'.join(lines).split('start version=')[1:]
                assert all(run.count('start 正在检查 MCP 程序完整性') == 2 for run in runs)
        metrics['passed'] = True
        record.write_text(json.dumps(metrics), encoding='utf8')
        print('PASS', {k:v for k,v in metrics.items() if not isinstance(v,list)})
