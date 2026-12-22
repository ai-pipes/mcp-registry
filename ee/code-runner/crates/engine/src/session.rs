// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! One script on Monty, step by step: it pauses at each host call, goes on with the host's answer,
//! and turns the end of the script into a result or a failure (design 7.1, 8).
//!
//! Monty runs as its JavaScript binding's worker ran it for the TypeScript runner: a REPL session
//! named `main.py` fed the script once, type-checked against the stubs first; every suspension
//! counts against `max_suspensions`, as the binding's pool counted them.

use std::{collections::HashSet, fmt, time::Duration};

use code_runner_protocol::{FailKind, LimitName, Outcome, StartRun, Step};
use monty::{
    MontyRepl, ReplFunctionCall, ReplProgress, ReplStartError, type_check_nesting_exception,
};
use monty_type_checking::{SourceFile, TypeChecker};
use monty_types::{
    CompileOptions, ExcType, ExtFunctionResult, MontyException, MontyObject, NameLookupResult,
    NamedValues, PrintWriter, ResourceLimits, ResourceTracker, SOURCE_SCAN_THRESHOLD,
    TypeCheckingConfig, TypeCheckingFormat,
};
use serde_json::Map;

use crate::{
    answer::{AnswerRefusal, from_json},
    classify::{STOPPED, failed, failure, typing},
    convert::{Budget, MAX_DEPTH, MAX_INT_DIGITS, Refusal},
    lines::Lines,
};

const SCRIPT: &str = "main.py";
/// The stubs' file name in the binding's worker; the checker star-imports it by this name.
const STUBS: &str = "repl_type_stubs.pyi";
const MAX_SUSPENSIONS: usize = 1000;
/// Call arguments, as serialized JSON, may take up to this.
const MAX_ARGUMENT_BYTES: u64 = 2 << 20;
/// Every name in `functions` resolves to a host function of this name: the TypeScript runner gave
/// Monty one JavaScript function, `answeredByResume`, for all of them. A call by the name itself
/// reaches the host under that name; one through another reference (`f = g; f()`) carries this
/// name, is not a known function, and raises NameError, as it did.
const HOST_FUNCTION: &str = "answeredByResume";

/// A started run: paused at a call the host must answer, or ended.
pub enum Started {
    Paused(Session, Step),
    Ended(Step),
}

/// A run paused at a call. Dropping it ends the run.
pub struct Session(Box<Paused>);

/// A paused run and the call it waits at; boxed, as Monty's call state is large.
struct Paused {
    run: Run,
    pending: ReplFunctionCall,
}

/// A resume for a call that is not the one waiting.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct NotWaiting {
    pub seq: u32,
}

impl fmt::Display for NotWaiting {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "call {} is not waiting for an answer", self.seq)
    }
}

impl std::error::Error for NotWaiting {}

/// What a run keeps between its steps.
struct Run {
    functions: HashSet<String>,
    source: String,
    lines: Lines,
    result_bytes: u64,
    /// The number of the last call sent to the host.
    seq: u32,
    suspensions: usize,
    /// The message of the last answer when it failed: the one a `tool` failure carries.
    tool_error: Option<String>,
}

/// Type-checks the script and runs it up to its first step.
#[must_use]
pub fn start(m: StartRun) -> Started {
    // The checker walks the stubs without a depth guard, and a stack overflow would end the process:
    // Monty's worker refuses deeply nested stubs before a session, so does this.
    if type_check_nesting_exception(&m.stubs, STUBS, SOURCE_SCAN_THRESHOLD).is_err() {
        return Started::Ended(failed(FailKind::Runtime, STOPPED, None, None));
    }
    let run = Run {
        functions: m.functions.iter().cloned().collect(),
        source: format!("{}\nresult\n", m.script),
        lines: Lines::new(&m.script),
        result_bytes: m.limits.result_bytes,
        seq: 0,
        suspensions: 0,
        tool_error: None,
    };
    let limits = ResourceLimits {
        // Monty's clock stands while the host answers, so this is execution without tool waits.
        max_feed_duration: Some(Duration::from_millis(u64::from(m.limits.cpu_ms))),
        max_memory: Some(usize::try_from(m.limits.memory_bytes).unwrap_or(usize::MAX)),
        max_suspensions: MAX_SUSPENSIONS,
        ..ResourceLimits::default()
    };
    let repl = MontyRepl::new(
        SCRIPT,
        ResourceTracker::new(limits),
        CompileOptions::default(),
    );
    let checked = match repl.check_source(&run.source) {
        Ok(checked) => checked,
        Err(e) => return Started::Ended(run.failure(&e)),
    };
    if let Err(e) = type_check_nesting_exception(&run.source, SCRIPT, usize::MAX) {
        return Started::Ended(run.failure(&e));
    }
    match type_check(&run.source, &m.stubs) {
        Ok(None) => {}
        Ok(Some(diagnostics)) => return Started::Ended(typing(&diagnostics, run.lines)),
        Err(_) => return Started::Ended(failed(FailKind::Runtime, STOPPED, None, None)),
    }
    let progress = repl.feed_start_checked(checked, NamedValues::new(), PrintWriter::Disabled);
    run.drive(progress)
}

