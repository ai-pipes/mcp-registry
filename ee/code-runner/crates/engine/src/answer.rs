// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! Tool answers as Monty values, read straight from the answer's JSON text.
//!
//! Answers are untrusted, so this reader never goes through `serde_json::Value`, whose number and
//! raw-value markers would reinterpret some object keys: every key is data. One pass, without
//! recursion, builds the value and refuses what the script must not get: an array or object at depth
//! `MAX_DEPTH` (the outermost at 0) and an integer literal of more than `MAX_INT_DIGITS` digits,
//! before any digit of it is converted. The value keeps what the TypeScript runner's `JSON.parse`
//! made of the text: objects with their keys in JavaScript's order (the last of equal keys wins, at
//! the place of the first), numbers as below, and a lone UTF-16 surrogate as U+FFFD.

use std::collections::HashMap;

use monty_types::{
    MontyObject,
    unstable::{self, MontyGraph, MontyNode, NodeId},
};
use num_bigint::BigInt;

use crate::convert::{MAX_DEPTH, MAX_INT_DIGITS};

/// 2^63: the integral non-literal numbers below it, and from -2^63, cross as `int`.
const TWO_POW_63: f64 = 9_223_372_036_854_775_808.0;

/// Why a tool answer does not reach the script as a value.
#[derive(Debug, PartialEq, Eq)]
pub(crate) enum AnswerRefusal {
    /// An array or object at depth `MAX_DEPTH` or deeper.
    TooDeep,
    /// An integer literal of more than `MAX_INT_DIGITS` digits.
    TooManyDigits,
    /// Not JSON (the protocol checks answers first, so this does not happen).
    Invalid,
}

/// A tool answer as a Monty value: objects become dicts whatever their keys (so a
/// `__monty_type__` key is just a key).
pub(crate) fn from_json(text: &str) -> Result<MontyObject, AnswerRefusal> {
    let mut reader = Reader {
        text,
        bytes: text.as_bytes(),
        at: 0,
        graph: MontyGraph::new(),
    };
    let root = reader.value()?;
    reader.space();
    if reader.at != reader.bytes.len() {
        return Err(AnswerRefusal::Invalid);
    }
    unstable::object_from_graph(reader.graph, root).map_err(|_| AnswerRefusal::Invalid)
}

/// An array or object still open.
enum Open {
    Array(Vec<NodeId>),
    Object(Entries),
}

/// The entries of an open object and the key whose value is being read.
#[derive(Default)]
struct Entries {
    list: Vec<(String, NodeId)>,
    places: HashMap<String, usize>,
    key: String,
}

impl Entries {
    /// Sets the value of the current key: a key seen before keeps its place and takes the value.
    fn set(&mut self, value: NodeId) {
        let key = std::mem::take(&mut self.key);
        if let Some(&place) = self.places.get(&key) {
            self.list[place].1 = value;
        } else {
            self.places.insert(key.clone(), self.list.len());
            self.list.push((key, value));
        }
    }
}

struct Reader<'a> {
    text: &'a str,
    bytes: &'a [u8],
    at: usize,
    graph: MontyGraph,
}

