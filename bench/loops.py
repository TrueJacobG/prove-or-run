"""One independent workspace/cache per candidate. Rotate order between edits."""
from workload import *
import subprocess,os,tempfile,re,sys,time,csv

HERE=Path(__file__).resolve().parent
RUN=HERE/'runner.cjs'
TOOL=HERE.parent/'target/release/prove-or-run'

def invoke(lang,mode,n,p,cache):
    def call(args):
        return subprocess.run(args,cwd=p,env={**os.environ,'BLOOD_CACHE_DIR':str(cache.resolve())},text=True,capture_output=True,timeout=300)
    start=time.perf_counter()
    if mode!='native':
        r=call([TOOL,lang,mode,str(n),RUN])
    elif lang=='blood':
        r=call(['blood','test','--offline'])
    elif lang=='ts':
        r=call(['tsc','-p','.'])
        if r.returncode==0:r=call(['node',RUN])
    else:
        r=call(['cargo','test','--lib','--offline','--quiet'])
    return (time.perf_counter()-start)*1000,r.returncode,r.stdout+r.stderr

def inspect(lang,mode,case,n,rc,output):
    if mode!='native' and case in ('shared','local','bug','repeat_bug','signature','broken'):
        expected=11 if case=='shared' else 1
        assert f'planned={expected} files=10' in output,(mode,case,output[:300])
    if case in ('broken','signature','bug','repeat_bug'):
        err={'ts':['TS2322','TS2362','bad_9'],'rs':['E0308','E0369','test_9'],'blood':['type_mismatch','type_mismatch','assert failed']}[lang]
        if rc==0 or err[0 if case=='broken' else 1 if case=='signature' else 2] not in output:
            raise RuntimeError((lang,mode,case,rc,output[:500]))
        if case in ('broken','signature'):
            file='m0' if case=='broken' else 'm1'
            assert file+'.'+lang in output,(lang,case,output[:300])
        return 'type_error' if case in ('broken','signature') else 'test_failure',''
    if rc!=0:raise RuntimeError((lang,mode,case,rc,output[:500]))
    if lang=='blood':
        executed=int(re.search(r'executed=(\d+)', output)[1])
        assert f'passed={n*11}' in output,output[:300]
        return 'pass',executed
    if mode!='native' and case in ('noop','revert'):
        assert 'cache hit' in output
        return 'pass',0
    expected=n*11 if mode=='native' or case=='cold' else (11 if case=='shared' else 1)
    pattern=r'passed=(\d+)' if lang=='ts' else r'(\d+) passed;'
    assert int(re.search(pattern,output)[1])==expected,(case,output[-200:])
    return 'pass',expected

def experiment(n,reps,out):
    configs=[(l,m) for m in ['native','select','slice'] for l in LANG if m=='native' or l!='blood']
    seq=[('cold',None),('noop',None)]
    for i,kind in [(1,'local'),(0,'shared')]:
        seq.extend((kind,(i,501+j)) for j in range(reps))
        seq.append(('revert',None))
    seq.extend([('bug','bug'),('repeat_bug','bug'),('broken','broken'),('signature','signature'),('revert',None)])
    with tempfile.TemporaryDirectory() as d,open(out,'x',newline='') as f:
        root=Path(d)
        w=csv.writer(f)
        w.writerow(['step','edit','lang','mode','ms','status','executed'])
        for lang,mode in configs:generate(root/(lang+mode),lang,n)
        for step,(case,edit) in enumerate(seq):
            for j in range(len(configs)):
                lang,mode=configs[(j+step)%len(configs)]
                p=root/(lang+mode)
                if case not in ('cold','noop','repeat_bug'):
                    (p/f'm0.{lang}').write_text(source(lang,0,edit))
                ms,rc,output=invoke(lang,mode,n,p,root/'bloodcache')
                status,executed=inspect(lang,mode,case,n,rc,output)
                w.writerow([step,case,lang,mode,round(ms,3),status,executed])
                f.flush()
                if step==0:print(lang,mode,'cold',round(ms),flush=True)
            print(step,case,'verified',flush=True)
if __name__=='__main__':experiment(int(sys.argv[1]),int(sys.argv[2]),sys.argv[3])
