import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { errorResponse, server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { AuditPage } from './AuditPage.tsx';

const ADA = '0b6f1c1e-3d2a-4c5b-9e8f-1a2b3c4d5e6f';

const person = (id: string, name: string) => ({
  id,
  name,
  email: null,
  role: 'admin',
  groups: [],
  disabled: false,
  createdAt: '2026-10-01T00:00:00.000Z',
  lastLoginAt: null,
  accessSuspendedAt: null,
  kind: 'person',
  sub: name.toLowerCase(),
});

const entry = (id: string, extra: Record<string, unknown> = {}) => ({
  id,
  at: '2026-10-30T10:00:00.000Z',
  actorId: ADA,
  action: 'server.create',
  target: 'gitea',
  meta: {},
  ip: null,
  requestId: null,
  via: null,
  ...extra,
});

/** Serves `GET /api/users` with Ada and records every `GET /api/audit` query. */
function serve(answer: (q: URLSearchParams) => Response = () => HttpResponse.json([])) {
  const queries: URLSearchParams[] = [];
  server.use(
    http.get('/api/users', () => HttpResponse.json([person(ADA, 'Ada')])),
    http.get('/api/audit', ({ request }) => {
      const q = new URL(request.url).searchParams;
      queries.push(q);
      return answer(q);
    }),
  );
  return queries;
}

/** The ISO UTC instant of a local wall-clock time (the test runs in the machine's zone). */
const utc = (v: string) => new Date(v).toISOString();

describe('AuditPage', () => {
  it('shows the IP and how the request came in, a dash where there was none', async () => {
    serve(() =>
      HttpResponse.json([
        entry('2', { ip: '203.0.113.7', via: 'session', requestId: 'req-2' }),
        entry('1', { action: 'auth.login' }),
      ]),
    );
    renderWithApp(<AuditPage />, { route: '/admin/audit' });
    const table = within(await screen.findByRole('table'));
    const headers = table.getAllByRole('columnheader').map((h) => h.textContent);
    const ip = headers.indexOf('IP');
    const via = headers.indexOf('Via');
    expect(ip).toBeGreaterThan(-1);
    expect(via).toBeGreaterThan(-1);
    const cells = table
      .getAllByRole('row')
      .slice(1)
      .map((row) =>
        within(row)
          .getAllByRole('cell')
          .map((c) => c.textContent),
      );
    expect(cells[0]?.[ip]).toBe('203.0.113.7');
    expect(cells[0]?.[via]).toBe('Web session');
    expect(cells[1]?.[ip]).toBe('—');
    expect(cells[1]?.[via]).toBe('—');
  });

  it("reads records made through an MCP client's OAuth sign-in and through SCIM", async () => {
    serve(() =>
      HttpResponse.json([
        entry('2', { action: 'user.create', via: 'scim' }),
        entry('1', { action: 'oauth.grant', via: 'oauth' }),
      ]),
    );
    renderWithApp(<AuditPage />, { route: '/admin/audit' });
    const table = within(await screen.findByRole('table'));
    const via = table
      .getAllByRole('columnheader')
      .map((h) => h.textContent)
      .indexOf('Via');
    const cells = table
      .getAllByRole('row')
      .slice(1)
      .map((row) =>
        within(row)
          .getAllByRole('cell')
          .map((c) => c.textContent),
      );
    expect(cells[0]?.[via]).toBe('SCIM');
    expect(cells[1]?.[via]).toBe('MCP client (OAuth)');
  });

  it('shows the request id of a row in its tooltip', async () => {
    serve(() => HttpResponse.json([entry('2', { requestId: 'req-7f3a' })]));
    const { user } = renderWithApp(<AuditPage />, { route: '/admin/audit' });
    const table = within(await screen.findByRole('table'));
    expect(screen.queryByText(/req-7f3a/)).toBeNull();
    await user.hover(table.getByText('server.create'));
    expect(await screen.findByText('Request ID: req-7f3a', {}, { timeout: 3000 })).toBeTruthy();
  });

  it('choosing a person sends actor and keeps it in the address', async () => {
    const queries = serve();
    const { user, router } = renderWithApp(<AuditPage />, { route: '/admin/audit' });
    await waitFor(() => expect(queries).toHaveLength(1));
    expect(queries[0]?.has('actor')).toBe(false);
    await user.click(await screen.findByRole('combobox', { name: 'Person' }));
    await user.click(await screen.findByRole('option', { name: 'Ada' }));
    await waitFor(() => expect(queries.at(-1)?.get('actor')).toBe(ADA));
    expect(new URLSearchParams(router.state.location.search).get('actor')).toBe(ADA);
  });

  it('applies the action and the time range, the dates as ISO UTC', async () => {
    const queries = serve();
    const { user, router } = renderWithApp(<AuditPage />, { route: '/admin/audit' });
    await waitFor(() => expect(queries).toHaveLength(1));
    await user.type(screen.getByLabelText('Action'), 'token.create');
    fireEvent.change(screen.getByLabelText('From'), {
      target: { value: '2026-12-01T09:30' },
    });
    fireEvent.change(screen.getByLabelText('To'), {
      target: { value: '2026-12-02T18:00' },
    });
    await user.click(screen.getByRole('button', { name: 'Apply' }));
    await waitFor(() => expect(queries).toHaveLength(2));
    const q = queries[1];
    expect(q?.get('action')).toBe('token.create');
    expect(q?.get('from')).toBe(utc('2026-12-01T09:30:00.000'));
    // The minute the "To" field names is included whole.
    expect(q?.get('to')).toBe(utc('2026-12-02T18:00:59.999'));
    const search = new URLSearchParams(router.state.location.search);
    expect(search.get('action')).toBe('token.create');
    expect(search.get('from')).toBe(utc('2026-12-01T09:30:00.000'));
  });

  it('reads the filters from the address and "Clear filters" removes them', async () => {
    const from = '2026-12-01T08:00:00.000Z';
    const to = '2026-12-02T08:00:59.999Z';
    const queries = serve();
    const { user, router } = renderWithApp(<AuditPage />, {
      route: `/admin/audit?actor=${ADA}&action=server.create&from=${from}&to=${to}`,
    });
    await waitFor(() => expect(queries).toHaveLength(1));
    expect(queries[0]?.get('actor')).toBe(ADA);
    expect(queries[0]?.get('action')).toBe('server.create');
    expect(queries[0]?.get('from')).toBe(from);
    expect(queries[0]?.get('to')).toBe(to);
    expect(screen.getByLabelText<HTMLInputElement>('Action').value).toBe('server.create');
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(queries).toHaveLength(2));
    for (const name of ['actor', 'action', 'from', 'to']) {
      expect(queries[1]?.has(name)).toBe(false);
    }
    expect(router.state.location.search).toBe('');
    expect(screen.getByLabelText<HTMLInputElement>('Action').value).toBe('');
  });

  it('shows a 422 under the field it names, with the server text', async () => {
    serve(() => errorResponse(422, 'invalid_request', 'to: must not be before from'));
    renderWithApp(<AuditPage />, {
      route: '/admin/audit?from=2026-12-02T00:00:00.000Z&to=2026-12-01T00:00:00.000Z',
    });
    const message = await screen.findByText('to: must not be before from');
    const field = screen.getByLabelText('To');
    expect(field.getAttribute('aria-invalid')).toBe('true');
    expect(field.getAttribute('aria-describedby')).toContain(message.id);
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('shows a 422 about the person under the person picker', async () => {
    serve(() => errorResponse(422, 'invalid_request', 'actor: must be a UUID'));
    renderWithApp(<AuditPage />, { route: '/admin/audit?actor=x' });
    const message = await screen.findByText('actor: must be a UUID');
    const picker = screen.getByRole('combobox', { name: 'Person' });
    expect(picker.getAttribute('aria-describedby')).toContain(message.id);
  });

  it('an unreadable date of the address is dropped by Apply', async () => {
    const queries = serve((q) =>
      q.has('from')
        ? errorResponse(422, 'invalid_request', 'from: must be an ISO date-time with an offset')
        : HttpResponse.json([]),
    );
    const { user } = renderWithApp(<AuditPage />, { route: '/admin/audit?from=yesterday' });
    expect(await screen.findByText('from: must be an ISO date-time with an offset')).toBeTruthy();
    expect(screen.getByLabelText<HTMLInputElement>('From').value).toBe('');
    await user.click(screen.getByRole('button', { name: 'Apply' }));
    await waitFor(() => expect(queries.at(-1)?.has('from')).toBe(false));
    expect(await screen.findByText('No entries yet')).toBeTruthy();
  });

  it('"Show more" sends before together with the filters', async () => {
    const queries = serve((q) =>
      HttpResponse.json(
        q.has('before') ? [] : Array.from({ length: 100 }, (_, n) => entry(String(500 - n))),
      ),
    );
    const { user } = renderWithApp(<AuditPage />, {
      route: '/admin/audit?action=server.create',
    });
    await user.click(await screen.findByRole('button', { name: 'Show more' }));
    await waitFor(() => expect(queries).toHaveLength(2));
    expect(queries[1]?.get('before')).toBe('401');
    expect(queries[1]?.get('action')).toBe('server.create');
  });
});