impl Reader<'_> {
    /// Reads one JSON value, containers without recursion, and returns its node.
    fn value(&mut self) -> Result<NodeId, AnswerRefusal> {
        let mut open: Vec<Open> = Vec::new();
        loop {
            // A value starts here.
            self.space();
            let mut node = match self.peek() {
                Some(b'[' | b'{') if open.len() >= MAX_DEPTH => return Err(AnswerRefusal::TooDeep),
                Some(b'[') => {
                    self.at += 1;
                    self.space();
                    if !self.eat(b']') {
                        open.push(Open::Array(Vec::new()));
                        continue;
                    }
                    self.graph.push(MontyNode::List(Vec::new()))
                }
                Some(b'{') => {
                    self.at += 1;
                    self.space();
                    if !self.eat(b'}') {
                        let key = self.key()?;
                        open.push(Open::Object(Entries {
                            key,
                            ..Entries::default()
                        }));
                        continue;
                    }
                    self.graph.push(MontyNode::Dict(Vec::new()))
                }
                Some(b'"') => {
                    let s = self.string()?;
                    self.graph.push(MontyNode::String(s))
                }
                Some(b'-' | b'0'..=b'9') => {
                    let n = self.number()?;
                    self.graph.push(n)
                }
                _ => {
                    let n = self.literal()?;
                    self.graph.push(n)
                }
            };
            // The value is complete: hand it to the containers it closes.
            loop {
                let Some(top) = open.last_mut() else {
                    return Ok(node);
                };
                self.space();
                let closed = match top {
                    Open::Array(items) => {
                        items.push(node);
                        if self.eat(b',') {
                            break;
                        }
                        self.expect(b']')?;
                        MontyNode::List(std::mem::take(items))
                    }
                    Open::Object(entries) => {
                        entries.set(node);
                        if self.eat(b',') {
                            self.space();
                            entries.key = self.key()?;
                            break;
                        }
                        self.expect(b'}')?;
                        let entries = std::mem::take(entries);
                        self.dict(entries)
                    }
                };
                open.pop();
                node = self.graph.push(closed);
            }
        }
    }

    /// A dict of the entries, in JavaScript's order: array-index keys ascending, then the others in
    /// the order they came.
    fn dict(&mut self, entries: Entries) -> MontyNode {
        let mut indices = Vec::new();
        let mut others = Vec::with_capacity(entries.list.len());
        for (k, v) in entries.list {
            match array_index(&k) {
                Some(i) => indices.push((i, k, v)),
                None => others.push((k, v)),
            }
        }
        indices.sort_by_key(|(i, ..)| *i);
        let ordered = indices.into_iter().map(|(_, k, v)| (k, v)).chain(others);
        MontyNode::Dict(
            ordered
                .map(|(k, v)| (self.graph.push(MontyNode::String(k)), v))
                .collect(),
        )
    }

    /// An object key and its colon.
    fn key(&mut self) -> Result<String, AnswerRefusal> {
        if self.peek() != Some(b'"') {
            return Err(AnswerRefusal::Invalid);
        }
        let key = self.string()?;
        self.space();
        self.expect(b':')?;
        Ok(key)
    }

    /// A string, from its opening quote.
    fn string(&mut self) -> Result<String, AnswerRefusal> {
        self.at += 1;
        let mut out = String::new();
        let mut run = self.at;
        loop {
            match self.peek() {
                Some(b'"') => {
                    out.push_str(&self.text[run..self.at]);
                    self.at += 1;
                    return Ok(out);
                }
                Some(b'\\') => {
                    out.push_str(&self.text[run..self.at]);
                    self.at += 1;
                    self.escape(&mut out)?;
                    run = self.at;
                }
                // Control characters must be escaped; bytes of multi-byte characters are >= 0x80,
                // so runs end on character boundaries.
                Some(0x20..) => self.at += 1,
                _ => return Err(AnswerRefusal::Invalid),
            }
        }
    }

    /// One escape, after its backslash.
    fn escape(&mut self, out: &mut String) -> Result<(), AnswerRefusal> {
        let c = self.peek().ok_or(AnswerRefusal::Invalid)?;
        self.at += 1;
        let ch = match c {
            b'"' => '"',
            b'\\' => '\\',
            b'/' => '/',
            b'b' => '\u{8}',
            b'f' => '\u{c}',
            b'n' => '\n',
            b'r' => '\r',
            b't' => '\t',
            b'u' => {
                let unit = self.hex4()?;
                match unit {
                    0xD800..=0xDBFF => {
                        // A pair only with a low surrogate right after it; alone, U+FFFD.
                        let low = self.low_surrogate();
                        low.map_or(Some(char::REPLACEMENT_CHARACTER), |low| {
                            char::from_u32(
                                0x10000
                                    + ((u32::from(unit) - 0xD800) << 10)
                                    + (u32::from(low) - 0xDC00),
                            )
                        })
                        .unwrap_or(char::REPLACEMENT_CHARACTER)
                    }
                    _ => char::from_u32(u32::from(unit)).unwrap_or(char::REPLACEMENT_CHARACTER),
                }
            }
            _ => return Err(AnswerRefusal::Invalid),
        };
        out.push(ch);
        Ok(())
    }

    /// Takes a `\uDC00`-`\uDFFF` escape if one follows; anything else stays.
    fn low_surrogate(&mut self) -> Option<u16> {
        if self.bytes.get(self.at..self.at + 2) != Some(b"\\u") {
            return None;
        }
        let start = self.at;
        self.at += 2;
        match self.hex4() {
            Ok(low @ 0xDC00..=0xDFFF) => Some(low),
            _ => {
                self.at = start;
                None
            }
        }
    }

    fn hex4(&mut self) -> Result<u16, AnswerRefusal> {
        let digits = self
            .text
            .get(self.at..self.at + 4)
            .ok_or(AnswerRefusal::Invalid)?;
        if !digits.bytes().all(|b| b.is_ascii_hexdigit()) {
            return Err(AnswerRefusal::Invalid);
        }
        self.at += 4;
        u16::from_str_radix(digits, 16).map_err(|_| AnswerRefusal::Invalid)
    }

    /// A number as JavaScript read it and the binding handed it over: an integer literal exactly (the
    /// runner read those past 2^53 as BigInt), any other integral number within the 64-bit range as
    /// `int`, the rest as `float`.
    fn number(&mut self) -> Result<MontyNode, AnswerRefusal> {
        let start = self.at;
        self.eat(b'-');
        let digits = self.digits();
        if digits == 0 || (digits > 1 && self.bytes[self.at - digits] == b'0') {
            return Err(AnswerRefusal::Invalid);
        }
        let mut literal = true;
        if self.eat(b'.') {
            literal = false;
            if self.digits() == 0 {
                return Err(AnswerRefusal::Invalid);
            }
        }
        if self.eat(b'e') || self.eat(b'E') {
            literal = false;
            if !self.eat(b'+') {
                self.eat(b'-');
            }
            if self.digits() == 0 {
                return Err(AnswerRefusal::Invalid);
            }
        }
        let text = &self.text[start..self.at];
        if literal {
            // Converting decimal digits takes time that grows faster than their number.
            if digits > MAX_INT_DIGITS {
                return Err(AnswerRefusal::TooManyDigits);
            }
            if let Ok(i) = text.parse::<i64>() {
                return Ok(MontyNode::Int(i));
            }
            let big: BigInt = text.parse().map_err(|_| AnswerRefusal::Invalid)?;
            return Ok(MontyNode::BigInt(big));
        }
        let x: f64 = text.parse().map_err(|_| AnswerRefusal::Invalid)?;
        if x.fract() == 0.0 && (-TWO_POW_63..TWO_POW_63).contains(&x) {
            // Integral and within i64, so the cast is exact (`-0` becomes 0).
            return Ok(MontyNode::Int(x as i64));
        }
        Ok(MontyNode::Float(x))
    }

    /// `true`, `false` or `null`.
    fn literal(&mut self) -> Result<MontyNode, AnswerRefusal> {
        let rest = &self.bytes[self.at..];
        let (node, len) = if rest.starts_with(b"true") {
            (MontyNode::Bool(true), 4)
        } else if rest.starts_with(b"false") {
            (MontyNode::Bool(false), 5)
        } else if rest.starts_with(b"null") {
            (MontyNode::None, 4)
        } else {
            return Err(AnswerRefusal::Invalid);
        };
        self.at += len;
        Ok(node)
    }

    /// Skips ASCII digits and returns how many.
    fn digits(&mut self) -> usize {
        let n = self.bytes[self.at..]
            .iter()
            .take_while(|b| b.is_ascii_digit())
            .count();
        self.at += n;
        n
    }

    fn space(&mut self) {
        while matches!(self.peek(), Some(b' ' | b'\t' | b'\n' | b'\r')) {
            self.at += 1;
        }
    }

    fn peek(&self) -> Option<u8> {
        self.bytes.get(self.at).copied()
    }

    fn eat(&mut self, b: u8) -> bool {
        let found = self.peek() == Some(b);
        if found {
            self.at += 1;
        }
        found
    }

    fn expect(&mut self, b: u8) -> Result<(), AnswerRefusal> {
        if self.eat(b) {
            Ok(())
        } else {
            Err(AnswerRefusal::Invalid)
        }
    }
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
    use monty_types::{MontyObject, unstable};

    use super::{AnswerRefusal, array_index, from_json};

    fn read(text: &str) -> Result<MontyObject, AnswerRefusal> {
        from_json(text)
    }

    #[test]
    fn depth_is_counted_outside_strings() {
        let nested = |n: usize| format!("{}{}", "[".repeat(n), "]".repeat(n));
        assert!(read(&nested(512)).is_ok());
        assert_eq!(read(&nested(513)).err(), Some(AnswerRefusal::TooDeep));
        assert!(read(&format!("[\"{}\"]", "[".repeat(600))).is_ok());
        assert!(read(&format!("[\"\\\"{}\"]", "{".repeat(600))).is_ok());
    }

    #[test]
    fn integer_literals_are_capped_before_they_are_converted() {
        assert!(read(&"9".repeat(4300)).is_ok());
        assert!(read(&format!("-{}", "9".repeat(4300))).is_ok());
        assert_eq!(
            read(&"9".repeat(4301)).err(),
            Some(AnswerRefusal::TooManyDigits)
        );
        assert_eq!(
            read(&format!("[1, {}]", "1".repeat(3_000_000))).err(),
            Some(AnswerRefusal::TooManyDigits)
        );
        // Not integer literals: read as floats, however long.
        assert!(read(&format!("{}.5", "1".repeat(5000))).is_ok());
    }

    #[test]
    fn malformed_text_is_invalid() {
        for text in [
            "",
            "[",
            "[1,]",
            "{\"a\"}",
            "{\"a\":1,}",
            "01",
            "1.",
            "1e",
            "-",
            "tru",
            "\"\u{1}\"",
            "\"\\x\"",
            "\"\\u12\"",
            "1 2",
            "{1:2}",
        ] {
            assert_eq!(read(text).err(), Some(AnswerRefusal::Invalid), "{text:?}");
        }
    }

    #[test]
    fn surrogates() {
        let s = |text: &str| match unstable::root_node(&read(text).expect("reads")) {
            monty_types::unstable::MontyNode::String(s) => s.clone(),
            _ => String::new(),
        };
        assert_eq!(s(r#""\ud83d\ude00""#), "😀");
        assert_eq!(s(r#""\ud800""#), "\u{fffd}");
        assert_eq!(s(r#""\udc00x""#), "\u{fffd}x");
        assert_eq!(s(r#""\ud800\u0041""#), "\u{fffd}A");
        assert_eq!(s(r#""\ud800\ud800\udc00""#), "\u{fffd}\u{10000}");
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
