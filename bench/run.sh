#!/bin/sh
# Every timed run, one after another. Usage: sh bench/run.sh data/crossfile
set -eu
out=$(cd "$1" && pwd)
cd "$(dirname "$0")"
cargo build --locked --release --quiet --manifest-path ../Cargo.toml
(cd ../gotool && go build -o prove-or-run-go .)
export SG="${SG:-$PWD/../tools/node_modules/@ast-grep/cli-darwin-arm64/ast-grep}"
note() {
  printf '\n## %s %s\n' "$1" "$(date '+%Y-%m-%d %H:%M:%S')"; uptime | sed 's/.*load/load/'
}
{
  note start
  sysctl -n machdep.cpu.brand_string
  go version; rustc --version; tsc --version; node --version; blood --version; "$SG" --version; sqlite3 --version; python3 --version
} > "$out/environment.txt"
note builds10k >> "$out/environment.txt"; python3 builds.py 100 3 2000 "$out/builds10k.csv"
note builds100k >> "$out/environment.txt"; python3 builds.py 1000 3 2000 "$out/builds100k.csv"
note loops10k >> "$out/environment.txt"; python3 loops.py 100 7 "$out/loops10k.csv"
note loops100k >> "$out/environment.txt"; python3 loops.py 1000 7 "$out/loops100k.csv"
note end >> "$out/environment.txt"
echo ALL DONE
