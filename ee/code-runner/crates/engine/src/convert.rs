// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! Values across the sandbox's edge: Monty values to JSON (call arguments, results) and tool
//! answers back to Monty.
//!
//! Both directions keep what the TypeScript runner's conversions did through JavaScript values,
//! since that is what the gateway and the scripts saw: floats written as JavaScript writes them,
//! integral answer numbers arriving as `int`, object keys in JavaScript's order.

use code_runner_protocol::json_number;
use monty_types::{
    MontyObject, ObjectRef,
    unstable::{self, MontyGraph, MontyNode, NodeId},
};
use num_bigint::BigInt;
use serde::Deserialize;
use serde_json::{Map, Number, Value};

/// Arrays and objects at this depth (the outermost at 0) are refused, both ways (design 9).
pub(crate) const MAX_DEPTH: usize = 512;
/// The most decimal digits of an integer sent as JSON (CPython's default int-to-str limit).
pub(crate) const MAX_INT_DIGITS: usize = 4300;
/// The bit length past which an integer surely has more than `MAX_INT_DIGITS` digits:
/// ceil(4300 × log2(10)).
const MAX_INT_BITS: u64 = 14285;
/// The largest integer a JavaScript number holds exactly (`Number.MAX_SAFE_INTEGER`).
const MAX_SAFE_INTEGER: f64 = 9_007_199_254_740_991.0;
/// 2^63: the integral floats below it, and from -2^63, cross as `int`.
const TWO_POW_63: f64 = 9_223_372_036_854_775_808.0;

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

/// Why a tool answer does not reach the script as a value.
#[derive(Debug)]
pub(crate) enum AnswerRefusal {
    /// An array or object at depth `MAX_DEPTH` or deeper.
    TooDeep,
    /// Not JSON (the protocol checks answers first, so this does not happen).
    Invalid,
}

/// A tool answer as a Monty value: objects become dicts whatever their keys (so a
/// `__monty_type__` key is just a key), numbers as JavaScript read them.
pub(crate) fn from_json(text: &str) -> Result<MontyObject, AnswerRefusal> {
    // Counted on the text, without recursion, before anything is built.
    if too_deep(text) {
        return Err(AnswerRefusal::TooDeep);
    }
    let mut de = serde_json::Deserializer::from_str(text);
    // The depth is checked above, so the recursion is bounded.
    de.disable_recursion_limit();
    let value = Value::deserialize(&mut de).map_err(|_| AnswerRefusal::Invalid)?;
    de.end().map_err(|_| AnswerRefusal::Invalid)?;
    let mut graph = MontyGraph::new();
    let root = push(&mut graph, &value);
    unstable::object_from_graph(graph, root).map_err(|_| AnswerRefusal::Invalid)
}

/// Whether the JSON text holds an array or object at depth `MAX_DEPTH` or deeper.
fn too_deep(text: &str) -> bool {
    let (mut depth, mut in_string, mut escaped) = (0usize, false, false);
    for b in text.bytes() {
        if in_string {
            if escaped {
                escaped = false;
            } else if b == b'\\' {
                escaped = true;
            } else if b == b'"' {
                in_string = false;
            }
            continue;
        }
        match b {
            b'"' => in_string = true,
            b'[' | b'{' => {
                if depth >= MAX_DEPTH {
                    return true;
                }
                depth += 1;
            }
            b']' | b'}' => depth = depth.saturating_sub(1),
            _ => {}
        }
    }
    false
}

/// Pushes a JSON value into the graph, children first, and returns its node.
fn push(graph: &mut MontyGraph, v: &Value) -> NodeId {
    let node = match v {
        Value::Null => MontyNode::None,
        Value::Bool(b) => MontyNode::Bool(*b),
        Value::Number(n) => from_number(&n.to_string()),
        Value::String(s) => MontyNode::String(s.clone()),
        Value::Array(items) => MontyNode::List(items.iter().map(|e| push(graph, e)).collect()),
        Value::Object(map) => {
            let pairs = js_key_order(map)
                .into_iter()
                .map(|(k, e)| (graph.push(MontyNode::String(k.clone())), push(graph, e)))
                .collect();
            MontyNode::Dict(pairs)
        }
    };
    graph.push(node)
}

/// A JSON number as JavaScript read it and the binding handed it over: an integer literal past
/// 2^53 exactly (the runner read those as BigInt), an integral number within the 64-bit range as
/// `int`, anything else as `float`.
fn from_number(text: &str) -> MontyNode {
    let digits = text.strip_prefix('-').unwrap_or(text);
    let literal = !digits.is_empty() && digits.bytes().all(|b| b.is_ascii_digit());
    let x: f64 = text.parse().unwrap_or(f64::NAN);
    if literal
        && x.abs() > MAX_SAFE_INTEGER
        && let Ok(exact) = text.parse::<BigInt>()
    {
        return i64::try_from(&exact).map_or(MontyNode::BigInt(exact), MontyNode::Int);
    }
    if x.fract() == 0.0 && (-TWO_POW_63..TWO_POW_63).contains(&x) {
        // Integral and within i64, so the cast is exact (`-0` becomes 0).
        return MontyNode::Int(x as i64);
    }
    MontyNode::Float(x)
}

/// The entries of an object in JavaScript's order: array-index keys ascending, then the others in
/// the order they came.
fn js_key_order(map: &Map<String, Value>) -> Vec<(&String, &Value)> {
    let mut indices: Vec<(u32, &String, &Value)> = Vec::new();
    let mut others = Vec::with_capacity(map.len());
    for (k, v) in map {
        match array_index(k) {
            Some(i) => indices.push((i, k, v)),
            None => others.push((k, v)),
        }
    }
    indices.sort_by_key(|(i, ..)| *i);
    indices
        .into_iter()
        .map(|(_, k, v)| (k, v))
        .chain(others)
        .collect()
}

/// The array index a key names: a canonical decimal below 2^32 - 1.
fn array_index(k: &str) -> Option<u32> {
    if k.is_empty() || !k.bytes().all(|b| b.is_ascii_digit()) || (k.len() > 1 && k.starts_with('0'))
    {
        return None;
    }
    k.parse::<u32>().ok().filter(|i| *i != u32::MAX)
}

#[cfg(test)]
mod tests {
    use super::{array_index, too_deep};

    #[test]
    fn depth_is_counted_outside_strings() {
        let nested = |n: usize| format!("{}{}", "[".repeat(n), "]".repeat(n));
        assert!(!too_deep(&nested(512)));
        assert!(too_deep(&nested(513)));
        assert!(!too_deep(&format!("[\"{}\"]", "[".repeat(600))));
        assert!(!too_deep(&format!("[\"\\\"{}\"]", "{".repeat(600))));
    }

    #[test]
    fn array_indices_are_canonical() {
        assert_eq!(array_index("0"), Some(0));
        assert_eq!(array_index("4294967294"), Some(4_294_967_294));
        assert_eq!(array_index("4294967295"), None);
        assert_eq!(array_index("01"), None);
        assert_eq!(array_index("-1"), None);
        assert_eq!(array_index(""), None);
    }
}
