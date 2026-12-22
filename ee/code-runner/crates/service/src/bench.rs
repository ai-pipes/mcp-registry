// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! `code-runner bench-run N` (feature `probes` only, never in a published build): the cost of a run
//! process and its sandbox. N processes, one after another, each started as the runner starts them
//! (empty environment) and given `result = 1`: the time from spawn to the ready line, and the CPU
//! the processes took, from `/proc/self/stat` once all are waited for (Linux; 0 elsewhere). With
//! `CODE_RUNNER_TEST_NO_SANDBOX=1` the processes turn no layer on, for the cost without them.
//! Prints one JSON object.

use std::{
    io::{BufRead, BufReader, Write},
    process::{Command, ExitCode, Stdio},
    time::Instant,
};

const START: &str = r#"{"start":{"protocol":1,"runId":"00000000-0000-4000-8000-000000000001","script":"result = 1","stubs":"","functions":[],"limits":{"cpuMs":10000,"memoryBytes":67108864,"idleMs":130000,"resultBytes":24000}}}"#;

/// The command; `runs` is its argument.
pub fn main(runs: Option<&str>) -> ExitCode {
    let Some(runs) = runs
        .and_then(|n| n.parse::<usize>().ok())
        .filter(|n| *n > 0)
    else {
        eprintln!("code-runner: bench-run takes a number of runs");
        return ExitCode::from(2);
    };
    let Ok(bin) = std::env::current_exe().map(|p| p.with_file_name("code-runner-run")) else {
        eprintln!("code-runner: cannot find its own binary");
        return ExitCode::from(1);
    };
    let no_sandbox = std::env::var_os("CODE_RUNNER_TEST_NO_SANDBOX").is_some_and(|v| v == "1");
    let cpu_before = children_cpu_ms();
    let mut ready_ms = Vec::with_capacity(runs);
    for _ in 0..runs {
        match one(&bin, no_sandbox) {
            Some(ms) => ready_ms.push(ms),
            None => {
                eprintln!("code-runner: a run process failed");
                return ExitCode::from(1);
            }
        }
    }
    let cpu = children_cpu_ms().saturating_sub(cpu_before);
    ready_ms.sort_by(f64::total_cmp);
    let at = |q: f64| {
        let i = ((ready_ms.len() as f64 - 1.0) * q).round() as usize;
        ready_ms.get(i).copied().unwrap_or(0.0)
    };
    println!(
        r#"{{"runs":{runs},"sandbox":{},"readyP50Ms":{:.3},"readyP95Ms":{:.3},"cpuMsPerRun":{:.3}}}"#,
        !no_sandbox,
        at(0.5),
        at(0.95),
        cpu as f64 / runs as f64
    );
    ExitCode::SUCCESS
}

/// One run process through `result = 1`; its time to ready, in ms.
fn one(bin: &std::path::Path, no_sandbox: bool) -> Option<f64> {
    let mut cmd = Command::new(bin);
    cmd.env_clear();
    if no_sandbox {
        cmd.env("CODE_RUNNER_TEST_NO_SANDBOX", "1");
    }
    let t0 = Instant::now();
    let mut child = cmd
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()
        .ok()?;
    let mut out = BufReader::new(child.stdout.take()?);
    let mut line = String::new();
    out.read_line(&mut line).ok()?;
    let ready = t0.elapsed().as_secs_f64() * 1000.0;
    let ok = line.starts_with(r#"{"ready":"#) && {
        let mut stdin = child.stdin.take()?;
        writeln!(stdin, "{START}").ok()?;
        line.clear();
        out.read_line(&mut line).ok()?;
        line.trim_end() == r#"{"type":"done","result":1}"#
    };
    let exited = child.wait().ok()?.success();
    (ok && exited).then_some(ready)
}

/// The CPU time of this process's waited-for children, in ms: `cutime` and `cstime` of
/// `/proc/self/stat`, in clock ticks of 10 ms (USER_HZ is 100 on Linux).
fn children_cpu_ms() -> u64 {
    let Ok(stat) = std::fs::read_to_string("/proc/self/stat") else {
        return 0;
    };
    // The fields after the command name, which ends with the last ')'.
    let Some((_, rest)) = stat.rsplit_once(')') else {
        return 0;
    };
    let fields: Vec<&str> = rest.split_whitespace().collect();
    // cutime and cstime are fields 16 and 17 of stat(5); `rest` starts at field 3.
    let ticks = |i: usize| fields.get(i - 3).and_then(|f| f.parse::<u64>().ok());
    ticks(16)
        .unwrap_or(0)
        .saturating_add(ticks(17).unwrap_or(0))
        * 10
}
