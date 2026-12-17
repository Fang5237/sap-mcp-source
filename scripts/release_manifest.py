"""Sign only release metadata. The signing seed stays outside the checkout."""

import argparse
import datetime
import hashlib
import json
import os
import re
from pathlib import Path
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
from cryptography.hazmat.primitives.serialization import (
    Encoding,
    PublicFormat,
    PrivateFormat,
    NoEncryption,
)
import win32crypt

ROOT = Path(__file__).resolve().parents[1]
KEY = Path(os.environ["LOCALAPPDATA"]) / "SAPMCP-Publisher" / "release.dpapi"
PUBLIC = ROOT / "internal/update/key.go"


def load_key(init):
    if init and not KEY.exists():
        if PUBLIC.exists():
            raise SystemExit("Restore the original publisher key before releasing")
        KEY.parent.mkdir(parents=True, exist_ok=True)
        seed = Ed25519PrivateKey.generate().private_bytes(
            Encoding.Raw, PrivateFormat.Raw, NoEncryption()
        )
        with KEY.open("xb") as f:
            f.write(
                win32crypt.CryptProtectData(
                    seed, "SAP MCP release", None, None, None, 1
                )
            )
    key = Ed25519PrivateKey.from_private_bytes(
        win32crypt.CryptUnprotectData(KEY.read_bytes(), None, None, None, 1)[1]
    )
    pub = key.public_key().public_bytes(Encoding.Raw, PublicFormat.Raw).hex()
    if init and not PUBLIC.exists():
        PUBLIC.write_text(
            f'package update\n\nconst PublicKey = "{pub}"\n', encoding="utf8"
        )
    if f'const PublicKey = "{pub}"' not in PUBLIC.read_text(encoding="utf8"):
        raise SystemExit("Wrong release key")
    return key


def main():
    p = argparse.ArgumentParser()
    p.add_argument("--init", action="store_true")
    p.add_argument("--exe", type=Path)
    p.add_argument("--out", type=Path)
    p.add_argument("--notes", type=Path)
    a = p.parse_args()
    key = load_key(a.init)
    if a.init:
        return
    from release_version import VERSION

    notes = a.notes.read_text(encoding="utf-8-sig").strip()
    if (
        not notes
        or len(notes.encode()) > 4096
        or not re.fullmatch(r"\d+\.\d+\.\d+", VERSION)
    ):
        raise SystemExit("Invalid release notes or version")
    data = a.exe.read_bytes()
    if not 0 < len(data) <= 200 * 1024 * 1024:
        raise SystemExit("Invalid release size")
    release = dict(
        version=VERSION,
        size=len(data),
        sha256=hashlib.sha256(data).hexdigest(),
        notes=notes,
        url=f"https://github.com/Fang5237/sap-mcp/releases/download/v{VERSION}/SAP-MCP.exe",
        published=datetime.datetime.now(datetime.timezone.utc).isoformat(
            timespec="seconds"
        ),
    )
    raw = json.dumps(release, ensure_ascii=False, indent=2).encode()
    signature = key.sign(raw)
    key.public_key().verify(signature, raw)
    a.out.mkdir(parents=True, exist_ok=True)
    (a.out / "latest.json").write_bytes(raw)
    (a.out / "latest.json.sig").write_bytes(signature)


if __name__ == "__main__":
    main()
