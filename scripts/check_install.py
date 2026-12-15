import hashlib
import json
import os
import pathlib
import subprocess
import tempfile
import tomllib
import zipfile
from release_version import VERSION, distribution_parser

P = pathlib.Path
archive = distribution_parser().parse_args().dist / f"SAP-GUI-Stable-v{VERSION}.zip"
if not __debug__:
    raise RuntimeError("Run without -O")


def extended(path):
    return P("\\\\?\\" + str(path))


def check(env, single=False):
    path_for_test = extended if single else P
    home = path_for_test(env["USERPROFILE"])
    files = [
        path_for_test(env["CODEX_HOME"]) / "config.toml",
        home / ".workbuddy/mcp.json",
        path_for_test(env["CLAUDE_CONFIG_DIR"]) / ".claude.json",
    ]

    def snapshot():
        other, commands = [], []
        for i, path in enumerate(files):
            data = path.read_text("utf-8-sig") if path.exists() else ""
            root = (json.loads(data) if i else tomllib.loads(data)) if data else {}
            servers = root.setdefault("mcpServers" if i else "mcp_servers", {})
            entry = servers.pop("sap-gui-stable", {})
            if entry:
                assert entry["args"] == ["serve"]
            commands.append(entry.get("command"))
            other.append(root)
        return other, commands

    for i, path in enumerate(files):
        path.parent.mkdir(exist_ok=True, parents=True)
        path.write_text("example = 42" if i == 0 else '{"example":42}', encoding="utf8")
    before, _ = snapshot()

    def handshake(path):
        init = {
            "jsonrpc": "2.0",
            "id": 1,
            "method": "initialize",
            "params": {
                "protocolVersion": "2025-06-18",
                "capabilities": {},
                "clientInfo": {"name": "isolated-test", "version": "1"},
            },
        }
        ready = {"jsonrpc": "2.0", "method": "notifications/initialized"}
        listing = {"jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": {}}
        import threading

        with subprocess.Popen(
            [path, "serve"], stdin=subprocess.PIPE, stdout=subprocess.PIPE, env=env
        ) as proc:
            watchdog = threading.Timer(20, proc.kill)
            watchdog.start()
            try:

                def send(m):
                    proc.stdin.write((json.dumps(m) + chr(10)).encode())
                    proc.stdin.flush()

                send(init)
                assert (
                    json.loads(proc.stdout.readline())["result"]["serverInfo"][
                        "version"
                    ]
                    == VERSION
                )
                send(ready)
                send(listing)
                assert len(json.loads(proc.stdout.readline())["result"]["tools"]) == 29
                proc.stdin.close()
                assert proc.wait() == 0
            finally:
                watchdog.cancel()
                if proc.poll() is None:
                    proc.kill()

    def apply(*args):
        subprocess.run(
            [setup, *args, "-clients", "all"],
            env=env,
            check=True,
            stdout=subprocess.DEVNULL,
        )
        after, commands = snapshot()
        assert before == after, "unrelated settings changed"
        assert len(set(commands)) == 1
        if args[0] == "uninstall":
            assert commands[0] is None
        else:
            assert P(commands[0]).is_file() and P(commands[0]).is_relative_to(home)
            handshake(commands[0])
        print("PASS", *args, "3 configs, unrelated settings preserved")
        return commands[0]

    names = ("codex", "workbuddy", "claude")
    root = P(env["LOCALAPPDATA"]) / "SAPGUIStable"

    def run_one(action, client, arch=None, fail=False):
        args = [setup, action, "-clients", client]
        if arch:
            args.extend(["-arch", arch])
        result = subprocess.run(args, env=env, capture_output=True, timeout=30)
        assert result.returncode == int(fail), (args, result.stderr)
        assert b"private-example" not in result.stderr + result.stdout

    def footprint():
        return {
            p: hashlib.sha256(p.read_bytes()).digest()
            for p in [*files, *root.rglob("*")]
            if p.is_file()
        }

    for i, client in enumerate(names if single else ()):
        selected = files[i]
        original = selected.read_bytes()
        peers = {p: p.read_bytes() for p in files if p != selected}

        def verify_one(expected_arch):
            other, commands = snapshot()
            assert other == before and all(
                p.read_bytes() == b for p, b in peers.items()
            )
            assert all(c is None for j, c in enumerate(commands) if j != i)
            history = json.loads((root / "state.json").read_bytes())
            if expected_arch is None:
                assert commands[i] is None and history == {}
                assert not list((root / "versions").rglob("*.exe"))
                return
            exe = P(commands[i])
            assert exe.is_relative_to(root / "versions") and len(str(selected)) > 264
            assert set(history) == {client} and history[client][-1] == commands[i]
            assert (
                exe.read_bytes()
                == (
                    setup.parent / "bin" / ("windows-" + expected_arch) / exe.name
                ).read_bytes()
            )
            handshake(str(exe))
            return exe

        unmanaged = (
            b'[mcp_servers.sap-gui-stable]\ncommand="private-example"\n'
            if i == 0
            else b'{"mcpServers":{"sap-gui-stable":{"command":"private-example"}}}'
        )
        selected.write_bytes(unmanaged)
        unchanged = footprint()
        run_one("install", client, "386", fail=True)
        assert unchanged == footprint()
        selected.write_bytes(b"\xef\xbb\xbf" + original + b"\r\n")
        run_one("install", client, "386")
        first = verify_one("386")
        unchanged = footprint()
        run_one("install", client, "386")
        run_one("rollback", client, fail=True)
        assert unchanged == footprint()
        run_one("install", client, "amd64")
        second = verify_one("amd64")
        managed = selected.read_bytes()
        assert managed.startswith(b"\xef\xbb\xbf")
        if i:
            doc = json.loads(managed)
            doc["mcpServers"]["sap-gui-stable"]["command"] = "private-example"
            modified = json.dumps(doc).encode()
        else:
            modified = managed.replace(b"enabled = true", b"enabled = false")
        selected.write_bytes(modified)
        unchanged = footprint()
        for action in ("install", "rollback", "uninstall", "status"):
            run_one(action, client, "386" if action == "install" else None, fail=True)
            assert unchanged == footprint()
        selected.write_bytes(managed)
        run_one("rollback", client)
        assert verify_one("386") == first and not second.exists()
        run_one("uninstall", client)
        verify_one(None)
        assert selected.read_bytes().startswith(b"\xef\xbb\xbf")
        selected.write_bytes(original)
        print(
            "PASS",
            client,
            "isolated lifecycle, BOM, conflicts, config path",
            len(str(selected)) - 4,
        )

    if single:
        return
    one = apply("install", "-arch", "386")
    assert one == apply("install", "-arch", "386")
    assert one != apply("install", "-arch", "amd64")
    assert one == apply("rollback")
    apply("uninstall")
    baseline = P(__file__).resolve().parents[1] / "dist/SAP-GUI-Stable-v1.0.0.zip"
    if baseline.exists():
        old = home / "baseline"
        assert (
            hashlib.sha256(baseline.read_bytes()).hexdigest()
            == P(str(baseline) + ".sha256").read_text().split()[0]
        )
        with zipfile.ZipFile(baseline) as z:
            for member in ("安装程序.exe", "bin/windows-386/sap-gui-stable.exe"):
                z.extract(member, old)
        subprocess.run(
            [old / "安装程序.exe", "install", "-arch", "386", "-clients", "all"],
            env=env,
            check=True,
            stdout=subprocess.DEVNULL,
        )
        prior = snapshot()
        exe = P(prior[1][0])
        assert exe.is_relative_to(home) and "1.0.0-" in exe.parent.name
        digest = hashlib.sha256(exe.read_bytes()).digest()
        apply("install", "-arch", "amd64")
        subprocess.run(
            [setup, "rollback", "-clients", "all"],
            env=env,
            check=True,
            stdout=subprocess.DEVNULL,
        )
        assert (
            snapshot() == prior and hashlib.sha256(exe.read_bytes()).digest() == digest
        )
        print(
            "PASS isolated v1 to v2 and rollback, original binary and settings restored"
        )


