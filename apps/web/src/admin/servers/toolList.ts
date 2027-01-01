import type { AdminTool } from '@mcp/contracts';

/** The filters of the list in the address, with their values. */
export const TOOL_LIST_FILTERS: Record<'effect' | 'seen' | 'rule' | 'checks', readonly string[]> = {
  effect: ['reads', 'deletes', 'unsaid'],
  seen: ['seen', 'hidden'],
  rule: ['same', 'own'],
  checks: ['found'],
};

export type ToolEffect = 'reads' | 'changes' | 'deletes' | 'unsaid';

/**
 * What the server claims that its tool does: a help in picking tools, never a protection. Two claims
 * may contradict each other, and both are told.
 */
export function toolEffects({
  annotations: { readOnlyHint, destructiveHint },
}: Pick<AdminTool, 'annotations'>): ToolEffect[] {
  if (readOnlyHint === undefined && destructiveHint === undefined) return ['unsaid'];
  const effects: ToolEffect[] = [];
  if (readOnlyHint === true) effects.push('reads');
  if (destructiveHint === true) effects.push('deletes');
  return effects.length > 0 ? effects : ['changes'];
}

/** Whether a tool is narrower than its server. */
export const hasOwnAccess = (tool: AdminTool) => tool.access?.kind === 'groups';

/** The tools whose name, title or description holds `q` and that match every filter; empty is any. */
export function filterTools(
  tools: AdminTool[],
  q: string,
  f: Record<keyof typeof TOOL_LIST_FILTERS, string>,
): AdminTool[] {
  const text = q.trim().toLowerCase();
  return tools.filter(
    (tool) =>
      [tool.name, tool.title ?? '', tool.description].some((s) => s.toLowerCase().includes(text)) &&
      (f.effect === '' || toolEffects(tool).some((effect) => effect === f.effect)) &&
      (f.seen === '' || tool.hidden === (f.seen === 'hidden')) &&
      (f.rule === '' || hasOwnAccess(tool) === (f.rule === 'own')) &&
      (f.checks === '' || tool.checks !== undefined),
  );
}
