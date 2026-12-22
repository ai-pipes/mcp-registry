// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The engine against the stubs the Go generator emits (ee/modules/codemode/domain/typegen): it
//! must run the right scripts and refuse the wrong ones before any host function is called.
//! A port of the TypeScript runner's `test/stubs.test.ts`.

mod common;

use common::{DEFAULTS, Opts, engine, message, ok, resume, split, testdata};
use serde_json::{Value, json};

/// How a script ended and how many host calls it made.
struct Ran {
    last: Value,
    calls: u32,
}

/// A fake tool host for variants.golden.pyi and paging.golden.pyi.
fn answer(call: &Value) -> Value {
    let args = &call["arguments"];
    match call["function"].as_str() {
        Some("gitea_pull_request_read") => {
            if args["method"] == "get" {
                json!({"number": 1, "title": "t", "merged": true})
            } else {
                json!([{"filename": "f", "additions": 1}])
            }
        }
        Some("gitea_list_pull_requests") => {
            if args.get("page").is_none_or(|p| *p == 1) {
                json!([{"number": 1, "title": "t"}, {"number": 2, "title": "u"}])
            } else {
                json!([])
            }
        }
        Some("gitea_list_pull_requests_all") => {
            json!([{"number": 1, "title": "t"}, {"number": 2, "title": "u"}])
        }
        _ => json!({}),
    }
}

/// Runs a script against stubs, answering every call from the fake host.
fn run(stubs: &str, names: &[&str], script: &str) -> Ran {
    let o = Opts {
        stubs: testdata(stubs),
        functions: names.iter().map(|s| (*s).to_owned()).collect(),
        limits: DEFAULTS,
    };
    let (mut session, mut last) = split(code_runner_engine::start(message(script, o)));
    let mut calls = 0;
    while let Some(x) = session {
        calls += 1;
        let seq = x.seq();
        (session, last) = resume(x, seq, ok(&answer(&last).to_string()));
    }
    Ran { last, calls }
}

const VARIANTS: [&str; 1] = ["gitea_pull_request_read"];
const PAGING: [&str; 6] = [
    "gitea_list_pull_requests",
    "gitea_list_pull_requests_all",
    "gitea_pull_request_read",
    "gitea_pull_request_read_all",
    "youtrack_search_issues",
    "youtrack_search_issues_all",
];
const A: &str = "owner=\"a\", repo=\"b\"";

fn read(method: &str) -> String {
    format!("gitea_pull_request_read({A}, index=1, method=\"{method}\")")
}

fn listed() -> String {
    format!("prs = gitea_list_pull_requests({A})\n")
}

#[test]
fn generated_stubs_are_accepted_by_a_type_checking_run() {
    let _e = engine();
    for name in ["plain", "variants", "paging", "nested"] {
        let r = run(name, &[], "result = 1");
        assert_eq!(r.last, json!({"type": "done", "result": 1}), "{name}");
        assert_eq!(r.calls, 0, "{name}");
    }
}

#[test]
fn scripts_that_match_the_types_run() {
    let _e = engine();
    let good: [(&str, &str, &[&str], String); 9] = [
        ("list", "paging", &PAGING, format!("{}result = [p[\"title\"] for p in prs]", listed())),
        (
            "variant chosen by method",
            "variants",
            &VARIANTS,
            format!("result = [f[\"filename\"] for f in {}]", read("get_files")),
        ),
        ("the other variant", "variants", &VARIANTS, format!("result = {}[\"merged\"]", read("get"))),
        (
            "repo from a variable",
            "paging",
            &PAGING,
            "full = \"a/b\"\nowner, repo = full.split(\"/\")\nresult = len(gitea_list_pull_requests(owner=owner, repo=repo))"
                .to_owned(),
        ),
        (
            "enum from a loop",
            "paging",
            &PAGING,
            format!("result = [len(gitea_list_pull_requests({A}, state=s)) for s in [\"open\", \"closed\"]]"),
        ),
        (
            "paging loop",
            "paging",
            &PAGING,
            format!(
                "n = 0\npage = 1\nwhile page < 4:\n    got = gitea_list_pull_requests({A}, state=\"all\", page=page)\n    n += len(got)\n    page += 1\nresult = n"
            ),
        ),
        (
            "all-pages variant",
            "paging",
            &PAGING,
            format!("result = len(gitea_list_pull_requests_all({A}))"),
        ),
        (
            "dict of counters",
            "paging",
            &PAGING,
            format!(
                "{}seen = {{}}\nfor p in prs:\n    seen[p[\"title\"]] = seen.get(p[\"title\"], 0) + 1\nresult = seen",
                listed()
            ),
        ),
        (
            "helper without annotations",
            "paging",
            &PAGING,
            format!(
                "def titles(items):\n    return [x[\"title\"] for x in items]\n{}result = titles(prs)",
                listed()
            ),
        ),
    ];
    for (name, stubs, names, script) in good {
        let r = run(stubs, names, &script);
        assert_eq!(r.last["type"], "done", "{name}: {}", r.last);
        assert!(r.calls > 0, "{name}");
    }
}

#[test]
fn scripts_that_contradict_the_types_are_refused_before_any_call() {
    let _e = engine();
    let bad: [(&str, &str, &[&str], String); 8] = [
        (
            "unknown field",
            "paging",
            &PAGING,
            format!("{}result = [p[\"merged_by_login\"] for p in prs]", listed()),
        ),
        (
            "list used as a dict",
            "paging",
            &PAGING,
            format!("{}result = prs[\"pull_requests\"]", listed()),
        ),
        (
            "field of another variant",
            "variants",
            &VARIANTS,
            format!("result = {}[\"filename\"]", read("get")),
        ),
        (
            "unknown function",
            "paging",
            &PAGING,
            format!("result = gitea_list_prs({A})"),
        ),
        (
            "missing argument",
            "paging",
            &PAGING,
            "result = gitea_list_pull_requests(owner=\"a\")".to_owned(),
        ),
        (
            "wrong enum value",
            "paging",
            &PAGING,
            format!("result = gitea_list_pull_requests({A}, state=\"merged\")"),
        ),
        (
            "unchecked object",
            "plain",
            &["gitea_get_me"],
            "result = gitea_get_me()[\"items\"]".to_owned(),
        ),
        (
            "page passed to the all-pages function",
            "paging",
            &PAGING,
            format!("result = gitea_list_pull_requests_all({A}, page=2)"),
        ),
    ];
    for (name, stubs, names, script) in bad {
        let r = run(stubs, names, &script);
        assert_eq!(r.calls, 0, "{name}");
        assert_eq!(r.last["type"], "failed", "{name}: {}", r.last);
        assert!(
            r.last["kind"] == "type" || r.last["kind"] == "syntax",
            "{name}: {}",
            r.last
        );
    }
}

// The type checker walks the stubs without a depth guard, so stubs nested too deep would overflow
// its stack and end the process: they are refused before the script, as Monty's worker refuses them.
#[test]
fn stubs_nested_too_deep_end_the_run_before_the_script() {
    let _e = engine();
    for stubs in [
        format!("x: {}int{}\n", "list[".repeat(5000), "]".repeat(5000)),
        format!("y = {}1{}\n", "(".repeat(20000), ")".repeat(20000)),
        format!("z = 1{}\n", "+1".repeat(400_000)),
    ] {
        let o = Opts {
            stubs,
            functions: Vec::new(),
            limits: DEFAULTS,
        };
        assert_eq!(
            split(code_runner_engine::start(message("result = 1", o))).1,
            json!({"type": "failed", "kind": "runtime", "message": "The script's process stopped."})
        );
    }
}
