import { ErrorBody } from '@mcp/contracts';
import type { ZodType } from 'zod';
import { strings } from '../strings.ts';
import { ApiError } from './errors.ts';

type Method = 'GET' | 'POST' | 'PUT' | 'DELETE';

const unauthorizedListeners = new Set<() => void>();

/**
 * Subscribes to 401 answers of any API call (the session expired or never existed).
 * Returns the unsubscribe function.
 */
export function onUnauthorized(listener: () => void): () => void {
  unauthorizedListeners.add(listener);
  return () => unauthorizedListeners.delete(listener);
}

async function errorFrom(res: Response): Promise<ApiError> {
  let body: unknown;
  try {
    body = await res.json();
  } catch {
    body = undefined;
  }
  const parsed = ErrorBody.safeParse(body);
  const retryAfter = Number(res.headers.get('retry-after') ?? Number.NaN);
  const retryAfterSec = Number.isFinite(retryAfter) && retryAfter >= 0 ? retryAfter : undefined;
  return parsed.success
    ? new ApiError(res.status, parsed.data.error.code, parsed.data.error.message, retryAfterSec)
    : new ApiError(
        res.status,
        `http_${res.status}`,
        strings.errors.http(res.status),
        retryAfterSec,
      );
}

async function send(method: Method, path: string, body?: BodyInit, json = false) {
  const headers: Record<string, string> = { accept: 'application/json' };
  if (json) headers['content-type'] = 'application/json';
  let res: Response;
  try {
    // Same-origin only: the browser sets `Origin`, which the server checks against CSRF.
    res = await fetch(path, {
      method,
      headers,
      credentials: 'same-origin',
      ...(body === undefined ? {} : { body }),
    });
  } catch {
    throw new ApiError(0, 'network_error', strings.errors.network);
  }
  if (!res.ok) {
    // A rejected sign-in link says nothing about the current session.
    if (res.status === 401 && path !== '/api/auth/link')
      for (const listener of unauthorizedListeners) listener();
    throw await errorFrom(res);
  }
  return res;
}

async function parse<T>(res: Response, schema: ZodType<T>): Promise<T> {
  let data: unknown;
  try {
    data = await res.json();
  } catch {
    throw new ApiError(res.status, 'bad_response', strings.errors.badResponse);
  }
  const parsed = schema.safeParse(data);
  if (!parsed.success) throw new ApiError(res.status, 'bad_response', strings.errors.badResponse);
  return parsed.data;
}

function jsonBody(body: unknown): BodyInit | undefined {
  return body === undefined ? undefined : JSON.stringify(body);
}

async function withJson<T>(
  method: 'POST' | 'PUT',
  path: string,
  body: unknown,
  schema?: ZodType<T>,
): Promise<T | undefined> {
  const res = await send(method, path, jsonBody(body), body !== undefined);
  return schema ? parse(res, schema) : undefined;
}

function post<T>(path: string, body: unknown, schema: ZodType<T>): Promise<T>;
function post(path: string, body?: unknown): Promise<void>;
async function post<T>(path: string, body?: unknown, schema?: ZodType<T>) {
  return withJson('POST', path, body, schema);
}

function put<T>(path: string, body: unknown, schema: ZodType<T>): Promise<T>;
function put(path: string, body?: unknown): Promise<void>;
async function put<T>(path: string, body?: unknown, schema?: ZodType<T>) {
  return withJson('PUT', path, body, schema);
}

/**
 * Typed REST client. JSON answers are validated with the given `@mcp/contracts` schema;
 * any failure is an `ApiError` (see errors.ts). Calls without a schema expect no body.
 */
export const api = {
  async get<T>(path: string, schema: ZodType<T>): Promise<T> {
    return parse(await send('GET', path), schema);
  },
  post,
  put,
  async delete(path: string): Promise<void> {
    await send('DELETE', path);
  },
  /** A DELETE whose answer has a body (resetting a folder's policy answers the folder). */
  async deleteJson<T>(path: string, schema: ZodType<T>): Promise<T> {
    return parse(await send('DELETE', path), schema);
  },
  /**
   * A multipart POST/PUT. The `content-type` (with its boundary) is the browser's to set, so we
   * never set one.
   */
  async upload<T>(
    method: 'POST' | 'PUT',
    path: string,
    form: FormData,
    schema: ZodType<T>,
  ): Promise<T> {
    return parse(await send(method, path, form), schema);
  },
  /** A text answer as is (a file of an artifact); never parsed or rendered as HTML by us. */
  async getText(path: string): Promise<string> {
    return (await send('GET', path)).text();
  },
  /** A file's bytes exactly (`text()` would drop a BOM and replace invalid UTF-8). */
  async getBlob(path: string): Promise<Blob> {
    return new Blob([await (await send('GET', path)).arrayBuffer()]);
  },
};
