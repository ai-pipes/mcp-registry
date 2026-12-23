// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).
//! The service's own connections: an accept loop over hyper's HTTP/1, for Node's timeouts. A
//! request must send its headers within `headers` of its first byte and all of itself within
//! `request`, and an idle connection is kept `keep_alive`, longer than the gateway keeps it.
//! (hyper's own header timeout also runs while a kept-alive connection is idle, and would close it.)

use std::{
    io,
    pin::Pin,
    sync::{Arc, Mutex, MutexGuard},
    task::{Context, Poll},
    time::Duration,
};

use axum::Router;
use hyper::service::Service as _;
use hyper_util::{
    rt::{TokioIo, TokioTimer},
    service::TowerToHyperService,
};
use tokio::{
    io::{AsyncRead, AsyncWrite, ReadBuf},
    net::{TcpListener, TcpStream},
    sync::{Notify, Semaphore, watch},
    task::JoinSet,
    time::Instant,
};

/// How long a client may take to send its headers and its whole request, and how long an idle
/// connection is kept.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Timeouts {
    pub headers: Duration,
    pub request: Duration,
    pub keep_alive: Duration,
}

impl Default for Timeouts {
    /// 10 s, 30 s and 65 s: longer than the gateway keeps its idle connections (30 s,
    /// idleConnTimeout in ee/modules/codemode/infra/runner/endpoints.go), so the gateway always
    /// closes first and never sends a request on a connection the runner has just closed.
    fn default() -> Self {
        Self {
            headers: Duration::from_secs(10),
            request: Duration::from_secs(30),
            keep_alive: Duration::from_secs(65),
        }
    }
}

pub(crate) fn lock<T>(m: &Mutex<T>) -> MutexGuard<'_, T> {
    m.lock().unwrap_or_else(std::sync::PoisonError::into_inner)
}

/// How long the connections of a stopping runner may take to finish the answers they owe.
const CLOSING: Duration = Duration::from_secs(2);

/// Serves `router` on the connections of `listener` until `shutdown` turns true, at most `max` at
/// once: past it, a connection is not accepted until another closes, and waits in the kernel's
/// backlog (security review M2: file descriptors are bounded). Then every connection finishes the
/// answer it owes, if any, and closes, within `CLOSING`; those still open after it are dropped.
pub(crate) async fn accept(
    listener: TcpListener,
    router: Router,
    timeouts: Timeouts,
    max: usize,
    mut shutdown: watch::Receiver<bool>,
) {
    let mut connections = JoinSet::new();
    let open = Arc::new(Semaphore::new(max));
    loop {
        // Ended connections are let go as they end.
        while connections.try_join_next().is_some() {}
        let permit = tokio::select! {
            permit = Arc::clone(&open).acquire_owned() => match permit {
                Ok(permit) => permit,
                Err(_) => break,
            },
            () = closed(&mut shutdown) => break,
        };
        let stream = tokio::select! {
            accepted = listener.accept() => match accepted {
                Ok((stream, _)) => stream,
                Err(_) => {
                    // Out of file descriptors, say: try again shortly.
                    tokio::time::sleep(Duration::from_millis(50)).await;
                    continue;
                }
            },
            () = closed(&mut shutdown) => break,
        };
        let _ = stream.set_nodelay(true);
        let serving = connection(stream, router.clone(), timeouts, shutdown.clone());
        connections.spawn(async move {
            serving.await;
            drop(permit);
        });
    }
    drop(listener);
    let _ = tokio::time::timeout(CLOSING, async {
        while connections.join_next().await.is_some() {}
    })
    .await;
    connections.shutdown().await;
}

/// Resolves once `shutdown` is true.
async fn closed(shutdown: &mut watch::Receiver<bool>) {
    let _ = shutdown.wait_for(|s| *s).await.map(drop);
}

/// The state of one connection, for its timeouts.
struct Conn {
    state: Mutex<ConnState>,
    changed: Notify,
}

struct ConnState {
    /// Requests whose answer or body is not done.
    in_flight: usize,
    /// When the first byte of the next request came, while its headers are awaited.
    began: Option<Instant>,
    /// When the connection last went idle.
    idle_since: Instant,
}

/// A request in flight on its connection; the connection is idle again once every one is dropped.
pub(crate) struct InFlight(Arc<Conn>);

impl Drop for InFlight {
    fn drop(&mut self) {
        let mut st = lock(&self.0.state);
        st.in_flight -= 1;
        if st.in_flight == 0 {
            st.idle_since = Instant::now();
        }
        drop(st);
        self.0.changed.notify_one();
    }
}

/// What a handler gets of its connection: when its request must be in, and its claim on the
/// connection (moved to whatever still reads the body after the answer).
#[derive(Clone)]
pub(crate) struct Ctx {
    pub(crate) deadline: Instant,
    pub(crate) in_flight: Arc<Mutex<Option<InFlight>>>,
}

