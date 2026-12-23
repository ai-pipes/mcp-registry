// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! How a run that did not end with a result failed: the kind, message and line of its step.
//!
//! A port of the TypeScript runner's `#failure`, `#typing` and `raisedAnew` (engine.ts), with the
//! same rules in the same order. The regular expressions there are written out by hand here, with
//! JavaScript's meaning of `\s`, `\p{L}` and `\p{N}`.

use code_runner_protocol::{FailKind, LimitName, Step};
use monty_types::{ExcType, MontyException, StackFrame};
use unicode_general_category::{GeneralCategory, get_general_category};

use crate::lines::Lines;

/// Messages longer than this many code points are cut (the schema counts them so).
const MAX_MESSAGE: usize = 2000;
pub(crate) const NO_RESULT: &str =
    "The script must assign its answer to result, as in: result = {...}";
pub(crate) const STOPPED: &str = "The script's process stopped.";

/// A failed step; the message is cut to 2000 code points.
pub(crate) fn failed(
    kind: FailKind,
    message: &str,
    line: Option<u32>,
    limit: Option<LimitName>,
) -> Step {
    let message = match message.char_indices().nth(MAX_MESSAGE) {
        Some((end, _)) => message[..end].to_owned(),
        None => message.to_owned(),
    };
    Step::Failed {
        kind,
        message,
        line,
        limit,
    }
}

/// `Type: message`, or the type alone for an empty message (the binding's `display('type-msg')`).
fn type_msg(e: &MontyException) -> String {
    match e.message().unwrap_or_default() {
        "" => e.exc_type().to_string(),
        message => format!("{}: {message}", e.exc_type()),
    }
}

/// The failed step for an exception Monty raised. `tool_error` is the message of the last failed
/// answer, when the last answer failed.
pub(crate) fn failure(
    e: &MontyException,
    source: &str,
    lines: Lines,
    tool_error: Option<&str>,
) -> Step {
    match e.exc_type() {
        // The JavaScript binding makes every SyntaxError a MontySyntaxError.
        ExcType::SyntaxError => {
            let line = first_line_number(&e.to_string()).map(|l| lines.clamp(l));
            failed(FailKind::Syntax, &type_msg(e), line, None)
        }
        ExcType::TimeoutError => failed(
            FailKind::Limit,
            &type_msg(e),
            None,
            Some(LimitName::CpuTime),
        ),
        ExcType::MemoryError => {
            failed(FailKind::Limit, &type_msg(e), None, Some(LimitName::Memory))
        }
        exc_type => {
            let frame = e.traceback().last();
            let line = frame.map(|f| u64::from(f.start.line));
            if exc_type == ExcType::NameError && line == Some(lines.result()) {
                return failed(FailKind::Runtime, NO_RESULT, None, None);
            }
            let at = line.map(|l| lines.clamp(l));
            let message = e.message().unwrap_or_default();
            if exc_type == ExcType::RuntimeError
                && tool_error == Some(message)
                && !raised_anew(frame, source)
            {
                return failed(FailKind::Tool, message, at, None);
            }
            failed(FailKind::Runtime, &type_msg(e), at, None)
        }
    }
}

/// The step for the type checker's diagnostics. The checker reports syntax errors too; a report on
/// the appended line is about `result`.
pub(crate) fn typing(text: &str, lines: Lines) -> Step {
    let all: Vec<(&str, Option<u64>)> = text
        .split('\n')
        .filter(|d| !d.is_empty())
        .map(|d| (d, diagnostic_line(d)))
        .collect();
    if let Some((d, line)) = all
        .iter()
        .find(|(d, _)| d.contains("error[invalid-syntax]"))
    {
        return failed(FailKind::Syntax, d, line.map(|l| lines.clamp(l)), None);
    }
    match all.iter().find(|(_, line)| *line != Some(lines.result())) {
        Some((d, line)) => failed(FailKind::Type, d, line.map(|l| lines.clamp(l)), None),
        None if !all.is_empty() => failed(FailKind::Runtime, NO_RESULT, None, None),
        None => failed(FailKind::Type, text, None, None),
    }
}

