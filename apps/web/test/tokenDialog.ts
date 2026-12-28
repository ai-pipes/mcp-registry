import { within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { expect } from 'vite-plus/test';
import { AGENT_NAMES } from './agents.ts';

/** A dialog that shows a new token: the token stays on top while the person chooses the agent. */
export async function expectSetupOfEveryAgent(
  user: UserEvent,
  element: HTMLElement,
  token: string,
  address: string,
) {
  const dialog = within(element);
  const fields = () =>
    dialog
      .getAllByRole<HTMLInputElement>('textbox')
      .map((field) => field.value === token || field.value);
  const header = `Authorization: Bearer ${token}`;
  const claude = `claude mcp add --transport http mcp-registry ${address} --header "${header}"`;
  const agents = within(dialog.getByRole('radiogroup', { name: 'Agent' }));
  expect(agents.getAllByRole('radio').map((radio) => radio.textContent)).toEqual(AGENT_NAMES);
  expect(dialog.getByText('The token is shown only once')).toBeTruthy();
  // `true` stands for the token itself.
  expect(fields()).toEqual([true, claude]);
  await user.click(agents.getByRole('radio', { name: 'Codex' }));
  expect(fields()).toEqual([
    true,
    `export MCP_REGISTRY_TOKEN=${token}`,
    `codex mcp add mcp-registry --url ${address} --bearer-token-env-var MCP_REGISTRY_TOKEN`,
  ]);
  await user.click(dialog.getByRole('button', { name: 'Copy: Command that sets the token' }));
  expect(await navigator.clipboard.readText()).toBe(`export MCP_REGISTRY_TOKEN=${token}`);
  await user.click(agents.getByRole('radio', { name: 'OpenCode' }));
  expect(fields()).toEqual([
    true,
    `opencode mcp add mcp-registry --url ${address} --header "Authorization=Bearer ${token}"`,
  ]);
  await user.click(agents.getByRole('radio', { name: 'Cursor' }));
  expect(fields()).toEqual([true, address, header]);
  await user.click(agents.getByRole('radio', { name: 'Another agent' }));
  expect(fields()).toEqual([true, address, header]);
  expect(dialog.getByText('The token is shown only once')).toBeTruthy();
}
