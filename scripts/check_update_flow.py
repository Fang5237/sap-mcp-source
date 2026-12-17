"""Executable-level rehearsal in check_distribution's disposable checkout only."""

import ctypes
import json
import os
from pathlib import Path
import subprocess
import tempfile
import threading
import time
import tomllib
import win32con as wc
import win32gui as gui
import win32process
from center_install import install
from check_online import CLIENTS, isolated, invoke, probe, VERSION

# Added only to the disposable source tree. No runtime switch in shipped binaries.
FIXTURE = r"""package update
import("net/http";"os";"path/filepath";"fmt")
type rehearsalTransport struct{}
func(rehearsalTransport) RoundTrip(r *http.Request)(*http.Response,error){
    path:=""
    switch r.URL.String(){
    case Site+"latest.json":path=filepath.Join(os.Getenv("SAP_TEST_SIGNED_FIXTURE"),"latest.json")
    case Site+"latest.json.sig":path=filepath.Join(os.Getenv("SAP_TEST_SIGNED_FIXTURE"),"latest.json.sig")
    case Asset(os.Getenv("SAP_TEST_VERSION")):path=os.Getenv("SAP_TEST_LOCAL_CENTER")
    default:return nil,fmt.Errorf("unknown fixture")
    }
    f,err:=os.Open(path);if err!=nil{return nil,err}
    return &http.Response{StatusCode:200,Body:f},nil
}
func init(){client.Transport=rehearsalTransport{}}
"""


def prompt_released(notice):
    try:
        with notice.with_name(f"prompt-{notice.stem}.lock").open("rb"):
            return True
    except PermissionError:
        return False


def answer(proc, target, choice, while_open=None):
    def collect(h, _):
        if (
            win32process.GetWindowThreadProcessId(h)[1] == proc.pid
            and gui.GetClassName(h) == "#32770"
            and gui.GetWindowText(h)
            == ("SAP MCP 更新结果" if choice == wc.IDOK else "SAP MCP 更新")
        ):
            if gui.IsWindowVisible(h):
                found.append(h)

    found = []
    deadline = time.monotonic() + (60 if choice == wc.IDOK else 20)
    while time.monotonic() < deadline and proc.poll() is None:
        gui.EnumWindows(collect, None)
        if found:
            children = []
            gui.EnumChildWindows(
                found[0], lambda h, _: children.append(gui.GetWindowText(h)), None
            )
            assert any(t.startswith(target + " ") and VERSION in t for t in children), (
                children
            )
            dialog = found[0]
            if choice == wc.IDOK:
                assert any("重启" in t for t in children), children
            else:
                assert {"立即升级", "稍后提醒", "查看详情"} <= set(children), children
                if while_open:
                    default_id = gui.SendMessage(dialog, wc.WM_USER, 0, 0) & 0xFFFF
                    assert default_id == wc.IDNO, default_id
                    notes = gui.GetDlgItem(dialog, 103)
                    assert not gui.IsWindowVisible(notes)
                    gui.SendMessage(gui.GetDlgItem(dialog, 101), wc.BM_CLICK, 0, 0)
                    assert gui.IsWindowVisible(notes)
                    expected = json.loads(
                        (
                            Path(os.environ["SAP_TEST_SIGNED_FIXTURE"]) / "latest.json"
                        ).read_bytes()
                    )["notes"]
                    size = gui.SendMessage(notes, wc.WM_GETTEXTLENGTH, 0, 0)
                    buf = ctypes.create_unicode_buffer(size + 1)
                    ctypes.windll.user32.SendMessageW(
                        notes, wc.WM_GETTEXT, size + 1, buf
                    )
                    assert (
                        buf.value.splitlines()
                        == (expected.strip() or "此版本未提供更新说明。").splitlines()
                    )
                    while_open()
            if choice in (wc.IDCANCEL, wc.IDOK):
                gui.SendMessage(dialog, wc.WM_CLOSE, 0, 0)
            else:
                gui.PostMessage(gui.GetDlgItem(dialog, choice), wc.BM_CLICK, 0, 0)
            return
        time.sleep(0.05)
    raise RuntimeError("Missing native update confirmation")


