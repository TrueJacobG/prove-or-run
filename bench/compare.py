"""Generate the comparison from raw CSV files. No third-party dependencies."""
from pathlib import Path
from summarize import read, med
import sys
import statistics

def table(header, rows):
    print('| '+' | '.join(header)+' |')
    print('| ' + ' | '.join(['---']+['---:']*(len(header)-1)) + ' |')
    for row in rows:
        print('| '+' | '.join(row)+' |')
    print()

def comparison(folder):
    build=[read(folder/f'builds{n}k.csv') for n in (10,100)]
    loop=[read(folder/f'loops{n}k.csv') for n in (10,100)]
    print('# Cross-file benchmark\n')
    print('The two projects contain 10,000 and 100,000 application functions. Their test suites contain 1,100 and 11,000 tests. The measurements below are wall times on one Apple M2 Pro.\n')
    languages=dict(blood='Blood',rs='Rust',ts='TypeScript')
    if any(r['lang']=='go' for r in build[0]):languages['go']='Go'
    for phase,label in [('runtime','Run including startup'),('startup','Startup and module loading'),('clean','Clean application build'),('rebuild','Application rebuild after one edit'),('warm','Unchanged application build')]:
        print('## '+label+'\n')
        rows=[]
        for lang,title in languages.items():
            a,b=[med(data,lang=lang,phase=phase) for data in build]
            rows.append([title,f'{a:,.1f}',f'{b:,.1f}',f'{b/a:.2f}×'])
        table(['Language','10k ms','100k ms','Growth'],rows)
    configs=[(l,m,title+suffix) for l,title in languages.items() for m,suffix in [('native',''),('select',' + selection'),('slice',' + isolation')] if l!='blood' or m=='native']
    def selection(data,lang,mode):
        return [r for r in data if r['lang']==lang and r['mode']==mode]
    for edit,title in [('local','One affected test'),('shared','Eleven affected tests'),('cold','First test run'),('noop','No changes'),('revert','Return to the original code')]:
        print('## '+title+'\n')
        rows=[]
        for lang,mode,name in configs:
            a,b=[med(selection(data,lang,mode),edit=edit) for data in loop]
            rows.append([name,f'{a:,.1f}',f'{b:,.1f}',f'{b/a:.2f}×'])
        table(['Workflow','10k ms','100k ms','Growth'],rows)
    print('## 22 warm steps\n')
    rows=[]
    for lang,mode,name in configs:
        a,b=[sum(float(r['ms']) for r in selection(data,lang,mode) if r['edit']!='cold')/1000 for data in loop]
        rows.append([name,f'{a:.2f}',f'{b:.2f}',f'{b/a:.2f}×'])
    table(['Workflow','10k seconds','100k seconds','Growth'],rows)
    print('The warm sequence excludes the first run. It includes seven changes of each kind, an unchanged run, three reverts, a failing assertion twice, an invalid body and a breaking signature. See [method and limits](METHOD.md).')
if __name__=='__main__':comparison(Path(sys.argv[1]) if len(sys.argv)>1 else Path('data'))
