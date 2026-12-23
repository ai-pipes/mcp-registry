// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! JSON text as `JSON.parse` reads it, into a flat tree that keeps where each value is in the text.
//!
//! Messages are untrusted, so they never go through `serde_json::Value`, whose number and raw-value
//! marker keys would be read as markers: here every key is data. One pass without recursion reads
//! any depth, and the tree is a flat list, so dropping it does not recurse either. What the
//! TypeScript runner's `JSON.parse` made of a text is kept: numbers as the nearest double (`1e400` is
//! infinite, `1.0` is 1), the last of equal keys wins at the place of the first, and a lone UTF-16
//! surrogate is U+FFFD.

use std::collections::HashMap;

/// A node of the tree; containers name their members by index.
#[derive(Debug)]
pub(crate) enum Node {
    Null,
    Bool(bool),
    Number(f64),
    String(String),
    Array(Vec<usize>),
    Object(Vec<(String, usize)>),
}

/// A JSON text read into nodes; the root is the last node.
pub(crate) struct Tree<'a> {
    pub(crate) text: &'a str,
    nodes: Vec<Node>,
    /// Where each node is in the text: `[start, end)`.
    spans: Vec<(usize, usize)>,
}

impl<'a> Tree<'a> {
    /// Reads `text`; `None` when it is not one JSON value.
    pub(crate) fn parse(text: &'a str) -> Option<Self> {
        let mut r = Reader {
            bytes: text.as_bytes(),
            text,
            at: 0,
            nodes: Vec::new(),
            spans: Vec::new(),
        };
        r.value()?;
        r.space();
        if r.at != r.bytes.len() {
            return None;
        }
        Some(Tree {
            text,
            nodes: r.nodes,
            spans: r.spans,
        })
    }

    pub(crate) fn root(&self) -> usize {
        self.nodes.len() - 1
    }

    pub(crate) fn node(&self, i: usize) -> &Node {
        &self.nodes[i]
    }

    /// The text of node `i`, as it came.
    pub(crate) fn source(&self, i: usize) -> &'a str {
        let (start, end) = self.spans[i];
        &self.text[start..end]
    }

    /// The member `name` of object node `i`.
    pub(crate) fn get(&self, i: usize, name: &str) -> Option<usize> {
        match &self.nodes[i] {
            Node::Object(entries) => entries.iter().find(|(k, _)| k == name).map(|(_, v)| *v),
            _ => None,
        }
    }

    /// Whether every number under node `i` is finite, as `JSON.stringify` could write it back.
    /// With `integers`, an integer literal (no fraction, no exponent) of at most `integers` digits
    /// counts as finite too, however far past a double's range it is.
    pub(crate) fn finite(&self, i: usize, integers: usize) -> bool {
        let mut stack = vec![i];
        while let Some(i) = stack.pop() {
            match &self.nodes[i] {
                Node::Number(x) if !x.is_finite() && !self.integer_literal(i, integers) => {
                    return false;
                }
                Node::Array(items) => stack.extend(items),
                Node::Object(entries) => stack.extend(entries.iter().map(|(_, v)| *v)),
                _ => {}
            }
        }
        true
    }

    /// Whether number node `i` is written as an integer of at most `digits` digits.
    fn integer_literal(&self, i: usize, digits: usize) -> bool {
        let text = self.source(i);
        let text = text.strip_prefix('-').unwrap_or(text);
        text.len() <= digits && text.bytes().all(|b| b.is_ascii_digit())
    }
}

/// An array or object still open, with where it started.
enum Open {
    Array(usize, Vec<usize>),
    Object(usize, Entries),
}

#[derive(Default)]
struct Entries {
    list: Vec<(String, usize)>,
    places: HashMap<String, usize>,
    key: String,
}

impl Entries {
    /// Sets the value of the current key: a key seen before keeps its place and takes the value.
    fn set(&mut self, value: usize) {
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
    bytes: &'a [u8],
    text: &'a str,
    at: usize,
    nodes: Vec<Node>,
    spans: Vec<(usize, usize)>,
}

impl Reader<'_> {
    fn push(&mut self, node: Node, start: usize) -> usize {
        self.nodes.push(node);
        self.spans.push((start, self.at));
        self.nodes.len() - 1
    }

