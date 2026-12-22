// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The gateway's bearer token and the licence check on starts.

use std::sync::Arc;

use axum::http::{HeaderMap, HeaderValue};
use sha2::{Digest, Sha256};
use subtle::ConstantTimeEq;

/// The token every `/v1/` request must carry, kept as its SHA-256 only.
pub struct Token([u8; 32]);

impl Token {
    #[must_use]
    pub fn new(token: &str) -> Self {
        Self(Sha256::digest(token.as_bytes()).into())
    }

    /// Whether `Authorization` is exactly `Bearer ` and the token, compared in constant time.
    #[must_use]
    pub fn authorized(&self, headers: &HeaderMap) -> bool {
        let Some(h) = headers.get(axum::http::header::AUTHORIZATION) else {
            return false;
        };
        let h = text(h);
        let Some(token) = h.strip_prefix("Bearer ") else {
            return false;
        };
        let digest: [u8; 32] = Sha256::digest(token.as_bytes()).into();
        digest.ct_eq(&self.0).into()
    }
}

/// A header value as Node read it: each byte one character (Latin-1).
#[must_use]
pub fn text(v: &HeaderValue) -> String {
    v.as_bytes().iter().copied().map(char::from).collect()
}

/// The licence header of a request, its repeats joined with `, ` as Node joined them.
#[must_use]
pub fn licence_header(headers: &HeaderMap) -> Option<String> {
    let all: Vec<String> = headers
        .get_all("x-mcp-registry-licence")
        .iter()
        .map(text)
        .collect();
    (!all.is_empty()).then(|| all.join(", "))
}

/// What the licence check says of a key.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Verdict {
    Ok,
    Missing,
    Invalid,
    NoFeature,
    Expired,
}

impl Verdict {
    #[must_use]
    pub fn as_str(self) -> &'static str {
        match self {
            Self::Ok => "ok",
            Self::Missing => "missing",
            Self::Invalid => "invalid",
            Self::NoFeature => "no_feature",
            Self::Expired => "expired",
        }
    }
}

/// Judges the licence header of a start (`None` when there is none).
pub type Licence = Arc<dyn Fn(Option<&str>) -> Verdict + Send + Sync>;

/// The check until the issuer's keys are built in (Task 5): no key is `missing`, any other is
/// `invalid`, so nothing runs unlicensed.
#[must_use]
pub fn no_keys() -> Licence {
    Arc::new(|key| match key {
        None | Some("") => Verdict::Missing,
        Some(_) => Verdict::Invalid,
    })
}

#[cfg(test)]
mod tests {
    use axum::http::{HeaderMap, HeaderValue, header::AUTHORIZATION};

    use super::{Token, Verdict, licence_header, no_keys};

    #[test]
    fn the_token_is_bearer_exactly() {
        let token = Token::new("a-test-token-of-at-least-32-bytes!!");
        let with = |value: &[u8]| {
            let mut h = HeaderMap::new();
            h.insert(
                AUTHORIZATION,
                HeaderValue::from_bytes(value).expect("a header"),
            );
            token.authorized(&h)
        };
        assert!(with(b"Bearer a-test-token-of-at-least-32-bytes!!"));
        assert!(!with(b"bearer a-test-token-of-at-least-32-bytes!!"));
        assert!(!with(b"Bearer  a-test-token-of-at-least-32-bytes!!"));
        assert!(!with(b"Bearer a-test-token-of-at-least-32-bytes!!x"));
        assert!(!with(b"a-test-token-of-at-least-32-bytes!!"));
        assert!(!token.authorized(&HeaderMap::new()));
    }

    #[test]
    fn repeated_licence_headers_are_joined() {
        let mut h = HeaderMap::new();
        assert_eq!(licence_header(&h), None);
        h.append("X-MCP-Registry-Licence", HeaderValue::from_static("a"));
        h.append("x-mcp-registry-licence", HeaderValue::from_static("b"));
        assert_eq!(licence_header(&h).as_deref(), Some("a, b"));
    }

    #[test]
    fn without_keys_nothing_is_licensed() {
        let judge = no_keys();
        assert_eq!(judge(None), Verdict::Missing);
        assert_eq!(judge(Some("")), Verdict::Missing);
        assert_eq!(judge(Some("mrl1.e30.AAAA")), Verdict::Invalid);
    }
}
