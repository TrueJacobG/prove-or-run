# Cross-file benchmark

The two projects contain 10,000 and 100,000 application functions. Their test suites contain 1,100 and 11,000 tests. The measurements below are wall times on one Apple M2 Pro.

## Run including startup

| Language | 10k ms | 100k ms | Growth |
| --- | ---: | ---: | ---: |
| Blood | 74.8 | 721.6 | 9.64× |
| Rust | 72.0 | 682.3 | 9.48× |
| TypeScript | 713.0 | 15,879.0 | 22.27× |

## Startup and module loading

| Language | 10k ms | 100k ms | Growth |
| --- | ---: | ---: | ---: |
| Blood | 3.7 | 3.9 | 1.06× |
| Rust | 3.5 | 4.3 | 1.21× |
| TypeScript | 87.4 | 498.3 | 5.70× |

## Clean application build

| Language | 10k ms | 100k ms | Growth |
| --- | ---: | ---: | ---: |
| Blood | 1,641.0 | 12,967.3 | 7.90× |
| Rust | 1,905.1 | 16,630.6 | 8.73× |
| TypeScript | 169.3 | 891.2 | 5.26× |

## Application rebuild after one edit

| Language | 10k ms | 100k ms | Growth |
| --- | ---: | ---: | ---: |
| Blood | 413.1 | 1,917.0 | 4.64× |
| Rust | 1,792.1 | 16,212.7 | 9.05× |
| TypeScript | 126.3 | 421.1 | 3.34× |

## Unchanged application build

| Language | 10k ms | 100k ms | Growth |
| --- | ---: | ---: | ---: |
| Blood | 13.9 | 48.0 | 3.45× |
| Rust | 23.1 | 29.3 | 1.27× |
| TypeScript | 110.2 | 264.3 | 2.40× |

## One affected test

| Workflow | 10k ms | 100k ms | Growth |
| --- | ---: | ---: | ---: |
| Blood | 374.6 | 4,438.2 | 11.85× |
| Rust | 999.5 | 9,328.9 | 9.33× |
| Rust + selection | 1,013.6 | 9,684.2 | 9.55× |
| Rust + isolation | 457.9 | 622.8 | 1.36× |
| TypeScript | 254.8 | 1,208.9 | 4.75× |
| TypeScript + selection | 228.0 | 595.9 | 2.61× |
| TypeScript + isolation | 215.0 | 458.9 | 2.13× |

## Eleven affected tests

| Workflow | 10k ms | 100k ms | Growth |
| --- | ---: | ---: | ---: |
| Blood | 748.1 | 6,098.8 | 8.15× |
| Rust | 997.0 | 9,534.1 | 9.56× |
| Rust + selection | 1,028.0 | 9,831.3 | 9.56× |
| Rust + isolation | 496.1 | 734.0 | 1.48× |
| TypeScript | 252.1 | 1,242.6 | 4.93× |
| TypeScript + selection | 223.2 | 607.0 | 2.72× |
| TypeScript + isolation | 215.2 | 461.5 | 2.14× |

## First test run

| Workflow | 10k ms | 100k ms | Growth |
| --- | ---: | ---: | ---: |
| Blood | 4,634.6 | 37,856.9 | 8.17× |
| Rust | 2,795.0 | 21,219.5 | 7.59× |
| Rust + selection | 2,303.4 | 21,676.1 | 9.41× |
| Rust + isolation | 2,303.5 | 21,918.0 | 9.51× |
| TypeScript | 291.5 | 1,700.3 | 5.83× |
| TypeScript + selection | 321.1 | 1,893.6 | 5.90× |
| TypeScript + isolation | 316.4 | 1,873.4 | 5.92× |

## No changes

| Workflow | 10k ms | 100k ms | Growth |
| --- | ---: | ---: | ---: |
| Blood | 8.0 | 61.2 | 7.61× |
| Rust | 42.8 | 262.6 | 6.14× |
| Rust + selection | 13.1 | 171.3 | 13.11× |
| Rust + isolation | 12.1 | 82.3 | 6.79× |
| TypeScript | 230.4 | 1,281.1 | 5.56× |
| TypeScript + selection | 14.5 | 174.7 | 12.08× |
| TypeScript + isolation | 13.9 | 227.5 | 16.38× |

## Return to the original code

| Workflow | 10k ms | 100k ms | Growth |
| --- | ---: | ---: | ---: |
| Blood | 102.1 | 1,804.4 | 17.68× |
| Rust | 999.7 | 9,195.0 | 9.20× |
| Rust + selection | 14.9 | 172.0 | 11.57× |
| Rust + isolation | 13.5 | 92.3 | 6.83× |
| TypeScript | 245.7 | 1,022.8 | 4.16× |
| TypeScript + selection | 16.4 | 175.5 | 10.71× |
| TypeScript + isolation | 14.6 | 107.1 | 7.34× |

## 22 warm steps

| Workflow | 10k seconds | 100k seconds | Growth |
| --- | ---: | ---: | ---: |
| Blood | 10.08 | 94.04 | 9.33× |
| Rust | 19.03 | 178.91 | 9.40× |
| Rust + selection | 16.60 | 159.71 | 9.62× |
| Rust + isolation | 8.26 | 11.96 | 1.45× |
| TypeScript | 5.19 | 24.26 | 4.67× |
| TypeScript + selection | 4.01 | 11.54 | 2.88× |
| TypeScript + isolation | 3.78 | 9.13 | 2.41× |

The warm sequence excludes the first run. It includes seven changes of each kind, an unchanged run, three reverts, a failing assertion twice, an invalid body and a breaking signature. See [method and limits](METHOD.md).

## Edits that pass when they should not

`python3 bench/probes.py`, 10 modules. The native command rejects every one of these edits.

| Damage | Language | select | slice |
| --- | --- | --- | --- |
| A test calls the code where the parser cannot see it (`assert_eq!(f9(7), …)`) | Rust | false pass | false pass |
| A test calls the code indirectly (`f9.call(null, 7)`) | TypeScript | rejected | rejected |
| Compiler settings change | Rust | false pass | false pass |
| Compiler settings change | TypeScript | false pass | false pass |

TypeScript rejects the indirect call because prove-or-run crashes on a call it does not recognise, not because it understands it.