with tempfile.TemporaryDirectory(prefix="SAP test 中文 ") as d:
    assert (
        hashlib.sha256(archive.read_bytes()).hexdigest()
        == P(str(archive) + ".sha256").read_text().split()[0]
    )
    with zipfile.ZipFile(archive) as z:
        entries = z.read("SHA256SUMS.txt").decode().splitlines()
        expected = {line.split("  ", 1)[1]: line[:64] for line in entries}
        assert (
            len(z.namelist()) == len(expected) + 1
            and {
                "管理中心.exe",
                "安装程序.exe",
                "使用手册.html",
                "第一次使用请看这里.html",
                "常见问题与故障排查.html",
                "数据保护与操作确认说明.html",
                "THIRD-PARTY.txt",
                "bin/windows-386/sap-gui-stable.exe",
                "bin/windows-amd64/sap-gui-stable.exe",
            }
            <= set(expected)
            and set(z.namelist()) == set(expected) | {"SHA256SUMS.txt"}
        )
        for path, digest in expected.items():
            assert ".." not in P(path).parts and not P(path).drive and not P(path).root
            assert hashlib.sha256(z.read(path)).hexdigest() == digest
        z.extractall(d)
    print("PASS ZIP and", len(expected), "member hashes")
    setup = P(d) / "安装程序.exe"
    env = dict(
        os.environ,
        USERPROFILE=d,
        HOME=d,
        APPDATA=d,
        LOCALAPPDATA=d,
        CODEX_HOME=d,
        CLAUDE_CONFIG_DIR=d,
    )
    subprocess.run(
        [P(d) / "管理中心.exe", "--check-ui"],
        env=env,
        check=True,
        timeout=20,
        creationflags=subprocess.CREATE_NO_WINDOW,
    )
    print("PASS hidden management window and controls")
    # Use the package's PE headers as fixtures. Neither fixture is executed.
    mixed = env.copy()
    for key, arch in [("ProgramW6432", "amd64"), ("ProgramFiles(x86)", "386")]:
        base = P(d) / arch
        fixture = base / "SAP/FrontEnd/SAPgui/saplogon.exe"
        fixture.parent.mkdir(parents=True)
        fixture.write_bytes((P(d) / f"bin/windows-{arch}/sap-gui-stable.exe").read_bytes())
        mixed[key] = str(base)
    mixed["ProgramFiles"] = mixed["ProgramFiles(x86)"]
    declined = subprocess.run(
        [setup], env=mixed, input=b"1\n\n\n", capture_output=True, timeout=20, check=True
    )
    assert "无法确定" in declined.stdout.decode("utf8")
    refused = subprocess.run(
        [setup, "install", "-clients", "codex"], env=mixed, capture_output=True, timeout=20
    )
    assert refused.returncode == 1 and b"-arch" in refused.stderr
    assert not (P(d) / "config.toml").exists()
    assert not (P(d) / "SAPGUIStable/state.json").exists()
    print("PASS mixed SAP GUI architectures require a choice before install")
    profile = P(d).joinpath(*(["财务中心 共享办公 & 测试"] * 19))
    assert len(str(profile)) > 260
    check(env)
    with tempfile.TemporaryDirectory(dir=extended(d)) as temp:
        profile = P(d) / P(temp).name / profile.relative_to(d)
        isolated = dict(
            env,
            USERPROFILE=str(profile),
            HOME=str(profile),
            APPDATA=str(profile),
            LOCALAPPDATA=str(profile),
            CODEX_HOME=str(profile / "配置 Codex"),
            CLAUDE_CONFIG_DIR=str(profile / "配置 Claude"),
        )
        failed = subprocess.run(
            [setup, "install", "-clients", "all", "-arch", "386"],
            env=isolated,
            capture_output=True,
            timeout=30,
        )
        assert failed.returncode == 1 and b"LOCALAPPDATA" in failed.stderr
        assert not extended(profile).exists()
        print("PASS overlong executable path rejected before installation")
        isolated["LOCALAPPDATA"] = str(P(d) / "本地 应用 & 服务")
        check(isolated, single=True)
