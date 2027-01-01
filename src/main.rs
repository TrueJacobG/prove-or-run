// Only for the generated, cross-file fixtures in workload.py. No arbitrary projects.
use serde_json::Value;
use std::{
    collections::{BTreeMap, BTreeSet},
    env, fs,
    io::Write,
    path::{Path, PathBuf},
    process::{Command, Stdio},
};

fn closure<'a>(
    edges: &[(&'a str, &'a str)],
    start: impl IntoIterator<Item = &'a str>,
    up: bool,
) -> BTreeSet<&'a str> {
    let mut seen = BTreeSet::new();
    let mut todo: Vec<_> = start.into_iter().collect();
    while let Some(n) = todo.pop() {
        if seen.insert(n) {
            for &(caller, callee) in edges {
                let (a, b) = if up {
                    (callee, caller)
                } else {
                    (caller, callee)
                };
                if a == n {
                    todo.push(b)
                }
            }
        }
    }
    seen
}

fn sql(script: &str) -> String {
    let mut proc = Command::new("sqlite3")
        .args(["-batch", "-bail", ".passes.db"])
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .spawn()
        .unwrap();
    proc.stdin
        .take()
        .unwrap()
        .write_all(script.as_bytes())
        .unwrap();
    let output = proc.wait_with_output().unwrap();
    assert!(output.status.success());
    String::from_utf8(output.stdout).unwrap()
}

fn parse(files: &BTreeSet<&str>, lang: &str) -> Vec<Value> {
    let (language, kind) = if lang == "rs" {
        ("Rust", "function_item")
    } else {
        ("TypeScript", "function_declaration")
    };
    let rule = format!(
        r#"id: fn
language: {language}
rule:
  kind: {kind}
  has: {{field: name, pattern: $NAME}}
severity: info
message: function
---
id: call
language: {language}
rule:
  kind: call_expression
  has: {{field: function, pattern: $FN}}
severity: info
message: call"#
    );
    let out = Command::new(env::var("SG").unwrap_or("ast-grep".into()))
        .args(["scan", "--inline-rules", &rule, "--json=compact"])
        .args(files)
        .output()
        .unwrap();
    assert!(out.status.success());
    serde_json::from_slice(&out.stdout).unwrap()
}

// The generated files have one definition or import per line and globally unique function names.
// Follow the complete file component, then resolve only direct calls inside it.
type Cut = BTreeMap<String, String>;
fn slice(file: &str, lang: &str, old: &str, files: &[String]) -> (Vec<String>, Cut) {
    let input: BTreeMap<_, _> = files
        .iter()
        .map(|name| (name.as_str(), fs::read_to_string(name).unwrap()))
        .collect();
    let mut imports = BTreeSet::new();
    for (&name, src) in &input {
        for line in src
            .lines()
            .take_while(|l| l.starts_with("use ") || l.starts_with("import "))
        {
            let target = if lang == "rs" {
                line.split("::").nth(1).unwrap()
            } else {
                line.split("./").nth(1).unwrap().split('"').next().unwrap()
            };
            imports.insert((name, format!("{target}.{lang}")));
        }
    }
    let links: Vec<_> = imports
        .iter()
        .flat_map(|(a, b)| [(*a, b.as_str()), (b.as_str(), *a)])
        .collect();
    let group = closure(&links, [file], false);
    let nodes = parse(&group, lang);
    let baseline: Vec<_> = old.lines().collect();
    let mut changed = Vec::new();
    let mut names = BTreeMap::new();
    let mut owners = BTreeMap::new();
    let lines: BTreeMap<_, Vec<_>> = group
        .iter()
        .map(|f| (*f, input[f].lines().collect()))
        .collect();
    assert_eq!(lines[file].len(), baseline.len());
    for n in nodes.iter().filter(|n| n["ruleId"] == "fn") {
        let path = n["file"].as_str().unwrap();
        let i = n["range"]["start"]["line"].as_u64().unwrap() as usize;
        let name = n["metaVariables"]["single"]["NAME"]["text"]
            .as_str()
            .unwrap();
        assert!(names.insert((path, i), name).is_none());
        assert!(owners.insert(name, path).is_none());
        if path == file && lines[path][i] != baseline[i] {
            changed.push(name)
        }
    }
    assert_eq!(names.len(), 1110);
    let mut edges = Vec::new();
    for n in nodes.iter().filter(|n| n["ruleId"] == "call") {
        let path = n["file"].as_str().unwrap();
        let i = n["range"]["start"]["line"].as_u64().unwrap() as usize;
        let target = n["metaVariables"]["single"]["FN"]["text"].as_str().unwrap();
        assert!(owners.contains_key(target));
        edges.push((names[&(path, i)], target));
    }
    let impacted = closure(&edges, changed, true);
    let tests: Vec<_> = impacted
        .iter()
        .filter(|s| s.starts_with("test_"))
        .map(|s| {
            let module = owners[s].split('.').next().unwrap();
            format!("{module}::{s}")
        })
        .collect();
    assert!(!tests.is_empty());
    let needed = closure(&edges, impacted, false);
    let mut cut = Cut::new();
    for (path, src) in lines {
        let mut code = String::new();
        for (i, line) in src.iter().enumerate() {
            let name = if let Some(n) = names.get(&(path, i)) {
                *n
            } else if lang == "rs" {
                line.split("::").last().unwrap().trim_end_matches(';')
            } else {
                line.split_whitespace().nth(2).unwrap()
            };
            if needed.contains(name) {
                code.push_str(line);
                code.push('\n')
            }
        }
        if !code.is_empty() {
            cut.insert(path.to_string(), code);
        }
    }
    (tests, cut)
}
fn check(dir: &Path, lang: &str, tests: &[String], runner: &Path) -> bool {
    if lang == "rs" {
        let mut c = Command::new("cargo");
        c.current_dir(dir)
            .args(["test", "--lib", "--offline", "--quiet"]);
        if !tests.is_empty() {
            c.args(["--", "--exact"]).args(tests);
        }
        c.status().unwrap().success()
    } else {
        Command::new("tsc")
            .current_dir(dir)
            .args(["-p", "."])
            .status()
            .unwrap()
            .success()
            && Command::new("node")
                .current_dir(dir)
                .arg(runner)
                .args(tests)
                .status()
                .unwrap()
                .success()
    }
}

