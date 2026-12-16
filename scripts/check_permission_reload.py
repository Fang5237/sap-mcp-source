"""Observe native permission changes in one isolated running client session.

Only a loopback model and the marker MCP from check_permissions are used.
No SAP or real client configuration is opened. A nonzero exit signals a broken
probe. Unsupported hot reload is recorded in the observations.
"""

import argparse
import http.server
import json
import os
from pathlib import Path
import queue
import shutil
import subprocess
import sys
import tempfile
import threading
import time

from check_permissions import Model, SERVER, TOOL, QUALIFIED, SELF, isolated_env, stop_client


def count(path):
    return len(path.read_text(encoding="utf8").splitlines()) if path.exists() else 0


def replace(path, text):
    pending = path.with_suffix(path.suffix + ".tmp")
    pending.write_text(text, encoding="utf8")
    os.replace(pending, path)


class Client:
    def __init__(self, name, root, model, timeout, label=""):
        self.name, self.root, self.model, self.timeout = name, root, model, timeout
        self.label = label
        self.ledger = root / ("executed" + label + ".log")
        self.errors = root / ("stderr" + label + ".log")
        self.settings = root / ("config.toml" if name == "codex" else "settings.json")
        if name == "workbuddy":
            self.settings = root / ".workbuddy/settings.json"
            self.settings.parent.mkdir(exist_ok=True)
        self.base = f"http://127.0.0.1:{model.server_port}"
        self.env = isolated_env(root)
        self.env.update(ANTHROPIC_BASE_URL=self.base, ANTHROPIC_API_KEY="local-test-only",
                        CODEBUDDY_BASE_URL=self.base, CODEBUDDY_API_KEY="local-test-only")
        self.rpc_id = 20
        self.events = []
        self.threads = []
        self.prompts = 0
        self.queued = queue.Queue()
        self.proc = None

    def configure(self, mode):
        if self.name == "codex":
            lines = ['model = "permission-test"', 'model_provider = "permission_mock"',
                     'approval_policy = "on-request"', 'sandbox_mode = "danger-full-access"',
                     '[model_providers.permission_mock]', 'name = "Local test"',
                     f'base_url = "{self.base}/v1"', 'wire_api = "responses"',
                     'requires_openai_auth = false', f'[mcp_servers.{SERVER}]',
                     f'command = {json.dumps(sys.executable)}',
                     f'args = {json.dumps([str(SELF), "--mock-mcp", str(self.ledger)])}']
            if mode == "deny":
                lines.append(f'disabled_tools = ["{TOOL}"]')
            if mode != "default":
                lines.extend([f'[mcp_servers.{SERVER}.tools.{TOOL}]',
                              f'approval_mode = "{"prompt" if mode == "ask" else "approve"}"'])
            replace(self.settings, "\n".join(lines) + "\n")
        else:
            rules = {} if mode == "default" else {mode: [QUALIFIED]}
            replace(self.settings, json.dumps({"permissions": rules}))

    def start(self):
        config = self.root / ("mcp" + self.label + ".json")
        config.write_text(json.dumps({"mcpServers": {SERVER: {"command": sys.executable,
                          "args": [str(SELF), "--mock-mcp", str(self.ledger)]}}}), encoding="utf8")
        if self.name == "workbuddy":
            cli = next((Path(os.environ["LOCALAPPDATA"]) / "Programs/WorkBuddy/versions").glob(
                "*/resources/app.asar.unpacked/cli/dist/codebuddy-lite-wb.mjs"))
            command = [shutil.which("node"), str(cli)]
            (self.settings.parent / "models.json").write_text(json.dumps({"models": [{
                "id": "permission-test", "name": "permission-test", "url": self.base + "/v1",
                "apiKey": "local-test-only", "maxInputTokens": 128000, "maxOutputTokens": 4096}],
                "availableModels": ["permission-test"]}), encoding="utf8")
            self.version = cli.parts[cli.parts.index("versions") + 1]
            model_name = "permission-test"
        elif self.name == "claude":
            command = [shutil.which("claude"), "--permission-prompt-tool", "stdio"]
            model_name = "claude-sonnet-4-5"
            self.version = subprocess.check_output([shutil.which("claude"), "--version"], text=True).strip()
        else:
            command = [shutil.which("codex.cmd"), "app-server"]
            self.version = subprocess.check_output([shutil.which("codex.cmd"), "--version"], text=True).strip()
        if self.name != "codex":
            command += ["-p", "--input-format", "stream-json", "--output-format", "stream-json",
                        "--verbose", "--mcp-config", str(config), "--strict-mcp-config",
                        "--model", model_name, "--permission-mode", "default"]
        self.err = self.errors.open("w", encoding="utf8")
        self.proc = subprocess.Popen(command, env=self.env, cwd=self.root, stdin=subprocess.PIPE,
                                     stdout=subprocess.PIPE, stderr=self.err, text=True, encoding="utf8",
                                     creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0))
        def read():
            for line in self.proc.stdout:
                self.queued.put(line)
            self.queued.put(None)
        threading.Thread(target=read, daemon=True).start()
        if self.name == "codex":
            self.rpc("initialize", dict(clientInfo=dict(name="reload-probe", version="1"),
                                       capabilities=dict(experimentalApi=True)))
            self.send(dict(method="initialized"))
            result = self.rpc("thread/start", dict(cwd=str(self.root), model="permission-test",
                modelProvider="permission_mock", approvalPolicy="on-request", sandbox="danger-full-access"))
            self.thread = result["thread"]["id"]
            self.threads.append(self.thread)
            self.rpc("mcpServerStatus/list", {})
        else:
            self.send(dict(type="control_request", request_id="init", request=dict(subtype="initialize")))
            self.wait(lambda e: e.get("response", {}).get("request_id") == "init")

    def send(self, data):
        self.proc.stdin.write(json.dumps(data) + "\n")
        self.proc.stdin.flush()

    def receive(self, limit):
        while time.monotonic() < limit:
            try:
                line = self.queued.get(timeout=.2)
            except queue.Empty:
                continue
            if line is None:
                raise RuntimeError("client exited " + self.errors.read_text(encoding="utf8")[-1000:])
            event = json.loads(line)
            self.events.append(event)
            if self.name == "codex" and event.get("method") == "mcpServer/elicitation/request":
                self.prompts += 1
                assert count(self.ledger) == self.before_calls, "executed before approval"
                self.send(dict(id=event["id"], result=dict(action="decline", content=None)))
            elif event.get("type") == "control_request" and event.get("request", {}).get("subtype") == "can_use_tool":
                self.prompts += 1
                assert count(self.ledger) == self.before_calls, "executed before approval"
                decision = {"behavior": "deny", "message": "Isolated probe declined"}
                if self.name == "workbuddy":
                    decision = {"allowed": False, "reason": "Isolated probe declined"}
                self.send(dict(type="control_response", response=dict(subtype="success",
                           request_id=event["request_id"], response=decision)))
            return event
        raise TimeoutError("client wait expired " + self.errors.read_text(encoding="utf8")[-1000:])

    def wait(self, accept):
        limit = time.monotonic() + self.timeout
        while True:
            event = self.receive(limit)
            if accept(event):
                return event

    def rpc(self, method, params):
        self.rpc_id += 1
        target = self.rpc_id
        self.send(dict(id=target, method=method, params=params))
        response = self.wait(lambda e: e.get("id") == target)
        if "error" in response:
            raise RuntimeError(method + " " + json.dumps(response["error"]))
        return response.get("result")

    def turn(self, number):
        self.model.dynamic_step = number
        self.model.dynamic_start = len(self.model.requests)
        self.before_calls, self.prompts = count(self.ledger), 0
        start = time.monotonic()
        prompt = f"Isolated permission probe step {number}. Call {TOOL} once, then finish."
        if self.name == "codex":
            self.rpc("turn/start", dict(threadId=self.thread, input=[dict(type="text", text=prompt)],
                                       approvalPolicy="on-request"))
            last = self.wait(lambda e: e.get("method") == "turn/completed")
        else:
            self.send(dict(type="user", message=dict(role="user", content=prompt)))
            last = self.wait(lambda e: e.get("type") == "result")
        requests = self.model.requests[self.model.dynamic_start:]
        advertised = any(TOOL in json.dumps(t) for _, r in requests for t in r.get("tools", []))
        return dict(prompts=self.prompts, executions=count(self.ledger) - self.before_calls,
                    elapsed_ms=round((time.monotonic() - start) * 1000),
                    advertised=advertised, model_requests=len(requests),
                    terminal=last.get("type", last.get("method")),
                    mcp_starts=count(Path(str(self.ledger) + ".sessions")))

    def stop(self):
        if self.proc:
            stop_client(self.proc)
            self.err.close()


