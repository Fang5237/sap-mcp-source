"""Explicit live acceptance. Run serially after publishing the signed feed."""

import argparse
import hashlib
import json
from pathlib import Path
import subprocess
import tempfile
import tomllib
import urllib.request
from check_online import CLIENTS, isolated, invoke, probe, VERSION
from stage_site import BASE, PAGES

SITE = "https://fang5237.github.io/sap-mcp/"


def fetch(url, reference):
    expected = reference.read_bytes()
    with urllib.request.urlopen(url, timeout=150) as response:
        body = response.read(len(expected) + 1)
        if (
            response.status != 200
            or not response.url.startswith("https://")
            or body != expected
        ):
            raise RuntimeError("Public file differs: " + reference.name)
    print(
        "PASS public bytes",
        reference.name,
        hashlib.sha256(body).hexdigest(),
        flush=True,
    )
    return body


def main():
    from center_install import install

    parser = argparse.ArgumentParser()
    parser.add_argument(
        "staged",
        type=Path,
        help="Trusted local output of stage_site with verified signature",
    )
    parser.add_argument("previous", type=Path, help="Local v2.0.5 center")
    args = parser.parse_args()
    if not __debug__:
        parser.error("Run without -O")
    for name in (*PAGES, "latest.json", "latest.json.sig"):
        fetch(
            SITE + ("" if name == "index.html" else name), args.staged / "pages" / name
        )
    with tempfile.TemporaryDirectory(prefix="sap-public-") as root:
        for name in ("SAP-MCP-Setup.exe", "SAP-MCP.exe", "THIRD-PARTY.txt"):
            (Path(root) / name).write_bytes(
                fetch(BASE + name, args.staged / "assets" / name)
            )
        center = Path(root) / "SAP-MCP.exe"
        boot = Path(root) / "SAP-MCP-Setup.exe"
        for arch in ("386", "amd64"):
            for client, path in zip(
                CLIENTS,
                (
                    "config.toml",
                    ".workbuddy/mcp.json",
                    ".claude.json",
                    "Claude/claude_desktop_config.json",
                ),
                strict=True,
            ):
                with tempfile.TemporaryDirectory(prefix="sap-client-") as profile:
                    home = Path(profile)
                    env = isolated(home)
                    result = subprocess.run(
                        [boot, "--client", client, "--arch", arch, "--json"],
                        env=env,
                        cwd=home,
                        capture_output=True,
                        timeout=480,
                    )
                    data = json.loads(result.stdout)
                    assert (
                        result.returncode == 0
                        and data["ok"]
                        and data["client"] == client
                        and data["arch"] == arch
                        and data["installed_version"] == VERSION
                        and data["status"] == "restart_required"
                        and not data["repaired"]
                        and data["restart_required"]
                    ), data
                    config = (home / path).read_text(encoding="utf-8-sig")
                    servers = (
                        tomllib.loads(config)["mcp_servers"]
                        if client == "codex"
                        else json.loads(config)["mcpServers"]
                    )
                    entry = servers["sap-gui-stable"]
                    state = home / (
                        "SAPGUIStable/desktop/state.json"
                        if client == "claude-desktop"
                        else "SAPGUIStable/state.json"
                    )

                    def snapshot():
                        return [
                            (
                                f.stat().st_mtime_ns,
                                hashlib.sha256(f.read_bytes()).digest(),
                            )
                            for f in (home / path, state, Path(entry["command"]))
                        ]

                    before = snapshot()
                    probe(entry, env, client, live_feed=True)
                    assert snapshot() == before, (client, arch)
                    print(
                        "PASS MCP live check, same-version no-op, unchanged status and files",
                        client,
                        arch,
                        flush=True,
                    )
                    assert invoke(center, env, "status", client)["arch"] == arch
                    print("PASS HTTPS install", client, arch, flush=True)
        with tempfile.TemporaryDirectory(prefix="sap-client-") as profile:
            home = Path(profile)
            env = isolated(home)
            install(
                args.previous.resolve(strict=True),
                home,
                "all",
                "amd64",
                desktop=True,
                keep_desktop=True,
                tool_count=45,
            )
            for client in CLIENTS:
                for rollback in (False, True):
                    install(
                        center,
                        home,
                        client,
                        "amd64",
                        online_upgrade=not rollback,
                        rollback=rollback,
                    )
                    for name in CLIENTS:
                        actual = invoke(center, env, "status", name)[
                            "installed_version"
                        ]
                        assert actual == (
                            VERSION if client == name and not rollback else "2.0.5"
                        ), (name, actual)
                    print(
                        "PASS",
                        client,
                        "rollback" if rollback else "HTTPS upgrade",
                        "cancel + confirm + isolation",
                        flush=True,
                    )


if __name__ == "__main__":
    main()
