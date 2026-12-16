"""Check the embedded signature and pinned signer independently of Windows trust."""
import hashlib
from pathlib import Path
import sys

try:
    import lief
except ModuleNotFoundError:
    sys.path.append(str(Path(__file__).resolve().parents[1] / 'build' / 'verify-lief'))
    import lief


def verify_pe(path, thumbprint):
    pe = lief.PE.parse(Path(path).read_bytes())
    if pe is None or not pe.has_signatures:
        raise ValueError('Missing embedded signature')
    signature, = pe.signatures
    signer, = signature.signers
    if signer.cert is None or hashlib.sha1(bytes(signer.cert.raw)).hexdigest() != thumbprint.lower():
        raise ValueError('Wrong signer')
    if (signature.digest_algorithm != lief.PE.ALGORITHMS.SHA_256 or
            signature.check() != lief.PE.Signature.VERIFICATION_FLAGS.OK or
            pe.verify_signature() != lief.PE.Signature.VERIFICATION_FLAGS.OK):
        raise ValueError('Invalid embedded signature or executable digest')


if __name__ == '__main__':
    verify_pe(*sys.argv[1:])
