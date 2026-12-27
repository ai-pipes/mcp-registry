import type { Page } from '@playwright/test';
import {
  CALLS_SUMMARY,
  CALM_SUMMARY,
  CHANGES,
  EXPIRING,
  FAILING,
  FIRST_CHANGES,
  FIRST_SERVERS,
  FIRST_USERS,
  NOBODY_CALLED,
  SERVERS,
  USERS,
  WORKING_SERVERS,
} from '../../apps/web/visual/data.ts';
import { broken, expect, expectNoOverflow, LOOKS, send, silent, test, type Api } from './page.ts';

const PATH = '/admin';

const problems: Api = {
  'GET /api/servers': send(SERVERS),
  'GET /api/calls/failing': send(FAILING),
  'GET /api/users/expiring-tokens': send(EXPIRING),
  'GET /api/users': send(USERS),
  'GET /api/calls/summary': send(CALLS_SUMMARY),
  'GET /api/audit': send(CHANGES),
};
const calm: Api = {
  ...problems,
  'GET /api/servers': send(WORKING_SERVERS),
  'GET /api/calls/failing': send([]),
  'GET /api/users/expiring-tokens': send([]),
  'GET /api/calls/summary': send(CALM_SUMMARY),
};
const unused: Api = {
  ...calm,
  'GET /api/servers': send(FIRST_SERVERS),
  'GET /api/users': send(FIRST_USERS),
  'GET /api/calls/summary': send(NOBODY_CALLED),
  'GET /api/audit': send(FIRST_CHANGES),
};

/** Every part has its answer, and the page says this first. */
const loaded = async (page: Page, heading: string) => {
  await expect(page.getByRole('heading', { level: 1, name: heading, exact: true })).toBeVisible();
  await expect(page.getByText('Loading…')).toHaveCount(0);
};

/** One caller is not in the list of people, which the page then asks for once more. */
const allProblems = async (page: Page) => {
  await loaded(page, '7 problems in the gateway');
  await expect(page.getByText('Someone who was removed', { exact: true })).toBeVisible();
};

for (const { theme, width, look } of LOOKS) {
  test(`overview with problems, ${theme}, ${width}px`, async ({ page, visual }) => {
    await visual.open(PATH, { theme, width, api: problems });
    await allProblems(page);
    await visual.expectPicture(`overview-${look}`, { fullPage: true });
  });
}

test('overview, all problems shown', async ({ page, visual }) => {
  await visual.open(PATH, { theme: 'light', width: 1280, api: problems });
  await allProblems(page);
  await page.getByRole('button', { name: 'Show all 7' }).click();
  await expect(page.getByText('Token “deploy” of deploy-bot expires in 6 days')).toBeVisible();
  // The focus is on what has taken the place of the button; a person who clicked sees no ring.
  await page.mouse.move(0, 0);
  await visual.expectPicture('overview-all-problems-light-1280', { fullPage: true });
});

const STATES: { name: string; api: Api; heading: string; alerts?: number }[] = [
  { name: 'calm', api: calm, heading: 'No problems in the gateway' },
  { name: 'no-calls', api: unused, heading: 'No problems in the gateway' },
  {
    name: 'no-servers',
    api: { ...unused, 'GET /api/servers': send([]), 'GET /api/audit': send([]) },
    heading: 'Add the first server',
  },
  {
    // The problems of the servers are known, not all problems.
    name: 'parts-failed',
    api: {
      ...problems,
      'GET /api/calls/failing': broken,
      'GET /api/users/expiring-tokens': broken,
      'GET /api/calls/summary': broken,
      'GET /api/audit': broken,
    },
    heading: 'Overview',
    alerts: 4,
  },
  {
    // The rest is there, without the names.
    name: 'names-failed',
    api: { ...problems, 'GET /api/servers': broken, 'GET /api/users': broken },
    heading: 'Overview',
    alerts: 2,
  },
];

for (const { name, api, heading, alerts = 0 } of STATES) {
  test(`overview, ${name}`, async ({ page, visual }) => {
    await visual.open(PATH, { theme: 'light', width: 1280, api });
    await expect(page.getByRole('alert')).toHaveCount(alerts);
    await loaded(page, heading);
    await visual.expectPicture(`overview-${name}-light-1280`, { fullPage: true });
  });
}

test('overview, loading', async ({ page, visual }) => {
  const api = Object.fromEntries(Object.keys(problems).map((request) => [request, silent]));
  await visual.open(PATH, { theme: 'light', width: 1280, api });
  await expect(
    page.getByRole('heading', { level: 1, name: 'Overview', exact: true }),
  ).toBeVisible();
  // The week and the last changes.
  await expect(page.getByText('Loading…')).toHaveCount(2);
  await visual.expectPicture('overview-loading-light-1280', { fullPage: true });
});

for (const { name, api, heading } of [
  { name: 'problems', api: problems, heading: '7 problems in the gateway' },
  { name: 'nothing wrong', api: calm, heading: 'No problems in the gateway' },
  { name: 'no calls', api: unused, heading: 'No problems in the gateway' },
]) {
  test(`overview, ${name}: nothing scrolls sideways`, async ({ page, visual }) => {
    await visual.open(PATH, { theme: 'light', width: 900, api });
    await loaded(page, heading);
    // The page, its cards, their rows and their sentences.
    await expectNoOverflow(page, 'html, section, section li, section p');
  });
}
