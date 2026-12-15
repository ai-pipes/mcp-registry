import type { ContentChecks } from '@mcp/contracts';
import { screen, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vite-plus/test';
import { strings } from '@/strings.ts';
import { errorResponse, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { ChecksPanel } from './ChecksPanel.tsx';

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
      'HighSKILL.md:7bidirectional control characters (U+202E)bidi-control',
      'WarningaU+200Bb.txtthe file name has zero-width characters (U+200B)zero-width',
    ]);
    expect(within(panel).getByText('Showing 2 of 3 findings.')).toBeTruthy();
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
    server.use(
      http.get('/api/artifacts/skill/deploy-docker/checks', () => errorResponse(500, 'internal')),
    );
    renderWithApp(<ChecksPanel kind="skill" slug="deploy-docker" version={1} />);
    expect((await screen.findByRole('status')).textContent).toContain(
      'The content checks did not run',
    );
  });
});
