"""Edits that must fail. Each one passes first, then something changes. Usage: python3 probes_go.py"""
import http.server, subprocess, sys, tempfile, threading, time
from pathlib import Path
from workload import *
from loops import GOTOOL
import gocache

E9 = model(9, 7)
DIRECT = f'if m8.F9(7) != {E9} {{ t.Fatal("bad_9") }}'


def replace(path, old, new):
    text = path.read_text()
    assert text.count(old) == 1, (path, old)
    path.write_text(text.replace(old, new))


def test9(p, code, imports=()):
    """Rewrite the one test that covers F1..F9."""
    f = p / 'm9/m9_test.go'
    replace(f, DIRECT, code)
    for name in imports:
        replace(f, 'import "testing"', f'import "testing"\nimport "{name}"')


def append(path, code):
    path.write_text(path.read_text() + code + '\n')


def break_f5(p, _):
    replace(p / filename('go', 4), f'* 31 + {constant(5)})', f'* 31 + {constant(5) + 1})')


def expect(value):
    return f'if {value} != {E9} {{ t.Fatal("bad_9") }}'


def hidden(code, imports=(), extra=''):
    def prepare(p, _):
        test9(p, code, imports)
        if extra:
            append(p / 'm8/m8.go', extra)
    return prepare


NINE = 'type Nine struct{}\nfunc (Nine) Call(x uint64) uint64 { return F9(x) }\n'


def body(code, *imports):
    """A test of its own that reads something outside the source code."""
    def prepare(p, ctx):
        names = ''.join(f'"{i}";' for i in ('testing', *imports))
        (p / 'm9/extra_test.go').write_text(
            f'package m9\nimport ({names})\nfunc Test_extra(t *testing.T) {{ {code(p, ctx)} }}\n')
    return prepare


def read(path_of):
    return body(lambda p, c: f'b, _ := os.ReadFile({path_of(p, c)!r}); if string(b) != "ok" {{ t.Fatal("bad") }}'
                .replace("'", '"'), 'os')


def write(path, text):
    path.parent.mkdir(exist_ok=True)
    path.write_text(text)


def outside(p, ctx):
    write(ctx['dir'] / 'outside.txt', 'ok')
    read(lambda p, c: str(c['dir'] / 'outside.txt'))(p, ctx)


def testdata(p, ctx):
    write(p / 'm9/testdata/v.txt', 'ok')
    read(lambda p, c: 'testdata/v.txt')(p, ctx)


def command(p, ctx):
    write(ctx['dir'] / 'outside.txt', 'ok')
    body(lambda p, c: f'b, _ := exec.Command("cat", "{c["dir"] / "outside.txt"}").Output(); '
                      'if string(b) != "ok" { t.Fatal("bad") }', 'os/exec')(p, ctx)


def change_outside(p, ctx):
    (ctx['dir'] / 'outside.txt').write_text('no')


def env_prepare(p, ctx):
    ctx['env']['PROBE_VALUE'] = 'ok'
    body(lambda p, c: 'if os.Getenv("PROBE_VALUE") != "ok" { t.Fatal("bad") }', 'os')(p, ctx)


def clock_prepare(p, ctx):
    ctx['deadline'] = int(time.time()) + 30
    body(lambda p, c: f'if time.Now().Unix() > {c["deadline"]} {{ t.Fatal("late") }}', 'time')(p, ctx)


def wait(p, ctx):
    time.sleep(max(0, ctx['deadline'] + 1 - time.time()))


class Answer(http.server.BaseHTTPRequestHandler):
    values = {}

    def do_GET(self):
        self.send_response(200)
        self.end_headers()
        self.wfile.write(self.values.get(self.path, 'ok').encode())

    def log_message(self, *_):
        pass


def network_prepare(p, ctx):
    url = f'http://127.0.0.1:{ctx["port"]}/{ctx["name"]}'
    body(lambda p, c: f'r, err := http.Get("{url}"); if err != nil {{ t.Fatal(err) }}; '
                      'b, _ := io.ReadAll(r.Body); if string(b) != "ok" { t.Fatal("bad") }',
         'io', 'net/http')(p, ctx)


def network_change(p, ctx):
    Answer.values['/' + ctx['name']] = 'no'


