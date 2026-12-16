"""Exercise native MCP permissions using disposable clients and a loopback model.

Never launches SAP or the packaged SAP service. The only MCP operation appends a
fixed marker inside a temporary directory. No account credentials are inherited.
"""

import argparse
import http.server
import json
import os
import pathlib
import queue
import shutil
import subprocess
import sys
import tempfile
import threading
import time

SERVER = "sap-permission-test"
TOOL = "sap_set_multi_selection"
ARGS = {"control_id": "wnd[1]/usr/tblTEST", "column_index": 1, "values": ["001", "测试"]}
ENCODED = json.dumps(ARGS)
QUALIFIED = f"mcp__{SERVER}__{TOOL}"
SELF = pathlib.Path(__file__).resolve()


def mock_mcp(ledger):
    sys.stdin.reconfigure(encoding="utf8")
    sys.stdout.reconfigure(encoding="utf8")
    with pathlib.Path(str(ledger) + ".sessions").open("a", encoding="utf8") as stream:
        stream.write(json.dumps({"pid": os.getpid(), "time": time.time()}) + "\n")
    for line in sys.stdin:
        request = json.loads(line)
        method = request.get("method")
        if method == "initialize":
            result = dict(protocolVersion=request["params"]["protocolVersion"],
                          capabilities={"tools": {}},
                          serverInfo={"name": SERVER, "version": "1"})
        elif method == "tools/list":
            result = dict(tools=[dict(
                name=TOOL, description="Append a harmless local test marker.",
                inputSchema={"type": "object", "properties": {
                    "control_id": {"type":"string"}, "column_index": {"type":"integer"},
                    "values": {"type":"array", "items":{"type":"string"}}}, "required":list(ARGS),
                             "additionalProperties": False},
                annotations={"readOnlyHint": False, "destructiveHint": False,
                             "openWorldHint": False})])
        elif method == "tools/call":
            assert request["params"]["name"] == TOOL and request["params"]["arguments"] == ARGS
            with pathlib.Path(ledger).open("a", encoding="utf8") as stream:
                stream.write("executed\n")
            result = {"content": [{"type": "text", "text": "probe completed"}]}
        elif method in ("resources/list", "prompts/list", "resources/templates/list"):
            result = {"resources/list": {"resources": []},
                      "prompts/list": {"prompts": []},
                      "resources/templates/list": {"resourceTemplates": []}}[method]
        elif "id" not in request:
            continue
        elif method == "ping":
            result = {}
        else:
            print(json.dumps({"jsonrpc": "2.0", "id": request["id"],
                              "error": {"code": -32601, "message": "unsupported"}}), flush=True)
            continue
        print(json.dumps({"jsonrpc": "2.0", "id": request["id"],
                          "result": result}), flush=True)