def rehearse():
    root = Path.cwd().resolve()
    if (
        not root.name.startswith("sap-rehearsal-")
        or root != Path(os.environ["LOCALAPPDATA"]).resolve()
    ):
        raise RuntimeError("Expected disposable checkout")
    center = Path(os.environ["SAP_TEST_LOCAL_CENTER"])
    os.environ["SAP_TEST_VERSION"] = VERSION
    fixture = root / "internal/update/rehearsal.go"
    with fixture.open("x", encoding="utf8") as f:
        f.write(FIXTURE)

    def build(name, cmd):
        subprocess.run(
            ["go", "build", "-trimpath", "-buildvcs=false", "-o", name, cmd],
            check=True,
            timeout=120,
        )

    build("fixture-bootstrap.exe", "./cmd/bootstrap")
    if os.getenv("SAP_TEST_AUTO_CONFIRM") == "0":
        exercise_recovery(root / "fixture-bootstrap.exe", center)
    with tempfile.TemporaryDirectory(prefix="sap-client-") as profile:
        home = Path(profile)
        env = isolated(home)
        out = subprocess.run(
            [
                root / "fixture-bootstrap.exe",
                "--client",
                "claude-desktop",
                "--arch",
                "386",
                "--json",
            ],
            env=env,
            capture_output=True,
            timeout=50,
            check=True,
        )
        assert json.loads(out.stdout)["restart_required"]
        assert (
            invoke(center, env, "status", "claude-desktop")["installed_version"]
            == VERSION
        )
        print(
            "PASS bootstrap executable to real center in isolated Desktop profile",
            flush=True,
        )
    previous = os.getenv("SAP_TEST_V210") or os.getenv("SAP_TEST_V205")
    if not previous:
        return
    prior = "2.1.0" if os.getenv("SAP_TEST_V210") else "2.0.5"
    assert tuple(map(int, VERSION.split("."))) > tuple(map(int, prior.split(".")))
    src = root / "internal/sap/tools.go"
    src.write_text(
        src.read_text(encoding="utf8").replace(
            f'const Version = "{VERSION}"', f'const Version = "{prior}"'
        ),
        encoding="utf8",
    )
    build("prior-service.exe", "./cmd/sap-gui-stable")
    clients = CLIENTS if prior == "2.1.0" else ("workbuddy",)
    for target in clients:
        exercise(root, center, previous, prior, target)


def registration(path):
    text = path.read_text(encoding="utf-8-sig")
    servers = (
        tomllib.loads(text)["mcp_servers"]
        if path.suffix == ".toml"
        else json.loads(text)["mcpServers"]
    )
    return servers["sap-gui-stable"]


def exercise_recovery(boot, center):
    """Real bootstrap, signed test feed and packaged service, no live profile."""
    import hashlib

    arch = os.environ["GOARCH"]
    previous = os.getenv("SAP_TEST_V211") or os.getenv("SAP_TEST_V210")
    if os.getenv("SAP_TEST_V211"):
        expected = "9fde26b1d9f3d27455cb890d4820a63b7d8e42bd35bfede155818c5e62767762"
        if hashlib.sha256(Path(previous).read_bytes()).hexdigest() != expected:
            raise ValueError("Expected the official V2.1.1 center")
    with tempfile.TemporaryDirectory(prefix="sap-client-") as profile:
        home = Path(profile)
        env = isolated(home)
        cfg = home / ".workbuddy/mcp.json"
        state = home / "SAPGUIStable/state.json"
        peer = home / ".claude.json"

        def bootstrap(expected, *, first=False, fail=False):
            args = [
                boot,
                "--client",
                "workbuddy",
                "--arch",
                arch if first else "auto",
                "--json",
            ]
            result = subprocess.run(
                args, env=env, cwd=home, capture_output=True, timeout=60
            )
            data = json.loads(result.stdout)
            assert result.returncode == int(fail) and data["ok"] is not fail, data
            assert data["client"] == "workbuddy" and data["status"] == expected, data
            assert data["restart_required"] == (expected == "restart_required"), data
            if not fail:
                assert data["arch"] == arch
            return data

        if previous:
            initial = invoke(previous, env, "install-new", "workbuddy", arch)
            assert initial["installed_version"] == (
                "2.1.1" if os.getenv("SAP_TEST_V211") else "2.1.0"
            )
        else:
            initial = bootstrap("restart_required", first=True)
            assert not initial["repaired"]
        before = state.read_bytes()
        old = Path(registration(cfg)["command"])
        assert old.is_relative_to(home)
        old_bytes = old.read_bytes()
        peer.write_bytes(b'{"mcpServers":{"peer":{"command":"other"}}}')
        original_peer = peer.read_bytes()
        cache = home / "SAPGUIStable/updates/latest.cache"
        original_cache = cache.read_bytes() if cache.exists() else None
        env["SAP_TEST_LOCAL_CENTER"] = str(home / "unavailable")
        assert (
            bootstrap("already_installed")["installed_version"]
            == initial["installed_version"]
        )
        for raw, code in (
            (
                b'{"mcpServers":{"sap-gui-stable":{"command":"custom"}}}',
                "CONFIG_CONFLICT",
            ),
            (b'{"mcpServers":{},"mcpServers":{}}', "CONFIG_INVALID"),
        ):
            cfg.write_bytes(raw)
            result = bootstrap("failed", fail=True)
            assert result["stage"] == "preflight" and result["error_code"] == code, (
                result
            )
            assert not result["retryable"] and cfg.read_bytes() == raw
            assert state.read_bytes() == before
        assert (cache.read_bytes() if cache.exists() else None) == original_cache
        cfg.unlink()
        if previous:
            old_result = invoke(previous, env, "status", "workbuddy", success=False)
            assert "非托管配置" in old_result["error"], old_result
            print(
                "PASS reproduced old conflict on missing WorkBuddy file",
                initial["installed_version"],
                arch,
                flush=True,
            )
            # Verify that a broken asset stops before the first configuration write.
            broken = home / "corrupt-center"
            broken.write_bytes(bytes(center.stat().st_size))
            env["SAP_TEST_LOCAL_CENTER"] = str(broken)
            result = bootstrap("failed", fail=True)
            assert (
                result["error_code"] == "HASH_MISMATCH" and result["attempts"] == 1
            ), result
            assert not cfg.exists() and state.read_bytes() == before
        env["SAP_TEST_LOCAL_CENTER"] = str(center)
        restored = bootstrap("restart_required")
        assert restored["repaired"] and restored["installed_version"] == VERSION, (
            restored
        )
        probe(registration(cfg), env, "workbuddy")
        history = state.read_bytes()
        for raw in (
            b"",
            b"{}",
            b'{"mcpServers":{}}',
            b'{"mcpServers":{"keep":{"command":"other"}}}',
        ):
            cfg.write_bytes(raw)
            restored = bootstrap("restart_required")
            assert restored["repaired"] and state.read_bytes() == history
            assert registration(cfg)["args"] == ["serve", "workbuddy"]
            if b"keep" in raw:
                assert json.loads(cfg.read_bytes())["mcpServers"]["keep"] == {
                    "command": "other"
                }
        unchanged = cfg.read_bytes()
        assert not bootstrap("already_installed")["repaired"]
        assert cfg.read_bytes() == unchanged and state.read_bytes() == history
        assert peer.read_bytes() == original_peer and old.read_bytes() == old_bytes
        assert not list(home.glob("sap-release-*"))
        if previous:
            rollback = invoke(center, env, "rollback", "workbuddy", arch)
            assert rollback["installed_version"] == initial["installed_version"]
            assert (
                state.read_bytes() == before
                and Path(registration(cfg)["command"]) == old
            )
        print(
            "PASS WorkBuddy bootstrap recovery, no-op, conflict, peer isolation and history",
            arch,
            flush=True,
        )


