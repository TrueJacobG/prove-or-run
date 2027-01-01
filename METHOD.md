# Method and limits

## The program

Generated code, 100 modules (10k functions) or 1,000 modules (100k), in Blood, Rust and TypeScript. Every ten files form a group: 100 chains of ten functions that cross all ten files through imports. Tests sit in the last file of each group. All three programs must print the checksum computed by a Python model of the same arithmetic.

## Timing

- Builds: three clean builds per language, then an unchanged build and a rebuild after a one-line edit. The program runs with zero rounds (startup) and 2,000 rounds.
- Loops: wall time from a file write to the verdict. One workspace and cache per workflow, order rotated between edits. Seven local and seven shared edits, reported as medians. Unchanged, revert and failure steps are single or few samples.
- `data/crossfile/environment.txt` records tool versions and the machine load before each stage. It was a desktop in use, not an idle machine. Spotlight indexing (`fseventsd`, `mds`) was busy around the 100k loops.

## The three approaches

- vanilla: `blood test`, `cargo test --lib`, or `tsc` then a Node test runner.
- select: find affected tests from the call graph, run only those in the existing project.
- slice: copy the affected functions and their dependencies into a temporary project, check and test that.

## What the numbers do not show

- A change can only reach one group of ten files, and at most eleven tests, at both sizes. That is why select and slice stay almost flat. A project where everything imports everything would not.
- The whole Rust program is one crate. Splitting a real project into crates changes Rust's rebuild times.
- All Blood files share one namespace. We have not checked whether that slows Blood down.
- The tool compares against the first passing state only. After two files have changed it runs everything on every later change.
- It expects one definition per line, fixed files, unique function names and exactly 1,110 definitions per group. It is a fixture-only experiment.
- See the false passes in [RESULTS.md](RESULTS.md).