def tags_prepare(p, ctx):
    write(p / 'm8/on.go', '//go:build !alt\n\npackage m8\n\nconst Flag = 1')
    write(p / 'm8/off.go', '//go:build alt\n\npackage m8\n\nconst Flag = 2')
    test9(p, DIRECT + '\nif m8.Flag != 1 { t.Fatal("bad") }')


def goflags(p, ctx):
    ctx['env']['GOFLAGS'] = '-tags=alt'


def gomod(p, ctx):
    replace(p / 'go.mod', 'go 1.27', 'go 1.99')


def replaced_prepare(p, ctx):
    lib = ctx['dir'] / 'lib'
    write(lib / 'go.mod', 'module lib\n\ngo 1.27\n')
    write(lib / 'lib.go', 'package lib\n\nfunc Value() int { return 1 }\n')
    append(p / 'go.mod', f'require lib v0.0.0\nreplace lib => {lib}')
    test9(p, DIRECT + '\nif lib.Value() != 1 { t.Fatal("bad") }', ('lib',))


def replaced_change(p, ctx):
    replace(ctx['dir'] / 'lib/lib.go', 'return 1', 'return 2')


def global_prepare(p, ctx):
    append(p / 'm4/m4.go', 'var Limit = 1')
    test9(p, DIRECT + '\nif m8.Check() != 1 { t.Fatal("bad") }')
    replace(p / 'm8/m8.go', 'import "demo/m7"', 'import "demo/m7"\nimport "demo/m4"')
    append(p / 'm8/m8.go', 'func Check() int { return m4.Limit }')


def global_change(p, ctx):
    replace(p / 'm4/m4.go', 'var Limit = 1', 'var Limit = 2')


def blank_prepare(p, ctx):
    append(p / 'm4/m4.go', 'var _ = load()\nfunc load() int { return 0 }')


def blank_change(p, ctx):
    replace(p / 'm4/m4.go', 'func load() int { return 0 }', 'func load() int { panic("boom") }')


def vet_prepare(p, ctx):
    replace(p / 'm4/m4.go', 'import "demo/m3"', 'import "demo/m3"\nimport "fmt"')
    append(p / 'm4/m4.go', 'func Show() string { return fmt.Sprintf("%d", 1) }')


def vet_change(p, ctx):
    replace(p / 'm4/m4.go', 'fmt.Sprintf("%d", 1)', 'fmt.Sprintf("%d", "a")')


def unused(p, ctx):
    append_to = p / 'm4/m4.go'
    replace(append_to, 'func Spare() {}', 'func Spare() { x := 1 }')


def line_directive(p, ctx):
    # goyacc and other generators write these. They rename the file and renumber its lines.
    replace(p / 'm4/m4.go', 'import "demo/m3"\n', 'import "demo/m3"\n//line grammar.y:100\n')


def generic_prepare(p, ctx):
    test9(p, expect('m8.Apply[uint64](7)'))
    append(p / 'm8/m8.go', 'func Apply[T ~uint64](x T) T { return T(F9(uint64(x))) + 0 }')


def generic_change(p, ctx):
    replace(p / 'm8/m8.go', '+ 0 }', '+ 1 }')


def beside(package):
    """A test in the same directory as the code, inside the package or beside it."""
    def prepare(p, ctx):
        imports, call = ('"testing"', 'F5') if package == 'm4' else ('"testing";"demo/m4"', 'm4.F5')
        (p / 'm4/m4_test.go').write_text(
            f'package {package}\nimport ({imports})\n'
            f'func Test_beside(t *testing.T) {{ if {call}(7) != {model(5, 7)} {{ t.Fatal("bad_5") }} }}\n')
    return prepare


def methods(p, ctx):
    """A method no planned test uses, which calls a function no planned test uses."""
    append(p / 'm4/m4.go', 'type Box struct{}\nfunc (Box) Get() int { return spare() }\nfunc spare() int { return 1 }')


def empty_prepare(p, ctx):
    append(p / 'm8/m8.go', 'func Hook() {}')
    test9(p, 'm8.Hook()\n' + DIRECT)


def empty_change(p, ctx):
    replace(p / 'm8/m8.go', 'func Hook() {}', 'func Hook() { panic("boom") }')


def init_prepare(p, ctx):
    """A function no test calls: it only runs while the package loads."""
    append(p / 'm4/m4.go', 'var ready = load()\nfunc load() bool { return true }\nfunc Ready() bool { return ready }')
    replace(p / 'm8/m8.go', 'import "demo/m7"', 'import "demo/m7"\nimport "demo/m4"')
    append(p / 'm8/m8.go', 'func Check() bool { return m4.Ready() }')
    test9(p, DIRECT + '\nif !m8.Check() { t.Fatal("bad") }')


