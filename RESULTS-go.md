# Go results

**Status: paused (January 2027), with no improvement for Go on real code.**

Go was added to the same experiment: the same generated program (10,000 and 100,000 functions), the same model checksum and the same edits. All four languages were timed again in one run. The [first results](RESULTS.md) are unchanged.

## Short answer

**On the generated program, plain `go test` is already faster than Blood at 100,000 functions**, with no tool at all. On real Go code, my tool can prove almost nothing, so it runs almost everything.

A second mode records what each test package really runs, and was replayed over 100 real commits. It never gave a wrong verdict, and **it does not beat plain `go test`**. For Go, the built-in package cache is already hard to improve on. See [record mode](#record-mode-watch-what-the-tests-do).

Time from saving a one-line edit to the test result:

| Workflow | 10k functions | 100k functions |
| --- | ---: | ---: |
| `blood test` | 382 ms | 4,457 ms |
| `go test ./...` | 559 ms | 1,561 ms |
| Go + selection | 674 ms | 1,114 ms |
| Rust + isolation | 491 ms | 623 ms |
| TypeScript + isolation | 214 ms | 439 ms |

- Go caches test results per package, and here every file is its own package. An edit reruns one group of ten packages. This layout suits Go. Blood and Rust get the whole program as one unit.
- The tool makes Go slower at 10k, because loading and analysing the code costs more than it saves. It helps at 100k.
- Slicing does not help Go. The temporary copy is compiled again and the checks `go test` runs are added on top, while Go's own cache already skips unchanged packages.

## How the tool decides

It is written in Go with `golang.org/x/tools` (`packages` and `ssa`), in [gotool](gotool).

- A test is **provable** when everything it can reach is a direct call into the same module, or into a short list of pure standard library packages (`math`, `strings`, `strconv`, `unicode`).
- A provable test is skipped when it cannot reach a changed function.
- Any other test always runs, even when no file changed.
- The whole suite runs when anything changed outside function bodies, or when the module has package-level variables, `init`, `TestMain`, examples, cgo, assembly, `unsafe`, a local `replace` or unusual `GOFLAGS`.

## Edits that should fail

`python3 bench/probes_go.py`. Each project passes first, then one thing changes. `go test -count=1` confirms that every change really fails. `record` is the second mode, described below.

| Change | go test | select | slice | record |
| --- | --- | --- | --- | --- |
| clock read through a dot import | **false pass** | fails | fails | fails |
| goroutine started by WaitGroup.Go | fails | fails | fails | fails |
| time zone changes | **false pass** | fails | fails | fails |
| empty function gets a body | fails | fails | fails | fails |
| function that runs only at load time | fails | fails | fails | fails |
| environment read all at once | **false pass** | fails | fails | fails |
| test reads Go source | fails | fails | fails | fails |
| goroutine and an outside file pick the path | fails | fails | fails | fails |
| line directive in the changed file | fails | fails | fails | fails |
| change inside a generic function | fails | fails | fails | fails |
| test inside the changed package | fails | fails | fails | fails |
| external test of the changed package | fails | fails | fails | fails |
| file given by GOFLAGS=-overlay changes | fails | fails | fails | fails |
| call through a function value | fails | fails | fails | fails |
| call through an interface | fails | fails | fails | fails |
| call through reflect | fails | fails | fails | fails |
| call inside a closure | fails | fails | fails | fails |
| call inside t.Run | fails | fails | fails | fails |
| method on an embedded type | fails | fails | fails | fails |
| package variable changes | fails | fails | fails | fails |
| code in a blank variable | fails | fails | fails | fails |
| vet finding in an unused function | fails | fails | fails | fails |
| type error in an unused function | fails | fails | fails | fails |
| go.mod asks for a newer Go | fails | fails | fails | fails |
| GOFLAGS adds a build tag | fails | fails | fails | fails |
| local replace directive | fails | fails | fails | fails |
| file in testdata | fails | fails | fails | fails |
| file outside the module | **false pass** | fails | fails | fails |
| output of another program | **false pass** | fails | fails | fails |
| environment variable | fails | fails | fails | fails |
| clock passes a deadline | **false pass** | fails | fails | fails |
| network answer changes | **false pass** | fails | fails | fails |

Plain `go test` reports a cached pass when the only change is a file outside the module, the output of another program, the clock, the time zone, the network, or the environment read with `os.Environ`. The tool runs those tests every time.

## False passes in my tool

Found by a probe, then fixed:

- **`//line` directives** (`select`, `slice`). Code generators such as goyacc write them. They renumber the lines of a file, so the tool did not connect a changed function with its test.
- **A dot import of `time`** (`record`). `Now()` did not look like a use of the clock.
- **The `TZ` variable** (`record`). The `time` package reads it without writing it to Go's test log.

Found by reading the code and closed before a probe could hit them: `GOFLAGS=-overlay` and `var _ = f()`.

One more bug gave a false failure: `slice` removed a function that a method still called. It no longer cuts files that have methods.

The Rust and TypeScript probes give the same false passes as before.

## Real Go code

`prove-or-run-go report` only analyses, it runs nothing. I ran it on three libraries and one private project.

| Code | Lines | Test functions | Provable | Why the whole module can never be narrowed |
| --- | ---: | ---: | ---: | --- |
| google/go-cmp v0.6.0 | 12,591 | 10 | 0 | package-level variable |
| golang.org/x/mod v0.44.0 | 18,897 | 116 | 3 | code in a package-level variable |
| golang.org/x/sync v0.25.0 | 2,414 | 29 | 0 | example functions |
| a private project | 946 | 1 | 0 | imports `unsafe` |

3 of 156 tests are provable, and all four projects would run everything anyway.

## Record mode: watch what the tests do

Reading the code proved almost nothing on real projects, so the second mode watches instead. It runs each test package once with Go's coverage tool and notes which functions ran. Later it skips the package while every edit is inside a function that did not run.

The unit is a whole test package, run as `go test` runs it. So package variables, closures, interfaces and `t.Run` need no analysis.

A package runs every time when a second run could give another result: it uses the clock, randomness, goroutines, `t.Parallel`, the network or another program, reads a file outside the module, or uses a library nobody checked. Go's own test log shows which files and environment variables a test read. On macOS the tests run with outside network access blocked. A package that fails that way runs again with the network, and is then never skipped.

### Replay of real commits

`python3 bench/replay.py` goes through a library's history. Plain `go test` and record mode each keep their own build cache, and `go test -count=1` then says what the right verdict was. The first commit only warms the caches.

| | golang.org/x/mod | google/go-cmp |
| --- | ---: | ---: |
| Commits compared | 60 | 40 |
| Wrong verdicts, record mode | 0 | 0 |
| Tests run by `go test` | 2,470 | 171 |
| Tests run by record mode | 5,821 | 415 |
| Commits where record ran fewer tests | 0 | 0 |
| Total time, `go test` | 641 s | 34 s |
| Total time, record mode | 839 s | 65 s |
| Median time per commit, `go test` | 7.9 s | 1.0 s |
| Median time per commit, record mode | 10.7 s | 1.8 s |

**Record mode does not beat plain `go test`.** It ran more tests on almost every commit and took longer in total.

- Go's cache already skips a lot, and it reuses results that use randomness or goroutines. Record mode refuses to, and in these libraries that is a large share of the packages: `math/rand`, `t.Parallel`, `go` statements, key generation.
- It runs everything when `go.mod`, test data or any other non-Go file changes, even a CI config. Go reruns only what read them.
- Only 7 of the 60 x/mod commits pass today. At the one older commit I checked, tests that fetch from live servers no longer pass. On those 7, `go test` ran 96 tests and record mode 673.

### Is it the idea or the rules?

I replayed the same commits with the repeatability rules switched off. This is unsafe and only a measurement: it was a one-line change in a throwaway build.

| Commits that change only Go files, rules off | golang.org/x/mod | google/go-cmp |
| --- | ---: | ---: |
| Commits | 30 | 18 |
| Tests run by `go test` | 1,270 | 85 |
| Tests run by record mode | 1,504 | 111 |
| Record ran fewer / the same / more | 0 / 24 / 6 | 2 / 9 / 7 |

Even then it mostly runs what Go runs. A changed function is usually run by the tests of its own package, and Go already skips the packages that do not depend on it. Function-level records only add something when a package depends on a file but never calls the changed function, which happened rarely here.

Part of the "more" comes from my rules: a changed test file also reruns packages that import that directory, which Go does not need to do. So this is not a strict upper limit.

Finer records, per test instead of per package, are the obvious next step. They bring back the problem that one test can depend on what another left behind.

## What got in the way

| Go feature | Why it blocks a proof |
| --- | --- |
| Package-level variables, such as `var ErrNotFound = errors.New(...)` | One test can change what another sees, so no test can run alone |
| `t.Run` and table tests | They pass functions as values |
| Interfaces | The called method is only known when the program runs |
| `t.Errorf("%v", value)` | `fmt` can call methods on the value that the analysis cannot see |
| Standard library calls | Each one must be checked by hand before it is allowed |
| `//line`, build tags, `GOFLAGS` | Each can change what is compiled without changing a function body |

## How hard was it

| Part | Lines |
| --- | ---: |
| Go tool, reading the code (`gotool/main.go` and `slice.go`) | 939 |
| Go tool, record mode (`gotool/record.go`) | 599 |
| Rust tool (`src/main.rs`), for Rust and TypeScript | 298 |
| Go probes (`bench/probes_go.py`) | 379 |

The first version of the Go tool passed the benchmark quickly. Most of the work is the list of ways to be wrong. A tool that is useful on real code would need to:

- see through closures, `t.Run` and interfaces,
- know which package variables are never written,
- know which standard library functions are pure.

Each of these makes the tool prove more, and each is a new place for a false pass. My guess is that this is where a language has the advantage, if it records in every function what that function may touch. I have not tested whether Blood's tool handles the cases above.

## Limits

- The tool's selection has only run on generated code and on the probes. On real code I only ran `report`.
- It trusts the Go installation and the module cache.
- It cannot see behavior that Go leaves unspecified, timeouts or memory limits.
- `slice` does not compile the functions it removes. It type-checks them.
- Record mode does not see random map order, `sync.Pool` or anything else that can make a second run take another path without using the things listed above.
- Record mode trusts a short hand-written list of standard library and third party packages.
- Record mode was not timed on the generated 10k and 100k programs.
- The replay ran on a laptop on battery, one side after the other. Treat small time differences as noise. Raw numbers are in [data/replay](data/replay).
- It has no unit tests. The benchmark loop and the probes are its checks.
- The Go tool compares with the last passing state. The Rust tool compares with the first one.

## Method

- A clean Go build starts from a cache that already holds the standard library, because Rust ships its standard library compiled and Go does not.
- Apple M2 Pro, in use during the run: load average between 3 and 7. Editors, browsers, other AI tools and a virtual machine were open, and macOS file indexing was busy around the 100k loops. Details are in [data/go/environment.txt](data/go/environment.txt).
- Raw numbers are in [data/go](data/go). Rebuild these tables with `python3 bench/compare.py data/go`.

## All numbers

### Run including startup

| Language | 10k ms | 100k ms | Growth |
| --- | ---: | ---: | ---: |
| Blood | 72.6 | 720.7 | 9.93× |
| Rust | 69.7 | 669.4 | 9.60× |
| TypeScript | 698.2 | 14,317.5 | 20.51× |
| Go | 89.7 | 875.0 | 9.75× |

### Startup and module loading

| Language | 10k ms | 100k ms | Growth |
| --- | ---: | ---: | ---: |
| Blood | 3.8 | 3.9 | 1.05× |
| Rust | 3.5 | 4.7 | 1.37× |
| TypeScript | 86.4 | 485.1 | 5.62× |
| Go | 4.5 | 5.2 | 1.15× |

### Clean application build

| Language | 10k ms | 100k ms | Growth |
| --- | ---: | ---: | ---: |
| Blood | 1,556.2 | 12,251.5 | 7.87× |
| Rust | 1,833.4 | 16,181.0 | 8.83× |
| TypeScript | 161.8 | 905.6 | 5.60× |
| Go | 601.3 | 5,196.6 | 8.64× |

### Application rebuild after one edit

| Language | 10k ms | 100k ms | Growth |
| --- | ---: | ---: | ---: |
| Blood | 399.6 | 1,921.0 | 4.81× |
| Rust | 1,731.5 | 15,576.3 | 9.00× |
| TypeScript | 125.3 | 414.8 | 3.31× |
| Go | 272.9 | 643.1 | 2.36× |

### Unchanged application build

| Language | 10k ms | 100k ms | Growth |
| --- | ---: | ---: | ---: |
| Blood | 13.6 | 46.8 | 3.45× |
| Rust | 22.9 | 25.9 | 1.13× |
| TypeScript | 107.1 | 257.4 | 2.40× |
| Go | 58.7 | 207.2 | 3.53× |

### One affected test

| Workflow | 10k ms | 100k ms | Growth |
| --- | ---: | ---: | ---: |
| Blood | 381.8 | 4,457.3 | 11.68× |
| Rust | 1,023.4 | 9,769.5 | 9.55× |
| Rust + selection | 1,066.6 | 10,062.1 | 9.43× |
| Rust + isolation | 491.3 | 623.4 | 1.27× |
| TypeScript | 251.4 | 1,206.3 | 4.80× |
| TypeScript + selection | 234.1 | 610.6 | 2.61× |
| TypeScript + isolation | 213.7 | 438.6 | 2.05× |
| Go | 558.5 | 1,561.1 | 2.80× |
| Go + selection | 674.4 | 1,113.8 | 1.65× |
| Go + isolation | 885.9 | 1,262.9 | 1.43× |

### Eleven affected tests

| Workflow | 10k ms | 100k ms | Growth |
| --- | ---: | ---: | ---: |
| Blood | 753.1 | 5,759.7 | 7.65× |
| Rust | 1,003.1 | 9,327.9 | 9.30× |
| Rust + selection | 1,034.9 | 9,499.3 | 9.18× |
| Rust + isolation | 490.2 | 648.1 | 1.32× |
| TypeScript | 247.5 | 1,197.6 | 4.84× |
| TypeScript + selection | 234.7 | 602.4 | 2.57× |
| TypeScript + isolation | 211.2 | 422.6 | 2.00× |
| Go | 559.0 | 1,475.8 | 2.64× |
| Go + selection | 677.1 | 1,130.1 | 1.67× |
| Go + isolation | 886.9 | 1,290.5 | 1.46× |

### First test run

| Workflow | 10k ms | 100k ms | Growth |
| --- | ---: | ---: | ---: |
| Blood | 5,203.5 | 38,922.6 | 7.48× |
| Rust | 2,707.4 | 21,629.6 | 7.99× |
| Rust + selection | 2,530.3 | 22,704.9 | 8.97× |
| Rust + isolation | 2,465.8 | 22,388.2 | 9.08× |
| TypeScript | 364.1 | 1,667.0 | 4.58× |
| TypeScript + selection | 631.7 | 1,904.6 | 3.02× |
| TypeScript + isolation | 323.8 | 1,933.1 | 5.97× |
| Go | 1,396.1 | 10,547.6 | 7.55× |
| Go + selection | 2,066.6 | 11,804.4 | 5.71× |
| Go + isolation | 1,616.4 | 12,011.3 | 7.43× |

### No changes

| Workflow | 10k ms | 100k ms | Growth |
| --- | ---: | ---: | ---: |
| Blood | 8.6 | 64.5 | 7.48× |
| Rust | 41.0 | 266.4 | 6.49× |
| Rust + selection | 14.4 | 132.8 | 9.25× |
| Rust + isolation | 14.0 | 95.2 | 6.82× |
| TypeScript | 238.7 | 1,269.8 | 5.32× |
| TypeScript + selection | 17.1 | 173.1 | 10.12× |
| TypeScript + isolation | 15.2 | 208.8 | 13.78× |
| Go | 135.0 | 1,008.6 | 7.47× |
| Go + selection | 38.9 | 187.4 | 4.82× |
| Go + isolation | 38.5 | 151.6 | 3.94× |

### Return to the original code

| Workflow | 10k ms | 100k ms | Growth |
| --- | ---: | ---: | ---: |
| Blood | 103.4 | 1,744.2 | 16.86× |
| Rust | 1,028.7 | 9,323.6 | 9.06× |
| Rust + selection | 13.3 | 119.1 | 8.98× |
| Rust + isolation | 13.5 | 132.8 | 9.86× |
| TypeScript | 240.2 | 1,183.6 | 4.93× |
| TypeScript + selection | 15.2 | 162.0 | 10.64× |
| TypeScript + isolation | 15.1 | 197.9 | 13.13× |
| Go | 131.7 | 991.5 | 7.53× |
| Go + selection | 39.0 | 173.9 | 4.46× |
| Go + isolation | 40.3 | 196.0 | 4.86× |

### 22 warm steps

| Workflow | 10k seconds | 100k seconds | Growth |
| --- | ---: | ---: | ---: |
| Blood | 10.01 | 93.60 | 9.36× |
| Rust | 19.36 | 181.94 | 9.40× |
| Rust + selection | 17.23 | 157.19 | 9.13× |
| Rust + isolation | 8.40 | 11.44 | 1.36× |
| TypeScript | 5.19 | 24.24 | 4.67× |
| TypeScript + selection | 4.17 | 11.04 | 2.64× |
| TypeScript + isolation | 3.74 | 8.34 | 2.23× |
| Go | 9.62 | 29.21 | 3.04× |
| Go + selection | 11.80 | 24.76 | 2.10× |
| Go + isolation | 15.64 | 28.81 | 1.84× |

The warm sequence excludes the first run. It includes seven changes of each kind, an unchanged run, three reverts, a failing assertion twice, an invalid body and a breaking signature. See [method and limits](METHOD.md).
