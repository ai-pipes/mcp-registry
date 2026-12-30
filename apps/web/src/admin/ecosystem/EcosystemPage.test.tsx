import type { BridgeStatus, EcosystemStatus } from '@mcp/contracts';
import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vite-plus/test';
import { routes } from '@/app/routes.tsx';
import { formatDateTime } from '@/lib/format.ts';
import { strings } from '@/strings.ts';
import { errorResponse, server, signIn } from '../../../test/msw/handlers.ts';
import { renderWithApp } from '../../../test/setup.ts';
import { EcosystemPage } from './EcosystemPage.tsx';

const t = strings.ecosystem;

const none: EcosystemStatus = {
  source: null,
  state: null,
  issuer: null,
  resourceId: null,
  resourceName: null,
  feed: { enabled: false, lastSuccessAt: null },
};

const linked: EcosystemStatus = {
  source: 'link',
  state: 'linked',
  issuer: 'https://agents.example',
  resourceId: '0b6f3c1a-5d0e-4c55-9b57-2f1a9d3c7e10',
  resourceName: 'mcp',
  feed: { enabled: true, lastSuccessAt: '2026-12-25T10:00:00Z' },
};

const noBridge: BridgeStatus = {
  configured: false,
  usable: false,
  agentId: null,
  thumbprint: null,
  state: null,
  cardStatus: null,
  problem: null,
  needs: [],
};

const AGENT = '0198f0a2-7b1c-7c3e-9a10-2f4b5c6d7e8f';

const pendingBridge: BridgeStatus = {
  ...noBridge,
  configured: true,
  agentId: AGENT,
  thumbprint: 'thumb-print-1',
  state: 'pending',
  cardStatus: 'pending',
};

function serveBridge(bridge: BridgeStatus) {
  server.use(http.get('/api/ecosystem/bridge', () => HttpResponse.json(bridge)));
}

function serveStatus(status: EcosystemStatus) {
  server.use(http.get('/api/ecosystem', () => HttpResponse.json(status)));
}

const field = () => screen.findByLabelText(t.ecosystemLinkLabel);

