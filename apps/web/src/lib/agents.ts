/**
 * The agents a person chooses from, in this order, in every place that asks. A place says what it
 * shows in a `Record<AgentKind, ...>`, so a new agent does not compile until each has its text.
 */
export const AGENTS = ['claude', 'codex', 'opencode', 'cursor', 'other'] as const;
export type AgentKind = (typeof AGENTS)[number];
