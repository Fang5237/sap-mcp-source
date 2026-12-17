"""Exercise the packaged center and its MCP, always in disposable profiles."""

import json
import os
import subprocess
import sys
import tempfile
import tomllib
from pathlib import Path
from release_version import VERSION

CLIENTS = ("codex", "workbuddy", "claude", "claude-desktop")


def isolated(root):
    env = os.environ.copy()
    for k in (
        "USERPROFILE",
        "APPDATA",
        "LOCALAPPDATA",
        "HOME",
        "CODEX_HOME",
        "CLAUDE_CONFIG_DIR",
        "TEMP",
        "TMP",
    ):
        env[k] = str(root)
    return env


def invoke(exe, env, action, client, arch="amd64", success=True, confirm=False):
    r = subprocess.run(
        [exe, action, "--client", client, "--arch", arch, "--json"]
        + (["--confirm", VERSION] if confirm else []),
        env=env,
        capture_output=True,
        timeout=60,
    )
    assert r.stdout, (r.returncode, r.stderr[:150])
    out = json.loads(r.stdout)
    assert (r.returncode == 0) == out["ok"] == success, out
    return out


def probe(entry, env, client, *, live_feed=False):
    assert entry["args"] == ["serve", client], entry["args"]
    with subprocess.Popen(
        [entry["command"], *entry["args"]],
        env=env,
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
    ) as proc:
        reqs = [
            (
                "initialize",
                dict(
                    protocolVersion="2025-06-18",
                    capabilities={},
                    clientInfo=dict(name="test", version="1"),
                ),
            ),
            ("notifications/initialized", {}),
            ("tools/list", {}),
            ("tools/call", dict(name="sap_update_status", arguments={})),
            (
                "tools/call",
                dict(
                    name="sap_install_update",
                    arguments={"url": "https://example.invalid/"},
                ),
            ),
        ]
        if live_feed:
            reqs.extend(
                ("tools/call", dict(name=tool, arguments={}))
                for tool in (
                    "sap_check_update",
                    "sap_install_update",
                    "sap_update_status",
                )
            )
        lines = []
        for i, (method, params) in enumerate(reqs, 1):
            req = dict(jsonrpc="2.0", method=method, params=params)
            if i != 2:
                req["id"] = i
            lines.append(json.dumps(req).encode() + b"\n")
        import threading

        timer = threading.Timer(60 if live_feed else 25, proc.kill)
        timer.start()
        try:
            results = {}
            for i, line in enumerate(lines, 1):
                proc.stdin.write(line)
                proc.stdin.flush()
                if i != 2:
                    results[i] = json.loads(proc.stdout.readline())
            assert results[1]["result"]["serverInfo"]["version"] == VERSION
            tools = {t["name"]: t for t in results[3]["result"]["tools"]}
            assert len(tools) == 48
            for tool in ("sap_update_status", "sap_check_update", "sap_install_update"):
                assert tool in tools
                assert bool(tools[tool]["annotations"].get("readOnlyHint")) == (
                    tool != "sap_install_update"
                )
            status = results[4]["result"]["structuredContent"]
            assert status["client"] == client and status["ok"], status
            assert status["running_version"] == VERSION, status
            assert "error" in results[5] or results[5]["result"]["isError"]
            if live_feed:
                for i in (6, 7):
                    reply = results[i]["result"]["structuredContent"]
                    assert reply["ok"] and reply["client"] == client, reply
                    assert (
                        reply["latest_version"] == reply["running_version"] == VERSION
                    ), reply
                    assert reply["available"] is False and not reply.get(
                        "restart_required"
                    ), reply
                assert results[8]["result"]["structuredContent"] == status
        finally:
            proc.stdin.close()
            proc.wait(timeout=12)
            timer.cancel()
        return status


def check(exe):
    for arch in ("386", "amd64"):
        with tempfile.TemporaryDirectory() as profile:
            home = Path(profile)
            env = isolated(home)
            paths = [
                home / "config.toml",
                home / ".workbuddy/mcp.json",
                home / ".claude.json",
                home / "Claude/claude_desktop_config.json",
            ]
            invoke(exe, env, "install", "all", arch, False)
            for name, path in zip(CLIENTS, paths):
                others = {
                    p: p.read_bytes() if p.exists() else None
                    for p in paths
                    if p != path
                }
                r = invoke(exe, env, "install-new", name, arch)
                invoke(exe, env, "install-new", name, arch, False)
                assert r["installed_version"] == VERSION and r["restart_required"], r
                assert invoke(exe, env, "status", name)["arch"] == arch
                config = path.read_text(encoding="utf-8-sig")
                servers = (
                    tomllib.loads(config)["mcp_servers"]
                    if name == "codex"
                    else json.loads(config)["mcpServers"]
                )
                probe(servers["sap-gui-stable"], env, name)
                invoke(exe, env, "apply-update", name, arch, False, True)
                assert all(
                    (p.read_bytes() if p.exists() else None) == before
                    for p, before in others.items()
                )
                print(
                    "PASS",
                    arch,
                    name,
                    "install, status, discovery, invalid URL rejection, isolation, same version rejection",
                    flush=True,
                )


def prior_upgrade(exe, previous):
    from center_install import install

    for arch in ("386", "amd64"):
        with tempfile.TemporaryDirectory(prefix="sap-client-") as profile:
            home = Path(profile)
            env = isolated(home)
            install(
                previous,
                profile,
                "all",
                arch,
                desktop=True,
                keep_desktop=True,
                tool_count=45,
            )
            for name in CLIENTS:
                state = home / (
                    "SAPGUIStable/desktop/state.json"
                    if name == "claude-desktop"
                    else "SAPGUIStable/state.json"
                )
                original = json.loads(state.read_bytes())
                before = state.read_bytes()
                assert invoke(exe, env, "status", name)["installed_version"] == "2.0.5"
                invoke(exe, env, "apply-update", name, arch, False)
                invoke(
                    exe,
                    env,
                    "apply-update",
                    name,
                    "386" if arch == "amd64" else "amd64",
                    False,
                    True,
                )
                assert state.read_bytes() == before
                result = invoke(exe, env, "apply-update", name, "auto", True, True)
                assert (
                    result["arch"] == arch and result["installed_version"] == VERSION
                ), result
                history = json.loads(state.read_bytes())
                assert history[name][:-1] == original[name] and all(
                    Path(p).is_file() for p in history[name]
                )
                assert all(history[k] == v for k, v in original.items() if k != name)
                if arch == "amd64":
                    install(exe, profile, name, arch, rollback=True)
                else:
                    assert (
                        invoke(exe, env, "rollback", name)["installed_version"]
                        == "2.0.5"
                    )
                assert json.loads(state.read_bytes()) == original
                assert (
                    invoke(exe, env, "status", name)["last_update"]["Version"]
                    == "2.0.5"
                )
                invoke(exe, env, "rollback", name, arch, False)
                print("PASS", arch, name, "2.0.5 upgrade and rollback", flush=True)


if __name__ == "__main__":
    exe = Path(sys.argv[1]).resolve(strict=True)
    check(exe)
    if previous := os.getenv("SAP_TEST_V205"):
        prior_upgrade(exe, previous)
