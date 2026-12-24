import type { AccessInput, AdminTool } from '@mcp/contracts';

/** The most tools one batch request changes (the contract's limit). */
export const BATCH_LIMIT = 500;

export const TOOL_FILTERS = [
  'all',
  'ruled',
  'hidden',
  'readOnly',
  'destructive',
  'unhinted',
] as const;
export type ToolFilter = (typeof TOOL_FILTERS)[number];
export const isToolFilter = (v: unknown): v is ToolFilter => TOOL_FILTERS.some((f) => f === v);

const FILTERS: Record<ToolFilter, (tool: AdminTool) => boolean> = {
  all: () => true,
  ruled: (tool) => tool.access !== undefined,
  hidden: (tool) => tool.hidden,
  // What the upstream claims about its own tool: a help in picking tools, never a protection.
  readOnly: (tool) => tool.annotations.readOnlyHint === true,
  destructive: (tool) => tool.annotations.destructiveHint === true,
  unhinted: ({ annotations: a }) => a.readOnlyHint === undefined && a.destructiveHint === undefined,
};

/** The tools a filter keeps whose name, title or description holds the query (any case). */
export function findTools(tools: AdminTool[], filter: ToolFilter, query: string): AdminTool[] {
  const q = query.trim().toLowerCase();
  return tools.filter(
    (tool) =>
      FILTERS[filter](tool) &&
      `${tool.name} ${tool.title ?? ''} ${tool.description}`.toLowerCase().includes(q),
  );
}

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
