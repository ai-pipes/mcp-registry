import { screen } from '@testing-library/react';
import { describe, expect, it } from 'vite-plus/test';
import { AuthProvider, useAuth } from '@/auth/AuthProvider.tsx';
import { signIn } from '../../test/msw/handlers.ts';
import { renderWithApp } from '../../test/setup.ts';
import { AgentSetup } from './AgentSetup.tsx';
import type { AgentKind } from '@/lib/agents.ts';

const TOKEN = 'sk_abcdSECRETSECRET';
const PUBLIC = 'https://tools.example.com/gateway/mcp';
const OF_THE_PAGE = `${window.location.origin}/mcp`;

function Setup(props: { agent: AgentKind; token?: string }) {
  return useAuth().me && <AgentSetup {...props} />;
}

/** On a page of its own: it needs no dialog around it. */
async function show(agent: AgentKind, { token, mcpUrl }: { token?: string; mcpUrl?: string }) {
  signIn('member', 'u1', mcpUrl);
  renderWithApp(
    <AuthProvider>
      <Setup agent={agent} {...(token && { token })} />
    </AuthProvider>,
  );
  await screen.findAllByRole('textbox');
  return screen.getAllByRole<HTMLInputElement>('textbox').map(({ value }) => value);
}

describe.each([
  ['the address the server tells', { mcpUrl: PUBLIC }, PUBLIC],
  ['the address of the page when an older server tells none', {}, OF_THE_PAGE],
])('%s', (_what, me, address) => {
  it.each<[AgentKind, string[]]>([
    ['claude', [`claude mcp add --transport http mcp-registry ${address}`]],
    ['codex', [`codex mcp add mcp-registry --url ${address}`]],
    [
      'opencode',
      [`opencode mcp add mcp-registry --url ${address}`, 'opencode mcp auth mcp-registry'],
    ],
    ['cursor', [address]],
    ['other', [address]],
  ])('is given to %s for a sign-in through the browser', async (agent, values) => {
    expect(await show(agent, me)).toEqual(values);
  });

  it.each<[AgentKind, string[]]>([
    [
      'claude',
      [
        `claude mcp add --transport http mcp-registry ${address} --header "Authorization: Bearer ${TOKEN}"`,
      ],
    ],
    [
      'codex',
      [
        `export MCP_REGISTRY_TOKEN=${TOKEN}`,
        `codex mcp add mcp-registry --url ${address} --bearer-token-env-var MCP_REGISTRY_TOKEN`,
      ],
    ],
    [
      'opencode',
      [`opencode mcp add mcp-registry --url ${address} --header "Authorization=Bearer ${TOKEN}"`],
    ],
    ['cursor', [address, `Authorization: Bearer ${TOKEN}`]],
    ['other', [address, `Authorization: Bearer ${TOKEN}`]],
  ])('is given to %s with a token', async (agent, values) => {
    expect(await show(agent, { ...me, token: TOKEN })).toEqual(values);
  });
});

describe('Codex', () => {
  it('is told what to do when no browser opens, and how to sign in later', async () => {
    await show('codex', {});
    expect(
      screen.getByText(/If no browser opens, use the address it prints/).textContent,
    ).toContain('To sign in later, run codex mcp login mcp-registry.');
  });

  it('with a token is told to keep the variable', async () => {
    await show('codex', { token: TOKEN });
    expect(screen.getByText(/reads the variable at every start/).textContent).toContain(
      'shell profile',
    );
    expect(screen.queryByText(/codex mcp login/)).toBeNull();
  });
});

describe('OpenCode', () => {
  // 1.x adds a server for every project, 2.x for the one the command runs in.
  const WHERE =
    'Depending on its version, OpenCode adds the gateway to this project only or to all of them.';

  it('is told where the command adds the gateway, and what the second one does', async () => {
    await show('opencode', {});
    expect(document.body.textContent).toContain(
      `Run both commands in a terminal, in the folder of your project. The second one opens your browser for the sign-in. ${WHERE}`,
    );
  });

  it('with a token is told that its settings file holds it', async () => {
    await show('opencode', { token: TOKEN });
    expect(document.body.textContent).toContain(
      `Run this command in a terminal, in the folder of your project. ${WHERE} The token is then in its settings file: do not commit or share it.`,
    );
  });
});