/// The checker's diagnostics for the source, one per line, or `None` when it is clean. The checker
/// is dropped before the script runs, so its memory is not the script's.
fn type_check(source: &str, stubs: &str) -> Result<Option<String>, String> {
    let mut checker = TypeChecker::default();
    let stubs = (!stubs.is_empty()).then(|| SourceFile::new(stubs, STUBS));
    let config = TypeCheckingConfig {
        format: TypeCheckingFormat::Concise,
        color: false,
    };
    let diagnostics = checker.run(&SourceFile::new(source, SCRIPT), stubs.as_ref(), config)?;
    Ok(diagnostics.map(|d| d.to_string()))
}

impl Session {
    /// The number of the call that waits for an answer.
    #[must_use]
    pub fn seq(&self) -> u32 {
        self.0.run.seq
    }

    /// Answers the waiting call and runs to the next step. A resume for another call changes
    /// nothing and gives the session back.
    pub fn resume(self, seq: u32, outcome: Outcome) -> Result<Started, (Session, NotWaiting)> {
        if seq != self.0.run.seq {
            return Err((self, NotWaiting { seq }));
        }
        let Paused { mut run, pending } = *self.0;
        let progress = match outcome {
            Outcome::Ok(value) => {
                run.tool_error = None;
                match from_json(&value) {
                    Ok(value) => {
                        pending.resume(ExtFunctionResult::Return(value), PrintWriter::Disabled)
                    }
                    Err(AnswerRefusal::TooDeep) => {
                        let message =
                            format!("the answer is nested deeper than {MAX_DEPTH} levels");
                        pending.resume(raise(ExcType::RuntimeError, message), PrintWriter::Disabled)
                    }
                    Err(AnswerRefusal::TooManyDigits) => {
                        let message = format!(
                            "the answer has an integer with more than {MAX_INT_DIGITS} digits"
                        );
                        pending.resume(raise(ExcType::RuntimeError, message), PrintWriter::Disabled)
                    }
                    Err(AnswerRefusal::Invalid) => {
                        return Ok(Started::Ended(failed(
                            FailKind::Runtime,
                            STOPPED,
                            None,
                            None,
                        )));
                    }
                }
            }
            Outcome::Err(message) => {
                run.tool_error = Some(message.clone());
                // Raised in the script as RuntimeError(message), as a JavaScript Error was.
                pending.resume(raise(ExcType::RuntimeError, message), PrintWriter::Disabled)
            }
        };
        Ok(run.drive(progress))
    }
}

fn raise(exc_type: ExcType, message: String) -> ExtFunctionResult {
    ExtFunctionResult::Error(MontyException::new(exc_type, Some(message)))
}

