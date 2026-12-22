// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! Monty values out of the sandbox as JSON: call arguments and results (tool answers come back in
//! `answer.rs`).
//!
//! The conversion keeps what the TypeScript runner's did through JavaScript values, since that is
//! what the gateway saw: floats written as JavaScript writes them, Python types named as it named
//! them.

use code_runner_protocol::json_number;
use monty_types::{
    ObjectRef,
    unstable::{self, MontyNode},
};
use serde_json::{Map, Number, Value};

/// Arrays and objects at this depth (the outermost at 0) are refused, both ways (design 9).
pub(crate) const MAX_DEPTH: usize = 512;
/// The most decimal digits of an integer sent as JSON (CPython's default int-to-str limit).
pub(crate) const MAX_INT_DIGITS: usize = 4300;
/// The bit length past which an integer surely has more than `MAX_INT_DIGITS` digits:
/// ceil(4300 × log2(10)).
const MAX_INT_BITS: u64 = 14285;

/// Why a value does not go out as JSON.
#[derive(Debug)]
pub(crate) enum Refusal {
    /// Its JSON would take more than the budget.
    TooLarge,
    /// It has no JSON form; the Python type, as the TypeScript runner named it.
    NotJson(String),
    /// An integer of more than `MAX_INT_DIGITS` digits.
    TooManyDigits,
}

/// Converts Monty values to JSON and stops as soon as their JSON would take more than its bytes.
/// A value shared by several places counts at each of them, as in the JSON text, so a small
/// sandbox value that is large as JSON is never built. The count is a lower bound (string lengths
/// in UTF-16 units, no escapes, as the TypeScript runner counted); the caller measures the JSON.
pub(crate) struct Budget {
    left: i64,
}

impl Budget {
    pub(crate) fn new(max_bytes: u64) -> Self {
        Self {
            left: i64::try_from(max_bytes).unwrap_or(i64::MAX),
        }
    }

    fn spend(&mut self, n: usize) -> Result<(), Refusal> {
        self.left = self
            .left
            .saturating_sub(i64::try_from(n).unwrap_or(i64::MAX));
        if self.left < 0 {
            Err(Refusal::TooLarge)
        } else {
            Ok(())
        }
    }

    pub(crate) fn key(&mut self, k: &str) -> Result<(), Refusal> {
        self.spend(utf16_len(k) + 4)
    }

    /// A tuple becomes an array; an integer past 2^53 keeps its digits.
    pub(crate) fn convert(&mut self, v: ObjectRef<'_>, depth: usize) -> Result<Value, Refusal> {
        let node = unstable::node(v);
        match node {
            MontyNode::None => {
                self.spend(4)?;
                return Ok(Value::Null);
            }
            MontyNode::Bool(b) => {
                self.spend(5)?;
                return Ok(Value::Bool(*b));
            }
            MontyNode::Float(f) => {
                if !f.is_finite() {
                    return Err(Refusal::NotJson("float".to_owned()));
                }
                let text = json_number(*f);
                self.spend(text.len())?;
                return Ok(Value::Number(number(&text)?));
            }
            MontyNode::Int(i) => {
                let digits = i.to_string();
                self.spend(digits.len())?;
                return Ok(Value::Number(Number::from(*i)));
            }
            MontyNode::BigInt(b) => {
                // Writing an integer in decimal takes time that grows faster than its size: no
                // integer of more than MAX_INT_DIGITS is written, and its bit length refuses a
                // larger one before it is.
                if b.bits() > MAX_INT_BITS {
                    return Err(Refusal::TooManyDigits);
                }
                let digits = b.to_string();
                if digits.trim_start_matches('-').len() > MAX_INT_DIGITS {
                    return Err(Refusal::TooManyDigits);
                }
                self.spend(digits.len())?;
                return Ok(Value::Number(number(&digits)?));
            }
            _ => {}
        }
        if let Some(s) = as_text(node) {
            self.spend(utf16_len(s) + 2)?;
            return Ok(Value::String(s.to_owned()));
        }
        if depth >= MAX_DEPTH {
            return Err(Refusal::NotJson(format!(
                "nested deeper than {MAX_DEPTH} levels"
            )));
        }
        match node {
            MontyNode::List(ids)
            | MontyNode::Tuple(ids)
            | MontyNode::NamedTuple { values: ids, .. } => {
                self.spend(2)?;
                let mut out = Vec::with_capacity(ids.len().min(1024));
                for id in ids {
                    self.spend(1)?;
                    out.push(self.convert(unstable::child(v, *id), depth + 1)?);
                }
                Ok(Value::Array(out))
            }
            MontyNode::Dict(pairs) => {
                self.spend(2)?;
                let mut out = Map::new();
                for (k, e) in pairs {
                    let key = unstable::child(v, *k);
                    let Some(key) = as_text(unstable::node(key)) else {
                        return Err(Refusal::NotJson(format!(
                            "dict with {} keys",
                            python_type(key)
                        )));
                    };
                    self.key(key)?;
                    let value = self.convert(unstable::child(v, *e), depth + 1)?;
                    out.insert(key.to_owned(), value);
                }
                Ok(Value::Object(out))
            }
            _ => Err(Refusal::NotJson(python_type(v).to_owned())),
        }
    }
}

/// The text of a value the JavaScript binding handed over as a string: a str, and also a path, a
/// host function (its name) and the repr Monty gives a value with no other form (a lambda, a
/// range, a container that holds itself).
fn as_text(node: &MontyNode) -> Option<&str> {
    match node {
        MontyNode::String(s) | MontyNode::Path(s) | MontyNode::Repr(s) | MontyNode::Cycle(s) => {
            Some(s)
        }
        MontyNode::Function { name, .. } => Some(name),
        _ => None,
    }
}

/// The type of a value with no JSON form, named as the TypeScript runner named the JavaScript value
/// the binding made of it.
fn python_type(v: ObjectRef<'_>) -> &'static str {
    match unstable::node(v) {
        MontyNode::Int(_) | MontyNode::BigInt(_) => "int",
        // A JavaScript number: integral ones read as int.
        MontyNode::Float(f) if f.is_finite() && f.fract() == 0.0 => "int",
        MontyNode::Float(_) => "float",
        MontyNode::Bool(_) => "bool",
        MontyNode::None => "NoneType",
        n if as_text(n).is_some() => "string",
        MontyNode::List(_) | MontyNode::Tuple(_) | MontyNode::NamedTuple { .. } => "tuple",
        MontyNode::Set(_) | MontyNode::FrozenSet(_) => "set",
        MontyNode::Bytes(_) => "bytes",
        MontyNode::Complex(_) => "complex",
        MontyNode::Date(_) => "date",
        MontyNode::DateTime(_) => "datetime",
        MontyNode::Time(_) => "time",
        MontyNode::TimeDelta(_) => "timedelta",
        MontyNode::TimeZone(_) => "timezone",
        MontyNode::Decimal(_) => "Decimal",
        MontyNode::Exception { .. } => "exception",
        _ => "object",
    }
}

/// A JSON number from its text.
fn number(text: &str) -> Result<Number, Refusal> {
    text.parse()
        .map_err(|_| Refusal::NotJson("float".to_owned()))
}

/// The length of a string in UTF-16 units, as JavaScript counts it.
fn utf16_len(s: &str) -> usize {
    s.chars().map(char::len_utf16).sum()
}
