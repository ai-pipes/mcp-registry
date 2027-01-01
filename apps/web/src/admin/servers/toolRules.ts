import type { AccessInput, AdminTool } from '@mcp/contracts';

/** The most tools one batch request changes (the contract's limit). */
export const BATCH_LIMIT = 500;

/** Whether the tools have different rules now (no rule is one of them). */
export function rulesDiffer(tools: AdminTool[]): boolean {
  return new Set(tools.map((tool) => JSON.stringify(tool.access ?? null))).size > 1;
}

/**
 * The groups of a tool's rule that the server's own access does not list. A rule never opens the
 * server, so being in such a group alone gives nobody the tool.
 */
export function groupsWithoutServer(rule: AccessInput, server: AccessInput): string[] {
  if (rule.kind !== 'groups' || server.kind !== 'groups') return [];
  return rule.groups.filter((g) => !server.groups.includes(g));
}
