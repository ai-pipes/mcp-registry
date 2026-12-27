import { expect, it } from 'vite-plus/test';
import type { Service, ServiceState } from '@/tools/services.ts';
import { questionsFor } from './questions.ts';

const service = (name: string, state: ServiceState = 'ready', tools = 1): Service => ({
  slug: name.toLowerCase(),
  name,
  description: '',
  state,
  tools: Array.from({ length: tools }, (_, i) => ({
    ref: `${name}.${i}`,
    title: null,
    description: '',
    annotations: {},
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
