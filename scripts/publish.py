"""Build privately and switch only the allowlisted public distribution files."""

import argparse
import base64
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import time

from check_public_release import SITE, fetch
from release_version import VERSION
from stage_site import ROOT, BASE, PAGES, digest, stage, verified_manifest

REPO = "Fang5237/sap-mcp"
TAG = "v" + VERSION
FILES = (*PAGES, "latest.json", "latest.json.sig")
ASSETS = ("SAP-MCP-Setup.exe", "SAP-MCP.exe", "THIRD-PARTY.txt")


def gh(*args, data=None):
    cmd = ["gh", *args]
    if data is not None:
        cmd.extend(["--input", "-"])
    result = subprocess.run(
        cmd,
        input=json.dumps(data).encode() if data else b"",
        stdout=subprocess.PIPE,
        check=True,
        timeout=300,
        env=dict(os.environ, GH_HOST="github.com", GH_PROMPT_DISABLED="1"),
    )
    return result.stdout


def api(path):
    # Repeat only idempotent reads. Never blindly replay a publish mutation.
    for attempt in range(3):
        try:
            return json.loads(gh("api", f"repos/{REPO}/{path}"))
        except (subprocess.CalledProcessError, subprocess.TimeoutExpired):
            if attempt == 2:
                raise
            time.sleep(2**attempt)


def head():
    return api("commits/main")["sha"]


def snapshot():
    sha = head()
    tree = api("git/trees/" + sha)
    if tree.get("truncated") or {x["path"] for x in tree["tree"]} != {
        *FILES,
        ".nojekyll",
    }:
        raise RuntimeError("Unexpected public tree")
    old = {}
    for item in tree["tree"]:
        if item["mode"] != "100644":
            raise RuntimeError("Expected regular files only")
        if item["path"] in FILES:
            old[item["path"]] = api("git/blobs/" + item["sha"])["content"].replace(
                "\n", ""
            )
    return sha, old


def commit(expected, files, title):
    if set(files) != set(FILES):
        raise ValueError("Invalid Pages file set")
    query = """mutation($input:CreateCommitOnBranchInput!){
      createCommitOnBranch(input:$input){commit{oid}}}"""
    change = dict(
        branch=dict(repositoryNameWithOwner=REPO, branchName="main"),
        expectedHeadOid=expected,
        message=dict(headline=title),
        fileChanges=dict(
            additions=[dict(path=k, contents=v) for k, v in files.items()]
        ),
    )
    reply = gh("api", "graphql", data=dict(query=query, variables=dict(input=change)))
    return json.loads(reply)["data"]["createCommitOnBranch"]["commit"]["oid"]


def verify_site(folder):
    for attempt in range(30):
        try:
            for name in FILES:
                fetch(SITE + ("" if name == "index.html" else name), folder / name)
            return
        except (OSError, RuntimeError):
            if attempt == 29:
                raise
            time.sleep(10)


def publish(folder, sha, old):
    prior_tag = api("releases/latest")["tag_name"]
    assets = folder / "assets"
    pages = folder / "pages"
    new = {k: base64.b64encode((pages / k).read_bytes()).decode() for k in FILES}
    if head() != sha:
        raise RuntimeError("Public branch changed during build")
    gh(
        "release",
        "create",
        TAG,
        "--repo",
        REPO,
        "--target",
        sha,
        "--draft",
        "--title",
        "SAP MCP " + TAG,
        "--notes-file",
        str(ROOT / "releases" / (VERSION + ".txt")),
        *(str(assets / name) for name in ASSETS),
    )
    draft = json.loads(
        gh("release", "view", TAG, "--repo", REPO, "--json", "isDraft,assets")
    )
    if not draft["isDraft"] or {a["name"]: a["digest"] for a in draft["assets"]} != {
        name: "sha256:" + digest(assets / name) for name in ASSETS
    }:
        raise RuntimeError("Draft assets differ")
    gh("release", "edit", TAG, "--repo", REPO, "--draft=false", "--latest=false")
    for name in ASSETS:
        fetch(BASE + name, assets / name)
    current = None
    promoting = False
    try:
        current = commit(sha, new, "Publish SAP MCP " + TAG)
        verify_site(pages)
        if head() != current:
            raise RuntimeError("Concurrent Pages change, check site manually")
        promoting = True
        gh("release", "edit", TAG, "--repo", REPO, "--latest")
        if api("releases/latest")["tag_name"] != TAG:
            raise RuntimeError("Latest release was not promoted")
    except BaseException:
        if not current:
            observed, content = snapshot()
            if (
                observed != sha
                and content == new
                and [p["sha"] for p in api("commits/" + observed)["parents"]] == [sha]
            ):
                current = observed
        if current:
            print("Restoring previous Pages snapshot", sha, flush=True)
            restored = commit(current, old, "Restore stable site before " + TAG)
            if promoting and api("releases/latest")["tag_name"] == TAG:
                gh("release", "edit", prior_tag, "--repo", REPO, "--latest")
            if (
                snapshot() != (restored, old)
                or api("releases/latest")["tag_name"] != prior_tag
            ):
                raise RuntimeError("Check rollback manually")
            with tempfile.TemporaryDirectory() as temp:
                for name, content in old.items():
                    (Path(temp) / name).write_bytes(
                        base64.b64decode(content, validate=True)
                    )
                verify_site(Path(temp))
        raise
    print("Published", TAG, current)