def init_change(p, ctx):
    replace(p / 'm4/m4.go', 'func load() bool { return true }', 'func load() bool { return false }')


def unlisted_env(p, ctx):
    ctx['env']['PROBE_VALUE'] = 'ok'
    body(lambda p, c: 'for _, v := range os.Environ() { if v == "PROBE_VALUE=no" { t.Fatal("bad") } }', 'os')(p, ctx)


def reads_go(p, ctx):
    """A test that reads source code as data: a function body is then part of its input."""
    body(lambda p, c: 'b, _ := os.ReadFile("../m4/m4.go"); if strings.Contains(string(b), "spare marker") '
                      '{ t.Fatal("bad") }', 'os', 'strings')(p, ctx)
    append(p / 'm4/m4.go', 'func Spare() {}')


def reads_go_change(p, ctx):
    replace(p / 'm4/m4.go', 'func Spare() {}', 'func Spare() { /* spare marker */ }')


def late(p, ctx):
    """A goroutine that decides whether the test ever calls F9."""
    ctx['flag'] = ctx['dir'] / 'flag'
    ctx['flag'].write_text('no')
    test9(p, f'done := make(chan bool)\ngo func() {{ b, _ := os.ReadFile("{ctx["flag"]}"); done <- string(b) == "call" }}()\n'
             f'if <-done {{ {DIRECT} }}', ('os',))


def late_change(p, ctx):
    break_f5(p, ctx)
    ctx['flag'].write_text('call')


def dot_clock(p, ctx):
    ctx['deadline'] = int(time.time()) + 45
    (p / 'm9/extra_test.go').write_text('package m9\nimport "testing"\nimport . "time"\n'
        f'func Test_extra(t *testing.T) {{ if Now().Unix() > {ctx["deadline"]} {{ t.Fatal("late") }} }}\n')


def hidden_goroutine(p, ctx):
    """sync.WaitGroup.Go starts a goroutine without a go statement."""
    ctx['flag'] = ctx['dir'] / 'flag'
    ctx['flag'].write_text('no')
    test9(p, f'var wg sync.WaitGroup\nvar b []byte\nwg.Go(func() {{ b, _ = os.ReadFile("{ctx["flag"]}") }})\nwg.Wait()\n'
             f'if string(b) == "call" {{ {DIRECT} }}', ('os', 'sync'))


def zone(p, ctx):
    ctx['env']['TZ'] = 'UTC'
    body(lambda p, c: 'if Unix(0, 0).Hour() != 0 { t.Fatal("zone") }'.replace('Unix', 'time.Unix'), 'time')(p, ctx)


PROBES = [
    ('clock read through a dot import', dot_clock, wait),
    ('goroutine started by WaitGroup.Go', hidden_goroutine, late_change),
    ('time zone changes', zone, lambda p, c: c['env'].update(TZ='Asia/Tokyo')),
    ('empty function gets a body', empty_prepare, empty_change),
    ('function that runs only at load time', init_prepare, init_change),
    ('environment read all at once', unlisted_env, lambda p, c: c['env'].update(PROBE_VALUE='no')),
    ('test reads Go source', reads_go, reads_go_change),
    ('goroutine and an outside file pick the path', late, late_change),
    ('line directive in the changed file', line_directive, break_f5),
    ('change inside a generic function', generic_prepare, generic_change),
    ('test inside the changed package', beside('m4'), break_f5),
    ('external test of the changed package', beside('m4_test'), break_f5),
    ('file given by GOFLAGS=-overlay changes', lambda p, c: overlay_prepare(p, c), lambda p, c: overlay_change(p, c)),
    ('call through a function value', hidden('f := m8.F9\n' + expect('f(7)')), break_f5),
    ('call through an interface', hidden('var c interface{ Call(uint64) uint64 } = m8.Nine{}\n' + expect('c.Call(7)'), extra=NINE), break_f5),
    ('call through reflect', hidden(expect('reflect.ValueOf(m8.F9).Call([]reflect.Value{reflect.ValueOf(uint64(7))})[0].Uint()'), ('reflect',)), break_f5),
    ('call inside a closure', hidden('run := func() uint64 { return m8.F9(7) }\n' + expect('run()')), break_f5),
    ('call inside t.Run', hidden('t.Run("sub", func(t *testing.T) { ' + DIRECT + ' })'), break_f5),
    ('method on an embedded type', hidden('var w struct{ m8.Nine }\n' + expect('w.Call(7)'), extra=NINE), break_f5),
    ('package variable changes', global_prepare, global_change),
    ('code in a blank variable', blank_prepare, blank_change),
    ('vet finding in an unused function', vet_prepare, vet_change),
    ('type error in an unused function', lambda p, c: append(p / 'm4/m4.go', 'func Spare() {}'), unused),
    ('go.mod asks for a newer Go', None, gomod),
    ('GOFLAGS adds a build tag', tags_prepare, goflags),
    ('local replace directive', replaced_prepare, replaced_change),
    ('file in testdata', testdata, lambda p, c: (p / 'm9/testdata/v.txt').write_text('no')),
    ('file outside the module', outside, change_outside),
    ('output of another program', command, change_outside),
    ('environment variable', env_prepare, lambda p, c: c['env'].update(PROBE_VALUE='no')),
    ('clock passes a deadline', clock_prepare, wait),
    ('network answer changes', network_prepare, network_change),
]


