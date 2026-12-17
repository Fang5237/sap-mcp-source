"""Interactive offline backup and recovery. Never overwrite an existing signing key."""

import argparse
import getpass
import secrets
import sys
from pathlib import Path
import win32crypt
from cryptography.hazmat.primitives.serialization import (
    BestAvailableEncryption,
    Encoding,
    PrivateFormat,
    PublicFormat,
    NoEncryption,
    load_pem_private_key,
)
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
from release_manifest import KEY, PUBLIC, ROOT, load_key


def verified(blob, password):
    key = load_pem_private_key(blob, password)
    if not isinstance(key, Ed25519PrivateKey):
        raise ValueError("Expected an Ed25519 backup")
    pub = key.public_key().public_bytes(Encoding.Raw, PublicFormat.Raw).hex()
    if f'const PublicKey = "{pub}"' not in PUBLIC.read_text(encoding="utf8"):
        raise ValueError("Backup does not match the pinned key")
    challenge = secrets.token_bytes(32)
    key.public_key().verify(key.sign(challenge), challenge)
    return key


def backup(path, password):
    if len(password) < 16:
        raise ValueError("Use a unique passphrase of at least 16 bytes")
    key = load_key(False)
    blob = key.private_bytes(
        Encoding.PEM, PrivateFormat.PKCS8, BestAvailableEncryption(password)
    )
    verified(blob, password)
    with path.open("xb") as f:
        f.write(blob)
    verified(path.read_bytes(), password)


def restore(path, password):
    key = verified(path.read_bytes(), password)
    data = win32crypt.CryptProtectData(
        key.private_bytes(Encoding.Raw, PrivateFormat.Raw, NoEncryption()),
        "SAP MCP release",
        None,
        None,
        None,
        1,
    )
    KEY.parent.mkdir(parents=True, exist_ok=True)
    with KEY.open("xb") as f:
        f.write(data)
    load_key(False)


def rehearsal():
    global KEY
    if not ROOT.name.startswith("sap-rehearsal-") or not KEY.resolve().is_relative_to(
        ROOT
    ):
        raise RuntimeError("Disposable release fixture required")
    import tempfile

    with tempfile.TemporaryDirectory() as d:
        path = Path(d) / "trial.pem"
        password = secrets.token_bytes(32).hex().encode()
        backup(path, password)
        try:
            verified(path.read_bytes(), b"incorrect")
        except ValueError:
            pass
        else:
            raise RuntimeError("Bad passphrase accepted")
        # Only run from the disposable fixture created by check_distribution.
        import release_manifest

        KEY = release_manifest.KEY = Path(d) / "recovered.dpapi"
        restore(path, password)
        try:
            restore(path, password)
        except FileExistsError:
            pass
        else:
            raise RuntimeError("Key overwritten")
        print("PASS disposable encrypted backup and DPAPI recovery")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("operation", choices=("backup", "verify", "restore"))
    parser.add_argument("file", type=Path)
    args = parser.parse_args()
    if not sys.stdin.isatty() or args.file.resolve().is_relative_to(ROOT):
        parser.error(
            "Use an interactive terminal and offline storage outside the checkout"
        )
    password = getpass.getpass("Backup passphrase: ").encode()
    if args.operation == "backup":
        if getpass.getpass("Repeat passphrase: ").encode() != password:
            parser.error("Passphrases differ")
        backup(args.file, password)
    elif args.operation == "verify":
        verified(args.file.read_bytes(), password)
    else:
        restore(args.file, password)
    print("PASS", args.operation)
