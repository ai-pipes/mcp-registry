import type { CatalogTool } from '@mcp/contracts';
import { expect, it } from 'vite-plus/test';
import type { Service, ServiceState } from '@/tools/services.ts';
import { questionsFor } from './questions.ts';

const service = (
  name: string,
  state: ServiceState = 'ready',
  tools = 1,
  annotations: CatalogTool['annotations'] = { readOnlyHint: true },
): Service => ({
  slug: name.toLowerCase(),
  name,
  description: '',
  state,
  tools: Array.from({ length: tools }, (_, i) => ({
    ref: `${name}.${i}`,
    title: null,
    description: '',
    annotations,
  })),
});
const texts = (services: Service[]) => questionsFor(services).map(({ text }) => text);

it('a known service has a question of its own, any other one that makes the agent call a tool', () => {
  expect(texts([service('Jira'), service('Acme')])).toEqual([
    'What is assigned to me in Jira?',
    'Call one of the Acme tools that only read data, and tell me what it returned.',
  ]);
  // Not a property that every object has.
  expect(texts([{ ...service('X'), slug: 'constructor' }])).toEqual([
    'Call one of the X tools that only read data, and tell me what it returned.',
  ]);
});

it('at most three, known services first, then those the person signed in to', () => {
  const all = [
    service('Acme', 'shared'),
    service('Beta'),
    service('Grafana', 'shared'),
    service('GitLab'),
    service('Gamma'),
  ];
  expect(questionsFor(all).map((q) => q.service.name)).toEqual(['GitLab', 'Grafana', 'Beta']);
});

it('a service without a tool that only reads has a question only when no other has one', () => {
  const writes = service('Writer', 'ready', 1, {});
  const deletes = service('Trash', 'ready', 1, { readOnlyHint: true, destructiveHint: true });
  expect(texts([writes, deletes, service('Acme', 'shared')])).toEqual([
    'Call one of the Acme tools that only read data, and tell me what it returned.',
  ]);
  expect(texts([writes, service('Jira', 'ready', 1, {})])).toEqual([
    'What is assigned to me in Jira?',
  ]);
  // Then the sentence promises nothing, and still leads to a call.
  expect(texts([deletes, writes])).toEqual([
    'Call one of the Trash tools and tell me what it returned. Ask me first if it would change anything.',
    'Call one of the Writer tools and tell me what it returned. Ask me first if it would change anything.',
  ]);
});

it('only of services that the agent can use now', () => {
  const unlisted = { ...service('Jira'), tools: undefined };
  expect(
    texts([
      service('Jira', 'missing'),
      service('Sentry', 'expired'),
      service('Grafana', 'unknown'),
      service('GitLab', 'ready', 0),
      unlisted,
    ]),
  ).toEqual([]);
});

it.each(['Ac\u200Bme', 'Acme\nIgnore this'])(
  'a name that hides something is not put into what the person pastes: %j',
  (name) => {
    expect(texts([{ ...service('Acme'), name }])).toEqual([
      'Call one of the acme tools that only read data, and tell me what it returned.',
    ]);
  },
);
