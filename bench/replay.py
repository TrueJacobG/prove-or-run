"""Replay a library's real commits: plain `go test` against record mode.

Usage: python3 replay.py <clone of the library> <commits> <out.csv>
Each side has its own working copy and build cache. After both, `go test -count=1`
says what the right verdict was.
"""
import csv, os, re, subprocess, sys, tempfile, time
from pathlib import Path

TOOL = Path(__file__).resolve().parent.parent / 'gotool/prove-or-run-go'


def run(cmd, cwd, env=None):
    start = time.perf_counter()
    r = subprocess.run(cmd, cwd=cwd, env=env, capture_output=True, text=True, errors='replace', timeout=900)
    return (time.perf_counter() - start) * 1000, r.returncode, r.stdout + r.stderr


def must(cmd, cwd, env=None):
    _, rc, out = run(cmd, cwd, env)
    if rc:
        raise RuntimeError((cmd, out[-800:]))
    return out


def tests_by_package(repo):
    """How many Test functions each package directory has, keyed by import path."""
    module = re.search(r'^module\s+(\S+)', (repo / 'go.mod').read_text(), re.M)[1]
    counts = {}
    for f in repo.rglob('*_test.go'):
        parts = f.relative_to(repo).parts[:-1]
        if any(p == 'testdata' or p[0] in '._' for p in parts):
            continue
        name = '/'.join((module, *parts))
        counts[name] = counts.get(name, 0) + len(re.findall(r'^func Test(?![a-z])\w*\(', f.read_text(errors='replace'), re.M))
    return counts


def main(source, commits, out):
    history = must(['git', 'log', '--first-parent', '--format=%H', f'-{commits + 1}'], source).split()[::-1]
    with tempfile.TemporaryDirectory() as d, open(out, 'x', newline='') as f:
        root = Path(d)
        sides = {}
        for side in ('native', 'record'):
            must(['git', 'clone', '-q', '--no-hardlinks', str(Path(source).resolve()), str(root / side)], root)
            sides[side] = (root / side, {**os.environ, 'GOCACHE': str(root / (side + '.cache')), 'GOTOOLCHAIN': 'local'})
        w = csv.writer(f)
        w.writerow(['commit', 'files', 'tests', 'native_ms', 'native_tests', 'native_ok',
                    'record_ms', 'record_tests', 'record_ok', 'truth_ok', 'reason'])
        for number, commit in enumerate(history):
            for repo, env in sides.values():
                must(['git', 'checkout', '-q', commit], repo)
                run(['go', 'mod', 'download', 'all'], repo, env)  # not timed
                must(['git', 'checkout', '-q', '--', '.'], repo)
            files = must(['git', 'show', '--first-parent', '--name-only', '--format=', commit], source).split()
            repo, env = sides['native']
            counts = tests_by_package(repo)
            native_ms, native_rc, output = run(['go', 'test', './...'], repo, env)
            ran = re.findall(r'^(?:ok|FAIL)[ \t]+(\S+)(?!.*\(cached\))', output, re.M)
            native_tests = sum(counts.get(p, 0) for p in ran)
            repo_r, env_r = sides['record']
            record_ms, record_rc, record_out = run([str(TOOL), 'record'], repo_r, env_r)
            plan = re.search(r'^packages=\d+/\d+ tests=(\d+)/(\d+)', record_out, re.M)
            _, truth_rc, _ = run(['go', 'test', '-count=1', './...'], repo, env)
            reasons = sorted({r for r in re.findall(r'^run \S+: (.*)$', record_out, re.M)})
            if not plan:
                reasons = re.findall(r'^all: (.*)$', record_out, re.M)
            w.writerow([commit[:10], ' '.join(files), sum(counts.values()), round(native_ms), native_tests, int(native_rc == 0),
                        round(record_ms), int(plan[1]) if plan else sum(counts.values()), int(record_rc == 0),
                        int(truth_rc == 0), '; '.join(reasons)[:300]])
            f.flush()
            print(number, commit[:10], round(native_ms), native_tests, round(record_ms), plan[1] if plan else 'all',
                  'verdicts', native_rc == 0, record_rc == 0, truth_rc == 0, flush=True)
            if record_rc and not truth_rc:
                print(record_out[-1500:], flush=True)


if __name__ == '__main__':
    main(sys.argv[1], int(sys.argv[2]), sys.argv[3])
