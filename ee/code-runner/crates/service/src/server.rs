// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The runner's HTTP service: the protocol of design 8, as the TypeScript runner answered it.
//! Only the gateway opens requests. Error bodies are `{"error": text}` and hold no value of the
//! request; every answer carries the load.
//!
//! The connections are the service's own (`conn`). The work of a request runs in a task of its
//! own: a client that goes away mid-request drops the answer, never the work, so no run is left half
//! claimed and no slot half freed.

use std::sync::Arc;

use axum::{
    Router,
    body::Body,
    extract::{Request, State},
    http::{HeaderValue, Method, StatusCode, header},
    response::Response,
};
use code_runner_protocol::check::{parse_resume, parse_start};
use http_body_util::BodyExt;
use tokio::{net::TcpListener, sync::watch, time::Instant};

pub use crate::conn::Timeouts;
use crate::{
    auth::{Licence, Token, Verdict, licence_header},
    conn::{self, Ctx, Cut, lock},
    log::{Log, Val},
    metrics::{Metrics, Refused},
    procs::Procs,
    runs::{Claim, Resumed, Runs, Started},
};

const START_LIMIT: usize = 8 << 20;
/// A tool answer is at most 2 MiB (MaxAnswerBytes in ee/modules/codemode/infra/validator.go). The
/// gateway's encoding/json escapes U+2028 and U+2029, three bytes each, to six: the worst case is
/// 4 MiB plus the envelope.
const RESUME_LIMIT: usize = 7 << 20;
const LOAD_HEADER: &str = "x-code-runner-load";

/// Serves the protocol on `listener` until `shutdown` turns true.
pub(crate) async fn serve(listener: TcpListener, app: Arc<App>, shutdown: watch::Receiver<bool>) {
    let router = Router::new()
        .fallback(route)
        .layer(axum::middleware::map_response_with_state(
            Arc::clone(&app),
            with_load,
        ))
        .with_state(Arc::clone(&app));
    let max = crate::procs::connections(app.runs.workers());
    conn::accept(listener, router, app.timeouts, max, shutdown).await;
}

/// What every request handler shares.
pub(crate) struct App {
    pub(crate) runs: Arc<Runs<Procs>>,
    pub(crate) token: Token,
    pub(crate) licence: Licence,
    pub(crate) metrics: Arc<Metrics>,
    pub(crate) log: Log,
    pub(crate) health: String,
    pub(crate) timeouts: Timeouts,
}

impl App {
    /// The load every answer reports: a stopping runner reports itself full, so gateways that pick
    /// the less busy runner pass it by.
    fn load(&self) -> String {
        let workers = self.runs.workers();
        if self.runs.draining() {
            format!("{workers}/{workers}")
        } else {
            format!("{}/{workers}", self.runs.busy())
        }
    }
}

/// Every answer carries the load, as it is once the answer is made.
async fn with_load(State(app): State<Arc<App>>, mut res: Response) -> Response {
    if let Ok(v) = HeaderValue::from_str(&app.load()) {
        res.headers_mut().insert(LOAD_HEADER, v);
    }
    res
}

/// Runs the request in a task of its own and waits for it. A task that panicked is logged, by its
/// class only (the panic's text could hold a value of the request), and answered 500.
async fn route(State(app): State<Arc<App>>, req: Request) -> Response {
    let log = app.log.clone();
    tokio::spawn(answer(app, req)).await.unwrap_or_else(|e| {
        let class = if e.is_panic() { "panic" } else { "cancelled" };
        log.event("request failed", &[("error", Val::Str(class))]);
        fail(StatusCode::INTERNAL_SERVER_ERROR, "internal error")
    })
}

fn json(status: StatusCode, body: String) -> Response {
    let mut res = Response::new(Body::from(body));
    *res.status_mut() = status;
    res.headers_mut().insert(
        header::CONTENT_TYPE,
        HeaderValue::from_static("application/json"),
    );
    res
}

