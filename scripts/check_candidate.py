"""Offline release checks. Uses only disposable Ed25519 keys and synthetic bytes."""
import base64
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import zipfile

from cryptography.exceptions import InvalidSignature
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
from cryptography.hazmat.primitives.serialization import Encoding, PublicFormat

import candidate as c
import stage_site as site


class CandidateTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = root = Path(temp.name)
        self.key = key = Ed25519PrivateKey.generate()
        public = key.public_key().public_bytes(Encoding.Raw, PublicFormat.Raw).hex()
        (root / 'internal/update').mkdir(parents=True)
        (root / 'internal/update/key.go').write_text(f'const PublicKey = "{public}"')
        (root / 'releases').mkdir()
        (root / 'releases' / (c.VERSION + '.txt')).write_text('notes')
        (root / 'site').mkdir()
        for name in site.PAGES:
            (root / 'site' / name).write_text('{{VERSION}}')
        self.enterContext(patch.object(site, 'ROOT', root))
        for name in c.pub.ASSETS:
            (root / name).write_bytes(b'fixture')
        raw = json.dumps(dict(version=c.VERSION, notes='notes', size=7,
                              url=site.BASE + 'SAP-MCP.exe', sha256=c.digest(root / 'SAP-MCP.exe'))).encode()
        (root / 'latest.json').write_bytes(raw)
        (root / 'latest.json.sig').write_bytes(key.sign(raw))
        self.sign()

    def sign(self):
        raw = json.dumps(c.index(self.root, 'commit')).encode()
        (self.root / c.INDEX).write_bytes(raw)
        (self.root / (c.INDEX + '.sig')).write_bytes(self.key.sign(raw))

    def verify(self, sha='commit', extra=False):
        archive = self.root / 'test.zip'
        with zipfile.ZipFile(archive, 'w') as z:
            for name in (*c.FILES, c.INDEX, c.INDEX + '.sig'):
                z.write(self.root / name, name)
            if extra:
                z.writestr('../other', b'x')
        with tempfile.TemporaryDirectory() as d:
            c.unpack(archive, Path(d), sha)
            self.assertEqual(len(list((Path(d) / 'public/pages').iterdir())), 6)

    def test_valid(self):
        self.verify()

    def test_extra(self):
        with self.assertRaises(ValueError):
            self.verify(extra=True)

    def test_wrong_commit(self):
        with self.assertRaises(ValueError):
            self.verify('other')

    def test_changed_bytes(self):
        for name in (*c.FILES, c.INDEX, c.INDEX + '.sig'):
            path = self.root / name
            original = path.read_bytes()
            path.write_bytes(original + b'x')
            with self.subTest(name=name), self.assertRaises((ValueError, InvalidSignature)):
                self.verify()
            path.write_bytes(original)

    def test_inner_signature(self):
        (self.root / 'latest.json.sig').write_bytes(b'bad')
        self.sign()
        with self.assertRaises(InvalidSignature):
            self.verify()

    def test_old_or_duplicate(self):
        old = {n: base64.b64encode(b'test') for n in ('latest.json', 'latest.json.sig')}
        for v, tags in [(c.VERSION, []), ('99.0.0', []), ('1.0.0', ['exists'])]:
            with (patch.object(c.pub, 'snapshot', return_value=('base', old)),
                  patch.object(c, 'verified_manifest', return_value={'version': v}),
                  patch.object(c.pub, 'api', side_effect=[{'tag_name': 'v' + v}, tags]),
                  self.assertRaises(ValueError)):
                c.preflight()


if __name__ == '__main__':
    unittest.main()