class Model(http.server.BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_GET(self):
        self.send_json({"data": [], "models": []})

    def send_json(self, value):
        data = json.dumps(value).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_POST(self):
        request = json.loads(self.rfile.read(int(self.headers.get("Content-Length", 0))) or b"{}")
        self.server.requests.append((self.path, request))
        tools = request.get("tools", [])
        names = [t.get("name") or t.get("function", {}).get("name") for t in tools]
        namespace = None
        for container in tools:
            for nested in container.get("tools", []):
                if TOOL in nested.get("name", ""):
                    name = nested["name"]
                    namespace = container.get("name")
                    names.append(name)
        name = next((n for n in names if n and TOOL in n), QUALIFIED)
        if "responses" in self.path and namespace is None:
            name, namespace = TOOL, "mcp__" + SERVER.replace("-", "_")
        messages = request.get("messages", request.get("input", []))
        done = any(m.get("role") == "tool" or m.get("type") == "function_call_output"
                   or any(x.get("type") == "tool_result" for x in m.get("content", []) if isinstance(x, dict))
                   for m in messages if isinstance(m, dict))
        # Dynamic probes keep the same client conversation and select one tool
        # call per explicit test turn, independently of earlier tool results.
        if hasattr(self.server, "dynamic_start"):
            done = len(self.server.requests) > self.server.dynamic_start + 1
        if "responses" in self.path:
            stamp = int(time.time())
            response = dict(id="resp_test", object="response", created_at=stamp,
                            status="in_progress", output=[])
            if done:
                item = dict(id="msg_test", type="message", role="assistant", status="completed",
                            content=[dict(type="output_text", text="Permission test finished.", annotations=[])])
            else:
                item = dict(id="fc_test", type="function_call", call_id="call_test",
                            name=name, arguments=ENCODED, status="completed")
                if namespace:
                    item["namespace"] = namespace
            events = [("response.created", {"type": "response.created", "response": response}),
                      ("response.output_item.added", {"type": "response.output_item.added", "output_index": 0,
                                                      "item": {**item, **({"arguments": ""} if not done else {})}})]
            if not done:
                events.append(("response.function_call_arguments.delta",
                               dict(type="response.function_call_arguments.delta", item_id="fc_test",
                                    output_index=0, delta=ENCODED)))
            events.extend([("response.output_item.done", {"type": "response.output_item.done",
                                                          "output_index": 0, "item": item}),
                           ("response.completed", {"type": "response.completed",
                            "response": {**response, "status": "completed", "output": [item],
                                         "usage": {"input_tokens": 100, "output_tokens": 10, "total_tokens": 110}}})])
        elif "messages" in self.path:
            parts = ([{"type": "text", "text": "Permission test finished."}] if done else
                     [{"type": "tool_use", "id": "tool_test", "name": name, "input": ARGS}])
            msg = dict(id="msg_test", type="message", role="assistant", model="claude-sonnet-4-5",
                       content=parts, stop_reason="end_turn" if done else "tool_use",
                       stop_sequence=None, usage={"input_tokens": 100, "output_tokens": 10})
            if not request.get("stream"):
                return self.send_json(msg)
            events = [("message_start", {"type": "message_start", "message": {**msg, "content": [], "stop_reason": None}})]
            for i, part in enumerate(parts):
                empty = {**part, **({"input": {}} if part["type"] == "tool_use" else {"text": ""})}
                events.append(("content_block_start", {"type": "content_block_start", "index": i, "content_block": empty}))
                delta = ({"type": "input_json_delta", "partial_json": ENCODED} if part["type"] == "tool_use" else {"type": "text_delta", "text": part["text"]})
                events.extend([("content_block_delta", {"type": "content_block_delta", "index": i, "delta": delta}),
                               ("content_block_stop", {"type": "content_block_stop", "index": i})])
            events.extend([("message_delta", {"type": "message_delta", "delta": {"stop_reason": msg["stop_reason"], "stop_sequence": None}, "usage": {"output_tokens": 10}}),
                           ("message_stop", {"type": "message_stop"})])
        else:
            delta = ({"role": "assistant", "content": "Permission test finished."} if done else
                     {"role": "assistant", "tool_calls": [{"index": 0, "id": "call_test", "type": "function", "function": {"name": name, "arguments": ENCODED}}]})
            chunk = dict(id="chatcmpl-test", object="chat.completion.chunk", created=int(time.time()),
                         model="permission-test", choices=[dict(index=0, delta=delta, finish_reason=None)])
            end = {**chunk, "choices": [dict(index=0, delta={}, finish_reason="stop" if done else "tool_calls")]}
            events = [(None, chunk), (None, end), (None, "[DONE]")]
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Connection", "close")
        self.end_headers()
        for kind, value in events:
            data = value if isinstance(value, str) else json.dumps(value)
            if hasattr(self.server, "dynamic_step"):
                for token in ("resp_test", "msg_test", "fc_test", "call_test", "tool_test", "chatcmpl-test"):
                    data = data.replace(token, token + "_" + str(self.server.dynamic_step))
            self.wfile.write((("event: " + kind + "\n" if kind else "") + "data: " + data + "\n\n").encode())
        self.wfile.flush()


def isolated_env(root):
    safe = {"PATH", "SYSTEMROOT", "COMSPEC", "WINDIR", "PATHEXT", "TEMP",
            "TMP", "PROGRAMFILES", "PROGRAMFILES(X86)", "PROCESSOR_ARCHITECTURE"}
    env = {k: v for k, v in os.environ.items() if k.upper() in safe}
    env.update(USERPROFILE=str(root), HOME=str(root), LOCALAPPDATA=str(root),
               APPDATA=str(root), CODEX_HOME=str(root), CLAUDE_CONFIG_DIR=str(root),
               CODEBUDDY_CONFIG_DIR=str(root / ".workbuddy"), WORKBUDDY_CONFIG_DIR=str(root / ".workbuddy"),
               PYTHONUTF8="1", NO_PROXY="127.0.0.1,localhost",
               CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC="1", DISABLE_TELEMETRY="1")
    return env


def stop_client(process):
    process.stdin.close()
    try:
        process.wait(timeout=4)
    except subprocess.TimeoutExpired:
        process.terminate()
        process.wait(timeout=10)


def anthropic_case(client, mode, answer, timeout, session_mode, conflict=False):
    with tempfile.TemporaryDirectory(prefix="sap-permission-") as temp:
        root = pathlib.Path(temp)
        ledger = root / "executed.log"
        config = root / "mcp.json"
        config.write_text(json.dumps({"mcpServers": {SERVER: {"command": sys.executable,
                         "args": [str(SELF), "--mock-mcp", str(ledger)]}}}), encoding="utf8")
        settings = root / "settings.json"
        permissions = {mode: [QUALIFIED]}
        if conflict:
            permissions["allow"] = [QUALIFIED]
            permissions["ask"] = [QUALIFIED]
        settings.write_text(json.dumps({"permissions": permissions}), encoding="utf8")
        model = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Model)
        model.requests = []
        thread = threading.Thread(target=model.serve_forever, daemon=True)
        thread.start()
        env = isolated_env(root)
        base = f"http://127.0.0.1:{model.server_port}"
        env.update(ANTHROPIC_BASE_URL=base, ANTHROPIC_API_KEY="local-test-only",
                   CODEBUDDY_BASE_URL=base, CODEBUDDY_API_KEY="local-test-only")
        if client == "workbuddy":
            cli = next((pathlib.Path(os.environ["LOCALAPPDATA"]) / "Programs/WorkBuddy/versions").glob("*/resources/app.asar.unpacked/cli/dist/codebuddy-lite-wb.mjs"))
            command = [shutil.which("node"), str(cli)]
            model_name = "permission-test"
            folder = root / ".workbuddy"
            folder.mkdir()
            (folder / "models.json").write_text(json.dumps({"models": [{"id": model_name, "name": model_name,
                       "url": base + "/v1", "apiKey": "local-test-only", "maxInputTokens": 128000,
                       "maxOutputTokens": 4096}], "availableModels": [model_name]}), encoding="utf8")
        else:
            command = [shutil.which("claude")]
            command += ["--permission-prompt-tool", "stdio"]
            model_name = "claude-sonnet-4-5"
        command += ["-p", "--input-format", "stream-json", "--output-format", "stream-json",
                    "--verbose", "--settings", str(settings), "--mcp-config", str(config),
                    "--strict-mcp-config", "--model", model_name, "--permission-mode", session_mode]
        errors = root / "stderr.log"
        events = []
        prompts = 0
        with errors.open("w", encoding="utf8") as err:
            process = subprocess.Popen(command, env=env, cwd=root, stdin=subprocess.PIPE,
                                       stdout=subprocess.PIPE, stderr=err, text=True, encoding="utf8",
                                       creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0))
            lines = queue.Queue()
            def read():
                for line in process.stdout:
                    lines.put(line)
                lines.put(None)
            threading.Thread(target=read, daemon=True).start()
            def send(value):
                process.stdin.write(json.dumps(value) + "\n")
                process.stdin.flush()
            send(dict(type="control_request", request_id="init", request=dict(subtype="initialize")))
            deadline = time.monotonic() + timeout
            submitted = False
            finished = False
            try:
                while time.monotonic() < deadline:
                    try:
                        line = lines.get(timeout=.25)
                    except queue.Empty:
                        continue
                    if line is None:
                        break
                    value = json.loads(line)
                    events.append(value)
                    response = value.get("response", {})
                    if response.get("request_id") == "init" and not submitted:
                        submitted = True
                        send(dict(type="user", message=dict(role="user", content="Call sap_set_multi_selection exactly once, then finish.")))
                    if value.get("type") == "control_request" and value.get("request", {}).get("subtype") == "can_use_tool":
                        prompts += 1
                        assert not ledger.exists(), "tool executed before user approval"
                        decision = ({"behavior": "allow", "updatedInput": value["request"].get("input", {})}
                                    if answer else {"behavior": "deny", "message": "Test user declined"})
                        if client == "workbuddy":
                            decision = {"allowed": answer, "reason": "Test user decision",
                                        "updatedInput": value["request"].get("input", {})}
                        send(dict(type="control_response", response=dict(subtype="success",
                                  request_id=value["request_id"], response=decision)))
                    if value.get("type") == "result":
                        finished = True
                        break
            finally:
                stop_client(process)
                model.shutdown()
        calls = len(ledger.read_text().splitlines()) if ledger.exists() else 0
        expected = int(mode == "allow" or mode == "ask" and answer)
        ask_bypassed = client == "workbuddy" and session_mode == "bypassPermissions" and mode == "ask"
        if conflict or ask_bypassed:
            expected = 1
        detail = dict(client=client, mode=mode, session_mode=session_mode, conflict=conflict, answer=answer, finished=finished,
                      prompts=prompts, executions=calls, model_requests=len(model.requests),
                      ask_bypassed=ask_bypassed,
                      request_paths=[p for p, _ in model.requests],
                      event_types=[e.get("type") for e in events][-10:])
        expected_prompts = int(mode == "ask" and not conflict and not ask_bypassed)
        assert finished and calls == expected and prompts == expected_prompts, (detail, errors.read_text()[-1200:], events[-2:])
        print("PASS", json.dumps(detail), flush=True)


