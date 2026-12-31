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

/** The page of an artifact (or of its `new`/`edit`/`history`/`diff`/`access` sub-page); the slug is encoded. */
export function artifactUrl(
  kind: ArtifactKind,
  slug?: string,
  sub?: 'new' | 'edit' | 'history' | 'diff' | 'access',
): string {
  const base = KIND_BASE[kind];
  if (sub === 'new') return `${base}/new`;
  if (slug === undefined) return base;
  const page = `${base}/${encodeURIComponent(slug)}`;
  return sub === undefined ? page : `${page}/${sub}`;
}

/** The comparison of two versions, or of one with the version that waits; `from` 0 is nothing. */
export const compareUrl = (
  kind: ArtifactKind,
  slug: string,
  from: number,
  to: number | 'pending',
): string => `${artifactUrl(kind, slug, 'diff')}?from=${from}&to=${to}`;

/** An edit that goes on from the person's rejected version. */
export const rejectedEditUrl = (kind: ArtifactKind, slug: string): string =>
  `${artifactUrl(kind, slug, 'edit')}?from=rejected`;

/** The review page of an artifact's pending version; the slug is encoded. */
export const reviewUrl = (kind: ArtifactKind, slug: string): string =>
  `/reviews/${kind}/${encodeURIComponent(slug)}`;

export const kindText = (kind: ArtifactKind) => strings.artifacts.kinds[kind];

const SLUG_RE = /^[a-z0-9]+(-[a-z0-9]+)*$/;

/** A valid slug (the domain's `ParseSlug`): kebab-case, 1–64 characters. */
export const isSlug = (s: string): boolean => s.length <= 64 && SLUG_RE.test(s);