def exercise(root, center, previous, prior, target):
    arch = os.environ["GOARCH"]
    print("Testing simulated service", target, arch, flush=True)
    with tempfile.TemporaryDirectory(prefix="sap-client-") as profile:
        home = Path(profile)
        env = isolated(home)
        install(
            Path(previous),
            profile,
            "all",
            os.environ["GOARCH"],
            desktop=prior == "2.1.0",
            keep_desktop=True,
            tool_count=48 if prior == "2.1.0" else 45,
        )
        paths = {
            "codex": home / "config.toml",
            "workbuddy": home / ".workbuddy/mcp.json",
            "claude": home / ".claude.json",
            "claude-desktop": home / "Claude/claude_desktop_config.json",
        }
        peers = {
            name: path.read_bytes()
            for name, path in paths.items()
            if name != target and path.exists()
        }
        assert len(peers) == (3 if prior == "2.1.0" else 2)
        assert invoke(center, env, "status", target)["installed_version"] == prior
        state = home / (
            "SAPGUIStable/desktop/state.json"
            if target == "claude-desktop"
            else "SAPGUIStable/state.json"
        )
        before = state.read_bytes()
        config_path = paths[target]
        old_config = config_path.read_bytes()
        entry = registration(config_path)
        if prior == "2.1.0":
            assert entry["args"] == ["serve", target]
        old_service = Path(entry["command"])
        assert old_service.resolve().is_relative_to(home.resolve())
        old_bytes = old_service.read_bytes()

        def verify_binary(path, version):
            assert path.resolve().is_relative_to(home.resolve())
            output = subprocess.check_output(
                [path, "version"], env=env, timeout=10, text=True
            )
            assert output.strip() == f"sap-gui-stable {version} windows/{arch}", output

        verify_binary(old_service, prior)
        # Change only a disposable copy served by the fixture. Keep the signed
        # manifest and the actual release artifact unchanged across all retries.
        download = home / "fixture-asset.bin"
        env["SAP_TEST_LOCAL_CENTER"] = str(download)
        payload = center.read_bytes()
        with subprocess.Popen(
            [root / "prior-service.exe", "serve", target],
            env=env,
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
        ) as proc:
            timer = threading.Timer(90, proc.kill)
            timer.start()
            try:

                def rpc(i, method, params, choice=None):
                    data = dict(jsonrpc="2.0", method=method, params=params)
                    if i:
                        data["id"] = i
                    proc.stdin.write(json.dumps(data).encode() + b"\n")
                    proc.stdin.flush()
                    if choice:
                        answer(proc, target, choice)
                    if i:
                        return json.loads(proc.stdout.readline())["result"]

                def call(i, tool, choice=None):
                    return rpc(
                        i, "tools/call", dict(name="sap_" + tool, arguments={}), choice
                    )["structuredContent"]

                rpc(
                    1,
                    "initialize",
                    dict(
                        protocolVersion="2025-06-18",
                        capabilities={},
                        clientInfo=dict(name="test", version="1"),
                    ),
                )
                rpc(0, "notifications/initialized", {})
                assert call(2, "check_update")["available"]

                notice = home / f"SAPGUIStable/updates/{target}.notice"

                def check_undecided():
                    assert not notice.exists(), "notice recorded before decision"
                    assert not prompt_released(notice), "prompt lock released early"
                    assert state.read_bytes() == before

                def check_open():
                    assert call(20, "update_status")["update"]["Stage"] == "idle"
                    assert call(21, "install_update")["ok"] is False
                    check_undecided()
                    assert not download.exists()

                auto = os.environ.get("SAP_TEST_AUTO_CONFIRM") == "1"
                if auto:
                    download.write_bytes(payload)

                    def check_open_auto():
                        assert call(22, "update_status")["update"]["Stage"] == "idle"
                        check_undecided()

                    answer(proc, target, wc.IDYES, check_open_auto)
                    answer(proc, target, wc.IDOK)
                    print(
                        "PASS automatic confirmation, details, responsive stdio, restart notice",
                        flush=True,
                    )
                else:
                    answer(proc, target, wc.IDCANCEL, check_open)
                    for _ in range(100):
                        if notice.exists() and prompt_released(notice):
                            break
                        time.sleep(0.05)
                    assert prompt_released(notice) and notice.read_text() == VERSION
                    print(
                        "PASS automatic details, responsive stdio, concurrent prompt excluded, close deferred",
                        flush=True,
                    )
                    expired = time.time() - 25 * 3600
                    os.utime(notice, (expired, expired))
                    started = time.time()
                    cancelled = call(3, "install_update", wc.IDNO)
                    assert cancelled.get("status") == "cancelled", cancelled
                    assert notice.read_text() == VERSION
                    assert notice.stat().st_mtime >= started - 1, "snooze not renewed"
                    assert state.read_bytes() == before
                    for request_id, label, body in (
                        (4, "truncated", payload[: len(payload) // 2]),
                        (
                            6,
                            "same-size corruption",
                            payload[:-1] + bytes([payload[-1] ^ 1]),
                        ),
                    ):
                        download.write_bytes(body)
                        result = call(request_id, "install_update", wc.IDYES)
                        assert result["ok"] is False and result["error"], result
                        failed = call(request_id + 1, "update_status")["update"]
                        assert (
                            failed["Stage"] == "failed" and failed["Version"] == VERSION
                        ), failed
                        assert (
                            state.read_bytes() == before
                            and config_path.read_bytes() == old_config
                        )
                        assert old_service.read_bytes() == old_bytes
                        assert not list(home.glob("sap-release-*"))
                        print(
                            "PASS",
                            label,
                            "rejected, previous service and registration preserved, no partial files",
                            flush=True,
                        )
                    download.write_bytes(payload)
                    assert call(8, "install_update", wc.IDYES)["restart_required"]
                assert call(9, "update_status")["update"]["Stage"] == "restart_required"
                if auto:
                    notice = home / f"SAPGUIStable/updates/{target}.notice"
                    for _ in range(100):
                        if prompt_released(notice):
                            break
                        time.sleep(0.05)
                assert call(10, "install_update")["restart_required"]
                assert (
                    invoke(center, env, "status", target)["installed_version"]
                    == VERSION
                )
                for name, original in peers.items():
                    assert paths[name].read_bytes() == original, name
                    assert (
                        invoke(center, env, "status", name)["installed_version"]
                        == prior
                    )
                print(
                    f"PASS simulated MCP {target} {arch} {prior} to {VERSION}, current client only, pending restart",
                    flush=True,
                )
            finally:
                proc.stdin.close()
                proc.wait(timeout=12)
                timer.cancel()
        entry = registration(config_path)
        verify_binary(Path(entry["command"]), VERSION)
        status = probe(entry, env, target)
        assert status["update"]["Stage"] == "active", status
        assert status["update"]["Version"] == VERSION, status
        print("PASS registered service restarted with active update", flush=True)


if __name__ == "__main__":
    rehearse()