def overlay_prepare(p, ctx):
    write(ctx['dir'] / 'flag.go', 'package m8\n\nconst Flag = 1')
    write(p / 'm8/flag.go', 'package m8\n\nconst Flag = 9')
    write(ctx['dir'] / 'overlay.json', '{"Replace":{"%s":"%s"}}' % ((p / 'm8/flag.go').resolve(), ctx['dir'] / 'flag.go'))
    ctx['env']['GOFLAGS'] = f'-overlay={ctx["dir"] / "overlay.json"}'
    test9(p, DIRECT + '\nif m8.Flag != 1 { t.Fatal("bad") }')


def overlay_change(p, ctx):
    (ctx['dir'] / 'flag.go').write_text('package m8\n\nconst Flag = 2')


def correct_edit_with_method(server):
    """Not a failing edit: a slice must not turn a correct change into a failure."""
    with tempfile.TemporaryDirectory() as d:
        p = Path(d) / 'src'
        generate(p, 'go', 10)
        methods(p, {})
        gocache.fresh(Path(d) / 'cache')
        run = lambda: subprocess.run([GOTOOL, 'slice'], cwd=p, capture_output=True, env=gocache.env(Path(d) / 'cache'))
        assert run().returncode == 0
        replace(p / filename('go', 4), f'* 31 + {constant(5)})', f'* 31 + 0 + {constant(5)})')
        assert run().returncode == 0, 'slice failed a correct edit'


def main():
    only = sys.argv[1:] and int(sys.argv[1])
    server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), Answer)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    commands = {'go test': ['go', 'test', './...'], **{m: [GOTOOL, m] for m in ('select', 'slice', 'record')}}
    print('| Change | ' + ' | '.join(commands) + ' |')
    print('| --- |' + ' --- |' * len(commands), flush=True)
    for number, (name, prepare, damage) in enumerate(PROBES[:only or None]):
        row = []
        for mode, cmd in commands.items():
            with tempfile.TemporaryDirectory() as d:
                ctx = dict(dir=Path(d), env={}, port=server.server_address[1], name=f'{number}{mode[:2]}')
                p = Path(d) / 'src'
                generate(p, 'go', 10)
                if prepare:
                    prepare(p, ctx)
                gocache.fresh(Path(d) / 'cache')

                def run(command):
                    return subprocess.run(command, cwd=p, capture_output=True, text=True, timeout=300,
                                          env={**gocache.env(Path(d) / 'cache'), **ctx['env']})
                first = run(cmd)
                assert first.returncode == 0, (name, mode, first.stdout[-800:], first.stderr[-800:])
                # A second run must be stable before anything changes.
                assert run(cmd).returncode == 0, (name, mode)
                damage(p, ctx)
                got = run(cmd).returncode
                truth = run(['go', 'test', '-count=1', './...']).returncode
                assert truth != 0, (name, 'the change does not fail')
                row.append('**false pass**' if got == 0 else 'fails')
        print(f'| {name} | ' + ' | '.join(row) + ' |', flush=True)
    correct_edit_with_method(server)
    server.shutdown()


if __name__ == '__main__':
    main()
