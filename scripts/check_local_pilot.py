"""Negative checks on disposable copies of an existing pilot, without signing."""
import sys
import tempfile
import zipfile
from pathlib import Path

import lief
from local_pilot import DIST, EXES, SUMS, ZIP, digest, manifest, read_zip, reference_for, verify


def reject(files, thumb, reason):
    with tempfile.TemporaryDirectory() as temp:
        root = Path(temp)
        with zipfile.ZipFile(root / ZIP, 'x') as z:
            for name, data in files.items():
                z.writestr(name, data)
            z.writestr(SUMS, manifest(files))
        sha = digest((root / ZIP).read_bytes())
        (root / (ZIP + '.sha256')).write_text(f'{sha}  {ZIP}', encoding='utf8')
        try:
            verify(root, thumb, reference)
        except ValueError as error:
            if reason not in str(error):
                raise
            print('PASS rejected', reason)
            return
        raise AssertionError(reason)


if __name__ == '__main__':
    thumbprint = sys.argv[1].lower()
    source = Path(sys.argv[2]).resolve() if len(sys.argv) > 2 else DIST
    reference = reference_for(source)
    verify(source, thumbprint, reference)
    base = read_zip(source)
    reject(base, '0' * 40, 'Wrong signer')
    reject({k: v for k, v in base.items() if k != EXES[0]}, thumbprint, 'Unexpected ZIP members')
    reject({**base, '使用说明.txt': b'changed'}, thumbprint, 'Changed document')
    changed = bytearray(base[EXES[0]])
    changed[4096] ^= 1
    reject({**base, EXES[0]: bytes(changed)}, thumbprint, 'Changed executable')
    pe = lief.PE.parse(base[EXES[0]])
    signature, = pe.signatures
    signer, = signature.signers
    changed = bytearray(base[EXES[0]])
    offset = changed.index(bytes(signer.encrypted_digest))
    changed[offset] ^= 1
    reject({**base, EXES[0]: bytes(changed)}, thumbprint, 'Invalid signature')
