"""Run release rehearsal with an ephemeral key in a disposable source copy."""

import argparse
import hashlib
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
from release_version import VERSION

ROOT = Path(__file__).resolve().parents[1]


def run(*args, timeout=240):
    subprocess.run(args, cwd=work, env=env, check=True, timeout=timeout)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("center", type=Path)
    parser.add_argument("notices", type=Path)
    args = parser.parse_args()
    center = args.center.resolve(strict=True)
    notices = args.notices.resolve(strict=True)
    with tempfile.TemporaryDirectory(prefix="sap-rehearsal-") as temp:
        work = Path(temp).resolve()
        env = os.environ.copy()
        env.update(
            LOCALAPPDATA=str(work),
            SAP_TEST_LOCAL_CENTER=str(center),
            SAP_TEST_SIGNED_FIXTURE=str(work / "metadata"),
        )
        for folder in ("scripts", "site", "releases", "internal/update"):
            shutil.copytree(
                ROOT / folder,
                work / folder,
                ignore=shutil.ignore_patterns("key.go", "__pycache__"),
            )
        for folder in (
            "internal/sap",
            "internal/setup",
            "internal/host",
            "cmd/sap-gui-stable",
        ):
            shutil.copytree(
                ROOT / folder, work / folder, ignore=shutil.ignore_patterns("*.syso")
            )
        for path in ("go.mod", "go.sum", "internal/sap/tools.go"):
            shutil.copyfile(ROOT / path, work / path)
        signer = (sys.executable, "-X", "utf8", "scripts/release_manifest.py")
        run(*signer, "--init")
        run(
            sys.executable,
            "-c",
            "import sys;sys.path.insert(0,'scripts');import publisher_recovery;publisher_recovery.rehearsal()",
        )
        run(
            *signer,
            "--exe",
            center,
            "--out",
            "metadata",
            "--notes",
            f"releases/{VERSION}.txt",
        )
        for arch in ("386", "amd64"):
            env["GOARCH"] = arch
            run("go", "test", "-count=1", "-v", "./internal/update")
        env["GOARCH"] = "386"
        shutil.copytree(ROOT / "cmd/bootstrap", work / "cmd/bootstrap")
        run(
            "go",
            "build",
            "-trimpath",
            "-buildvcs=false",
            "-o",
            "trial.exe",
            "./cmd/bootstrap",
        )
        run(
            sys.executable,
            "scripts/stage_site.py",
            "--center",
            center,
            "--bootstrap",
            "trial.exe",
            "--notices",
            notices,
            "--signed",
            "metadata",
            "--out",
            "staged",
        )
        cases = [("386", "0")]
        if env.get("SAP_TEST_V210") or env.get("SAP_TEST_V205"):
            cases.extend([("amd64", "1"), ("386", "1"), ("amd64", "0")])
        elif env.get("SAP_TEST_V211"):
            cases.append(("amd64", "0"))
        for index, (arch, auto) in enumerate(cases):
            if index:
                (work / "internal/update/rehearsal.go").unlink()
                shutil.copyfile(
                    ROOT / "internal/sap/tools.go", work / "internal/sap/tools.go"
                )
            env.update(GOARCH=arch, SAP_TEST_AUTO_CONFIRM=auto)
            print("Testing service", arch, "automatic confirmation", auto, flush=True)
            run(
                sys.executable,
                "-X",
                "utf8",
                "scripts/check_update_flow.py",
                timeout=960 if env.get("SAP_TEST_V210") else 240,
            )
        pages = work / "staged/pages"
        assert len(list(pages.iterdir())) == 6
        assert not any(
            b"{{" in p.read_bytes()
            for p in pages.iterdir()
            if p.suffix in (".html", ".md")
        )
        assert (
            hashlib.sha256((work / "trial.exe").read_bytes()).hexdigest()
            in (work / "staged/internal-only.txt").read_text()
        )
        assert (work / "staged/assets/SAP-MCP.exe").read_bytes() == center.read_bytes()
        print(
            "PASS disposable signer, signed feed, redirect, real center, staged pages and assets"
        )
