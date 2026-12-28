import { useAuth } from '@/auth/AuthProvider.tsx';
import type { AgentKind } from '@/lib/agents.ts';
import { strings } from '@/strings.ts';

const t = strings.connectAgent;

/** Where agents connect. A server that does not tell it yet is taken to be where the page is open. */
export function useGatewayAddress(): string {
  return useAuth().me?.mcpUrl ?? `${window.location.origin}/mcp`;
}

const authorizationHeader = (token: string) => `Authorization: Bearer ${token}`;
const CODEX_VARIABLE = 'MCP_REGISTRY_TOKEN';

/** What the person reads, and what they copy. */
interface Setup {
  text: string;
  fields: { label: string; value: string }[];
}
interface Ways {
  /** With a sign-in through the browser. */
  browser: (address: string) => Setup;
  token: (address: string, token: string) => Setup;
}

const command = (value: string) => ({ label: strings.tokens.connectCommand, value });

/** For an agent without a command known here. */
const byHand = (settings: string): Ways => ({
  browser: (address) => ({
    text: t.addressBrowser(settings),
    fields: [{ label: t.address, value: address }],
  }),
  token: (address, token) => ({
    text: t.addressToken(settings),
    fields: [
      { label: t.address, value: address },
      { label: t.header, value: authorizationHeader(token) },
    ],
  }),
});

const claude = (address: string) => `claude mcp add --transport http mcp-registry ${address}`;
const codex = (address: string) => `codex mcp add mcp-registry --url ${address}`;
const opencode = (address: string) => `opencode mcp add mcp-registry --url ${address}`;

/** How each agent connects to the gateway. */
export const SETUP: Record<AgentKind, Ways> = {
  claude: {
    browser: (address) => ({ text: t.commandBrowser.claude, fields: [command(claude(address))] }),
    token: (address, token) => ({
      text: t.commandToken.claude,
      fields: [command(`${claude(address)} --header "${authorizationHeader(token)}"`)],
    }),
  },
  codex: {
    browser: (address) => ({ text: t.commandBrowser.codex, fields: [command(codex(address))] }),
    // The command names the variable, never the value.
    token: (address, token) => ({
      text: t.commandToken.codex,
      fields: [
        { label: t.variable, value: `export ${CODEX_VARIABLE}=${token}` },
        command(`${codex(address)} --bearer-token-env-var ${CODEX_VARIABLE}`),
      ],
    }),
  },
  opencode: {
    browser: (address) => ({
      text: t.commandBrowser.opencode,
      fields: [
        command(opencode(address)),
        { label: t.signInCommand, value: 'opencode mcp auth mcp-registry' },
      ],
    }),
    // KEY=VALUE, unlike the header itself.
    token: (address, token) => ({
      text: t.commandToken.opencode,
      fields: [command(`${opencode(address)} --header "Authorization=Bearer ${token}"`)],
    }),
  },
  cursor: byHand(t.settingsOf.cursor),
  other: byHand(t.settingsOf.other),
};
