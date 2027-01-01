// Scenario 3: an API token is shown once, until the person is done with it, then only its prefix;
// revoking ends it and puts it behind "Show 1 old token".
import {
  expect,
  strings,
  test,
  getStacks,
  newPerson,
  signInWith,
  shellReady,
  reloadDocument,
  openPage,
  expectSecretly,
} from './fixtures.ts';

const t = strings.tokens;

test('a token and its connect command are shown once; afterwards only the prefix exists anywhere', async ({
  page,
  request,
  guard,
}) => {
  const stacks = await getStacks();
  const base = stacks.plain.baseURL;
  const person = await newPerson('plain', 'Token Keeper', false);
  await signInWith(page, person.link);
  await openPage(page, strings.nav.agents);
  await expect(page.getByRole('heading', { level: 1, name: t.title })).toBeVisible();
  await expect(page.getByText(t.own.none)).toBeVisible();

  await page.getByRole('button', { name: t.own.create }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('textbox', { name: t.name }).fill('laptop');
  await dialog.getByRole('button', { name: t.submit }).click();

  // Shown once, with the command that registers the gateway for an agent.
  await expect(dialog.getByText(t.shownOnce)).toBeVisible();
  const token = await dialog.getByRole('textbox', { name: t.token }).inputValue();
  // The answer that created it is the one response allowed to carry it.
  guard.secret(token, 'the token', { page, method: 'POST', path: '/api/tokens' });
  expect(/^sk_[A-Za-z0-9_-]{41,}$/.test(token), 'the token has its form').toBe(true);
  const command = await dialog.getByRole('textbox', { name: t.connectCommand }).inputValue();
  guard.secret(command, 'the connect command');
  const expected = `claude mcp add --transport http mcp-registry ${base}/mcp --header "Authorization: Bearer ${token}"`;
  expect(command === expected, 'the command is the one of Claude Code').toBe(true);
  // Another agent is a choice away, and the token stays on top.
  await dialog.getByRole('radio', { name: strings.agentChoice.agents.codex }).click();
  const variable = await dialog
    .getByRole('textbox', { name: strings.connectAgent.variable })
    .inputValue();
  expect(variable === `export MCP_REGISTRY_TOKEN=${token}`).toBe(true);
  await expectSecretly(
    dialog.getByRole('textbox', { name: t.connectCommand }),
    `codex mcp add mcp-registry --url ${base}/mcp --bearer-token-env-var MCP_REGISTRY_TOKEN`,
    'the command is the one of Codex',
  );
  await dialog.getByRole('radio', { name: strings.agentChoice.agents.opencode }).click();
  await expectSecretly(
    dialog.getByRole('textbox', { name: t.connectCommand }),
    `opencode mcp add mcp-registry --url ${base}/mcp --header "Authorization=Bearer ${token}"`,
    'the command is the one of OpenCode',
  );
  const shown = await dialog.getByRole('textbox', { name: t.token, exact: true }).inputValue();
  expect(shown === token).toBe(true);
  // Not vacuous: it is on the page now.
  expect((await page.content()).includes(token), 'the token is on the page').toBe(true);

  // While the token is active it opens /mcp.
  const mcp = (bearer: string) =>
    request.post(`${base}/mcp`, {
      headers: {
        Authorization: `Bearer ${bearer}`,
        'Content-Type': 'application/json',
        Accept: 'application/json, text/event-stream',
      },
      data: { jsonrpc: '2.0', id: 1, method: 'tools/list' },
    });
  expect((await mcp(token)).status()).toBe(200);
  expect((await mcp(`${token}x`)).status()).toBe(401); // negative control: a wrong token is refused

  // The list behind the dialog has the new row, and a press outside of the dialog does not take the
  // value away: only Done and Escape do.
  await expect(page.getByRole('row', { name: /laptop/, includeHidden: true })).toBeVisible();
  const box = await dialog.boundingBox();
  expect(box !== null && box.x > 10 && box.y > 10, 'the corner is outside of the dialog').toBe(
    true,
  );
  await page.mouse.click(5, 5);
  await expectSecretly(
    dialog.getByRole('textbox', { name: t.token, exact: true }),
    token,
    'the token is still shown after a press outside',
  );
  // One that closes is on the page a moment longer.
  await expect(dialog).toHaveAttribute('data-open');
  await dialog.getByRole('button', { name: t.done }).click();
  await expect(dialog).toBeHidden();
  await guard.secretGone(page, token, 'the token');
  await guard.secretGone(page, command, 'the connect command');

  // The list keeps the name and the prefix only.
  const row = page.getByRole('row', { name: /laptop/ });
  await expect(row).toBeVisible();
  const prefix = (await row.getByText(/^sk_\S+…$/).innerText()).replace('…', '');
  expect(prefix).toMatch(/^sk_/);
  expect(token.startsWith(prefix)).toBe(true);
  expect(prefix.length).toBeLessThan(token.length);
  await expect(row.getByText(t.active)).toBeVisible();

  // A reload (the list comes from the server again) still has no token anywhere.
  await reloadDocument(page);
  await shellReady(page);
  await expect(page.getByRole('row', { name: /laptop/ })).toBeVisible();
  await guard.secretGone(page, token, 'the token after a reload');

  // Revoking asks first; declining changes nothing, confirming ends the token.
  const revoke = row.getByRole('button', { name: t.revokeAria('laptop') });
  await revoke.click();
  const question = t.own.revokeQuestion('laptop', true);
  const confirm = page.getByRole('alertdialog', { name: question.title });
  await expect(confirm.getByText(question.description)).toBeVisible();
  await confirm.getByRole('button', { name: strings.confirm.cancel }).click();
  await expect(confirm).toBeHidden();
  expect((await mcp(token)).status()).toBe(200);

  await revoke.click();
  await confirm.getByRole('button', { name: t.revoke }).click();
  await expect(page.getByText(t.revokedToast)).toBeVisible();
  // It no longer works, so it is behind a button, without one of its own.
  await expect(page.getByText(t.own.noneWorks)).toBeVisible();
  await expect(row).toHaveCount(0);
  await page.getByRole('button', { name: t.showOld(1) }).click();
  await expect(row.getByText(t.revoked)).toBeVisible();
  await expect(row.getByRole('button')).toHaveCount(0);
  expect((await mcp(token)).status()).toBe(401);
});