V210_SHA256 = "e32bd9828da324b416287efae4e92071b122f8a6aa09eee276bacca8ddbb1fa4"


def rehearsal_env(version, prior):
    env = os.environ.copy()
    env.pop("SAP_TEST_V210", None)
    if prior is not None:
        if tuple(map(int, version.split("."))) <= (2, 1, 0):
            raise ValueError("The V2.1.0 upgrade matrix requires a newer target")
        path = prior.resolve(strict=True)
        if not path.is_file() or digest(path) != V210_SHA256:
            raise ValueError("Expected the official V2.1.0 SAP-MCP.exe")
        env["SAP_TEST_V210"] = str(path)
    return env


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("version")
    parser.add_argument("--dry-run", action="store_true")
    parser.add_argument(
        "--previous-v210",
        type=Path,
        help="Official V2.1.0 center for four-client upgrade rehearsal",
    )
    args = parser.parse_args()
    if (
        not __debug__
        or args.version != VERSION
        or not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", VERSION)
    ):
        parser.error(
            "Use the exact stable version from internal/sap/tools.go and enable assertions"
        )
    try:
        env = rehearsal_env(VERSION, args.previous_v210)
    except (OSError, ValueError) as exc:
        parser.error(str(exc))
    notes = ROOT / "releases" / (VERSION + ".txt")
    if not notes.read_text(encoding="utf-8-sig").strip():
        parser.error("Empty release notes")
    if not args.dry_run:
        sha, old = snapshot()
        stable = verified_manifest(
            base64.b64decode(old["latest.json"], validate=True),
            base64.b64decode(old["latest.json.sig"], validate=True),
        )["version"]
        if api("releases/latest")["tag_name"] != "v" + stable:
            parser.error(
                "Latest release differs from Pages, reconcile before publishing"
            )
        if tuple(map(int, VERSION.split("."))) <= tuple(
            map(int, stable.split("."))
        ) or api("git/matching-refs/tags/" + TAG):
            parser.error("Publish a new version only")
    (ROOT / "build").mkdir(exist_ok=True)
    work = Path(tempfile.mkdtemp(dir=ROOT / "build", prefix="publish-" + TAG + "-"))
    print("Private release workspace:", work, flush=True)
    for src in ("cmd", "internal", "scripts", "site", "docs", "releases"):
        shutil.copytree(
            ROOT / src,
            work / src,
            ignore=shutil.ignore_patterns("*.syso", "__pycache__", "payload"),
        )
    (work / "cmd/center/payload").mkdir()
    for src in ("cmd/center/payload/README", "go.mod", "go.sum", "README.md"):
        shutil.copyfile(ROOT / src, work / src)
    env.update(
        SAP_TEST_BASELINE=str(ROOT / "dist/SAP-GUI-Stable-v2.0.3.zip"),
        SAP_TEST_PREVIOUS_CENTER=str(ROOT / "dist/SAP-GUI-Stable-v2.0.4/管理中心.exe"),
        SAP_TEST_V205=str(ROOT / "dist/SAP-GUI-Stable-v2.0.5/管理中心.exe"),
    )
    subprocess.run(
        ["pwsh", "-NoProfile", "-File", "scripts/build.ps1"],
        cwd=work,
        env=env,
        check=True,
    )
    (bundle,) = (work / "build").glob("bundle-*")
    center = bundle / "管理中心.exe"
    notices = bundle / "THIRD-PARTY.txt"
    python = [sys.executable, "-X", "utf8"]
    subprocess.run(
        [*python, "scripts/check_distribution.py", center, notices],
        cwd=work,
        env=env,
        check=True,
    )
    if args.dry_run:
        print("PASS dry run. No official signing or upload.")
        return
    subprocess.run(
        [
            *python,
            "scripts/release_manifest.py",
            "--exe",
            center,
            "--notes",
            notes,
            "--out",
            "signed",
        ],
        cwd=work,
        check=True,
    )
    stage(
        center, bundle / "SAP-MCP-Setup.exe", notices, work / "public", work / "signed"
    )
    publish(work / "public", sha, old)


if __name__ == "__main__":
    main()
