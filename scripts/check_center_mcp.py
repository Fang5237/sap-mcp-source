"""Repeat the existing offline MCP probe against extracted signed binaries."""
import argparse
from pathlib import Path
import subprocess


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--release', type=Path, required=True)
    options = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    probe = root/'build/check-probe202.exe'
    subprocess.run(['go','build','-o',probe,'./cmd/probe'], cwd=root, check=True)
    for arch in ('386','amd64'):
        target = options.release.resolve(strict=True)/f'bin/windows-{arch}/sap-gui-stable.exe'
        for i in range(100):
            proc = subprocess.run([probe, target], capture_output=True, timeout=100, check=True)
            if not all(marker in proc.stdout for marker in (
                    b'PASS initialize, tools/list 45 ', b'PASS live mode switch and read-only list 24',
                    b'PASS sap_run_query_template READ_ONLY')):
                raise RuntimeError((arch, i+1, 'incomplete probe'))
            if (i+1) % 10 == 0:
                print(arch, i+1, 'PASS initialize, 45 full, 24 read-only', flush=True)


if __name__ == '__main__':
    main()
