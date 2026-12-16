"""Apply a version-checked Go overlay without modifying the module cache."""
import json
from pathlib import Path
import subprocess

root = Path(__file__).resolve().parents[1]
info = json.loads(subprocess.check_output(['go','list','-json','github.com/lxn/walk'],cwd=root))
if info['Module']['Version'] != 'v0.0.0-20210112085537-c389da54e794':
    raise RuntimeError('Recheck Walk layout cancellation before upgrading')
src = Path(info['Dir']) / 'layout.go'
text = src.read_text('utf8')
# No receiver remains after quit. Each old tree must have its own result
# channel so it cannot accidentally finish a subsequent layout request.
for before, after in [
    ('done := make(chan []LayoutResult)', 'var done chan []LayoutResult'),
    ('go layoutTree(root,', 'done = make(chan []LayoutResult)\n\t\t\t\tgo layoutTree(root,'),
    ('close(done)', '// Pending senders exit through cancel.'),
    ('done <- layoutResults', 'select {\n\t\t\tcase done <- layoutResults:\n\t\t\tcase <-cancel:\n\t\t\t}'),
]:
    if text.count(before) != 1:
        raise RuntimeError('Unexpected Walk layout source: '+before)
    text = text.replace(before, after)
out = root / 'build' / 'walk-overlay'
out.mkdir(exist_ok=True, parents=True)
import shutil
module = out/'walk'
shutil.copytree(src.parent,module,dirs_exist_ok=True,ignore=shutil.ignore_patterns('examples','.git'),copy_function=shutil.copyfile)
(module/'layout.go').write_bytes(text.encode())
if not (module/'go.mod').is_file():
    (module/'go.mod').write_text('module github.com/lxn/walk\n\ngo 1.18\n',encoding='utf8')
(out/'go.mod').write_text('module local/walkoverlay\n',encoding='utf8')
(out/'center.mod').write_bytes((root/'go.mod').read_bytes()+b'\nreplace github.com/lxn/walk => ./build/walk-overlay/walk\n')
shutil.copyfile(root/'go.sum',out/'center.sum')
