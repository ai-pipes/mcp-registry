import type { ArtifactKind } from '@mcp/contracts';
import { strings } from '@/strings.ts';

const KIND_BASE: Record<ArtifactKind, '/skills' | '/subagents'> = {
  skill: '/skills',
  subagent: '/subagents',
};

export const ENTRY_FILE: Record<ArtifactKind, 'SKILL.md' | 'SUBAGENT.md'> = {
  skill: 'SKILL.md',
  subagent: 'SUBAGENT.md',
};

/** The page of an artifact (or of its `new`/`edit`/`history`/`diff` sub-page); the slug is encoded. */
export function artifactUrl(
  kind: ArtifactKind,
  slug?: string,
  sub?: 'new' | 'edit' | 'history' | 'diff',
): string {
  const base = KIND_BASE[kind];
  if (sub === 'new') return `${base}/new`;
  if (slug === undefined) return base;
  const page = `${base}/${encodeURIComponent(slug)}`;
  return sub === undefined ? page : `${page}/${sub}`;
}

export const kindText = (kind: ArtifactKind) => strings.artifacts.kinds[kind];
