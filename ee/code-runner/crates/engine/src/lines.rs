// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! Lines of a script as steps report them.
//!
//! The engine runs the script with `\nresult\n` appended, so Monty and the type checker may point
//! past the script's last line: steps never do.

/// The lines of one script.
#[derive(Debug, Clone, Copy)]
pub(crate) struct Lines {
    /// The last line of the script: a trailing newline starts one more.
    last: u32,
}

impl Lines {
    pub(crate) fn new(script: &str) -> Self {
        let newlines = script.bytes().filter(|b| *b == b'\n').count();
        Self {
            last: u32::try_from(newlines).map_or(u32::MAX, |n| n.saturating_add(1)),
        }
    }

    /// The line of the appended `result`.
    pub(crate) fn result(self) -> u64 {
        u64::from(self.last) + 1
    }

    /// Keeps a line inside the script: an error at its end may point past it.
    pub(crate) fn clamp(self, line: u64) -> u32 {
        u32::try_from(line.clamp(1, u64::from(self.last))).unwrap_or(self.last)
    }

    /// The line of a UTF-8 byte offset into `source`.
    pub(crate) fn at(self, source: &str, offset: usize) -> u32 {
        let before = &source.as_bytes()[..offset.min(source.len())];
        let newlines = before.iter().filter(|b| **b == b'\n').count();
        self.clamp(
            u64::try_from(newlines)
                .unwrap_or(u64::MAX)
                .saturating_add(1),
        )
    }
}

#[cfg(test)]
mod tests {
    use super::Lines;

    #[test]
    fn a_trailing_newline_starts_a_line() {
        assert_eq!(Lines::new("result = 1\n").result(), 3);
        assert_eq!(Lines::new("result = 1").result(), 2);
    }

    #[test]
    fn lines_stay_inside_the_script() {
        let l = Lines::new("a\nb");
        assert_eq!((l.clamp(0), l.clamp(2), l.clamp(9)), (1, 2, 2));
        let source = "s = \"é\"\nx = f()\nresult\n";
        assert_eq!(l.at(source, source.find('x').unwrap_or(0)), 2);
        assert_eq!(l.at(source, usize::MAX), 2);
    }
}
