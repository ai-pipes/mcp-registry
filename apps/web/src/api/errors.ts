/**
 * A failed API call. `code` is the server's `ErrorBody.error.code` (e.g. `version_conflict`),
 * `http_<status>` when the error body is not an `ErrorBody`, `bad_response` when a 2xx body
 * does not match its contract schema, and `network_error` (status 0) when the request did not
 * reach the server. `retryAfterSec` is the `Retry-After` header of the answer, when present
 * (rate limiting).
 */
export class ApiError extends Error {
  override readonly name = 'ApiError';
  readonly status: number;
  readonly code: string;
  readonly retryAfterSec: number | undefined;

  constructor(status: number, code: string, message: string, retryAfterSec?: number) {
    super(message);
    this.status = status;
    this.code = code;
    this.retryAfterSec = retryAfterSec;
  }
}

export function isApiError(e: unknown): e is ApiError {
  return e instanceof ApiError;
}

/**
 * No answer of the server came back: the connection broke, or a proxy in front of the server answered
 * in its place (without the server's `ErrorBody`). A success that cannot be read is as good as none.
 * What was asked for may have been done.
 */
export function isAnswerLost(e: unknown): boolean {
  return (
    isApiError(e) && ['network_error', 'bad_response', 'http_502', 'http_504'].includes(e.code)
  );
}

/**
 * As `isAnswerLost`, and after any other 5xx that is not the gateway's own: whoever made it up may have
 * passed the request on before. For what must not be told as a failure when it may have been done.
 */
export function mayBeDone(e: unknown): boolean {
  return isAnswerLost(e) || (isApiError(e) && /^http_5\d\d$/.test(e.code));
}

/** The gateway itself has no such thing. A 404 of a proxy in front of it says nothing about that. */
export function isNotFound(e: unknown): boolean {
  return isApiError(e) && e.status === 404 && e.code === 'not_found';
}

/** What the change was decided on is no longer what the server has: nothing was written. */
export function isOutdated(e: unknown): boolean {
  return isApiError(e) && e.code === 'version_conflict';
}
