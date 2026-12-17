"""Seal an offline build or verify a fixed set of bytes before publication."""
import argparse
import base64
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import urllib.request
import zipfile

import publish as pub
from stage_site import ROOT, VERSION, digest, stage, verified_manifest

FILES = (*pub.ASSETS, 'latest.json', 'latest.json.sig')
INDEX = 'candidate.json'
LIMIT = 250 * 1024 * 1024
SOURCE = 'Fang5237/sap-mcp-source'


def check(ok, message):
    if not ok:
        raise ValueError(message)


def index(folder, sha):
    return dict(source=SOURCE, commit=sha, version=VERSION, target=pub.REPO,
                files={name: digest(folder / name) for name in FILES})


def unpack(archive, folder, sha):
    with zipfile.ZipFile(archive) as z:
        check(sorted(z.namelist()) == sorted([*FILES, INDEX, INDEX + '.sig']), 'Unexpected ZIP entries')
        check(sum(i.file_size for i in z.infolist()) <= LIMIT, 'Candidate too large')
        for name in (*FILES, INDEX, INDEX + '.sig'):
            info = z.getinfo(name)
            check(info.compress_type == zipfile.ZIP_STORED and info.file_size > 0, 'Invalid entry')
            (folder / name).write_bytes(z.read(name))
    signed = verified_manifest((folder / INDEX).read_bytes(), (folder / (INDEX + '.sig')).read_bytes())
    check(signed == index(folder, sha), 'Wrong candidate, assets or commit')
    stage(folder / 'SAP-MCP.exe', folder / 'SAP-MCP-Setup.exe', folder / 'THIRD-PARTY.txt',
          folder / 'public', folder)


def seal(bundle, archive):
    from release_manifest import load_key
    check(not subprocess.check_output(['git', 'status', '--porcelain'], cwd=ROOT), 'Dirty checkout')
    sha = subprocess.check_output(['git', 'rev-parse', 'HEAD'], cwd=ROOT, text=True).strip()
    check(not archive.exists(), 'Output exists')
    check(tuple(map(int, VERSION.split('.'))) > (2, 1, 0), 'Only sign a new version')
    with tempfile.TemporaryDirectory() as d:
        folder = Path(d)
        for name in pub.ASSETS:
            src = bundle / ('管理中心.exe' if name == 'SAP-MCP.exe' else name)
            (folder / name).write_bytes(src.read_bytes())
        subprocess.run([sys.executable, '-X', 'utf8', ROOT / 'scripts/release_manifest.py',
                        '--exe', folder / 'SAP-MCP.exe', '--notes', ROOT / 'releases' / (VERSION + '.txt'),
                        '--out', folder], check=True)
        raw = json.dumps(index(folder, sha), sort_keys=True).encode()
        (folder / INDEX).write_bytes(raw)
        (folder / (INDEX + '.sig')).write_bytes(load_key(False).sign(raw))
        with zipfile.ZipFile(archive, 'x') as z:
            for name in (*FILES, INDEX, INDEX + '.sig'):
                z.write(folder / name, name)
        with tempfile.TemporaryDirectory() as check_dir:
            unpack(archive, Path(check_dir), sha)
        print(sha, VERSION, digest(archive))


def preflight():
    sha, old = pub.snapshot()
    stable = verified_manifest(*(base64.b64decode(old[n], validate=True)
                                 for n in ('latest.json', 'latest.json.sig')))['version']
    check(pub.api('releases/latest')['tag_name'] == 'v' + stable, 'Latest differs from Pages')
    check(tuple(map(int, VERSION.split('.'))) > tuple(map(int, stable.split('.'))), 'Version must increase')
    check(not pub.api('git/matching-refs/tags/' + pub.TAG), 'Existing tag')
    return sha, old


def run(action):
    env = os.environ
    check(env['GITHUB_REPOSITORY'] == SOURCE and env['GITHUB_REF'] == 'refs/heads/main'
          and env['GITHUB_EVENT_NAME'] == 'workflow_dispatch', 'Unexpected workflow context')
    check(re.fullmatch(r'\d+\.\d+\.\d+', VERSION) and env['RELEASE_VERSION'] == VERSION, 'Version mismatch')
    archive = Path(env['RUNNER_TEMP']) / 'candidate.zip'
    if action == 'download':
        url = env['CANDIDATE_URL']
        check(url.startswith('https://'), 'HTTPS required')
        with urllib.request.urlopen(url, timeout=120) as response, archive.open('xb') as out:
            check(response.url.startswith('https://'), 'Insecure redirect')
            while block := response.read(1024 * 1024):
                check(out.tell() + len(block) <= LIMIT, 'Download too large')
                out.write(block)
    check(digest(archive) == env['CANDIDATE_SHA256'], 'Archive digest mismatch')
    with tempfile.TemporaryDirectory() as d:
        folder = Path(d)
        unpack(archive, folder, env['GITHUB_SHA'])
        sha, old = preflight()
        if action == 'publish':
            check(env['GH_TOKEN'] and env['GITHUB_JOB'] == 'publish', 'Missing approved job')
            pub.publish(folder / 'public', sha, old)
        else:
            print('Verified', VERSION, env['GITHUB_SHA'], digest(archive))


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    commands = parser.add_subparsers(required=True, dest='action')
    local = commands.add_parser('seal')
    local.add_argument('bundle', type=Path)
    local.add_argument('archive', type=Path)
    commands.add_parser('download')
    commands.add_parser('publish')
    args = parser.parse_args()
    if args.action == 'seal':
        seal(args.bundle, args.archive)
    else:
        run(args.action)