    /// Reads one JSON value, containers without recursion.
    fn value(&mut self) -> Option<usize> {
        let mut open: Vec<Open> = Vec::new();
        loop {
            self.space();
            let start = self.at;
            let mut node = match self.peek()? {
                b'[' => {
                    self.at += 1;
                    self.space();
                    if !self.eat(b']') {
                        open.push(Open::Array(start, Vec::new()));
                        continue;
                    }
                    self.push(Node::Array(Vec::new()), start)
                }
                b'{' => {
                    self.at += 1;
                    self.space();
                    if !self.eat(b'}') {
                        let key = self.key()?;
                        open.push(Open::Object(
                            start,
                            Entries {
                                key,
                                ..Entries::default()
                            },
                        ));
                        continue;
                    }
                    self.push(Node::Object(Vec::new()), start)
                }
                b'"' => {
                    let s = self.string()?;
                    self.push(Node::String(s), start)
                }
                b'-' | b'0'..=b'9' => {
                    let n = self.number()?;
                    self.push(Node::Number(n), start)
                }
                _ => {
                    let n = self.literal()?;
                    self.push(n, start)
                }
            };
            loop {
                let Some(top) = open.last_mut() else {
                    return Some(node);
                };
                self.space();
                let (start, closed) = match top {
                    Open::Array(start, items) => {
                        items.push(node);
                        if self.eat(b',') {
                            break;
                        }
                        self.expect(b']')?;
                        (*start, Node::Array(std::mem::take(items)))
                    }
                    Open::Object(start, entries) => {
                        entries.set(node);
                        if self.eat(b',') {
                            self.space();
                            entries.key = self.key()?;
                            break;
                        }
                        self.expect(b'}')?;
                        (*start, Node::Object(std::mem::take(&mut entries.list)))
                    }
                };
                open.pop();
                node = self.push(closed, start);
            }
        }
    }

    fn key(&mut self) -> Option<String> {
        if self.peek() != Some(b'"') {
            return None;
        }
        let key = self.string()?;
        self.space();
        self.expect(b':')?;
        Some(key)
    }

    fn string(&mut self) -> Option<String> {
        self.at += 1;
        let mut out = String::new();
        let mut run = self.at;
        loop {
            match self.peek()? {
                b'"' => {
                    out.push_str(&self.text[run..self.at]);
                    self.at += 1;
                    return Some(out);
                }
                b'\\' => {
                    out.push_str(&self.text[run..self.at]);
                    self.at += 1;
                    let c = self.escape()?;
                    out.push(c);
                    run = self.at;
                }
                // Control characters must be escaped; bytes of multi-byte characters are >= 0x80,
                // so runs end on character boundaries.
                0x20.. => self.at += 1,
                _ => return None,
            }
        }
    }

    fn escape(&mut self) -> Option<char> {
        let c = self.peek()?;
        self.at += 1;
        Some(match c {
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
                if (0xD800..=0xDBFF).contains(&unit) {
                    // A pair only with a low surrogate right after it; alone, U+FFFD.
                    self.low_surrogate()
                        .and_then(|low| {
                            char::from_u32(
                                0x10000
                                    + ((u32::from(unit) - 0xD800) << 10)
                                    + (u32::from(low) - 0xDC00),
                            )
                        })
                        .unwrap_or(char::REPLACEMENT_CHARACTER)
                } else {
                    char::from_u32(u32::from(unit)).unwrap_or(char::REPLACEMENT_CHARACTER)
                }
            }
            _ => return None,
        })
    }

    fn low_surrogate(&mut self) -> Option<u16> {
        if self.bytes.get(self.at..self.at + 2) != Some(b"\\u") {
            return None;
        }
        let start = self.at;
        self.at += 2;
        match self.hex4() {
            Some(low @ 0xDC00..=0xDFFF) => Some(low),
            _ => {
                self.at = start;
                None
            }
        }
    }

    fn hex4(&mut self) -> Option<u16> {
        let digits = self.bytes.get(self.at..self.at + 4)?;
        if !digits.iter().all(u8::is_ascii_hexdigit) {
            return None;
        }
        self.at += 4;
        u16::from_str_radix(std::str::from_utf8(digits).ok()?, 16).ok()
    }

    /// A number as a double, as JavaScript reads it: the nearest one, infinite past its range.
    fn number(&mut self) -> Option<f64> {
        let start = self.at;
        self.eat(b'-');
        let digits = self.digits();
        if digits == 0 || (digits > 1 && self.bytes[self.at - digits] == b'0') {
            return None;
        }
        if self.eat(b'.') && self.digits() == 0 {
            return None;
        }
        if self.eat(b'e') || self.eat(b'E') {
            if !self.eat(b'+') {
                self.eat(b'-');
            }
            if self.digits() == 0 {
                return None;
            }
        }
        self.text[start..self.at].parse().ok()
    }

    fn literal(&mut self) -> Option<Node> {
        let rest = &self.bytes[self.at..];
        let (node, len) = if rest.starts_with(b"true") {
            (Node::Bool(true), 4)
        } else if rest.starts_with(b"false") {
            (Node::Bool(false), 5)
        } else if rest.starts_with(b"null") {
            (Node::Null, 4)
        } else {
            return None;
        };
        self.at += len;
        Some(node)
    }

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

    fn expect(&mut self, b: u8) -> Option<()> {
        self.eat(b).then_some(())
    }
}

