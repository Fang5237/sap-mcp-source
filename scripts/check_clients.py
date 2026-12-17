"""Check client discovery with disposable profiles. WorkBuddy CLI uses an explicit config and list observer."""

from release_version import VERSION, distribution_parser
from center_install import install
from check_online import invoke
import json
import os
import pathlib
import tempfile
import shutil
import subprocess as sp
import sys
import threading
import time

name = "sap-gui-stable"
parser = distribution_parser()
parser.add_argument(
    "--previous",
    type=pathlib.Path,
    help="Earlier 48-tool management center for upgrade and rollback discovery",
)
parser.add_argument("--arch", choices=("386", "amd64"), default="amd64")
parser.add_argument("client", choices=("claude", "codex", "workbuddy"))
parser.add_argument(
    "--workbuddy-cli",
    type=pathlib.Path,
    help="Installed codebuddy-lite-wb.mjs for a custom WorkBuddy location",
)
parser.add_argument(
    "--recover",
    action="store_true",
    help="Remove only the isolated WorkBuddy registration and exercise install-new",
)
options = parser.parse_args()
if not __debug__:
    raise RuntimeError("Run without -O")
buddy = options.client == "workbuddy"
if options.recover and (not buddy or not options.previous):
    parser.error("--recover requires workbuddy and --previous")
claude = options.client != "codex"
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
center = options.dist.resolve() / f"SAP-GUI-Stable-v{VERSION}/管理中心.exe"
if buddy:
    cli = options.workbuddy_cli or next(
        (pathlib.Path(os.environ["LOCALAPPDATA"]) / "Programs/WorkBuddy/versions").glob(
            "*/resources/app.asar.unpacked/cli/dist/codebuddy-lite-wb.mjs"
        ),
        None,
    )
    if cli is None or cli.name != "codebuddy-lite-wb.mjs" or not cli.is_file():
        parser.error(
            "WorkBuddy CLI unavailable. Specify --workbuddy-cli. Discovery was not tested."
        )
    cmd = [
        shutil.which("node"),
        cli.resolve(strict=True),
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

previous = options.previous.resolve(strict=True) if options.previous else None
install(previous or center, home, options.client, options.arch)


def observe_buddy():
    global observed
    cfg = pathlib.Path(home) / ".workbuddy/mcp.json"
    original = cfg.read_bytes()
    config = json.loads(original.decode("utf-8-sig"))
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
    return cfg, original


# Pin both public inventories independently of the service policy implementation.
EXPECTED_TOOLS = set(
    """
check_update install_update update_status health_check list_instances list_connections connect_existing disconnect
get_session_info get_screen_info read_field read_fields read_table get_screen_tree
find_control get_status_bar get_popup list_tables get_selection_screen
wait_ready get_table_summary export_excel get_export_status cancel_export
list_query_templates inspect_context wait_for_screen
connect execute_transaction send_key set_field set_batch_fields press_button
select_checkbox run_query_template check_query_fields set_multi_selection select_dropdown select_radio select_tab handle_dialog select_table_rows open_table_cell filter_table sort_table select_layout navigate_tree select_menu
""".split()
)


def check_names(tools):
    names = [item if isinstance(item, str) else item["name"] for item in tools]
    actual = set(names)
    required = {"sap_" + tool for tool in EXPECTED_TOOLS}
    assert len(actual) == len(names), "duplicate tool names"
    assert actual == required, (required - actual, actual - required)


def discover():
    if not buddy:
        return discover_client()
    cfg, original = observe_buddy()
    try:
        discover_client()
    finally:
        cfg.write_bytes(original)


def discover_client():
    if buddy:
        observed.unlink(missing_ok=True)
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
                    type="control_request",
                    request_id=str(i),
                    request=dict(subtype=m, **a),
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
                check_names(tools)
                print("WorkBuddy CLI received tools/list", len(tools))
                return
            for i in range(2, 15):
                time.sleep(1)
                r = rpc(i, "mcp_status", {})
                items = [s for s in r.get("mcpServers", []) if s["name"] == name]
                if items and items[0]["status"] == "connected":
                    break
            print(
                options.client, [(s["status"], len(s.get("tools", []))) for s in items]
            )
            assert len(items) == 1 and items[0]["status"] == "connected"
            check_names(items[0]["tools"])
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
            (server,) = [s for s in a["data"] if s["name"] == name]
            check_names(server["tools"])
    finally:
        p.stdin.close()
        timer.cancel()
        try:
            p.wait(4)
        except sp.TimeoutExpired:
            p.kill()
            p.wait()


try:
    marker = pathlib.Path(home) / "SAPGUIStable" / "readonly"
    assert not marker.exists()
    if previous:
        prior = invoke(center, env, "status", options.client)["installed_version"]
        assert prior and prior != VERSION
        discover()
        if options.recover:
            cfg = pathlib.Path(home) / ".workbuddy/mcp.json"
            cfg.unlink()
            diagnosis = invoke(center, env, "status", "workbuddy")
            assert diagnosis["status"] == "repairable" and not cfg.exists()
            upgraded = invoke(center, env, "install-new", "workbuddy", "auto")
            assert upgraded["repaired"] and upgraded["status"] == "restart_required"
            print(
                "PASS WorkBuddy recovery with old installation history", prior, VERSION
            )
        else:
            upgraded = invoke(
                center, env, "apply-update", options.client, options.arch, confirm=True
            )
        assert (
            upgraded["installed_version"] == VERSION and upgraded["restart_required"]
        ), upgraded
        assert upgraded["arch"] == options.arch
    discover()
    marker.write_text("1", encoding="ascii")
    discover()
    marker.unlink()
    discover()
    if previous:
        assert (
            invoke(center, env, "rollback", options.client)["installed_version"]
            == prior
        )
        discover()
        print(
            "PASS",
            options.client,
            options.arch,
            prior,
            "->",
            VERSION,
            "->",
            prior,
            "real client discovery",
        )
    print(
        "PASS",
        options.client,
        options.arch,
        "exact tool names after restart: 48 tools with and without legacy marker",
    )
finally:
    sandbox.cleanup()
