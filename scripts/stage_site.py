"""Render an isolated preview, or stage already approved and signed assets locally."""

import argparse
import hashlib
import html
import json
import re
import shutil
from pathlib import Path
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PublicKey
from release_version import VERSION

ROOT = Path(__file__).resolve().parents[1]
BASE = f"https://github.com/Fang5237/sap-mcp/releases/download/v{VERSION}/"
PAGES = ("index.html", "install.md", "help.html", "changelog.html")


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def verified_manifest(raw, sig):
    (key,) = re.findall(
        r'const PublicKey = "([0-9a-f]{64})"',
        (ROOT / "internal/update/key.go").read_text(),
    )
    Ed25519PublicKey.from_public_bytes(bytes.fromhex(key)).verify(sig, raw)
    return json.loads(raw)


def stage(center, bootstrap, notices, out, signed=None):
    notes = (
        (ROOT / "releases" / f"{VERSION}.txt").read_text(encoding="utf-8-sig").strip()
    )
    values = dict(
        VERSION=VERSION,
        NOTES=notes,
        BOOT_URL=BASE + "SAP-MCP-Setup.exe",
        URL=BASE + "SAP-MCP.exe",
        BOOT_HASH=digest(bootstrap),
    )
    if signed:
        raw = (signed / "latest.json").read_bytes()
        sig = (signed / "latest.json.sig").read_bytes()
        data = verified_manifest(raw, sig)
        expected = dict(
            version=VERSION,
            url=values["URL"],
            notes=notes,
            sha256=digest(center),
            size=center.stat().st_size,
        )
        if any(data[k] != v for k, v in expected.items()):
            raise ValueError("Signed manifest does not match this release")
    pages = out / ("pages" if signed else "preview-only")
    out.mkdir(parents=True, exist_ok=False)
    pages.mkdir()
    for name in PAGES:
        text = (ROOT / "site" / name).read_text(encoding="utf8")
        text = re.sub(
            r"[{][{]([A-Z_]+)[}][}]", lambda m: html.escape(values[m[1]]), text
        )
        if "{{" in text or "}}" in text and name.endswith(".md"):
            raise ValueError(name)
        (pages / name).write_text(text, encoding="utf8", newline="\n")
    if signed:
        (pages / "latest.json").write_bytes(raw)
        (pages / "latest.json.sig").write_bytes(sig)
        assets = out / "assets"
        assets.mkdir()
        for src, name in (
            (center, "SAP-MCP.exe"),
            (bootstrap, "SAP-MCP-Setup.exe"),
            (notices, "THIRD-PARTY.txt"),
        ):
            shutil.copyfile(src, assets / name)
        if (
            digest(assets / "SAP-MCP.exe") != data["sha256"]
            or digest(assets / "SAP-MCP-Setup.exe") != values["BOOT_HASH"]
        ):
            raise ValueError("Asset changed while staging")
        (out / "internal-only.txt").write_text(
            f"{VERSION}\n{values['BOOT_URL']}\nSHA-256 {values['BOOT_HASH']}\n{values['URL']}\nSHA-256 {data['sha256']}\n",
            encoding="utf8",
        )
    print(pages)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    for arg in ("center", "bootstrap", "notices", "out", "signed"):
        parser.add_argument("--" + arg, type=Path, required=arg != "signed")
    stage(**vars(parser.parse_args()))
