"""Verify a standalone center in a fresh profile without touching SAP."""
import hashlib
from html.parser import HTMLParser
import json
import zipfile
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
from release_version import VERSION


class ManualLinks(HTMLParser):
    def __init__(self, files):
        super().__init__()
        self.files = files

    def handle_starttag(self, tag, attrs):
        for key, value in attrs:
            if key in ('href', 'src') and value and not value.startswith('#'):
                if value.split('#')[0] not in self.files:
                    raise ValueError(f'Missing embedded manual resource: {value}')


def check_manual():
    docs = Path(__file__).resolve().parents[1] / 'docs'
    files = {p.name for p in docs.iterdir() if p.suffix in ('.txt', '.html')}
    for name in files:
        if name.endswith(('.html', '.txt')):
            text = (docs / name).read_text(encoding='utf-8-sig')
            for stale in ('45 项', '45项', r'F:' + chr(92) + 'test', r'C:\Users', '回退上一版', '安装程序.exe', '保留 bin 子目录', '恢复旧版'):
                if stale in text:
                    raise ValueError(f'Obsolete installation instruction in {name}: {stale}')
            if name.endswith('.html'):
                parser = ManualLinks(files | {'THIRD-PARTY.txt'})
                parser.feed(text)
                parser.close()
    print('PASS offline manual links and single-file instructions')


def check(source):
    if not __debug__:
        raise RuntimeError("Run without -O")
    check_manual()
    with tempfile.TemporaryDirectory(prefix="SAP standalone ") as directory:
        root = Path(directory)
        app = root / '交付'
        app.mkdir()
        exe = shutil.copy2(source, app / '管理中心.exe')
        env = os.environ.copy()
        for name in ('USERPROFILE', 'APPDATA', 'LOCALAPPDATA', 'CODEX_HOME', 'CLAUDE_CONFIG_DIR', 'TEMP', 'TMP'):
            folder = root / name
            folder.mkdir()
            env[name] = str(folder)
        for option in ('--check-bundle', '--check-ui'):
            subprocess.run([exe, option], cwd=app, env=env, check=True, timeout=45)
        if list(app.iterdir()) != [exe]:
            raise RuntimeError('Unexpected companion files')
        from center_install import install
        with tempfile.TemporaryDirectory(prefix='sap-client-') as profile:
            config = Path(profile) / '.workbuddy/mcp.json'
            config.parent.mkdir()
            entry = {'command':'python','args':['-m','sap_gui_stable'],'disabled':True}
            config.write_text(json.dumps({'mcpServers':{'old':entry,'sap-gui-stable':entry,'keep':{'command':'other'}}}),encoding='utf8')
            install(exe,profile,'workbuddy','386',desktop=True)
            assert set(json.loads(config.read_bytes())['mcpServers']) == {'sap-gui-stable','keep'}
        print('PASS WorkBuddy legacy migration and independent Desktop install/uninstall')
        baseline = os.getenv('SAP_TEST_BASELINE')
        if baseline:
            verify_previous(exe,Path(baseline),root,install)
        previous_center = os.getenv('SAP_TEST_PREVIOUS_CENTER')
        if previous_center:
            verify_center_upgrade(exe, Path(previous_center), root, install, '2.0.4')
        if prior := os.getenv('SAP_TEST_V205'):
            verify_center_upgrade(exe,Path(prior),root,install,'2.0.5')
        print('PASS standalone payload, manual and UI')


def verify_center_upgrade(exe, previous, root, install, prior):
    old_dir = root / ('previous-center-'+prior)
    old_dir.mkdir()
    old_exe = shutil.copy2(previous, old_dir / '管理中心.exe')
    expected={'2.0.4':'2f9e88c69ce385df455d1d9c496ec64e8517024152e7aa556725b0c6af07aec2','2.0.5':'a103f3532f3769ccdf84da2fc1168672ed197839b15b495f34e8e2f4abcda705'}
    if hashlib.sha256(old_exe.read_bytes()).hexdigest() != expected[prior]:
        raise ValueError(f'Expected original {prior} center')
    with tempfile.TemporaryDirectory(prefix='sap-client-') as profile:
        home = Path(profile)
        state = home / 'SAPGUIStable/state.json'
        config = home / '.workbuddy/mcp.json'
        for center, version in ((old_exe, prior), (exe, VERSION)):
            install(center, profile, 'workbuddy', 'amd64',tool_count=45 if center==old_exe else 48)
            program, = json.loads(state.read_bytes())['workbuddy']
            path = Path(program)
            assert path.is_relative_to(home) and path.is_file() and path.parent.name.startswith(version + '-')
            assert json.loads(config.read_bytes())['mcpServers']['sap-gui-stable']['command'] == program
            if center == old_exe:
                old = path
        assert not old.exists()
        print(f'PASS actual V{prior} center to V{VERSION} and old executable cleanup')


def verify_previous(exe,baseline,root,install):
    if hashlib.sha256(baseline.read_bytes()).hexdigest() != '7370eb3f4b362f137ae9493cb6cdc0c294bcf53d79cf6eb8b7bcaa72e37e3e5c':
        raise ValueError('Expected original 2.0.3 release')
    previous = root / 'previous'
    with zipfile.ZipFile(baseline) as archive:
        for name in ('安装程序.exe','bin/windows-386/sap-gui-stable.exe'):
            archive.extract(name,previous)
    with tempfile.TemporaryDirectory(prefix='sap-client-') as profile:
        home = Path(profile)
        env = os.environ.copy()
        for key in ('USERPROFILE','HOME','LOCALAPPDATA','APPDATA','CODEX_HOME','CLAUDE_CONFIG_DIR','TEMP','TMP'):
            env[key]=profile
        subprocess.run([previous/'安装程序.exe','install','-clients','workbuddy','-arch','386'],
                       cwd=home,env=env,check=True,timeout=40,stdout=subprocess.DEVNULL)
        state = home / 'SAPGUIStable/state.json'
        old = Path(json.loads(state.read_bytes())['workbuddy'][-1])
        assert old.is_relative_to(home) and old.is_file() and old.parent.name.startswith('2.0.3-')
        install(exe,profile,'workbuddy','amd64')
        new, = json.loads(state.read_bytes())['workbuddy']
        assert Path(new).is_file() and not old.exists()
        print(f'PASS actual V2.0.3 setup to standalone V{VERSION} and old executable cleanup')


if __name__ == '__main__':
    check(Path(sys.argv[1]).resolve(strict=True))
