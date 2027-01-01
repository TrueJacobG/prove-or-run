from workload import *
import gocache
import subprocess,os,csv,time,tempfile,sys

def timed(cmd,p,cache):
    start=time.perf_counter()
    r=subprocess.run(cmd,cwd=p,capture_output=True,text=True,env={**gocache.env(cache.parent/'gocache'),'BLOOD_CACHE_DIR':str(cache.resolve())},timeout=300)
    dt=(time.perf_counter()-start)*1000
    if r.returncode:raise RuntimeError((cmd,r.stdout[:400],r.stderr[:400]))
    return round(dt,3),r.stdout.strip()

def main(modules,repeats,rounds,out):
    expected=answer(rounds,modules)
    print('oracle',expected,flush=True)
    with open(out,'x',newline='') as csvfile:
        w=csv.writer(csvfile)
        w.writerow(['lang','round','phase','ms','answer'])
        def record(phase,cmd,expect=None):
            ms,s=timed(cmd,p,cache)
            if expect!=None: assert s==str(expect),(lang,s[:100],expect)
            w.writerow([lang,k,phase,ms,s if expect!=None else ''])
            csvfile.flush()
            if expect==None:print(lang,k,phase,ms,flush=True)
        for k in range(repeats):
            for j in range(len(LANG)):
                lang=LANG[(j+k+2)%len(LANG)]
                with tempfile.TemporaryDirectory() as d:
                    cache=Path(d)/'cache'
                    p=Path(d)/'src'
                    generate(p,lang,modules,True)
                    if lang=='go':gocache.fresh(Path(d)/'gocache')
                    build={'ts':['tsc','-p','.'],'rs':['cargo','build','--release','--offline','--bin','run'],'blood':['blood','build','--offline','--release','-o','run'],'go':['go','build','-o','run','.']}[lang]
                    run={'ts':['node','out/main.js'],'rs':['./target/release/run'],'blood':['./run'],'go':['./run']}[lang]
                    record('clean',build)
                    record('warm',build)
                    record('sanity',run+['1'],answer(1,modules))
                    for _ in range(3):
                        record('startup',run+['0'],7)
                        record('runtime',run+[str(rounds)],expected)
                    (p/filename(lang,0)).write_text(source(lang,0,(1,501),False))
                    record('rebuild',build)
if __name__=='__main__':main(*map(int,sys.argv[1:4]),sys.argv[4])