fn main() {
    let args: Vec<_> = env::args().collect();
    let (lang, mode) = (&args[1][..], &args[2][..]);
    let count = args[3].parse::<usize>().unwrap();
    let runner = PathBuf::from(&args[4]);
    assert!(matches!(lang, "ts" | "rs") && matches!(mode, "select" | "slice"));
    let files: Vec<_> = (0..count).map(|i| format!("m{i}.{lang}")).collect();
    // Remember complete passing workspace states. Combining separately cached file versions
    // could accept a combination that was never checked. Harness configuration stays fixed.
    let mut query = String::from(
        "CREATE TABLE IF NOT EXISTS baseline(name TEXT PRIMARY KEY,src BLOB);
        CREATE TABLE IF NOT EXISTS verdict(id TEXT PRIMARY KEY);
        CREATE TEMP TABLE current(name TEXT PRIMARY KEY, src BLOB NOT NULL);\n",
    );
    for f in &files {
        query.push_str(&format!(
            "INSERT INTO current VALUES ('{f}',readfile('{f}'));\n"
        ));
    }
    query.push_str("CREATE TEMP VIEW fingerprint AS SELECT hex(sha3(group_concat(h,''),256)) AS id
        FROM (SELECT hex(sha3(src,256)) AS h FROM current ORDER BY name);
        SELECT json_object('id',id,'hit',EXISTS(SELECT 1 FROM verdict WHERE verdict.id=fingerprint.id),
        'diff',(SELECT json_group_array(json_object('name',current.name,'old',cast(baseline.src AS TEXT)))
        FROM current LEFT JOIN baseline USING(name) WHERE baseline.src IS NOT current.src)) FROM fingerprint;\n");
    let state: Value = serde_json::from_str(&sql(&query)).unwrap();
    if state["hit"] == 1 {
        println!("cache hit");
        return;
    }
    let id = state["id"].as_str().unwrap();
    assert!(id.len() == 64 && id.chars().all(|c| c.is_ascii_hexdigit()));
    let diff = state["diff"].as_array().unwrap();
    let ok = if diff.len() == 1 && diff[0]["old"].is_string() {
        let (tests, cut) = slice(
            diff[0]["name"].as_str().unwrap(),
            lang,
            diff[0]["old"].as_str().unwrap(),
            &files,
        );
        println!("planned={} files={}", tests.len(), cut.len());
        if mode == "select" {
            check(Path::new("."), lang, &tests, &runner)
        } else {
            let dir = env::temp_dir().join(format!("feedback-cut-{}", std::process::id()));
            fs::create_dir(&dir).unwrap();
            let config = if lang == "rs" {
                "Cargo.toml"
            } else {
                "tsconfig.json"
            };
            fs::copy(config, dir.join(config)).unwrap();
            let mut modules = String::new();
            for (file, code) in cut {
                fs::write(dir.join(&file), code).unwrap();
                modules.push_str(&format!("pub mod {};\n", file.split('.').next().unwrap()));
            }
            if lang == "rs" {
                fs::write(dir.join("lib.rs"), modules).unwrap();
            }
            let good = check(&dir, lang, &tests, &runner);
            fs::remove_dir_all(dir).unwrap();
            good
        }
    } else {
        check(Path::new("."), lang, &[], &runner)
    };
    if !ok {
        std::process::exit(1);
    }
    let mut save = String::from("BEGIN;\n");
    if diff.iter().all(|d| d["old"].is_null()) {
        for f in &files {
            save.push_str(&format!(
                "INSERT OR IGNORE INTO baseline VALUES ('{f}',readfile('{f}'));\n"
            ));
        }
    }
    save.push_str(&format!("INSERT INTO verdict VALUES ('{id}');COMMIT;\n"));
    sql(&save);
}
#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn includes_callers_and_all_dependencies() {
        let deps = vec![
            ("tax", "base"),
            ("total", "tax"),
            ("total", "extra"),
            ("test", "total"),
            ("other", "extra"),
        ];
        let hits = closure(&deps, ["tax"], true);
        assert!(hits.contains("test") && !hits.contains("other"));
        let cut = closure(&deps, hits, false);
        assert!(cut.contains("base") && cut.contains("extra") && !cut.contains("other"));
    }
}