/// The line of a diagnostic, as `/^[^:\n]*:(\d+):\d+: /` reads it: `main.py:3:5: error...` → 3.
fn diagnostic_line(d: &str) -> Option<u64> {
    let rest = &d[d.find(':')? + 1..];
    let (line, rest) = split_digits(rest)?;
    let (_, rest) = split_digits(rest.strip_prefix(':')?)?;
    rest.starts_with(": ").then(|| parse_line(line))
}

/// The number after the first `line ` in a traceback, as `/line (\d+)/` reads it.
fn first_line_number(text: &str) -> Option<u64> {
    text.match_indices("line ")
        .find_map(|(i, m)| split_digits(&text[i + m.len()..]))
        .map(|(digits, _)| parse_line(digits))
}

/// Splits off the ASCII digits a string starts with, if any.
fn split_digits(s: &str) -> Option<(&str, &str)> {
    let n = s.bytes().take_while(u8::is_ascii_digit).count();
    (n > 0).then(|| s.split_at(n))
}

/// A line number: too large a number is past every line.
fn parse_line(digits: &str) -> u64 {
    digits.parse().unwrap_or(u64::MAX)
}

/// Whether the error ended the script at a raise statement that made a new error:
/// `raise RuntimeError(str(e))`, `raise X from e`. The error a failed answer raised ends it at the
/// call that got the answer (or at the call of the function that made it, also inside the argument
/// of a raise), or, raised again as it is, at `raise e` (`from` or not) or, for a bare `raise`, at
/// its except clause. Monty keeps no chain of causes, so the source just before the innermost frame
/// is all that tells them apart: a new error starts right after `raise` or `from`. An error made
/// earlier and raised by name (`err = RuntimeError(str(e)); raise err`) reads as one raised again.
fn raised_anew(frame: Option<&StackFrame>, source: &str) -> bool {
    let Some(frame) = frame else {
        return false;
    };
    // The frame's line from the script; its columns count code points from the line's start.
    let lines: Vec<&str> = source.split('\n').collect();
    let number = i64::from(frame.start.line);
    let Some(line) = usize::try_from(number - 1).ok().and_then(|i| lines.get(i)) else {
        return false;
    };
    let chars: Vec<char> = line.chars().collect();
    let column = i64::from(frame.start.column);
    // The statement up to the frame, over the lines it continues (`\` or an open bracket).
    let mut before = js_slice(&chars, 0, column - 1);
    let mut n = number - 1;
    while n >= 1 && before.chars().all(|c| js_space(c) || c == '(') {
        let previous = usize::try_from(n - 1)
            .ok()
            .and_then(|i| lines.get(i))
            .map_or("", |l| l.trim_end_matches(js_space));
        if !previous.ends_with('\\') && !previous.ends_with('(') {
            break;
        }
        // What `before` held is only whitespace and `(`, which neither the loop's test nor `head`
        // looks past, so the previous line replaces it: each line is read once.
        before = format!("{} ", previous.strip_suffix('\\').unwrap_or(previous));
        n -= 1;
    }
    let head = before.trim_end_matches(|c| js_space(c) || c == '(');
    if raises_name_from(head) {
        return false; // `raise e from None`
    }
    if ends_with_word(head, "from", &[';', ':', ')']) {
        return true;
    }
    if !ends_with_word(head, "raise", &[';', ':']) {
        return false;
    }
    // `raise e`: the frame is the name alone, right after the keyword.
    let raised = if frame.start.line == frame.end.line {
        js_slice(&chars, column - 1, i64::from(frame.end.column) - 1)
    } else {
        String::new()
    };
    !is_name(&raised)
}

/// `/(^|[\s;:])raise\s+NAME\s+from$/u`.
fn raises_name_from(head: &str) -> bool {
    let Some(h) = head.strip_suffix("from") else {
        return false;
    };
    let Some(t) = strip_spaces(h) else {
        return false;
    };
    let start = t
        .char_indices()
        .rev()
        .take_while(|(_, c)| is_word(*c))
        .last()
        .map_or(t.len(), |(i, _)| i);
    if !is_name(&t[start..]) {
        return false;
    }
    strip_spaces(&t[..start]).is_some_and(|r| ends_with_word(r, "raise", &[';', ':']))
}