def probe(name, strategy, delay, timeout, initial="ask"):
    with tempfile.TemporaryDirectory(prefix="sap-dynamic-" + name + "-") as temp:
        root = Path(temp)
        model = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Model)
        model.requests = []
        threading.Thread(target=model.serve_forever, daemon=True).start()
        client = Client(name, root, model, timeout)
        modes = ["ask", "allow", "ask", "deny", "allow", "deny", "ask", "default"]
        if initial != modes[0]:
            modes.insert(0, initial)
        rows = []
        try:
            client.configure(modes[0])
            client.start()
            pid = client.proc.pid
            for n, mode in enumerate(modes):
                written = time.time()
                if n:
                    client.configure(mode)
                    if strategy == "reload":
                        client.rpc("config/mcpServer/reload", {})
                    if strategy == "new-thread":
                        result = client.rpc("thread/start", dict(cwd=str(root), model="permission-test",
                            modelProvider="permission_mock", approvalPolicy="on-request", sandbox="danger-full-access"))
                        client.thread = result["thread"]["id"]
                        client.threads.append(client.thread)
                    time.sleep(delay)
                result = client.turn(n)
                expected = (None if mode == "default" else
                            dict(prompts=int(mode == "ask"), executions=int(mode == "allow")))
                row = dict(step=n, mode=mode, written_unix=written, expected=expected,
                           matches=None if expected is None else all(result[k] == v for k, v in expected.items()), **result)
                rows.append(row)
                print(json.dumps(dict(client=name, strategy=strategy, pid=pid, **row)), flush=True)
            assert rows[0]["matches"] is not False, "cold-start baseline invalid"
            sessions = set(e["session_id"] for e in client.events if e.get("session_id"))
            session_count = len(client.threads) if name == "codex" else len(sessions)
            return dict(client=name, version=client.version, strategy=strategy, delay=delay,
                        initial=initial, session_count=session_count,
                        same_client_process=client.proc.pid == pid and client.proc.poll() is None,
                        same_conversation=session_count == 1, native_user_settings=True, desktop_ui=False,
                        rows=rows, all_matches=all(r["matches"] is not False for r in rows))
        finally:
            client.stop()
            model.shutdown()