fn fail(status: StatusCode, text: &str) -> Response {
    let text = serde_json::to_string(text).unwrap_or_else(|_| "\"\"".to_owned());
    json(status, format!(r#"{{"error":{text}}}"#))
}

fn cut() -> Response {
    let mut res = Response::new(Body::empty());
    res.extensions_mut().insert(Cut);
    res
}

/// How reading a body ended.
enum Read {
    Body(Vec<u8>),
    TooLarge,
    /// The client went away before the end.
    Gone,
    /// The request is past its deadline.
    Late,
}

/// Reads a body of at most `limit` bytes. A larger one is read to its end and dropped (nothing of
/// it kept), so the client gets the 413.
async fn read_body(mut body: Body, limit: usize, declared: Option<u64>, deadline: Instant) -> Read {
    let mut kept = Vec::new();
    let mut size = 0usize;
    let mut over = declared.is_some_and(|n| n > limit as u64);
    loop {
        let frame = match tokio::time::timeout_at(deadline, body.frame()).await {
            Err(_) => return Read::Late,
            Ok(None) => break,
            Ok(Some(Err(_))) => return Read::Gone,
            Ok(Some(Ok(frame))) => frame,
        };
        let Ok(data) = frame.into_data() else {
            continue;
        };
        size = size.saturating_add(data.len());
        if size > limit {
            over = true;
            kept = Vec::new();
        }
        if !over {
            kept.extend_from_slice(&data);
        }
    }
    if over {
        Read::TooLarge
    } else {
        Read::Body(kept)
    }
}

/// Answers once the body (not wanted) is read and dropped, so the client, still sending it, gets
/// the answer and not a broken connection. The request deadline bounds the wait.
async fn refuse(body: Body, ctx: &Ctx, status: StatusCode, text: &str) -> Response {
    match read_body(body, 0, None, ctx.deadline).await {
        Read::Late => cut(),
        _ => fail(status, text),
    }
}

/// Answers before the body is read, and drops the body as it comes without keeping it; the
/// connection is busy until it has come.
fn answer_now(body: Body, ctx: &Ctx, status: StatusCode, text: &str) -> Response {
    let in_flight = lock(&ctx.in_flight).take();
    let deadline = ctx.deadline;
    tokio::spawn(async move {
        let _ = read_body(body, 0, None, deadline).await;
        drop(in_flight);
    });
    fail(status, text)
}

async fn answer(app: Arc<App>, req: Request) -> Response {
    let (parts, body) = req.into_parts();
    let Some(ctx) = parts.extensions.get::<Ctx>().cloned() else {
        return fail(StatusCode::INTERNAL_SERVER_ERROR, "internal error");
    };
    let res = respond(&app, parts, body, &ctx).await;
    // The answer is made: the connection waits for nothing else of this request.
    drop(lock(&ctx.in_flight).take());
    res
}

async fn respond(
    app: &Arc<App>,
    parts: axum::http::request::Parts,
    body: Body,
    ctx: &Ctx,
) -> Response {
    let path = parts.uri.path();
    let method = &parts.method;
    if method == Method::GET && path == "/healthz" {
        return json(StatusCode::OK, app.health.clone());
    }
    if method == Method::GET && path == "/readyz" {
        if app.runs.draining() {
            return fail(StatusCode::SERVICE_UNAVAILABLE, "the runner is stopping");
        }
        let body = format!(
            r#"{{"busy":{},"workers":{}}}"#,
            app.runs.busy(),
            app.runs.workers()
        );
        return json(StatusCode::OK, body);
    }
    if method == Method::GET && path == "/metrics" {
        let mut res = Response::new(Body::from(
            app.metrics.render(app.runs.busy(), app.runs.workers()),
        ));
        res.headers_mut().insert(
            header::CONTENT_TYPE,
            HeaderValue::from_static("text/plain; version=0.0.4; charset=utf-8"),
        );
        return res;
    }
    if !path.starts_with("/v1/") {
        return answer_now(body, ctx, StatusCode::NOT_FOUND, "not found");
    }
    if !app.token.authorized(&parts.headers) {
        return refuse(body, ctx, StatusCode::UNAUTHORIZED, "unauthorized").await;
    }
    if method == Method::POST && path == "/v1/runs" {
        return start(app, &parts, body, ctx).await;
    }
    let segments: Vec<&str> = path["/v1/".len()..].split('/').collect();
    match (method, segments.as_slice()) {
        (&Method::POST, ["runs", id, "resume"]) if !id.is_empty() => match decode(id) {
            Some(id) => resume(app, &id, &parts, body, ctx).await,
            None => refuse(body, ctx, StatusCode::NOT_FOUND, "unknown run").await,
        },
        (&Method::DELETE, ["runs", id]) if !id.is_empty() => {
            // The run stops in the background: a resume in flight ends first.
            let id = decode(id).unwrap_or_default();
            let runs = Arc::clone(&app.runs);
            tokio::spawn(async move { runs.cancel(&id).await });
            let mut res = Response::new(Body::empty());
            *res.status_mut() = StatusCode::NO_CONTENT;
            res
        }
        _ => answer_now(body, ctx, StatusCode::NOT_FOUND, "not found"),
    }
}

fn declared(parts: &axum::http::request::Parts) -> Option<u64> {
    parts
        .headers
        .get(header::CONTENT_LENGTH)
        .and_then(|v| v.to_str().ok())
        .and_then(|v| v.parse().ok())
}

async fn start(
    app: &Arc<App>,
    parts: &axum::http::request::Parts,
    body: Body,
    ctx: &Ctx,
) -> Response {
    let verdict = (app.licence)(licence_header(&parts.headers).as_deref());
    if verdict != Verdict::Ok {
        app.metrics.refused(Refused::Licence);
        let reason = format!("licence {}", verdict.as_str());
        app.log.event(
            "start refused",
            &[("status", Val::Num(403)), ("reason", Val::Str(&reason))],
        );
        let text = format!("licence: {}", verdict.as_str());
        return refuse(body, ctx, StatusCode::FORBIDDEN, &text).await;
    }
    if app.runs.draining() || app.runs.busy() >= app.runs.workers() {
        app.metrics.refused(Refused::Busy);
        return refuse(body, ctx, StatusCode::TOO_MANY_REQUESTS, busy_text(app)).await;
    }
    let bytes = match read_body(body, START_LIMIT, declared(parts), ctx.deadline).await {
        Read::Body(bytes) => bytes,
        Read::TooLarge => {
            let text = format!("the body is larger than {START_LIMIT} bytes");
            return fail(StatusCode::PAYLOAD_TOO_LARGE, &text);
        }
        Read::Gone => return fail(StatusCode::BAD_REQUEST, "the body did not arrive"),
        Read::Late => return cut(),
    };
    let m = match parse_start(&bytes) {
        Ok(m) => m,
        Err(invalid) => return fail(StatusCode::BAD_REQUEST, &invalid.text),
    };
    match app.runs.start(m).await {
        Started::Busy | Started::Draining => {
            app.metrics.refused(Refused::Busy);
            fail(StatusCode::TOO_MANY_REQUESTS, busy_text(app))
        }
        Started::Exists => fail(StatusCode::CONFLICT, "the run id is in use"),
        Started::Step(step) => {
            app.metrics.started();
            json(StatusCode::OK, step.text)
        }
    }
}

fn busy_text(app: &App) -> &'static str {
    if app.runs.draining() {
        "the runner is stopping"
    } else {
        "no free worker"
    }
}

async fn resume(
    app: &Arc<App>,
    id: &str,
    parts: &axum::http::request::Parts,
    body: Body,
    ctx: &Ctx,
) -> Response {
    // The run is claimed before its body is read: a body is held only for a paused run, one at a
    // time, so bodies in flight stay below workers × the resume limit.
    match app.runs.claim(id) {
        Claim::Unknown => return answer_now(body, ctx, StatusCode::NOT_FOUND, "unknown run"),
        Claim::Conflict => {
            let text = "another resume of the run is in progress";
            return answer_now(body, ctx, StatusCode::CONFLICT, text);
        }
        Claim::Ok => {}
    }
    let bytes = match read_body(body, RESUME_LIMIT, declared(parts), ctx.deadline).await {
        Read::Body(bytes) => bytes,
        other => {
            app.runs.release(id);
            return match other {
                Read::TooLarge => {
                    let text = format!("the body is larger than {RESUME_LIMIT} bytes");
                    fail(StatusCode::PAYLOAD_TOO_LARGE, &text)
                }
                Read::Late => cut(),
                _ => fail(StatusCode::BAD_REQUEST, "the body did not arrive"),
            };
        }
    };
    let r = match parse_resume(&bytes) {
        Ok(r) => r,
        Err(invalid) => {
            app.runs.release(id);
            return fail(StatusCode::BAD_REQUEST, &invalid.text);
        }
    };
    drop(bytes);
    match app.runs.resume(id, r, true).await {
        Resumed::Unknown => fail(StatusCode::NOT_FOUND, "unknown run"),
        Resumed::Conflict => fail(StatusCode::CONFLICT, "the run waits for another seq"),
        Resumed::Step(step) => json(StatusCode::OK, step.text),
    }
}

/// A path segment with its percent-encoding decoded, as `decodeURIComponent` did; `None` when the
/// encoding or the UTF-8 it makes is invalid.
fn decode(segment: &str) -> Option<String> {
    let bytes = segment.as_bytes();
    let mut out = Vec::with_capacity(bytes.len());
    let mut i = 0;
    while i < bytes.len() {
        if bytes[i] == b'%' {
            let hex = std::str::from_utf8(bytes.get(i + 1..i + 3)?).ok()?;
            if !hex.bytes().all(|b| b.is_ascii_hexdigit()) {
                return None;
            }
            out.push(u8::from_str_radix(hex, 16).ok()?);
            i += 3;
        } else {
            out.push(bytes[i]);
            i += 1;
        }
    }
    String::from_utf8(out).ok()
}

#[cfg(test)]
mod tests {
    use super::decode;

    #[test]
    fn segments_decode_as_decode_uri_component_did() {
        assert_eq!(decode("abc").as_deref(), Some("abc"));
        assert_eq!(decode("a%2Fb%41").as_deref(), Some("a/bA"));
        assert_eq!(decode("%C3%A9").as_deref(), Some("é"));
        assert_eq!(decode("%"), None);
        assert_eq!(decode("%4"), None);
        assert_eq!(decode("%G1"), None);
        assert_eq!(decode("%C3"), None);
    }
}
