"""Generate equal, bounded integer workloads. Only the harness uses language-specific IO."""
from pathlib import Path
import json

MOD = 1000003
LANG = ('ts', 'rs', 'blood', 'go')

def filename(lang,m):
    # Go needs one directory per package, and tests in _test.go files.
    if lang=='go':
        return f'm{m}/m{m}'+('_test' if m%10==9 else '')+'.go'
    return f'm{m}.{lang}'

def outputs(m):
    return range(100*m+9,100*m+100,9)

def dep(i):
    j=i%100
    return i-j if j%9==1 else i-1

def constant(i):
    return (17*i+13)%997 + 1

def model(i,x):
    if i%100:
        y=model(dep(i), x)
    else:
        y=x
    return (31*y+constant(i)+int(i%100 in (0,1) and x>500))%MOD

def answer(rounds, modules=100):
    x=7
    # Flatten the same paths for the independent oracle.
    ops=[]
    for m in range(modules):
        for i in outputs(m):
            ops.append([constant(m*100)]+[constant(k) for k in range(i-8,i+1)])
    for _ in range(rounds):
        for idx,cs in enumerate(ops):
            b=int(x>500)
            x=(31*x+cs[0]+b)%MOD
            for j in range(1,10):
                x=(31*x+cs[j]+(b if idx%11==0 and j==1 else 0))%MOD
    return x

def source(lang,m,edit=None,tests=True):
    rows=['namespace demo'] if lang=='blood' else []
    stage=m%10
    base=(m-stage)*100
    ends=[i for k in range(m-stage,m-stage+10) for i in outputs(k)]
    if lang=='go':
        rows=[f'package m{m}']
        if tests and stage==9:
            rows.append('import "testing"')
        if stage and (tests or stage<9):
            rows.append(f'import "demo/m{m-1}"')
    if stage and lang in ('ts','rs'):
        for k in ends:
            symbol=f'f{k-9+stage}'
            rows.append(f'import {{ {symbol} }} from "./m{m-1}";' if lang=='ts' else f'use crate::m{m-1}::{symbol};')
    ids=[k-8+stage for k in ends] if stage<9 else []
    if not stage:
        ids=list(range(base,base+1000,100))+ids
    for i in ids:
        x='x' if i%100==0 else f'f{dep(i)}(x)'
        k=constant(i)+(edit=='bug' and i==1)
        extra=''
        if i%100 in (0,1):
            t=edit[1] if isinstance(edit,tuple) and i==edit[0] else 500
            extra=f' + (x > {t} ? 1 : 0)' if lang=='ts' else f' + (if x > {t} {{ 1 }} else {{ 0 }})'
        expr=f'({x} * 31 + {k}{extra}) % {MOD}'
        sig=edit=='signature' and i==1
        if sig or (edit=='broken' and i==1):
            expr='true'
        if lang=='go':
            call='x' if i%100==0 else f'F{dep(i)}(x)'
            if stage and i%100:
                call=f'm{m-1}.F{dep(i)}(x)'
            before=''
            if i%100 in (0,1):
                before=f'var b uint64; if x > {t} {{ b = 1 }}; '
            body=f'return ({call} * 31 + {k}'+(' + b' if before else '')+f') % {MOD}'
            ty='bool' if sig else 'uint64'
            if sig or (edit=='broken' and i==1):
                body,before='return true',''
            rows.append(f'func F{i}(x uint64) {ty} {{ {before}{body} }}')
        elif lang=='ts':
            ty='boolean' if sig else 'number'
            rows.append(f'export function f{i}(x: number): {ty} {{ return {expr}; }}')
        else:
            ty='bool' if sig else 'u64'
            rows.append(f'pub fn f{i}(x: u64) -> {ty} {{ {expr} }}')
    if tests and stage==9:
        for i in ends:
            expected=model(i,7)
            rows.append({
              'go':f'func Test_{i}(t *testing.T) {{ if m{m-1}.F{i}(7) != {expected} {{ t.Fatal("bad_{i}") }} }}',
              'ts':f'export function test_{i}(): void {{ if (f{i}(7) !== {expected}) throw "bad_{i}"; }}',
              'rs':f'#[test] pub fn test_{i}() {{ let y=f{i}(7); assert_eq!(y, {expected}); }}',
              'blood':f'test "test_{i}" {{ assert f{i}(7) == {expected} }}'
            }[lang])
    return '\n'.join(rows)+'\n'

