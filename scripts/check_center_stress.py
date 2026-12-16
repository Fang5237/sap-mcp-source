"""Audit stress_center output independently of the process exit status."""
import hashlib
import json
import re
import statistics
import sys
from pathlib import Path


def check(record, exe, case, soak=False):
    data = json.loads(record.read_text(encoding='utf8'))
    events = record.with_suffix('.events').read_text(encoding='utf8')
    runs = events.split('start version=')[1:]
    samples = data['module_checks']
    arch = '386' if case in 'BC' else 'amd64'
    count = 1 if soak else 100
    expected = dict(case=case, passed=True, errors=0, starts=count,
                    machine='0x14c' if arch == '386' else '0x8664',
                    GODEBUG='asyncpreemptoff=1' if case in 'CE' else 'default',
                    sha256=hashlib.sha256(exe.read_bytes()).hexdigest())
    if not soak:
        expected.update(refresh=500, preflight=200, rapid=100, resize=100, close_busy=50)
    for key, value in expected.items():
        if data.get(key) != value:
            raise ValueError(f'{record}: unexpected {key} = {data.get(key)}')
    if soak and (data['seconds'] < 7200 or data['refresh'] < 1):
        raise ValueError('Incomplete two-hour run')
    if soak and (data['success'] != data['refresh'] + 1 or data['canceled'] or
                 events.count(' finish ') != data['success']):
        raise ValueError('Unreconciled refresh or initial read')
    if events.count('ok=true') != data['success'] or events.count('hash canceled') != data['canceled']:
        raise ValueError('Verification totals differ from the event log')
    if record.with_suffix('.stderr').stat().st_size or 'hang threshold=' in events or 'ok=false' in events:
        raise ValueError(f'{record}: inspect errors')
    if len(runs) != count or len(data['pids']) != count or len(samples) != data['dll_samples']:
        raise ValueError('Missing process or module records')
    if len(samples) < 2 * count or any(s['pid'] not in data['pids'] for s in samples):
        raise ValueError('Incomplete module sampling')
    for i, (pid, run) in enumerate(zip(data['pids'], runs)):
        if not re.match(rf'\S+ arch={arch} go=\S+ pid={pid}\s', run) or len(re.findall(r' exit$', run, re.M)) != 1:
            raise ValueError(f'{pid}: invalid launch or exit')
        if not soak and any(s['pid'] != pid for s in samples[2*i:2*i+2]):
            raise ValueError(f'{pid}: module sample mismatch')
        for phase in ('start', 'finish'):
            if run.count(phase + ' 正在检查 MCP 程序完整性') != (0 if soak else 2):
                raise ValueError(f'{pid}: unexpected preflight {phase}')
        if run.count('ok=true') < (data['refresh'] if soak else 8):
            raise ValueError(f'{pid}: missing verification')
    handles = [s['handles'] for s in samples]
    print(record.stem, arch, data['GODEBUG'], 'starts', count, 'refresh', data['refresh'],
          'worst_ms', data['worst_ms'], 'peak_MiB', round(data['rss_peak']/2**20, 2),
          'handles', min(handles), max(handles), 'winhook', sum(s['winhook'] for s in samples),
          'samples', len(samples), 'success', data['success'], 'canceled', data['canceled'])
    if soak:
        print('seconds', data['seconds'], 'median_MiB',
              *(round(statistics.median(data[k])/2**20, 2) for k in ('rss_first', 'rss_last')),
              'handles_first_last', handles[0], handles[-1])


if __name__ == '__main__':
    if len(sys.argv) != 5:
        sys.exit('usage: check_center_stress.py OUTPUT RELEASE CONTROL_EXE SOAK_DIR')
    output, release, control, soak_dir = map(Path, sys.argv[1:])
    center = release / '管理中心.exe'
    for group in 'BCDE':
        check(output / f'stress-{group}.json', center if group in 'BC' else control, group)
    check(soak_dir / 'soak-B.json', center, 'B', soak=True)
