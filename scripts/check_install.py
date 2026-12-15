import hashlib, json, os, pathlib, subprocess, tempfile, tomllib, zipfile
from release_version import VERSION
P = pathlib.Path
archive = P(f'dist/SAP-GUI-Stable-v{VERSION}.zip').resolve()
if not __debug__: raise RuntimeError('Run without -O')
def check(env):
    home = P(env['USERPROFILE'])
    files = [P(env.get('CODEX_HOME') or home/'.codex')/'config.toml',home/'.workbuddy/mcp.json',P(env.get('CLAUDE_CONFIG_DIR') or home)/'.claude.json']
    def snapshot():
        other, commands = [], []
        for i, path in enumerate(files):
            data = path.read_text('utf-8-sig') if path.exists() else ''
            root = (json.loads(data) if i else tomllib.loads(data)) if data else {}
            servers = root.setdefault('mcpServers' if i else 'mcp_servers', {})
            entry=servers.pop('sap-gui-stable', {})
            if entry:
                assert entry['args']==['serve']
            commands.append(entry.get('command'))
            other.append(root)
        return other, commands
    for i,path in enumerate(files):
        path.parent.mkdir(exist_ok=True,parents=True)
        path.write_text('example = 42' if i==0 else '{"example":42}',encoding='utf8')
    before,_ = snapshot()
    def handshake(path):
        init={'jsonrpc':'2.0','id':1,'method':'initialize','params':{'protocolVersion':'2025-06-18','capabilities':{},'clientInfo':{'name':'isolated-test','version':'1'}}}
        ready={'jsonrpc':'2.0','method':'notifications/initialized'}
        listing={'jsonrpc':'2.0','id':2,'method':'tools/list','params':{}}
        import threading
        with subprocess.Popen([path,'serve'],stdin=subprocess.PIPE,stdout=subprocess.PIPE,env=env) as proc:
            watchdog=threading.Timer(20,proc.kill)
            watchdog.start()
            try:
                def send(m):
                    proc.stdin.write((json.dumps(m)+chr(10)).encode())
                    proc.stdin.flush()
                send(init)
                assert json.loads(proc.stdout.readline())['result']['serverInfo']['version']==VERSION
                send(ready)
                send(listing)
                assert len(json.loads(proc.stdout.readline())['result']['tools'])==29
                proc.stdin.close()
                assert proc.wait()==0
            finally:
                watchdog.cancel()
                if proc.poll() is None: proc.kill()
    def apply(*args):
        subprocess.run([setup,*args,'-clients','all'],env=env,check=True,stdout=subprocess.DEVNULL)
        after, commands = snapshot()
        assert before == after, 'unrelated settings changed'
        assert len(set(commands)) == 1
        if args[0]=='uninstall': assert commands[0] is None
        else:
            assert P(commands[0]).is_file() and P(commands[0]).is_relative_to(home)
            handshake(commands[0])
        print('PASS', *args, '3 configs, unrelated settings preserved')
        return commands[0]
    one=apply('install','-arch','386')
    assert one==apply('install','-arch','386')
    assert one!=apply('install','-arch','amd64')
    assert one==apply('rollback')
    apply('uninstall')
    baseline=archive.with_name('SAP-GUI-Stable-v1.0.0.zip')
    if baseline.exists():
        old=home/'baseline'
        assert hashlib.sha256(baseline.read_bytes()).hexdigest()==P(str(baseline)+'.sha256').read_text().split()[0]
        with zipfile.ZipFile(baseline) as z:
            for member in ('安装程序.exe','bin/windows-386/sap-gui-stable.exe'):
                z.extract(member,old)
        subprocess.run([old/'安装程序.exe','install','-arch','386','-clients','all'],env=env,check=True,stdout=subprocess.DEVNULL)
        prior=snapshot()
        exe=P(prior[1][0])
        assert exe.is_relative_to(home) and '1.0.0-' in exe.parent.name
        digest=hashlib.sha256(exe.read_bytes()).digest()
        apply('install','-arch','amd64')
        subprocess.run([setup,'rollback','-clients','all'],env=env,check=True,stdout=subprocess.DEVNULL)
        assert snapshot()==prior and hashlib.sha256(exe.read_bytes()).digest()==digest
        print('PASS isolated v1 to v2 and rollback, original binary and settings restored')
with tempfile.TemporaryDirectory(prefix='SAP test 中文 ') as d:
    assert hashlib.sha256(archive.read_bytes()).hexdigest()==P(str(archive)+'.sha256').read_text().split()[0]
    with zipfile.ZipFile(archive) as z:
        entries = z.read('SHA256SUMS.txt').decode().splitlines()
        expected = {line.split('  ',1)[1]:line[:64] for line in entries}
        assert len(z.namelist())==len(expected)+1 and {'管理中心.exe','安装程序.exe','使用手册.html','第一次使用请看这里.html','常见问题与故障排查.html','数据保护与操作确认说明.html','管理中心.png','THIRD-PARTY.txt','bin/windows-386/sap-gui-stable.exe','bin/windows-amd64/sap-gui-stable.exe'} <= set(expected) and set(z.namelist())==set(expected)|{'SHA256SUMS.txt'}
        for path, digest in expected.items():
            assert '..' not in P(path).parts and not P(path).drive and not P(path).root
            assert hashlib.sha256(z.read(path)).hexdigest()==digest
        z.extractall(d)
    print('PASS ZIP and',len(expected),'member hashes')
    setup=P(d)/'安装程序.exe'
    env=dict(os.environ,USERPROFILE=d,LOCALAPPDATA=d,CODEX_HOME=d,CLAUDE_CONFIG_DIR=d)
    subprocess.run([P(d)/'管理中心.exe','--check-ui'],env=env,check=True,timeout=20,creationflags=subprocess.CREATE_NO_WINDOW)
    print('PASS hidden management window and controls')
    check(env)