/// The array index a key names: a canonical decimal below 2^32 - 1. JavaScript lists such keys of
/// an object first, in ascending order, before the others in the order they came.
pub(crate) fn array_index(k: &str) -> Option<u32> {
    if k.is_empty() || !k.bytes().all(|b| b.is_ascii_digit()) || (k.len() > 1 && k.starts_with('0'))
    {
        return None;
    }
    k.parse::<u32>().ok().filter(|i| *i != u32::MAX)
}

#[cfg(test)]
mod tests {
    use super::{Node, Tree};

    fn root_string(text: &str) -> String {
        let t = Tree::parse(text).expect("JSON");
        match t.node(t.root()) {
            Node::String(s) => s.clone(),
            other => panic!("{other:?}"),
        }
    }

    #[test]
    fn reads_what_json_parse_reads() {
        for bad in [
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
            "\u{feff}1",
            "NaN",
            "'a'",
        ] {
            assert!(Tree::parse(bad).is_none(), "{bad:?}");
        }
        for good in [" 1 ", "\t[1,\r\n2]", "-0", "1e400", "{\"a\":{\"a\":[]}}"] {
            assert!(Tree::parse(good).is_some(), "{good:?}");
        }
        assert_eq!(root_string(r#""\ud83d\ude00""#), "😀");
        assert_eq!(root_string(r#""\ud800""#), "\u{fffd}");
        assert_eq!(root_string(r#""\udc00x""#), "\u{fffd}x");
    }

    #[test]
    fn keeps_spans_numbers_and_the_last_of_equal_keys() {
        let t = Tree::parse(r#"{"a": [1, 2] , "b":1.0,"a" : {"x":1e400}}"#).expect("JSON");
        let a = t.get(t.root(), "a").expect("a");
        assert_eq!(t.source(a), r#"{"x":1e400}"#);
        assert!(!t.finite(a, 0));
        let b = t.get(t.root(), "b").expect("b");
        assert!(matches!(t.node(b), Node::Number(x) if *x == 1.0));
        match t.node(t.root()) {
            Node::Object(entries) => {
                let keys: Vec<&str> = entries.iter().map(|(k, _)| k.as_str()).collect();
                assert_eq!(keys, ["a", "b"]);
            }
            other => panic!("{other:?}"),
        }
    }

    #[test]
    fn integer_literals_past_a_double_may_count_as_finite() {
        let big = format!("1{}", "0".repeat(400));
        for (text, integers, finite) in [
            (big.clone(), 0, false),
            (big.clone(), 401, true),
            (big.clone(), 400, false),
            (format!("-{big}"), 401, true),
            (format!("[{big}]"), 401, true),
            (format!("{big}.0"), 4300, false),
            ("1e400".to_owned(), 4300, false),
            ("-1E+400".to_owned(), 4300, false),
            ("1.5".to_owned(), 0, true),
        ] {
            let t = Tree::parse(&text).expect("JSON");
            assert_eq!(
                t.finite(t.root(), integers),
                finite,
                "{integers} {text:.20}"
            );
        }
    }

    #[test]
    fn reads_any_depth() {
        let n = 100_000;
        let text = format!("{}{}", "[".repeat(n), "]".repeat(n));
        let t = Tree::parse(&text).expect("JSON");
        assert!(t.finite(t.root(), 0));
        assert_eq!(t.source(t.root()).len(), 2 * n);
    }
}
