"""Verify every expected row and print medians. Usage: python3 summarize.py builds.csv loops.csv"""
import csv,statistics,sys
from collections import Counter

def read(path):
    with open(path) as f:return list(csv.DictReader(f))

def med(rows,**filters):
    return statistics.median(float(r['ms']) for r in rows if all(r[k]==v for k,v in filters.items()))

def main():
    builds,loops=map(read,sys.argv[1:3])
    reps=int(sys.argv[3]) if len(sys.argv)>3 else 7
    modules=int(sys.argv[4]) if len(sys.argv)>4 else 100
    rounds=int(sys.argv[5]) if len(sys.argv)>5 else 3
    for phase in ('runtime','sanity','startup'):
        assert len({r['answer'] for r in builds if r['phase']==phase})==1
    print('Release: language, clean, unchanged, rebuild, startup, runtime (ms)')
    for lang in ('blood','rs','ts'):
        run=[r for r in builds if r['lang']==lang]
        assert len(run)==rounds*10
        print(lang,*[round(med(run,phase=p),2) for p in ['clean','warm','rebuild','startup','runtime']])
    print('Loop: language mode cold noop local shared revert bug repeat_bug broken signature | total warm seconds')
    for lang,mode in [('blood','native')]+[(l,m) for l in ['go','rs','ts'] for m in ['native','select','slice']]:
        rows=[r for r in loops if r['lang']==lang and r['mode']==mode]
        assert Counter(r['edit'] for r in rows)==dict(cold=1,noop=1,local=reps,shared=reps,revert=3,bug=1,repeat_bug=1,broken=1,signature=1)
        for r in rows:
            case=r['edit']
            expected={'bug':'test_failure','repeat_bug':'test_failure','signature':'type_error','broken':'type_error'}.get(case,'pass')
            assert r['status']==expected
            if expected=='pass':
                count=modules*11 if mode=='native' and lang not in ('blood','go') or case=='cold' else {'local':1,'shared':11}.get(case,0)
                if int(r['executed'])!=count:
                    print('observed count',case,lang,mode,r['executed'],'predicted',count)
        print(lang,mode,*[round(med(rows,edit=e),1) for e in 'cold noop local shared revert bug repeat_bug broken signature'.split()],round(sum(float(r['ms']) for r in rows if r['edit']!='cold')/1000,3))
    assert len(loops)==10*(9+2*reps)
if __name__=='__main__':main()
