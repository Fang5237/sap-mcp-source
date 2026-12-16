"""Verify the local pilot against the unsigned build, or build a fresh trial copy."""
import argparse
import hashlib
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import uuid
import zipfile

import lief
from release_version import VERSION, previous_release

ROOT = Path(__file__).resolve().parents[1]
DIST = ROOT / 'dist'
ZIP = f'SAP-GUI-Stable-v{VERSION}.zip'
EXES = ('管理中心.exe', '安装程序.exe', 'bin/windows-386/sap-gui-stable.exe',
        'bin/windows-amd64/sap-gui-stable.exe')
NOTICES = {'第一次使用请看这里.html': '当前试用包未签名', '使用手册.html': '本包未签名',
           '使用说明.txt': '此包未做代码签名'}
WARNING = '仅限内部试验。四个程序采用本地自签证书，Windows 未信任，请勿自行安装证书或绕过公司策略'
SUMS = 'SHA256SUMS.txt'


def require(ok, detail):
    if not ok:
        raise ValueError(detail)


def digest(data):
    return hashlib.sha256(data).hexdigest()


def manifest(files):
    return ''.join(f'{digest(data)}  {name}\n' for name, data in files.items()).encode()


def read_zip(directory):
    path = directory / ZIP
    checksum, filename = Path(str(path) + '.sha256').read_text('utf8').strip().split('  ')
    require(filename == ZIP and digest(path.read_bytes()) == checksum, 'ZIP checksum mismatch')
    with zipfile.ZipFile(path) as z:
        names = z.namelist()
        expected = set(EXES) | {SUMS, 'THIRD-PARTY.txt'} | {
            p.name for p in (ROOT / 'docs').iterdir() if p.suffix in ('.html', '.txt', '.png')}
        require(len(names) == len(expected) and set(names) == expected, 'Unexpected ZIP members')
        files = {n: z.read(n) for n in names if n != SUMS}
        require(z.read(SUMS).replace(b'\r\n', b'\n') == manifest(files), 'Member checksum mismatch')
    return files


def trial_files(unsigned):
    files = read_zip(unsigned)
    for name, notice in NOTICES.items():
        text = files[name].decode().replace('\r\n', '\n')
        require(text.count(notice) == 1, name)
        files[name] = text.replace(notice, WARNING).encode()
    return files


def reference_for(directory):
    if directory.resolve() in (DIST.resolve(), (DIST / ('员工试用-V' + VERSION)).resolve()):
        return ROOT / 'build' / ('verification-' + VERSION) / 'unsigned'
    reference = directory / 'unsigned'
    return reference if reference.is_dir() else DIST


def verify(directory, thumb, unsigned):
    original, signed = trial_files(unsigned), read_zip(directory)
    for name, data in signed.items():
        if name not in EXES:
            require(data == original[name], f'Changed document: {name}')
            continue
        before, after = lief.PE.parse(original[name]), lief.PE.parse(data)
        require(before and after and not before.has_signatures, name)
        require(before.authentihash_sha256 == after.authentihash_sha256, f'Changed executable: {name}')
        sig, = after.signatures
        cert, = sig.certificates
        require(hashlib.sha1(bytes(cert.raw)).hexdigest() == thumb, f'Wrong signer: {name}')
        require(sig.digest_algorithm == lief.PE.ALGORITHMS.SHA_256 and
                sig.check() == after.verify_signature() == lief.PE.Signature.VERIFICATION_FLAGS.OK,
                f'Invalid signature: {name}')
        print('PASS SHA256 signature and original contents', name)
    print('PASS local trial only. Windows trust is not established by this check.')


def build(thumb, baseline):
    require(baseline.is_file() and Path(str(baseline) + '.sha256').is_file(), 'Missing previous ZIP or adjacent checksum')
    with tempfile.TemporaryDirectory(prefix='sap-pilot-src-') as work:
        source = Path(work)
        for name in ('go.mod', 'go.sum'):
            shutil.copyfile(ROOT / name, source / name)
        for name in ('cmd', 'docs', 'internal', 'scripts'):
            shutil.copytree(ROOT / name, source / name,
                            ignore=shutil.ignore_patterns('*.syso', '__pycache__'))
        subprocess.run(['pwsh', '-NoProfile', '-File', 'scripts/build.ps1', '-Baseline', str(baseline)], cwd=source, check=True)
        package(thumb, source / 'dist', baseline)


def package(thumb, unsigned, baseline):
    files = trial_files(unsigned)
    with tempfile.TemporaryDirectory(dir=DIST, prefix='pending-pilot-') as temp:
        parent = Path(temp)
        folder = parent / Path(ZIP).stem
        for name, data in files.items():
            path = folder / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(data)
        subprocess.run(['pwsh', '-NoProfile', '-File', 'scripts/sign_local_trial.ps1',
                        str(folder), thumb], cwd=ROOT, check=True)
        for name in EXES:
            files[name] = (folder / name).read_bytes()
        files[SUMS] = manifest(files)
        (folder / SUMS).write_bytes(files[SUMS])
        with zipfile.ZipFile(parent / ZIP, 'x', zipfile.ZIP_DEFLATED) as z:
            for name, data in files.items():
                z.writestr(zipfile.ZipInfo(name), data, compress_type=zipfile.ZIP_DEFLATED)
        sha = digest((parent / ZIP).read_bytes())
        (parent / (ZIP + '.sha256')).write_bytes(f'{sha}  {ZIP}'.encode())
        verify(parent, thumb, unsigned)
        subprocess.run([sys.executable, 'scripts/check_install.py', '--dist', temp,
                        '--baseline', str(baseline)], cwd=ROOT, check=True)
        reference = parent / 'unsigned'
        reference.mkdir()
        for name in (ZIP, ZIP + '.sha256'):
            shutil.copyfile(unsigned / name, reference / name)
        target = DIST / ('local-pilot-' + uuid.uuid4().hex)
        parent.rename(target)
        print(target / ZIP, sha)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument('--thumbprint', required=True, type=str.lower)
    parser.add_argument('--baseline', type=Path, default=previous_release(),
                        help='Previous release ZIP for isolated upgrade tests')
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument('--build', action='store_true', help='Run full unsigned build then sign a trial copy')
    mode.add_argument('--dist', type=Path, default=DIST)
    args = parser.parse_args()
    if not re.fullmatch('[a-f0-9]{40}', args.thumbprint):
        parser.error('Expected a 40-character thumbprint')
    if args.build:
        build(args.thumbprint, args.baseline.resolve())
    else:
        verify(args.dist, args.thumbprint, reference_for(args.dist))