/// The string without its trailing whitespace, when it has some (`\s+$`).
fn strip_spaces(s: &str) -> Option<&str> {
    let t = s.trim_end_matches(js_space);
    (t.len() < s.len()).then_some(t)
}

/// `/(^|[\s<after>])<word>$/u`: the string ends with the word, which starts it or follows
/// whitespace or one of `after`.
fn ends_with_word(s: &str, word: &str, after: &[char]) -> bool {
    s.strip_suffix(word).is_some_and(|p| {
        p.chars()
            .next_back()
            .is_none_or(|c| js_space(c) || after.contains(&c))
    })
}

/// `/^[\p{L}_][\p{L}\p{N}_]*$/u`.
fn is_name(s: &str) -> bool {
    let mut chars = s.chars();
    chars.next().is_some_and(|c| c == '_' || is_letter(c)) && chars.all(is_word)
}

fn is_word(c: char) -> bool {
    c == '_' || is_letter(c) || is_number(c)
}

/// `\p{L}`.
fn is_letter(c: char) -> bool {
    matches!(
        get_general_category(c),
        GeneralCategory::UppercaseLetter
            | GeneralCategory::LowercaseLetter
            | GeneralCategory::TitlecaseLetter
            | GeneralCategory::ModifierLetter
            | GeneralCategory::OtherLetter
    )
}

/// `\p{N}`.
fn is_number(c: char) -> bool {
    matches!(
        get_general_category(c),
        GeneralCategory::DecimalNumber
            | GeneralCategory::LetterNumber
            | GeneralCategory::OtherNumber
    )
}

/// JavaScript's `\s`, which `trimEnd` also strips: WhiteSpace and LineTerminator.
fn js_space(c: char) -> bool {
    matches!(
        c,
        '\t' | '\n' | '\u{b}' | '\u{c}' | '\r' | ' ' | '\u{a0}' | '\u{1680}' | '\u{2000}'
            ..='\u{200a}'
                | '\u{2028}'
                | '\u{2029}'
                | '\u{202f}'
                | '\u{205f}'
                | '\u{3000}'
                | '\u{feff}'
    )
}

/// `Array.prototype.slice(start, end).join('')`: negative indices count from the end.
fn js_slice(chars: &[char], start: i64, end: i64) -> String {
    let len = i64::try_from(chars.len()).unwrap_or(i64::MAX);
    let at =
        |i: i64| usize::try_from(if i < 0 { (len + i).max(0) } else { i.min(len) }).unwrap_or(0);
    let (start, end) = (at(start), at(end));
    if end <= start {
        String::new()
    } else {
        chars[start..end].iter().collect()
    }
}

#[cfg(test)]
mod tests {
    use super::{
        diagnostic_line, ends_with_word, first_line_number, is_name, js_slice, raises_name_from,
    };

    #[test]
    fn diagnostics_give_their_line() {
        assert_eq!(diagnostic_line("main.py:3:5: error[x] y"), Some(3));
        assert_eq!(diagnostic_line("main.py:3:5 error"), None);
        assert_eq!(diagnostic_line("main.py:3: error"), None);
        assert_eq!(diagnostic_line("no colon"), None);
        assert_eq!(
            first_line_number("File \"main.py\", line 12, in <module>"),
            Some(12)
        );
        assert_eq!(first_line_number("line x, line 4"), Some(4));
    }

    #[test]
    fn source_patterns_read_as_the_typescript_ones() {
        assert!(raises_name_from("raise e from"));
        assert!(raises_name_from("x = 1; raise e_1 from"));
        assert!(!raises_name_from("raise e.x from"));
        assert!(!raises_name_from("raise f(e) from"));
        assert!(!raises_name_from("raisee from"));
        assert!(ends_with_word("x) from", "from", &[';', ':', ')']));
        assert!(!ends_with_word("xfrom", "from", &[';', ':', ')']));
        assert!(ends_with_word("raise", "raise", &[]));
        assert!(
            is_name("é_1") && is_name("_") && !is_name("1a") && !is_name("") && !is_name("a.b")
        );
        let chars: Vec<char> = "abc".chars().collect();
        assert_eq!(js_slice(&chars, 0, -1), "ab");
        assert_eq!(js_slice(&chars, 1, 9), "bc");
        assert_eq!(js_slice(&chars, 2, 1), "");
    }
}