impl Run {
    /// Answers what only the engine may answer and stops at a host call or at the end. The
    /// suspension limit bounds how long this goes on.
    fn drive(mut self, mut progress: Result<ReplProgress, Box<ReplStartError>>) -> Started {
        loop {
            let p = match progress {
                Ok(ReplProgress::Complete { value, .. }) => {
                    return Started::Ended(self.result(&value));
                }
                Ok(p) => p,
                Err(e) => return Started::Ended(self.failure(&e.error)),
            };
            self.suspensions += 1;
            if self.suspensions > MAX_SUSPENSIONS {
                // The binding's pool ends the run here with an error the script cannot catch.
                let e = MontyException::new(
                    ExcType::RuntimeError,
                    Some(format!("suspension limit {MAX_SUSPENSIONS} exceeded")),
                );
                progress = match p {
                    ReplProgress::FunctionCall(c) => c.abort(e, PrintWriter::Disabled),
                    ReplProgress::OsCall(c) => c.abort(e, PrintWriter::Disabled),
                    ReplProgress::NameLookup(l) => l.abort(e, PrintWriter::Disabled),
                    ReplProgress::ResolveFutures(f) => f.abort(e, PrintWriter::Disabled),
                    ReplProgress::Complete { .. } => unreachable!("handled above"),
                };
                continue;
            }
            progress = match p {
                ReplProgress::NameLookup(lookup) => {
                    // Names of functions resolve; any other name raises NameError.
                    let found =
                        lookup.object_id().is_none() && self.functions.contains(&lookup.name);
                    let answer = if found {
                        NameLookupResult::Value(MontyObject::function(HOST_FUNCTION, None))
                    } else {
                        NameLookupResult::Undefined
                    };
                    lookup.resume(answer, PrintWriter::Disabled)
                }
                ReplProgress::OsCall(call) => {
                    // Not handled: Monty's own answer (no file system, no environment).
                    let answer = call.function_call.no_handler_result();
                    call.resume(answer, PrintWriter::Disabled)
                }
                ReplProgress::ResolveFutures(_) => {
                    // None is ever made, as every call is answered at once.
                    let message = "The script waits for something that never comes.";
                    return Started::Ended(failed(FailKind::Runtime, message, None, None));
                }
                ReplProgress::FunctionCall(call) => {
                    if call.object_id.is_some() || !self.functions.contains(&call.function_name) {
                        let name = call.function_name.clone();
                        call.resume(ExtFunctionResult::NotFound(name), PrintWriter::Disabled)
                    } else {
                        match self.call(&call) {
                            Ok(step) => {
                                return Started::Paused(
                                    Session(Box::new(Paused {
                                        run: self,
                                        pending: call,
                                    })),
                                    step,
                                );
                            }
                            Err(message) => call
                                .resume(raise(ExcType::TypeError, message), PrintWriter::Disabled),
                        }
                    }
                }
                ReplProgress::Complete { .. } => unreachable!("handled above"),
            };
        }
    }

    /// The call step for `call`, or why its arguments cannot go to the host (raised in the script
    /// as TypeError, without spending a seq).
    fn call(&mut self, call: &ReplFunctionCall) -> Result<Step, String> {
        let name = &call.function_name;
        if call.args.args().len() > 0 {
            return Err(format!("{name}() takes keyword arguments only"));
        }
        let too_large = || format!("arguments of {name} are larger than 2 MiB");
        let mut budget = Budget::new(MAX_ARGUMENT_BYTES);
        let mut arguments = Map::new();
        for (k, v) in call.args.kwargs() {
            let key = k.as_str().unwrap_or_default();
            let converted = budget.key(key).and_then(|()| budget.convert(v, 0));
            let value = converted.map_err(|e| match e {
                Refusal::NotJson(t) => format!("{name}() argument {key} is not JSON: {t}"),
                Refusal::TooManyDigits => {
                    format!("arguments of {name} contain an integer with more than {MAX_INT_DIGITS} digits")
                }
                Refusal::TooLarge => too_large(),
            })?;
            arguments.insert(key.to_owned(), value);
        }
        let bytes = serde_json::to_string(&arguments)
            .map_err(|_| format!("arguments of {name} cannot be sent as JSON"))?;
        if bytes.len() as u64 > MAX_ARGUMENT_BYTES {
            return Err(too_large());
        }
        self.seq += 1;
        Ok(Step::Call {
            seq: self.seq,
            function: name.clone(),
            arguments,
            line: self.lines.at(
                &self.source,
                usize::try_from(call.position.start).unwrap_or(usize::MAX),
            ),
        })
    }

    fn result(&self, output: &MontyObject) -> Step {
        let too_large = || {
            let message = format!("result is more than {} bytes of JSON", self.result_bytes);
            failed(FailKind::Limit, &message, None, Some(LimitName::ResultSize))
        };
        let json = match Budget::new(self.result_bytes).convert(output.as_ref(), 0) {
            Ok(json) => json,
            Err(Refusal::TooLarge) => return too_large(),
            Err(Refusal::NotJson(t)) => {
                return failed(
                    FailKind::Runtime,
                    &format!("result is not JSON: {t}"),
                    None,
                    None,
                );
            }
            Err(Refusal::TooManyDigits) => {
                let message = format!("integer has more than {MAX_INT_DIGITS} digits");
                return failed(FailKind::Runtime, &message, None, None);
            }
        };
        // Measured as written. Not through `RawValue`, whose check would refuse serde_json's
        // marker names as keys: a result may hold any key.
        match serde_json::to_string(&json) {
            Ok(text) if text.len() as u64 > self.result_bytes => too_large(),
            Ok(_) => Step::Done { result: json },
            Err(_) => failed(
                FailKind::Runtime,
                "result cannot be sent as JSON",
                None,
                None,
            ),
        }
    }

    fn failure(&self, e: &MontyException) -> Step {
        failure(e, &self.source, self.lines, self.tool_error.as_deref())
    }
}
