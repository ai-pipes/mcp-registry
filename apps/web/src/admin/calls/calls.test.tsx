import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { strings } from '@/strings.ts';
import { server } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { AuditPage } from '../audit/AuditPage.tsx';
import { CallsPage } from './CallsPage.tsx';

const row = (n: number) => ({
  id: String(1000 - n),
  userId: 'u1',
  tokenId: null,
  server: 'gitea',
  tool: `tool_${n}`,
  startedAt: '2026-10-30T10:00:00.000Z',
  durationMs: 1,
  outcome: 'ok',
  actorId: null,
  delegationId: null,
  txn: null,
});

const account = (id: string, name: string, kind: 'person' | 'service') => ({
  id,
  name,
  email: null,
  role: 'member',
  groups: [],
  disabled: false,
  createdAt: '2026-10-30T10:00:00.000Z',
  lastLoginAt: null,
  accessSuspendedAt: null,
  kind,
  sub: id,
});

describe('CallsPage and AuditPage', () => {
  it('the call log shows the user by name and the outcome in Russian', async () => {
    server.use(
      http.get('/api/servers', () => HttpResponse.json([])),
      http.get('/api/users', () => HttpResponse.json([])),
      http.get('/api/calls', () =>
        HttpResponse.json([
          {
            id: '1',
            userId: 'u1',
            tokenId: null,
            server: 'gitea',
            tool: 'create_issue',
            startedAt: '2026-10-30T10:00:00Z',
            durationMs: 42,
            outcome: 'denied:quota',
            actorId: null,
            delegationId: null,
            txn: null,
          },
        ]),
      ),
    );
    renderWithApp(<CallsPage />, { route: '/admin/calls' });
    expect(await screen.findByText('create_issue')).toBeTruthy();
    const table = within(screen.getByRole('table'));
    expect(table.getByText('Denied: quota')).toBeTruthy();
    expect(table.getByText('42 ms')).toBeTruthy();
  });

  it('shows the MCP client and txn of a bridge call', async () => {
    server.use(
      http.get('/api/servers', () => HttpResponse.json([])),
      http.get('/api/users', () => HttpResponse.json([])),
      http.get('/api/calls', () =>
        HttpResponse.json([
          {
            ...row(1),
            server: 'extractor',
            outcome: 'denied:needs_delegation',
            txn: '0123456789abcdef0123456789abcdef',
            parentTraceId: '4bf92f3577b34da6a3ce929d0e0e4736',
            jti: 'jti-1\u202E',
            mcpClientId: 'https://client.example/app.json',
            mcpClientName: 'Claude\u200B Code',
          },
          { ...row(2), outcome: 'denied:agent_refused', mcpClientId: 'client-without-name' },
          { ...row(3), outcome: 'denied:needs_confirmation' },
        ]),
      ),
    );
    renderWithApp(<CallsPage />, { route: '/admin/calls' });
    expect(await screen.findByText('Denied: needs delegation')).toBeTruthy();
    expect(screen.getByText('Denied: agent refused')).toBeTruthy();
    expect(screen.getByText('Denied: needs confirmation')).toBeTruthy();
    expect(screen.getByText(/0123456789abcdef0123456789abcdef/)).toBeTruthy();
    expect(screen.getByText(/4bf92f3577b34da6a3ce929d0e0e4736/)).toBeTruthy();
    expect(screen.getByText(/jti-1/)).toBeTruthy();
    const marks = screen.getAllByTitle(strings.checks.hiddenCharacter);
    expect(marks.map((m) => m.textContent)).toEqual([
      expect.stringContaining('200B'),
      expect.stringContaining('202E'),
    ]);
    expect(screen.getByText(/client-without-name/)).toBeTruthy();
  });

  it('a call made on behalf of a person names the agent', async () => {
    server.use(
      http.get('/api/servers', () => HttpResponse.json([])),
      http.get('/api/users', () =>
        HttpResponse.json([
          account('u1', 'Alice', 'person'),
          account('6f1c1b1a-0000-4000-8000-000000000001', 'Release agent', 'service'),
        ]),
      ),
      http.get('/api/calls', () =>
        HttpResponse.json([
          {
            ...row(1),
            actorId: '6f1c1b1a-0000-4000-8000-000000000001',
            delegationId: '6f1c1b1a-0000-4000-8000-000000000002',
            txn: '0123456789abcdef0123456789abcdef',
          },
        ]),
      ),
    );
    renderWithApp(<CallsPage />, { route: '/admin/calls' });
    expect(await screen.findByText('on behalf, by Release agent')).toBeTruthy();
    expect(screen.getByText('Alice')).toBeTruthy();
  });

  it('the outcome filter sends the chosen outcome and "All" clears it', async () => {
    const seen: (string | null)[] = [];
    server.use(
      http.get('/api/servers', () => HttpResponse.json([])),
      http.get('/api/users', () => HttpResponse.json([])),
      http.get('/api/calls', ({ request }) => {
        seen.push(new URL(request.url).searchParams.get('outcome'));
        return HttpResponse.json([]);
      }),
    );
    const { user } = renderWithApp(<CallsPage />, { route: '/admin/calls' });
    await user.click(await screen.findByRole('combobox', { name: 'Outcome' }));
    await user.click(await screen.findByRole('option', { name: 'Denied: quota' }));
    await waitFor(() => expect(seen.at(-1)).toBe('denied:quota'));
    await user.click(screen.getByRole('combobox', { name: 'Outcome' }));
    await user.click(await screen.findByRole('option', { name: 'All' }));
    await waitFor(() => expect(seen.at(-1)).toBeNull());
  });

  it('the second page request carries both the time and the id of the last row', async () => {
    const queries: URLSearchParams[] = [];
    server.use(
      http.get('/api/servers', () => HttpResponse.json([])),
      http.get('/api/users', () => HttpResponse.json([])),
      http.get('/api/calls', ({ request }) => {
        const q = new URL(request.url).searchParams;
        queries.push(q);
        return HttpResponse.json(
          q.has('before') ? [] : Array.from({ length: 100 }, (_, n) => row(n)),
        );
      }),
    );
    const { user } = renderWithApp(<CallsPage />, { route: '/admin/calls' });
    await user.click(await screen.findByRole('button', { name: 'Show more' }));
    await waitFor(() => expect(queries).toHaveLength(2));
    expect(queries[1]?.get('before')).toBe('2026-10-30T10:00:00.000Z');
    expect(queries[1]?.get('beforeId')).toBe('901');
  });

  it('the audit log lists actions', async () => {
    server.use(
      http.get('/api/users', () => HttpResponse.json([])),
      http.get('/api/audit', () =>
        HttpResponse.json([
          {
            id: '5',
            at: '2026-10-30T10:00:00Z',
            actorId: null,
            action: 'server.created',
            target: 'gitea',
            meta: {},
            ip: null,
            requestId: null,
            via: null,
          },
        ]),
      ),
    );
    renderWithApp(<AuditPage />, { route: '/admin/audit' });
    expect(await screen.findByText('server.created')).toBeTruthy();
    expect(screen.getByText('system')).toBeTruthy();
  });
});
