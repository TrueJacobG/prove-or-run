"""Edits the native tools reject. Shows what prove-or-run does with each. Usage: python3 probes.py"""
from workload import *
from loops import invoke
import tempfile


def replace(path, old, new):
    text = path.read_text()
    assert text.count(old) == 1, (path.name, old)
    path.write_text(text.replace(old, new))


def defining(p, lang, i):
    return next(f for f in p.glob(f'm*.{lang}') if f'function f{i}(' in f.read_text() or f'fn f{i}(' in f.read_text())


def hide_call(p, lang):
    """One test reaches f9 without a plain call the parser can read."""
    e = model(9, 7)
    if lang == 'rs':
        replace(p / 'm9.rs', f'let y=f9(7); assert_eq!(y, {e});', f'assert_eq!(f9(7), {e});')
    else:
        replace(p / 'm9.ts', f'f9(7) !== {e}', f'f9.call(null, 7) !== {e}')


def break_hidden_chain(p, lang):
    """Break f5 (under test_9) and reformat f14 (under test_18) in the same file."""
    f = defining(p, lang, 5)
    replace(f, f'* 31 + {constant(5)})', f'* 31 + {constant(5) + 1})')
    replace(f, f'* 31 + {constant(14)})', f'*31 + {constant(14)})')


def break_config(p, lang):
    if lang == 'rs':
        replace(p / 'Cargo.toml', 'edition="2021"', 'edition="1999"')
    else:
        replace(p / 'tsconfig.json', '"ES2022"', '"ES1999"')


PROBES = [
    ('test calls the code indirectly', hide_call, break_hidden_chain),
    ('compiler settings change', None, break_config),
]


def main():
    print('probe | language | mode | native | prove-or-run')
    with tempfile.TemporaryDirectory() as d:
        for number, (name, prepare, damage) in enumerate(PROBES):
            for lang in ('rs', 'ts'):
                for mode in ('select', 'slice'):
                    p = Path(d) / f'{number}{lang}{mode}'
                    generate(p, lang, 10)
                    if prepare:
                        prepare(p, lang)
                    _, rc, out = invoke(lang, mode, 10, p, Path(d) / 'cache')
                    assert rc == 0, out[:500]
                    damage(p, lang)
                    _, tool, _ = invoke(lang, mode, 10, p, Path(d) / 'cache')
                    _, native, _ = invoke(lang, 'native', 10, p, Path(d) / 'cache')
                    assert native != 0, (name, lang, 'native accepted the damage')
                    verdict = 'FALSE PASS' if tool == 0 else 'rejected'
                    print(name, lang, mode, 'rejected', verdict, sep=' | ', flush=True)


if __name__ == '__main__':
    main()
