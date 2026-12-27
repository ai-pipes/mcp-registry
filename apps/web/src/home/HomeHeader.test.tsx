import { render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { expect, it } from 'vite-plus/test';
import type { Service, ServiceState } from '@/tools/services.ts';
import { HomeHeader } from './HomeHeader.tsx';

const service = (state: ServiceState, i: number): Service => ({
  slug: `s${i}`,
  name: `S${i}`,
  description: '',
  tools: [],
  state,
});

const ALL = 'Connect one, and it can use the services that are open to you.';
const SOME =
  'Connect one, and it can use the services that are ready. The rest needs your sign-in.';
const NONE = 'Connect one, then sign in to the services it should use.';
const UNKNOWN = 'Connect one, and it acts under your name.';

const draw = (props: Partial<Parameters<typeof HomeHeader>[0]>) =>
  render(
    <HomeHeader
      view={{ kind: 'noAgent' }}
      services={[]}
      needs={[]}
      problems={0}
      agents={0}
      admin={false}
      page={createRef()}
      onConnectAgent={() => {}}
      onGuide={() => {}}
      {...props}
    />,
  );

it.each<[ServiceState[], string]>([
  [['ready', 'shared'], ALL],
  [['ready', 'missing'], SOME],
  [['shared', 'expired'], SOME],
  [['missing', 'expired'], NONE],
  [['unknown', 'shared'], UNKNOWN],
  [[], UNKNOWN],
])('without an agent it promises what the services %j allow', (states, text) => {
  draw({ services: states.map(service) });
  expect(screen.getByRole('heading', { name: 'No agent connected' })).toBeTruthy();
  expect(screen.getByText(text)).toBeTruthy();
});

it.each([3, undefined])(
  'without an agent it promises no service while the gateway has problems: %s',
  (problems) => {
    draw({ services: [service('ready', 0)], problems });
    expect(screen.getByText(UNKNOWN)).toBeTruthy();
  },
);
