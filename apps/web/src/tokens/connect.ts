import { useAuth } from '@/auth/AuthProvider.tsx';

/** What an agent needs to reach the gateway; `token` is left out for a sign-in through the browser. */

/** The agents a person chooses from, in this order. */
export const AGENTS = ['claude', 'codex', 'cursor', 'other'] as const;
export type AgentKind = (typeof AGENTS)[number];

/** Where agents connect. A server that does not tell it yet is taken to be where the page is open. */
export function useGatewayAddress(): string {
  return useAuth().me?.mcpUrl ?? `${window.location.origin}/mcp`;
}

export const authorizationHeader = (token: string) => `Authorization: Bearer ${token}`;

const CODEX_VARIABLE = 'MCP_REGISTRY_TOKEN';

/** Gives Codex the token: its command names the variable, never the value. */
export const exportToken = (token: string) => `export ${CODEX_VARIABLE}=${token}`;

/** The command that registers the gateway in an agent that has one. */
export function connectCommand(agent: 'claude' | 'codex', address: string, token?: string): string {
  if (agent === 'codex') {
    const command = `codex mcp add mcp-registry --url ${address}`;
    return token === undefined ? command : `${command} --bearer-token-env-var ${CODEX_VARIABLE}`;
  }
  const command = `claude mcp add --transport http mcp-registry ${address}`;
  return token === undefined ? command : `${command} --header "${authorizationHeader(token)}"`;
}
