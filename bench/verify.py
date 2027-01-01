"""Check the shape of the generated graph and its independent arithmetic oracle."""
import unittest
import re
from workload import *

class WorkloadChecks(unittest.TestCase):
    def test_sizes_and_edges(self):
        for lang in LANG:
            seen={}
            tests=0
            edges=0
            for m in range(1000):
                src=source(lang,m)
                for name in re.findall(r'(?:function|fn|func) [fF](\d+)\(',src):
                    i=int(name)
                    self.assertNotIn(i,seen)
                    seen[i]=m
                    if i%100:
                        self.assertIn(dep(i),seen)
                        self.assertIn(f'{"F" if lang=="go" else "f"}{dep(i)}(x)',src)
                        edges+=int(seen[dep(i)]!=m)
                cases=re.findall(r'[tT]est_(\d+)',src)
                tests+=len(cases)
                if lang=='go' and m%10:
                    self.assertIn(f'import "demo/m{m-1}"',src)
                for n in cases:
                    self.assertEqual(seen[int(n)],m-1)
                    self.assertIn(f'{"F" if lang=="go" else "f"}{n}(7)',src)
                if lang in ('ts','rs') and m%10:
                    self.assertEqual(len(re.findall('^(?:import|use) ',src,re.M)),110)
                    self.assertIn(f'm{m-1}',src)
            self.assertEqual(len(seen),100000)
            self.assertEqual(tests,11000)
            self.assertEqual(edges,88000)

    def test_oracle(self):
        for n in (10,20):
            x=7
            for rounds in range(4):
                self.assertEqual(x,answer(rounds,n))
                for m in range(n):
                    for i in outputs(m):
                        x=model(i,x)

    def test_changes(self):
        for lang in LANG:
            original=source(lang,0).splitlines()
            for edit in ['bug','broken','signature',(0,501),(1,501)]:
                other=source(lang,0,edit).splitlines()
                changed=[i for i,(before,after) in enumerate(zip(original,other)) if before!=after]
                self.assertEqual(changed,[int(lang in ('blood','go'))+(0 if edit==(0,501) else 10)])
                self.assertEqual(source(lang,1),source(lang,1,edit))
if __name__=='__main__':unittest.main()