/// Marks an answer that is no answer: the connection is cut (the request took too long).
#[derive(Clone, Copy)]
pub(crate) struct Cut;

async fn connection(
    stream: TcpStream,
    router: Router,
    timeouts: Timeouts,
    mut shutdown: watch::Receiver<bool>,
) {
    let conn = Arc::new(Conn {
        state: Mutex::new(ConnState {
            in_flight: 0,
            began: None,
            idle_since: Instant::now(),
        }),
        changed: Notify::new(),
    });
    let io = TokioIo::new(Tracked {
        inner: stream,
        conn: Arc::clone(&conn),
    });
    let entered = Arc::clone(&conn);
    let service =
        hyper::service::service_fn(move |mut req: hyper::Request<hyper::body::Incoming>| {
            let deadline = {
                let mut st = lock(&entered.state);
                st.in_flight += 1;
                st.began.take().unwrap_or_else(Instant::now) + timeouts.request
            };
            entered.changed.notify_one();
            let ctx = Ctx {
                deadline,
                in_flight: Arc::new(Mutex::new(Some(InFlight(Arc::clone(&entered))))),
            };
            req.extensions_mut().insert(ctx);
            let call = TowerToHyperService::new(router.clone()).call(req);
            async move {
                let Ok(res) = call.await;
                if res.extensions().get::<Cut>().is_some() {
                    return Err(io::Error::other("the request took too long"));
                }
                Ok::<_, io::Error>(res)
            }
        });
    let http = hyper::server::conn::http1::Builder::new()
        .timer(TokioTimer::new())
        // hyper's own header timer (30 s by default) also runs while a kept-alive connection is
        // idle, and would close it at the gateway's own idle timeout: the watchdog keeps time.
        .header_read_timeout(None)
        .keep_alive(true)
        .serve_connection(io, service);
    tokio::pin!(http);
    let mut closing = false;
    loop {
        tokio::select! {
            _ = http.as_mut() => return,
            () = watchdog(&conn, timeouts) => return,
            () = closed(&mut shutdown), if !closing => {
                // The answer in progress, if any, still goes out; then the connection closes.
                closing = true;
                http.as_mut().graceful_shutdown();
            }
        }
    }
}

/// Resolves when the connection is to be cut: headers not in within `headers` of their first
/// byte, or idle for `keep_alive`.
async fn watchdog(conn: &Conn, timeouts: Timeouts) {
    loop {
        let deadline = {
            let st = lock(&conn.state);
            if st.in_flight > 0 {
                None
            } else if let Some(began) = st.began {
                Some(began + timeouts.headers)
            } else {
                Some(st.idle_since + timeouts.keep_alive)
            }
        };
        match deadline {
            Some(deadline) if deadline <= Instant::now() => return,
            Some(deadline) => {
                tokio::select! {
                    () = tokio::time::sleep_until(deadline) => {}
                    () = conn.changed.notified() => {}
                }
            }
            None => conn.changed.notified().await,
        }
    }
}

/// A connection that notes the first byte of each request.
struct Tracked {
    inner: TcpStream,
    conn: Arc<Conn>,
}

impl AsyncRead for Tracked {
    fn poll_read(
        mut self: Pin<&mut Self>,
        cx: &mut Context<'_>,
        buf: &mut ReadBuf<'_>,
    ) -> Poll<io::Result<()>> {
        let before = buf.filled().len();
        let polled = Pin::new(&mut self.inner).poll_read(cx, buf);
        if buf.filled().len() > before {
            let mut st = lock(&self.conn.state);
            if st.in_flight == 0 && st.began.is_none() {
                st.began = Some(Instant::now());
                drop(st);
                self.conn.changed.notify_one();
            }
        }
        polled
    }
}

impl AsyncWrite for Tracked {
    fn poll_write(
        mut self: Pin<&mut Self>,
        cx: &mut Context<'_>,
        buf: &[u8],
    ) -> Poll<io::Result<usize>> {
        Pin::new(&mut self.inner).poll_write(cx, buf)
    }

    fn poll_flush(mut self: Pin<&mut Self>, cx: &mut Context<'_>) -> Poll<io::Result<()>> {
        Pin::new(&mut self.inner).poll_flush(cx)
    }

    fn poll_shutdown(mut self: Pin<&mut Self>, cx: &mut Context<'_>) -> Poll<io::Result<()>> {
        Pin::new(&mut self.inner).poll_shutdown(cx)
    }

    fn poll_write_vectored(
        mut self: Pin<&mut Self>,
        cx: &mut Context<'_>,
        bufs: &[io::IoSlice<'_>],
    ) -> Poll<io::Result<usize>> {
        Pin::new(&mut self.inner).poll_write_vectored(cx, bufs)
    }

    fn is_write_vectored(&self) -> bool {
        self.inner.is_write_vectored()
    }
}
