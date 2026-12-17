"""One-time documentation update pinned to the signed release and Pages tree."""

import base64
import hashlib
import os
import sys
import tempfile
from pathlib import Path

import publish as pub
from stage_site import verified_manifest


def main():
    sha, old = pub.snapshot()
    if sha != "1725a1fe8ddb7a368b991d9bc119c92a34217eb0":
        raise SystemExit("Distribution changed")
    manifest = verified_manifest(
        *(base64.b64decode(old[k]) for k in ["latest.json", "latest.json.sig"])
    )
    release = pub.api("releases/latest")
    if (
        release["tag_name"] != "v2.1.1"
        or manifest["version"] != "2.1.1"
        or pub.TAG != "v2.1.1"
    ):
        raise SystemExit("Release changed")
    (boot,) = [a for a in release["assets"] if a["name"] == "SAP-MCP-Setup.exe"]
    values = {
        "VERSION": "2.1.1",
        "URL": manifest["url"],
        "BOOT_URL": boot["browser_download_url"],
        "BOOT_HASH": boot["digest"].removeprefix("sha256:"),
    }
    expected = {
        "index.html": "cd6e0bead009e4807181715b606c6aa5a90a91ba3cfe38e0b58323c508907bd5",
        "install.md": "a8a902748f5e0a5f5e53c290c86d62c33a5560bee99cde98e633afd08ee1d5b1",
        "help.html": "b215a15465b0eb2461b34d51c850177e25b29aca3aeb212fc93ef575b7ab5b0e",
    }
    new = old.copy()
    for name, digest in expected.items():
        text = (Path("site") / name).read_text(encoding="utf8")
        for key, value in values.items():
            text = text.replace("{{" + key + "}}", value)
        raw = text.encode()
        if hashlib.sha256(raw).hexdigest() != digest:
            raise SystemExit("Unexpected content in " + name)
        print(name, digest)
        new[name] = base64.b64encode(raw).decode()

    if sys.argv[1:] == ["--publish"]:
        if (
            os.getenv("GITHUB_JOB") != "publish"
            or os.getenv("GITHUB_REF") != "refs/heads/main"
            or os.getenv("GITHUB_WORKFLOW_REF")
            != "Fang5237/sap-mcp-source/.github/workflows/install-docs.yml@refs/heads/main"
        ):
            raise SystemExit("Requires approved installation guide workflow")
        current = pub.commit(sha, new, "docs: simplify first-time SAP MCP installation")
        print("Updated Pages", current)
        if pub.snapshot() != (current, new):
            raise SystemExit("Check concurrent changes")
        with tempfile.TemporaryDirectory() as temp:
            for name, content in new.items():
                (Path(temp) / name).write_bytes(base64.b64decode(content))
            pub.verify_site(Path(temp))


if __name__ == "__main__":
    main()
