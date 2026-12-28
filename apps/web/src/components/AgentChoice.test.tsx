import { screen, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import type { ReactNode } from 'react';
import { expect, it } from 'vite-plus/test';
import { ArtifactListPage } from '@/artifacts/ArtifactListPage.tsx';
import { AuthProvider } from '@/auth/AuthProvider.tsx';
import { ConnectAgentDialog } from '@/home/ConnectAgentDialog.tsx';
import { HomePage } from '@/home/HomePage.tsx';
import { ShownToken } from '@/tokens/CreateTokenDialog.tsx';
import { AGENT_NAMES } from '../../test/agents.ts';
import { artifactSummary } from '../../test/fixtures.ts';
import { foldersHandler, server, signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';

const nothing = () => {};
const PLACES: [string, ReactNode][] = [
  ['the dialog that connects an agent', <ConnectAgentDialog open browser onClose={nothing} />],
  ['the guide on Home', <HomePage />],
  ['a new token', <ShownToken token="sk_test" onDone={nothing} />],
  ['the list of subagents', <ArtifactListPage kind="subagent" />],
];

it.each(PLACES)('%s shows every agent, in the same order and look', async (_place, element) => {
  signIn();
  localStorage.clear();
  const reviewer = artifactSummary({ kind: 'subagent', slug: 'reviewer', name: 'reviewer' });
  const jira = { slug: 'jira', name: 'Jira', description: '', tools: [] };
  const missing = { server: 'jira', name: 'Jira', authKind: 'pat_user', status: 'missing' };
  server.use(
    http.get('/api/artifacts/subagent', () => HttpResponse.json({ artifacts: [reviewer] })),
    foldersHandler(),
    http.get('/api/catalog', () => HttpResponse.json([jira])),
    http.get('/api/connections', () => HttpResponse.json([missing])),
    http.get('/api/usage', () => HttpResponse.json({ hasCalls: false, days: [], servers: [] })),
    ...['tokens', 'oauth/grants', 'skill-set'].map((path) =>
      http.get(`/api/${path}`, () => HttpResponse.json([])),
    ),
  );
  const { user } = renderWithApp(<AuthProvider>{element}</AuthProvider>);
  const choice = within(await screen.findByRole('radiogroup', { name: 'Agent' }));
  const radios = choice.getAllByRole('radio');
  // The label is the control itself.
  expect(radios.map((radio) => radio.textContent)).toEqual(AGENT_NAMES);
  expect(choice.getByRole('radio', { checked: true })).toBe(radios[0]);

  radios[0]!.focus();
  await user.keyboard('{ArrowLeft}');
  expect(choice.getByRole('radio', { checked: true })).toBe(radios.at(-1));
  expect(document.activeElement).toBe(radios.at(-1));
});
