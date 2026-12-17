import hashlib
import json
import os
import pathlib
import re
import subprocess
import tempfile
import tomllib
import zipfile
from release_version import VERSION, distribution_parser, previous_release

P = pathlib.Path
parser = distribution_parser()
parser.add_argument(
    "--baseline",
    type=lambda p: P(p).resolve(strict=True),
    help="Previous release ZIP for upgrade checks, with adjacent .sha256",
)
options = parser.parse_args()
archive = options.dist / f"SAP-GUI-Stable-v{VERSION}.zip"
baseline = options.baseline or previous_release()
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
                assert entry["args"] == ["serve", ["codex","workbuddy","claude"][i]]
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
                hello = json.loads(proc.stdout.readline())["result"]
                assert hello["serverInfo"]["version"] == VERSION
                assert "su3_structure" in hello["instructions"]
                assert "原生权限策略" in hello["instructions"]
                assert "不得改用其他工具重试" in hello["instructions"]
                send(ready)
                send(listing)
                tools = json.loads(proc.stdout.readline())["result"]["tools"]
                by_name = {tool["name"]: tool for tool in tools}
                assert len(tools) == len(by_name) == 48
                assert set(by_name) == documented, (set(by_name) ^ documented)
                assert all(name.removeprefix("mcp__sap-gui-stable__") in by_name for name in permission_names)
                for tool in tools:
                    assert not any(x in tool["description"] for x in (
                        "免确认", "逐次确认", "本机确认", "本地确认", "弹窗确认", "逐项确认"
                    )), tool["name"]
                    assert not {"approved", "confirmed"}.intersection(
                        tool["inputSchema"].get("properties", {})
                    )
                assert by_name["sap_read_fields"]["inputSchema"]["required"] == ["field_ids"]
                assert by_name["sap_check_query_fields"]["inputSchema"]["required"] == ["fields"]
                wait = by_name["sap_get_export_status"]["inputSchema"]["properties"]["wait_seconds"]
                assert wait["minimum"] == 0 and wait["default"] == wait["maximum"] == 20
                assert (
                    "su3_structure" in by_name["sap_execute_transaction"]["description"]
                )
                schema = by_name["sap_run_query_template"]["inputSchema"]
                assert schema["required"] == ["template_id"]
                assert schema["additionalProperties"] is False
                assert list(schema["properties"]) == ["template_id"]
                ids = schema["properties"]["template_id"]["enum"]
                assert sorted(ids) == [
                    "selection_overview",
                    "su3_structure",
                    "table_inventory",
                ]
                send(
                    {
                        "jsonrpc": "2.0",
                        "id": 3,
                        "method": "tools/call",
                        "params": {"name": "sap_list_query_templates", "arguments": {}},
                    }
                )
                catalog = json.loads(proc.stdout.readline())["result"][
                    "structuredContent"
                ]
                assert catalog["ok"] and sorted(
                    t["id"] for t in catalog["templates"]
                ) == sorted(ids)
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
        return result.stderr.decode("utf8")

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
    state = root / "state.json"
    saved = state.read_bytes()
    state.unlink()
    unchanged = footprint()
    for action in ("status", "install", "rollback", "uninstall"):
        error = run_one(action, "all", "386", fail=True)
        assert "保留配置并联系 IT" in error and "安装 / 修复" not in error
        assert unchanged == footprint()
    state.write_bytes(saved)
    print("PASS orphaned configs stop packaged CLI without writes")
    assert one == apply("install", "-arch", "386")
    assert one != apply("install", "-arch", "amd64")
    assert one == apply("rollback")
    apply("uninstall")
    if options.baseline is None and not baseline.exists():
        print("SKIP upgrade and rollback: no baseline ZIP, supply --baseline")
        return
    assert (
        hashlib.sha256(baseline.read_bytes()).hexdigest()
        == P(str(baseline) + ".sha256").read_text().split()[0]
    )
    version_match = re.fullmatch(r"SAP-GUI-Stable-v([0-9a-zA-Z.-]+)[.]zip", baseline.name)
    assert version_match and version_match[1] != VERSION
    previous = version_match[1]
    for old_arch in ("386", "amd64"):
        without_workbuddy = files[1].read_bytes()
        old = home / ("baseline-" + old_arch)
        with zipfile.ZipFile(baseline) as z:
            for member in (
                "安装程序.exe",
                f"bin/windows-{old_arch}/sap-gui-stable.exe",
            ):
                z.extract(member, old)
        subprocess.run(
            [old / "安装程序.exe", "install", "-arch", old_arch, "-clients", "all"],
            env=env,
            check=True,
            stdout=subprocess.DEVNULL,
        )
        # Simulate employee choices after installing the old release.
        native = (
            b'\n[mcp_servers.sap-gui-stable.tools.sap_send_key]\n'
            b'approval_mode = "prompt"\n'
            b'[mcp_servers.sap-gui-stable.tools.sap_press_button]\n'
            b'approval_mode = "prompt"\n'
        )
        files[0].write_bytes(files[0].read_bytes() + native)
        prior = snapshot()
        assert prior[0] == before and len(set(prior[1])) == 1
        prior_config = [path.read_bytes() for path in files]
        exe = P(prior[1][0])
        assert exe.is_relative_to(home) and exe.parent.name.startswith(previous + "-")
        digest = hashlib.sha256(exe.read_bytes()).digest()
        assert (
            digest
            == hashlib.sha256(
                (old / f"bin/windows-{old_arch}/sap-gui-stable.exe").read_bytes()
            ).digest()
        )
        for new_arch in ("386", "amd64"):
            # Trial one client before a wider rollout. Both versions can be shared.
            original_state = json.loads(state.read_bytes())
            # Simulate removal in WorkBuddy without changing installer history.
            files[1].write_bytes(without_workbuddy)
            missing = footprint()
            run_one("install", "all", new_arch, fail=True)
            assert footprint() == missing
            run_one("install", "workbuddy", new_arch)
            repaired, repaired_commands = snapshot()
            assert repaired == before
            for peer in (0, 2):
                assert files[peer].read_bytes() == prior_config[peer]
            assert repaired_commands[0] == repaired_commands[2] == str(exe)
            assert P(repaired_commands[1]).read_bytes() == (
                setup.parent / f"bin/windows-{new_arch}/sap-gui-stable.exe"
            ).read_bytes()
            run_one("rollback", "workbuddy")
            assert [p.read_bytes() for p in files] == prior_config
            assert json.loads(state.read_bytes()) == original_state
            print(f"PASS WorkBuddy removal {previous} {old_arch} to {new_arch} and rollback")
            run_one("install", "workbuddy", new_arch)
            other, commands = snapshot()
            trial = P(commands[1])
            assert other == before and commands == [str(exe), str(trial), str(exe)]
            assert trial != exe and trial.is_relative_to(root / "versions")
            assert trial.read_bytes() == (
                setup.parent / f"bin/windows-{new_arch}/sap-gui-stable.exe"
            ).read_bytes()
            assert all(files[i].read_bytes() == prior_config[i] for i in (0, 2))
            assert hashlib.sha256(exe.read_bytes()).digest() == digest
            handshake(trial)
            run_one("install", "codex", new_arch)
            assert snapshot() == (before, [str(trial), str(trial), str(exe)])
            run_one("rollback", "workbuddy")
            assert snapshot() == (before, [str(trial), str(exe), str(exe)])
            assert all(files[i].read_bytes() == prior_config[i] for i in (1, 2))
            handshake(trial)
            run_one("rollback", "codex")
            assert not trial.exists() and json.loads(state.read_bytes()) == original_state
            assert snapshot() == prior and [p.read_bytes() for p in files] == prior_config
            assert hashlib.sha256(exe.read_bytes()).digest() == digest
            print(f"PASS staged {previous} {old_arch} to {VERSION} {new_arch}, WorkBuddy first, shared rollback")

            installed = P(apply("install", "-arch", new_arch))
            assert native in files[0].read_bytes(), "native tool policy changed"
            assert (
                installed.read_bytes()
                == (
                    setup.parent / f"bin/windows-{new_arch}/sap-gui-stable.exe"
                ).read_bytes()
            )
            subprocess.run(
                [setup, "rollback", "-clients", "all"],
                env=env,
                check=True,
                stdout=subprocess.DEVNULL,
            )
            assert (
                snapshot() == prior
                and hashlib.sha256(exe.read_bytes()).digest() == digest
            )
            assert [path.read_bytes() for path in files] == prior_config
            print(
                f"PASS {previous} {old_arch} to {VERSION} {new_arch} and rollback, binary and settings restored"
            )
        apply("uninstall")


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
                "智能体权限设置.txt",
                "第一次使用请看这里.html",
                "常见问题与故障排查.html",
                "数据保护与操作确认说明.html",
                "工具清单.txt",
                "THIRD-PARTY.txt",
                "bin/windows-386/sap-gui-stable.exe",
                "bin/windows-amd64/sap-gui-stable.exe",
            }
            <= set(expected)
            and set(z.namelist()) == set(expected) | {"SHA256SUMS.txt"}
        )
        for path, digest in expected.items():
            assert ".." not in P(path).parts and not P(path).drive and not P(path).root
            member = z.read(path)
            assert hashlib.sha256(member).hexdigest() == digest
            if path.endswith("/sap-gui-stable.exe"):
                assert b"MessageBoxTimeoutW" not in member, path
        for name in expected:
            if name.endswith(".html"):
                html = z.read(name).decode("utf-8-sig")
                for link in re.findall(r'(?:src|href)="([^"#?]+)', html):
                    if ":" not in link:
                        assert link in expected, (name, link)
        catalog = z.read("工具清单.txt").decode("utf-8-sig").splitlines()
        documented = {line for line in catalog if line.startswith("sap_")}
        assert len(documented) == 48
        assert "报表查询规则.png" not in expected
        guide = chr(10).join(z.read("智能体权限设置.txt").decode("utf-8-sig").splitlines())
        rules = json.JSONDecoder().raw_decode(guide[guide.index("{"):])[0]["permissions"]
        permission_names = rules["ask"] + rules["allow"] + rules["deny"]
        assert len(permission_names) == len(set(permission_names)) and not any("*" in name for name in permission_names)
        example = guide[guide.index("[mcp_servers."):].split("\n\nprompt ", 1)[0]
        tools = tomllib.loads(example)["mcp_servers"]["sap-gui-stable"]["tools"]
        for tool in ("sap_send_key", "sap_press_button"):
            assert "mcp__sap-gui-stable__" + tool in rules["ask"]
            assert tools[tool]["approval_mode"] == "prompt"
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
        fixture.write_bytes(
            (P(d) / f"bin/windows-{arch}/sap-gui-stable.exe").read_bytes()
        )
        mixed[key] = str(base)
    mixed["ProgramFiles"] = mixed["ProgramFiles(x86)"]
    declined = subprocess.run(
        [setup],
        env=mixed,
        input=b"1\n\n\n",
        capture_output=True,
        timeout=20,
        check=True,
    )
    assert "无法确定" in declined.stdout.decode("utf8")
    refused = subprocess.run(
        [setup, "install", "-clients", "codex"],
        env=mixed,
        capture_output=True,
        timeout=20,
    )
    assert refused.returncode == 1 and b"-arch" in refused.stderr
    assert not (P(d) / "config.toml").exists()
    assert not (P(d) / "SAPGUIStable/state.json").exists()
    print("PASS mixed SAP GUI architectures require a choice before install")
    profile = P(d).joinpath(*(["财务中心 共享办公 & 测试"] * 19))
    assert len(str(profile)) > 260
    check(env)
    with tempfile.TemporaryDirectory(dir=d) as desktop_home:
        home = P(desktop_home)
        isolated = dict(env, **dict.fromkeys(('APPDATA','LOCALAPPDATA','HOME','USERPROFILE','CLAUDE_CONFIG_DIR','CODEX_HOME'), desktop_home))
        config = home/'Claude/claude_desktop_config.json'
        config.parent.mkdir()
        config.write_text('{"preferences":{"keep":true}}', 'utf8')
        def desktop(action, *args):
            result = subprocess.run([setup, action, '-clients', 'claude-desktop', *args],
                                    env=isolated, capture_output=True, check=True, timeout=30)
            data = json.loads(config.read_bytes())
            assert data['preferences']['keep'] and not (home/'.claude.json').exists()
            entry = data.get('mcpServers', {}).get('sap-gui-stable')
            if entry:
                assert entry['args'] == ['serve','claude-desktop'] and P(entry['command']).is_file()
                assert '配置正常' in result.stdout.decode()
            return entry
        assert not desktop('status')
        first = desktop('install', '-arch','386')
        assert first and desktop('status') == first
        second = desktop('install','-arch','amd64')
        assert second and first != second and desktop('rollback') == first
        assert not desktop('uninstall') and not desktop('status')
        print('PASS Claude Desktop isolated configuration lifecycle')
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
