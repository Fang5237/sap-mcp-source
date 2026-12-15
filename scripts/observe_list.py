"""Test-only stdio relay. Record only the tool names from the isolated server."""

import json
import pathlib
import subprocess
import sys
import threading

child = subprocess.Popen(sys.argv[2:], stdin=subprocess.PIPE, stdout=subprocess.PIPE)


def forward():
    for line in child.stdout:
        result = json.loads(line).get("result", {})
        if isinstance(result, dict) and "tools" in result:
            destination = pathlib.Path(sys.argv[1])
            pending = destination.with_suffix(".tmp")
            pending.write_text(
                json.dumps([t["name"] for t in result["tools"]]), encoding="utf8"
            )
            pending.replace(destination)
        sys.stdout.buffer.write(line)
        sys.stdout.buffer.flush()


thread = threading.Thread(target=forward)
thread.start()
try:
    for line in sys.stdin.buffer:
        msg = json.loads(line)
        if msg.get("method") == "tools/call":
            raise RuntimeError("no SAP calls in this test")
        child.stdin.write(line)
        child.stdin.flush()
finally:
    child.stdin.close()
    child.wait(timeout=5)
    thread.join()
