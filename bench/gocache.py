"""A Go build cache that holds only the standard library, copied for every clean workspace.

Go ships no compiled standard library. Rust does, so without this a clean Go build
would also pay for compiling fmt and testing.
"""
import atexit, os, shutil, subprocess, tempfile
from pathlib import Path

_template = None

def env(cache):
    return {**os.environ, 'GOCACHE': str(cache.resolve()), 'GOTOOLCHAIN': 'local', 'GOPROXY': 'off'}

def fresh(cache):
    global _template
    if _template is None:
        root = Path(tempfile.mkdtemp())
        atexit.register(shutil.rmtree, root, True)
        src = root / 'src'
        src.mkdir()
        (src / 'go.mod').write_text('module warm\n\ngo 1.27\n')
        (src / 'main.go').write_text('package main\nimport ("fmt";"os";"strconv")\nfunc main() { n, _ := strconv.Atoi(os.Args[0]); fmt.Println(n) }\n')
        (src / 'main_test.go').write_text('package main\nimport "testing"\nfunc Test_warm(t *testing.T) {}\n')
        for cmd in (['go', 'build', '-o', 'warm', '.'], ['go', 'test', './...'], ['go', 'vet', './...']):
            subprocess.run(cmd, cwd=src, env=env(root / 'cache'), check=True, capture_output=True)
        _template = root / 'cache'
    shutil.copytree(_template, cache)
