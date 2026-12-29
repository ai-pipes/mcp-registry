import type { ContentChecks } from '@mcp/contracts';
import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { strings } from '@/strings.ts';
import { errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { ChecksClean, ChecksPanel } from './ChecksPanel.tsx';

const checks: ContentChecks = {
  high: 1,
  warnings: 2,
  findings: [
    {
      rule: 'bidi-control',
      severity: 'high',
      path: 'SKILL.md',
      line: 7,
      description: 'bidirectional control characters (U+202E)',
    },
    {
      rule: 'zero-width',
      severity: 'warning',
      path: 'a\u200Bb.txt',
      line: null,
      description: 'the file name has zero-width characters (U+200B)',
    },
  ],
};

function answer(body: ContentChecks) {
  const urls: string[] = [];
  signIn();
  server.use(
    http.get('/api/artifacts/skill/deploy-docker/checks', ({ request }) => {
      urls.push(new URL(request.url).search);
      return HttpResponse.json(body);
    }),
  );
  return urls;
}

const fail = () =>
  server.use(
    http.get('/api/artifacts/skill/deploy-docker/checks', () => errorResponse(500, 'internal')),
  );

const clean: ContentChecks = { high: 0, warnings: 0, findings: [] };

describe('<ChecksPanel>', () => {
  it('lists the findings with file and line, hidden characters as code points', async () => {
    const urls = answer(checks);
    renderWithApp(<ChecksPanel kind="skill" slug="deploy-docker" version={3} />);
    const panel = await screen.findByRole('region', { name: strings.checks.title });
    expect(urls).toEqual(['?version=3']);
    expect(within(panel).getByText('Content checks: 1 high, 2 warnings')).toBeTruthy();
    const items = within(panel).getAllByRole('listitem');
    expect(items.map((i) => i.textContent)).toEqual([
      'Highbidirectional control characters (U+202E)SKILL.md:7bidi-control',
      'Warningthe file name has zero-width characters (U+200B)aU+200Bb.txtzero-width',
    ]);
    expect(within(panel).queryByRole('link')).toBeNull();
    expect(within(panel).getByText('Showing 2 of 3 findings.')).toBeTruthy();
  });

  it('leads to the file of a finding, with its line if it has one', async () => {
    answer(checks);
    renderWithApp(
      <ChecksPanel
        kind="skill"
        slug="deploy-docker"
        version={3}
        fileHref={(path) => `?file=${encodeURIComponent(path)}`}
      />,
      { route: '/skills/deploy-docker' },
    );
    const links = await screen.findAllByRole('link');
    expect(links.map((l) => [l.textContent, l.getAttribute('href')])).toEqual([
      ['SKILL.md, line 7', '/skills/deploy-docker?file=SKILL.md'],
      ['aU+200Bb.txt', '/skills/deploy-docker?file=a%E2%80%8Bb.txt'],
    ]);
    expect(screen.getByText('bidi-control')).toBeTruthy();
  });

  it('keeps the findings when they cannot be read again', async () => {
    answer(checks);
    const { queryClient } = renderWithApp(
      <ChecksPanel kind="skill" slug="deploy-docker" version={3} />,
    );
    await screen.findByRole('region', { name: strings.checks.title });
    fail();
    await act(() => queryClient.refetchQueries());
    expect(screen.getByText('SKILL.md:7')).toBeTruthy();
  });

  it('asks for the pending version and says when it is clean', async () => {
    const urls = answer(clean);
    renderWithApp(
      <ChecksPanel kind="skill" slug="deploy-docker" version="pending" pendingId="p1" showClean />,
    );
    expect(await screen.findByText(strings.checks.clean)).toBeTruthy();
    expect(urls).toEqual(['?version=pending']);
  });

  it('says when the checks did not run', async () => {
    signIn();
    fail();
    renderWithApp(<ChecksPanel kind="skill" slug="deploy-docker" version={1} />);
    expect((await screen.findByRole('status')).textContent).toContain(
      'The content checks did not run',
    );
  });
});

const show = () => renderWithApp(<ChecksClean kind="skill" slug="deploy-docker" version={3} />);

describe('<ChecksClean>', () => {
  const FOUND_NOTHING = 'Content checks found nothing';

  it('says that nothing was found, until that is no longer known', async () => {
    const urls = answer(clean);
    const { queryClient } = show();
    expect(await screen.findByText(FOUND_NOTHING)).toBeTruthy();
    expect(urls).toEqual(['?version=3']);
    fail();
    await act(() => queryClient.refetchQueries());
    await waitFor(() => expect(screen.queryByText(FOUND_NOTHING)).toBeNull());
  });

  it('says nothing while there is no answer', async () => {
    signIn();
    let asked = false;
    server.use(
      http.get('/api/artifacts/skill/deploy-docker/checks', () => {
        asked = true;
        return new Promise<never>(() => {});
      }),
    );
    show();
    await waitFor(() => expect(asked).toBe(true));
    expect(screen.queryByText(FOUND_NOTHING)).toBeNull();
  });

  it.each([
    ['a failure', fail],
    ['findings', () => void answer(checks)],
  ])('says nothing after %s', async (_, respond) => {
    signIn();
    respond();
    const { queryClient } = show();
    await waitFor(() => expect(queryClient.getQueryCache().getAll()).toHaveLength(1));
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));
    expect(screen.queryByText(FOUND_NOTHING)).toBeNull();
  });
});
