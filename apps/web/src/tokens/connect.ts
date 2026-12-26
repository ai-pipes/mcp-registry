/** What an agent needs to reach the gateway; `token` is left out for a sign-in through the browser. */

export const gatewayAddress = () => `${window.location.origin}/mcp`;

export const authorizationHeader = (token: string) => `Authorization: Bearer ${token}`;

/** The command that registers the gateway in Claude Code. */
export function connectCommand(token?: string): string {
  const command = `claude mcp add --transport http mcp-registry ${gatewayAddress()}`;
  return token === undefined ? command : `${command} --header "${authorizationHeader(token)}"`;
}