def driver(lang,modules):
    if lang=='go':
        lines=['package main','import (','"fmt"','"os"','"strconv"']
        lines+=[f'"demo/m{m}"' for m in range(8,modules,10)]
        lines+=[')','func main() {','rounds, _ := strconv.Atoi(os.Args[1])','x := uint64(7)','for i := 0; i < rounds; i++ {']
        lines+=[f'x = batch{m}(x)' for m in range(0,modules,10)]
        lines+=['}','fmt.Println(x)','}']
        for base in range(0,modules,10):
            lines.append(f'func batch{base}(x uint64) uint64 {{')
            lines+=[f'x = m{base+8}.F{i}(x)' for k in range(base,base+10) for i in outputs(k)]
            lines+=['return x','}']
        return '\n'.join(lines)+'\n'
    lines=[]
    batches=[]
    for base in range(0,modules,10):
        prefix={'rs':f'demo::m{base+8}::','ts':f'm{base+8}.','blood':''}[lang]
        batches.append({'ts':f'function batch{base}(x: number): number {{','rs':f'fn batch{base}(mut x: u64) -> u64 {{','blood':f'priv fn batch{base}(start: u64) -> u64 {{ let x = start'}[lang])
        for k in range(base,base+10):
            for i in outputs(k):
                batches.append(f'x = {prefix}f{i}(x)'+('' if lang=='blood' else ';'))
        batches.append('return x; }' if lang=='ts' else 'x }')
    if lang=='blood':
        lines=['namespace demo','pub fn main() needs { std.sys.Env, std.sys.Stdio } fails { std.sys.IoError } {',
               'let rounds = (std.sys.Env.arg(0) ?? "0").parse_u64() ?? 0',
               'let x: u64 = 7','for _ in 0..rounds {']
    if lang=='rs':
        lines=['fn main() {','let rounds:u64=std::env::args().nth(1).unwrap().parse().unwrap();',
               'let mut x:u64=7;', 'for _ in 0..rounds {']
    if lang=='ts':
        lines=[f'import * as m{m} from "./m{m}";' for m in range(8,modules,10)]
        lines+=['declare const process: { argv: string[] };','const rounds=Number(process.argv[2]);','let x=7;', 'for(let i=0;i<rounds;i++){']
    for m in range(0,modules,10):
        lines.append(f'x = batch{m}(x)'+('' if lang=='blood' else ';'))
    lines.append('}')
    lines+=dict(rs=['println!("{}",x);','}'],ts=['console.log(x);'],blood=['std.sys.Stdio.write_out("$x\\n")?','}'])[lang]
    return '\n'.join(lines+batches)+'\n'

def configure(p,lang,names,release=False):
    if lang=='rs':
        (p/'Cargo.toml').write_text('[package]\nname="demo"\nversion="0.1.0"\nedition="2021"\n[lib]\npath="lib.rs"\n[workspace]\n'+('[[bin]]\nname="run"\npath="main.rs"\n' if release else ''))
        (p/'lib.rs').write_text(''.join(f'pub mod {n};\n' for n in names))
    if lang=='ts':
        opts=dict(strict=True,types=[],target='ES2022',module='commonjs',skipLibCheck=True,outDir='out',incremental=True,noEmitOnError=True)
        (p/'tsconfig.json').write_text(json.dumps(dict(compilerOptions=opts,include=["*.ts"])))
    if lang=='go':
        (p/'go.mod').write_text('module demo\n\ngo 1.27\n')
    if lang=='blood':
        (p/'package.blood').write_text('Package { name: "demo", version: "0.1.0"'+(', entry: "demo.main"' if release else '')+' }\n')

def generate(p,lang,modules,release=False):
    p.mkdir(parents=True)
    assert modules%10==0
    units=[m for m in range(modules) if not release or m%10!=9]
    configure(p,lang,[f'm{m}' for m in units],release)
    for m in units:
        f=p/filename(lang,m)
        f.parent.mkdir(exist_ok=True)
        f.write_text(source(lang,m,tests=not release))
    if release:
        (p/f'main.{lang}').write_text(driver(lang,modules))
