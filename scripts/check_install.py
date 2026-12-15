import hashlib, json, os, pathlib, subprocess, tempfile, tomllib, sys, zipfile
P = pathlib.Path
archive = P('dist/SAP-GUI-Stable-v2.0.0-rc.1.zip').resolve()
if not __debug__: raise RuntimeError('Run without -O')
def check(env, local):
    home = P(env['USERPROFILE'])
    files = [P(env.get('CODEX_HOME') or home/'.codex')/'config.toml',home/'.workbuddy/mcp.json',P(env.get('CLAUDE_CONFIG_DIR') or home)/'.claude.json']
    def snapshot():
        other, commands = [], []
        for i, path in enumerate(files):
            data = path.read_text('utf-8-sig') if path.exists() else ''
            root = (json.loads(data) if i else tomllib.loads(data)) if data else {}
            servers = root.setdefault('mcpServers' if i else 'mcp_servers', {})
            commands.append(servers.pop('sap-gui-stable', {}).get('command'))
            other.append(root)
        return other, commands
    before,_ = snapshot()
    def apply(*args):
        subprocess.run([setup,*args,'-clients','all'],env=env,check=True,stdout=subprocess.DEVNULL)
        after, commands = snapshot()
        assert before == after, 'unrelated settings changed'
        assert len(set(commands)) == 1
        if args[0]=='uninstall': assert commands[0] is None
        else: assert P(commands[0]).is_file()
        print('PASS', *args, '3 configs, unrelated settings preserved')
        return commands[0]
    if local:
        apply('install')
        apply('status')
    else:
        one=apply('install','-arch','386')
        assert one==apply('install','-arch','386')
        assert one!=apply('install','-arch','amd64')
        assert one==apply('rollback')
        apply('uninstall')
with tempfile.TemporaryDirectory(prefix='SAP test 中文 ') as d:
    assert hashlib.sha256(archive.read_bytes()).hexdigest()==P(str(archive)+'.sha256').read_text().split()[0]
    with zipfile.ZipFile(archive) as z:
        entries = z.read('SHA256SUMS.txt').decode().splitlines()
        expected = {line.split('  ',1)[1]:line[:64] for line in entries}
        assert len(z.namelist())==10 and {'管理中心.exe','使用手册.html'} <= set(expected) and set(z.namelist())==set(expected)|{'SHA256SUMS.txt'}
        for path, digest in expected.items():
            assert '..' not in P(path).parts and not P(path).drive and not P(path).root
            assert hashlib.sha256(z.read(path)).hexdigest()==digest
        z.extractall(d)
    print('PASS ZIP and',len(expected),'member hashes')
    setup=P(d)/'安装程序.exe'
    env=dict(os.environ,USERPROFILE=d,LOCALAPPDATA=d,CODEX_HOME=d,CLAUDE_CONFIG_DIR=d)
    subprocess.run([P(d)/'管理中心.exe','--check-ui'],env=env,check=True,timeout=20,creationflags=subprocess.CREATE_NO_WINDOW)
    print('PASS hidden management window and controls')
    check(env,False)
