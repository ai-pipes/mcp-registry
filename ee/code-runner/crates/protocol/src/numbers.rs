// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! Numbers as JavaScript writes them.
//!
//! The TypeScript runner sent every float through `JSON.stringify`, and the gateway checks answers
//! against JSON Schema: `2.0` went as `2`, `-0.0` as `0`, `1e300` as `1e+300`. This keeps that form.

/// A finite number as ECMAScript's Number::toString writes it (shortest round trip, exponent form
/// from 1e21 up and below 1e-6, `-0` as `0`). Not finite: `NaN`, `Infinity` or `-Infinity`.
#[must_use]
pub fn json_number(v: f64) -> String {
    if v == 0.0 {
        // -0 as well: JSON.stringify(-0) is "0".
        return "0".to_owned();
    }
    ryu_js::Buffer::new().format(v).to_owned()
}
