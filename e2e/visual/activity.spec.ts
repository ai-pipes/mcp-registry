import { SERVERS, USERS } from '../../apps/web/visual/data.ts';
import { expect, send, test, type Api } from './page.ts';

const CALLS = '/admin/calls';

const call = {
  id: '1',
  userId: 'deploy-bot',
  tokenId: null,
  server: 'gitlab',
  tool: 'list_pipelines',
  startedAt: '2026-12-25T18:10:00Z',
  durationMs: 188,
  outcome: 'ok',
};
const calls: Api = {
  'GET /api/users': send(USERS),
  'GET /api/servers': send(SERVERS),
  'GET /api/calls': send([call]),
};

// The error comes when the field is left, so on a press: what is pressed must not go from under it.
for (const width of [1280, 390]) {
  test(`call log, ${width}px: a wrong date moves nothing, and one press clears it`, async ({
    page,
    visual,
  }) => {
    await visual.open(`${CALLS}?from=2026-12-25T08:00:00Z`, { theme: 'light', width, api: calls });
    const row = page.getByRole('row').filter({ hasText: 'list_pipelines' });
    await expect(row).toBeVisible();
    const to = page.getByLabel('To', { exact: true });
    await to.fill('2026-12-24T08:00');
    await page.getByRole('button', { name: 'Clear' }).hover();
    const before = await row.boundingBox();

    await page.mouse.down();
    await expect(page.getByText('Must not be before From')).toBeVisible();
    expect(await row.boundingBox()).toEqual(before);
    await page.mouse.up();
    await expect(to).toHaveCount(0);
    await expect(page).toHaveURL((url) => url.pathname === CALLS && url.search === '');
  });
}
