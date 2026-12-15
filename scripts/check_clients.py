"""Check client discovery with disposable profiles. WorkBuddy CLI uses an explicit config and list observer."""

from release_version import VERSION
import json
import shutil
import subprocess as sp
import sys
import threading
import time

name = "sap-gui-stable"
if sys.argv[-1] not in ("claude", "codex", "workbuddy"):
    raise SystemExit("choose claude, codex or workbuddy")
buddy = sys.argv[-1] == "workbuddy"
claude = sys.argv[-1] != "codex"
cmd = (
    [
        shutil.which("claude"),
        "-p",
        "--input-format",
        "stream-json",
        "--output-format",
        "stream-json",
        "--verbose",
        "--no-session-persistence",
    ]
    if claude
    else [shutil.which("codex.cmd"), "app-server"]
)
import os
import pathlib
import tempfile

sandbox = tempfile.TemporaryDirectory(prefix="sap-client-")
home = sandbox.name
env = {
    k: v
    for k, v in os.environ.items()
    if k.upper()
    in (
        "PATH",
        "SYSTEMROOT",
        "COMSPEC",
        "WINDIR",
        "PATHEXT",
        "TEMP",
        "TMP",
        "PROGRAMFILES",
        "PROGRAMFILES(X86)",
        "PROCESSOR_ARCHITECTURE",
    )
}
env.update(
    USERPROFILE=home,
    HOME=home,
    CODEX_HOME=home,
    CLAUDE_CONFIG_DIR=home,
    LOCALAPPDATA=home,
    APPDATA=home,
    CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC="1",
)
setup = (
    pathlib.Path(__file__)
    .resolve()
    .parents[1]
    .joinpath(f"dist/SAP-GUI-Stable-v{VERSION}/安装程序.exe")
    .resolve()
)
if buddy:
    cli = next(
        (pathlib.Path(os.environ["LOCALAPPDATA"]) / "Programs/WorkBuddy/versions").glob(
            "*/resources/app.asar.unpacked/cli/dist/codebuddy-lite-wb.mjs"
        )
    )
    cmd = [
        shutil.which("node"),
        cli,
        "-p",
        "--input-format",
        "stream-json",
        "--output-format",
        "stream-json",
        "--verbose",
        "--mcp-config",
        pathlib.Path(home) / ".workbuddy/mcp.json",
        "--strict-mcp-config",
    ]
sp.run(
    [setup, "install", "-arch", "amd64", "-clients", sys.argv[-1]],
    env=env,
    cwd=home,
    check=True,
    stdout=sp.DEVNULL,
)
if buddy:
    cfg = pathlib.Path(home) / ".workbuddy/mcp.json"
    config = json.loads(cfg.read_text(encoding="utf-8-sig"))
    entry = config["mcpServers"][name]
    observed = pathlib.Path(home) / "tools.json"
    entry["args"] = [
        str(pathlib.Path(__file__).resolve().with_name("observe_list.py")),
        str(observed),
        entry["command"],
        *entry["args"],
    ]
    entry["command"] = sys.executable
    cfg.write_text(json.dumps(config), encoding="utf8")
p = sp.Popen(
    cmd,
    stdin=sp.PIPE,
    stdout=sp.PIPE,
    stderr=sp.DEVNULL,
    cwd=home,
    env=env,
    creationflags=sp.CREATE_NO_WINDOW,
)
timer = threading.Timer(40, p.kill)
timer.start()


def send(d):
    p.stdin.write(json.dumps(d).encode() + b"\n")
    p.stdin.flush()


def rpc(i, m, a):
    if claude:
        send(
            dict(
                type="control_request", request_id=str(i), request=dict(subtype=m, **a)
            )
        )
    else:
        send(dict(id=i, method=m, params=a))
    for line in p.stdout:
        d = json.loads(line)
        if claude:
            r = d.get("response", {})
            if isinstance(r, dict) and r.get("request_id") == str(i):
                return r.get("response", {})
        elif d.get("id") == i:
            if "error" in d:
                raise ValueError(str(d["error"]["message"])[:100])
            return d["result"]
    raise ValueError("EOF")


try:
    if claude:
        rpc(1, "initialize", {})
        if buddy:
            for _ in range(40):
                if observed.exists() and observed.stat().st_size:
                    break
                time.sleep(0.25)
            assert observed.exists(), "tool list not requested"
            tools = json.loads(observed.read_text())
            assert len(set(tools)) == 29 and all(t.startswith("sap_") for t in tools)
            print("WorkBuddy CLI received tools/list", len(tools))
            sys.exit(0)
        for i in range(2, 15):
            time.sleep(1)
            r = rpc(i, "mcp_status", {})
            items = [s for s in r.get("mcpServers", []) if s["name"] == name]
            if items and items[0]["status"] == "connected":
                break
        print(sys.argv[-1], [(s["status"], len(s.get("tools", []))) for s in items])
        assert (
            items
            and items[0]["status"] == "connected"
            and len(items[0].get("tools", [])) == 29
        )
    else:
        rpc(
            1,
            "initialize",
            dict(
                clientInfo=dict(name="localcheck", version="1"),
                capabilities=dict(experimentalApi=True),
            ),
        )
        send(dict(method="initialized"))
        a = rpc(2, "mcpServerStatus/list", dict(serverName=name))
        print(
            "Codex",
            [(s["name"], len(s["tools"])) for s in a["data"] if s["name"] == name],
            flush=True,
        )
        assert any(s["name"] == name and len(s["tools"]) == 29 for s in a["data"])
finally:
    p.stdin.close()
    timer.cancel()
    try:
        p.wait(4)
    except sp.TimeoutExpired:
        p.kill()
        p.wait()
    sandbox.cleanup()