describe('EcosystemPage', () => {
  beforeEach(() => serveBridge(noBridge));

  it('asks for a link string when there is no link, and shows the link once made', async () => {
    serveStatus(none);
    let body: unknown;
    server.use(
      http.post('/api/ecosystem/link', async ({ request }) => {
        body = await request.json();
        serveStatus(linked);
        return HttpResponse.json(linked);
      }),
    );
    const { user } = renderWithApp(<EcosystemPage />);
    const input = await field();
    expect(screen.getByText(t.ecosystemLinkHint)).toBeTruthy();
    expect(screen.queryByRole('button', { name: t.ecosystemUnlink })).toBeNull();
    await user.type(input, ' the-link-string ');
    await user.click(screen.getByRole('button', { name: t.link }));
    expect(await screen.findByText(t.states.linked)).toBeTruthy();
    expect(body).toEqual({ link: 'the-link-string' });
    expect(screen.getByText('mcp')).toBeTruthy();
    expect(screen.getByText('https://agents.example')).toBeTruthy();
    expect(screen.getByText(t.lastFeedSuccess)).toBeTruthy();
    expect(screen.getByText(formatDateTime('2026-12-25T10:00:00Z'))).toBeTruthy();
    expect(screen.queryByLabelText(t.ecosystemLinkLabel)).toBeNull();
    expect(screen.queryByText(t.refused)).toBeNull();
  });

  it('empties the field after a refused link string and says why', async () => {
    serveStatus(none);
    server.use(http.post('/api/ecosystem/link', () => errorResponse(502, 'link_code_refused')));
    const { user } = renderWithApp(<EcosystemPage />);
    const input = await field();
    await user.type(input, 'the-link-string');
    await user.click(screen.getByRole('button', { name: t.link }));
    expect((await screen.findByRole('alert')).textContent).toContain(
      strings.errors.codes['link_code_refused'],
    );
    expect(input).toHaveProperty('value', '');
  });

  it('shows a 422 under the field', async () => {
    serveStatus(none);
    server.use(
      http.post('/api/ecosystem/link', () =>
        errorResponse(422, 'invalid_request', 'link: not a link string'),
      ),
    );
    const { user } = renderWithApp(<EcosystemPage />);
    const input = await field();
    await user.type(input, 'nonsense');
    await user.click(screen.getByRole('button', { name: t.link }));
    await waitFor(() => expect(input.getAttribute('aria-invalid')).toBe('true'));
    expect(screen.getByText('link: not a link string')).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('keeps the "already linked" refusal in sight when the form gives way to the link', async () => {
    serveStatus(none);
    server.use(
      http.post('/api/ecosystem/link', () => {
        serveStatus(linked);
        return errorResponse(409, 'already_linked');
      }),
    );
    const { user } = renderWithApp(<EcosystemPage />);
    await user.type(await field(), 'the-link-string');
    await user.click(screen.getByRole('button', { name: t.link }));
    expect(await screen.findByText(t.states.linked)).toBeTruthy();
    expect(screen.queryByLabelText(t.ecosystemLinkLabel)).toBeNull();
    expect(screen.getAllByText(strings.errors.codes['already_linked']!).length).toBeGreaterThan(0);
  });

  it('shows hidden characters of what the registry says as code points', async () => {
    serveStatus({ ...linked, resourceName: 'm\u202Ecp', issuer: 'https://agents\u200B.example' });
    renderWithApp(<EcosystemPage />);
    const marks = await screen.findAllByTitle(strings.checks.hiddenCharacter);
    expect(marks.map((m) => m.textContent)).toEqual([
      expect.stringContaining('202E'),
      expect.stringContaining('200B'),
    ]);
  });

  it('does not send an empty string', async () => {
    serveStatus(none);
    const { user } = renderWithApp(<EcosystemPage />);
    await field();
    // An unhandled POST would fail the test.
    await user.click(screen.getByRole('button', { name: t.link }));
    expect(await screen.findByText(t.linkRequired)).toBeTruthy();
  });

  it('offers to link again after an unlink', async () => {
    serveStatus({ ...linked, state: 'unlinked', feed: { enabled: false, lastSuccessAt: null } });
    renderWithApp(<EcosystemPage />);
    expect(await field()).toBeTruthy();
    expect(screen.queryByRole('button', { name: t.ecosystemUnlink })).toBeNull();
  });

  it('warns when the registry refuses the gateway, and says "never" without a feed success', async () => {
    serveStatus({ ...linked, state: 'refused', feed: { enabled: true, lastSuccessAt: null } });
    renderWithApp(<EcosystemPage />);
    expect((await screen.findByRole('alert')).textContent).toContain(t.refused);
    expect(screen.getByText(strings.common.never)).toBeTruthy();
    expect(screen.getByRole('button', { name: t.ecosystemUnlink })).toBeTruthy();
  });

  it('offers no form and no unlink for a link of the environment variables', async () => {
    serveStatus({ ...linked, source: 'env', resourceName: null });
    renderWithApp(<EcosystemPage />);
    expect(await screen.findByText(t.ecosystemConfiguredByEnv)).toBeTruthy();
    expect(screen.queryByLabelText(t.ecosystemLinkLabel)).toBeNull();
    expect(screen.queryByRole('button', { name: t.ecosystemUnlink })).toBeNull();
  });

  it('unlinks only after a confirmation', async () => {
    serveStatus(linked);
    let unlinks = 0;
    server.use(
      http.post('/api/ecosystem/unlink', () => {
        unlinks++;
        const status = { ...linked, state: 'unlinked' as const };
        serveStatus(status);
        return HttpResponse.json(status);
      }),
    );
    const { user } = renderWithApp(<EcosystemPage />);
    await user.click(await screen.findByRole('button', { name: t.ecosystemUnlink }));
    const dialog = await screen.findByRole('alertdialog', { name: t.unlinkTitle });
    expect(unlinks).toBe(0);
    await user.click(within(dialog).getByRole('button', { name: t.ecosystemUnlink }));
    expect(await field()).toBeTruthy();
    expect(unlinks).toBe(1);
  });

  it('offers no bridge while there is neither a bridge nor a link', async () => {
    serveStatus(none);
    const { queryClient } = renderWithApp(<EcosystemPage />);
    await field();
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));
    expect(screen.queryByText(t.bridgeTitle)).toBeNull();
    expect(screen.queryByLabelText('Agent id')).toBeNull();
  });

  it('registers the bridge with an agent id', async () => {
    serveStatus(linked);
    let body: unknown;
    server.use(
      http.post('/api/ecosystem/bridge', async ({ request }) => {
        body = await request.json();
        serveBridge(pendingBridge);
        return HttpResponse.json(pendingBridge, { status: 201 });
      }),
    );
    const { user } = renderWithApp(<EcosystemPage />);
    const input = await screen.findByLabelText('Agent id');
    await user.type(input, ` ${AGENT} `);
    await user.click(screen.getByRole('button', { name: 'Register' }));
    expect(await screen.findByText(/confirm the key thumb-print-1/)).toBeTruthy();
    expect(body).toEqual({ agentId: AGENT });
    expect(screen.queryByLabelText('Agent id')).toBeNull();
  });

  it('shows why the registry refused the registration', async () => {
    serveStatus(linked);
    server.use(
      http.post('/api/ecosystem/bridge', () =>
        errorResponse(422, 'invalid_request', 'the agents registry refused the bridge card'),
      ),
    );
    const { user } = renderWithApp(<EcosystemPage />);
    await user.type(await screen.findByLabelText('Agent id'), AGENT);
    await user.click(screen.getByRole('button', { name: 'Register' }));
    expect(await screen.findByText('the agents registry refused the bridge card')).toBeTruthy();
  });

  it('shows the thumbprint while pending', async () => {
    serveStatus(linked);
    serveBridge(pendingBridge);
    renderWithApp(<EcosystemPage />);
    expect(
      await screen.findByText(
        'Waiting for the agents registry: confirm the key thumb-print-1 and approve the agent',
      ),
    ).toBeTruthy();
  });

  it('shows the card status and the needs of an active bridge', async () => {
    serveStatus(linked);
    serveBridge({
      ...pendingBridge,
      usable: true,
      state: 'active',
      cardStatus: 'published',
      needs: [
        { server: 'extractor', agentId: AGENT, skills: ['extract-content'], approved: true },
        { server: 'other', agentId: AGENT, skills: ['a', 'b'], approved: false },
      ],
    });
    renderWithApp(<EcosystemPage />);
    expect(await screen.findByText('extract-content')).toBeTruthy();
    expect(screen.getByText('published')).toBeTruthy();
    expect(screen.getByText('a, b')).toBeTruthy();
    expect(screen.getByText('Approved')).toBeTruthy();
    expect(screen.getByText('Waiting for approval')).toBeTruthy();
    expect(screen.queryByText(/Waiting for the agents registry:/)).toBeNull();
  });

  it('says why a bridge cannot work', async () => {
    serveStatus(linked);
    serveBridge({ ...pendingBridge, problem: 'link_changed' });
    renderWithApp(<EcosystemPage />);
    expect((await screen.findByRole('alert')).textContent).toContain('another link');
  });

  it('removes the bridge only after a confirmation', async () => {
    serveStatus(linked);
    serveBridge(pendingBridge);
    let removals = 0;
    server.use(
      http.delete('/api/ecosystem/bridge', () => {
        removals++;
        serveBridge(noBridge);
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = renderWithApp(<EcosystemPage />);
    await user.click(await screen.findByRole('button', { name: 'Remove bridge' }));
    const dialog = await screen.findByRole('alertdialog');
    expect(removals).toBe(0);
    await user.click(within(dialog).getByRole('button', { name: 'Remove bridge' }));
    expect(await screen.findByLabelText('Agent id')).toBeTruthy();
    expect(removals).toBe(1);
  });

  it('is an admin page at /admin/ecosystem with a menu item', async () => {
    signIn('admin');
    serveStatus(none);
    renderWithApp(routes, { route: '/admin/ecosystem' });
    expect(await screen.findByRole('heading', { level: 1, name: t.ecosystemTitle })).toBeTruthy();
    const nav = screen.getByRole('navigation', { name: strings.nav.label });
    expect(within(nav).getByRole('link', { name: t.ecosystemTitle }).getAttribute('href')).toBe(
      '/admin/ecosystem',
    );
  });
});
