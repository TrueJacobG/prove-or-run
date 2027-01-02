# prove-or-run

Skip only what you can prove, run everything else.

[Blood](https://github.com/anomalyco/blood) is a new language built to give AI agents fast feedback. Do we need a new language for that, or can a tool around Rust and TypeScript do the same? This is a small experiment, not a usable tool: it only understands the code that `bench/workload.py` generates.

- [Results](RESULTS.md)
- [Go results](RESULTS-go.md): a second run with Go, a Go version of the tool, and a replay of real commits
- [Method and limits](METHOD.md)
- Blog series: [Why AI agents keep waiting](https://jakub.gradzewi.cz/blog/why-agents-wait), [How Blood links functions](https://jakub.gradzewi.cz/blog/how-blood-links-functions), [Do agents need a new language?](https://jakub.gradzewi.cz/blog/blood-tooling) (about this experiment, out 5 January 2027)

## Run

Needs Rust, Go, Node, TypeScript 7, Python 3, `sqlite3` and [Blood](https://github.com/anomalyco/blood) on `PATH`.

```sh
npm ci --prefix tools --ignore-scripts
cargo test --locked
cargo build --locked --release
mkdir -p data/mine
sh bench/run.sh data/mine
python3 bench/compare.py data/mine
```
