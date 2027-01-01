// The same Node runner for both the full and filtered test suite.
const fs = require("node:fs");
const path = require("node:path");
const selected = new Set(process.argv.slice(2));
let count = 0;
const dir = path.resolve("out");
for (const file of fs.readdirSync(dir).filter(f => /^m\d+\.js$/.test(f))) {
  if (selected.size && ![...selected].some(n => n.startsWith(file.slice(0,-3)+"::"))) continue;
  for (const [name,fn] of Object.entries(require(path.join(dir,file)))) {
    if (!name.startsWith("test_")) continue;
    if (selected.size && !selected.has(file.slice(0,-3)+"::"+name)) continue;
    fn();
    count++;
  }
}
if (!count || (selected.size && count !== selected.size)) throw Error("missing test");
console.log("passed="+count);