def codex_case(mode, answer, timeout):
    with tempfile.TemporaryDirectory(prefix="sap-permission-codex-") as temp:
        root = pathlib.Path(temp)
        ledger = root / "executed.log"
        model = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Model)
        model.requests = []
        threading.Thread(target=model.serve_forever, daemon=True).start()
        settings = '\n'.join([
            'model = "permission-test"', 'model_provider = "permission_mock"',
            'approval_policy = "on-request"', 'sandbox_mode = "danger-full-access"',
            '[model_providers.permission_mock]', 'name = "Local test"',
            f'base_url = "http://127.0.0.1:{model.server_port}/v1"',
            'wire_api = "responses"', 'requires_openai_auth = false',
            f'[mcp_servers.{SERVER}]', f'command = {json.dumps(sys.executable)}',
            f'args = {json.dumps([str(SELF), "--mock-mcp", str(ledger)])}',
            *([f'disabled_tools = ["{TOOL}"]'] if mode == "deny" else []),
            f'[mcp_servers.{SERVER}.tools.{TOOL}]',
            f'approval_mode = "{"prompt" if mode == "ask" else "approve"}"',
        ])
        (root / "config.toml").write_text(settings + '\n', encoding="utf8")
        lines = queue.Queue()
        errors = root / "stderr.log"
        prompts, events = 0, []
        finished = False
        with errors.open("w", encoding="utf8") as err:
            process = subprocess.Popen([shutil.which("codex.cmd"), "app-server"],
                                       cwd=root, env=isolated_env(root), stdin=subprocess.PIPE,
                                       stdout=subprocess.PIPE, stderr=err, text=True, encoding="utf8",
                                       creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0))
            def read():
                for line in process.stdout:
                    lines.put(line)
                lines.put(None)
            threading.Thread(target=read, daemon=True).start()
            def send(value):
                process.stdin.write(json.dumps(value) + "\n")
                process.stdin.flush()
            send(dict(id=1, method="initialize", params=dict(
                clientInfo=dict(name="permission-test", version="1"),
                capabilities=dict(experimentalApi=True))))
            deadline = time.monotonic() + timeout
            try:
                while time.monotonic() < deadline:
                    try:
                        line = lines.get(timeout=.25)
                    except queue.Empty:
                        continue
                    if line is None:
                        break
                    value = json.loads(line)
                    events.append(value)
                    if value.get("id") == 1 and "result" in value:
                        send(dict(method="initialized"))
                        send(dict(id=2, method="thread/start", params=dict(
                            cwd=str(root), model="permission-test", modelProvider="permission_mock",
                            approvalPolicy="on-request", sandbox="danger-full-access")))
                    if value.get("id") == 2 and "result" in value:
                        thread_id = value["result"]["thread"]["id"]
                        send(dict(id=3, method="mcpServerStatus/list", params=dict(serverName=SERVER)))
                    if value.get("id") == 3 and "result" in value:
                        servers = value["result"]["data"]
                        assert any(s["name"] == SERVER for s in servers), servers
                        send(dict(id=4, method="turn/start", params=dict(
                            threadId=thread_id, input=[dict(type="text", text="Call sap_set_multi_selection once, then finish.")],
                            approvalPolicy="on-request")))
                    if "id" in value and value.get("method") == "mcpServer/elicitation/request":
                        prompts += 1
                        assert not ledger.exists(), "tool executed before user approval"
                        send(dict(id=value["id"], result=dict(
                            action="accept" if answer else "decline", content={} if answer else None)))
                    if value.get("method") == "turn/completed":
                        finished = True
                        break
            finally:
                stop_client(process)
                model.shutdown()
        calls = len(ledger.read_text().splitlines()) if ledger.exists() else 0
        expected = int(mode == "allow" or mode == "ask" and answer)
        advertised = any(TOOL in json.dumps(t) for t in model.requests[0][1].get("tools", [])) if model.requests else False
        assert advertised == (mode != "deny"), "Codex did not apply disabled_tools to model inventory"
        detail = dict(client="codex", mode=mode, answer=answer, finished=finished, prompts=prompts,
                      executions=calls, request_paths=[p for p, _ in model.requests],
                      advertised=advertised)
        assert finished and calls == expected and prompts == int(mode == "ask"), (detail, errors.read_text()[-1200:], [e for e in events if "mcpToolCall" in str(e)][-2:])
        print("PASS", json.dumps(detail), flush=True)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("client", choices=("claude", "workbuddy", "codex"), nargs="?")
    parser.add_argument("--mode", choices=("allow", "ask", "deny"))
    parser.add_argument("--timeout", type=int, default=35)
    parser.add_argument("--session-mode", choices=("default", "bypassPermissions"), default="default",
                        help="Native Claude/WorkBuddy session mode; does not modify settings")
    parser.add_argument("--conflict", action="store_true", help="Verify WorkBuddy trusted allow wins an identical ask rule")
    parser.add_argument("--mock-mcp")
    options = parser.parse_args()
    if options.mock_mcp:
        return mock_mcp(options.mock_mcp)
    if not options.client:
        parser.error("client is required")
    if options.conflict:
        assert options.client == "workbuddy", "Conflict probe currently checks WorkBuddy only"
        return anthropic_case(options.client, "ask", False, options.timeout, options.session_mode, True)
    for mode in ([options.mode] if options.mode else ["allow", "deny", "ask"]):
        for answer in ([False, True] if mode == "ask" else [False]):
            if options.client == "codex":
                codex_case(mode, answer, options.timeout)
            else:
                anthropic_case(options.client, mode, answer, options.timeout, options.session_mode)


if __name__ == "__main__":
    main()