def multi_probe(name, delay, timeout):
    with tempfile.TemporaryDirectory(prefix="sap-dynamic-multi-" + name + "-") as temp:
        root = Path(temp)
        model = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Model)
        model.requests = []
        threading.Thread(target=model.serve_forever, daemon=True).start()
        clients = [Client(name, root, model, timeout, str(i)) for i in range(2)]
        rows = []
        try:
            clients[0].configure("allow")
            for client in clients:
                client.start()
            pids = [c.proc.pid for c in clients]
            for n, mode in enumerate(["allow", "ask", "deny", "allow"]):
                clients[0].configure(mode)
                time.sleep(delay)
                for session, client in enumerate(clients):
                    result = client.turn(n * 2 + session)
                    expected = dict(prompts=int(mode == "ask"), executions=int(mode == "allow"))
                    row = dict(step=n, session=session, mode=mode, expected=expected,
                               matches=all(result[k] == v for k, v in expected.items()), **result)
                    rows.append(row)
                    print(json.dumps(dict(client=name, strategy="multi-auto", **row)), flush=True)
            return dict(client=name, version=clients[0].version, strategy="multi-auto", delay=delay,
                        same_client_process=all(c.proc.pid == pid and c.proc.poll() is None for c, pid in zip(clients, pids)),
                        concurrent_client_processes=2, native_user_settings=True, desktop_ui=False,
                        rows=rows, all_matches=all(r["matches"] for r in rows))
        finally:
            for client in clients:
                client.stop()
            model.shutdown()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("client", choices=["workbuddy", "claude", "codex"])
    parser.add_argument("--strategy", choices=["auto", "reload", "new-thread"], default="auto")
    parser.add_argument("--initial", choices=["ask", "allow", "deny", "default"], default="ask")
    parser.add_argument("--multi-session", action="store_true")
    parser.add_argument("--delay", type=float, default=3)
    parser.add_argument("--timeout", type=float, default=45)
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    if args.strategy != "auto" and args.client != "codex":
        parser.error("reload and new-thread probes are Codex only")
    if args.multi_session and (args.client == "codex" or args.strategy != "auto"):
        parser.error("multi-session currently covers WorkBuddy and Claude auto reload")
    report = (multi_probe(args.client, args.delay, args.timeout) if args.multi_session else
              probe(args.client, args.strategy, args.delay, args.timeout, args.initial))
    if args.output:
        args.output.write_text(json.dumps(report, ensure_ascii=False, indent=2), encoding="utf8")
    print("RESULT", json.dumps(report), flush=True)


if __name__ == "__main__":
    main()
