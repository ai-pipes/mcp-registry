import {
  ArtifactAccess,
  ArtifactList,
  ArtifactView,
  Baseline,
  BaselineCheck,
  ContentChecks,
  FileDiff,
  FolderView,
  ReviewItem,
  SkillSetChoices,
  SkillSetEntry,
  MAX_ARTIFACTS_LIMIT,
  VersionView,
  type AccessInput,
  type ArtifactKind,
  type ArtifactSummary,
} from '@mcp/contracts';
import { useInfiniteQuery, useQuery } from '@tanstack/react-query';
import { z } from 'zod';
import { api } from './client.ts';

export type ListStatus = 'active' | 'archived' | 'all';

export interface ArtifactListQuery {
  status?: ListStatus;
  folder?: string;
  q?: string;
}

/** Which page of a list: the `nextCursor` of the one before, and how many artifacts on it. */
interface PageParams {
  cursor?: string | undefined;
  limit?: number;
}

type Sub = 'history' | 'restore' | 'archive' | 'unarchive' | 'move' | 'approve' | 'reject';

const seg = encodeURIComponent;

/** `/api/artifacts/<kind>[/<slug>[/<sub>]]`, the slug encoded. */
export function artifactPath(kind: ArtifactKind, slug?: string, sub?: Sub): string {
  const base = `/api/artifacts/${kind}`;
  if (slug === undefined) return base;
  return sub === undefined ? `${base}/${seg(slug)}` : `${base}/${seg(slug)}/${sub}`;
}

export const versionPath = (kind: ArtifactKind, slug: string, n: number) =>
  `${artifactPath(kind, slug)}/versions/${n}`;

/** The URL of one file; `path` is a query value, so every reserved character is escaped. */
export function fileUrl(kind: ArtifactKind, slug: string, path: string, version?: number): string {
  const v = version === undefined ? '' : `&version=${version}`;
  return `${artifactPath(kind, slug)}/file?path=${seg(path)}${v}`;
}

export const diffPath = (kind: ArtifactKind, slug: string, from: number, to: number | 'pending') =>
  `${artifactPath(kind, slug)}/diff?from=${from}&to=${to}`;

const checksPath = (kind: ArtifactKind, slug: string, version: number | 'pending') =>
  `${artifactPath(kind, slug)}/checks?version=${version}`;

/** The URL of one page of the list with only the non-empty params; `q` is trimmed. */
export function listPath(
  kind: ArtifactKind,
  q: ArtifactListQuery,
  { cursor, limit }: PageParams = {},
): string {
  const params = new URLSearchParams();
  if (q.status) params.set('status', q.status);
  if (q.folder) params.set('folder', q.folder);
  const text = q.q?.trim();
  if (text) params.set('q', text);
  if (limit !== undefined) params.set('limit', String(limit));
  if (cursor !== undefined) params.set('cursor', cursor);
  const qs = params.toString();
  return qs ? `${artifactPath(kind)}?${qs}` : artifactPath(kind);
}

export const artifactKeys = {
  all: ['artifacts'] as const,
  list: (kind: ArtifactKind, q: ArtifactListQuery) => ['artifacts', kind, 'list', q] as const,
  allActive: (kind: ArtifactKind) => ['artifacts', kind, 'all', 'active'] as const,
  view: (kind: ArtifactKind, slug: string) => ['artifacts', kind, slug] as const,
  version: (kind: ArtifactKind, slug: string, n: number) =>
    ['artifacts', kind, slug, 'version', n] as const,
  file: (kind: ArtifactKind, slug: string, path: string, version: number | undefined) =>
    ['artifacts', kind, slug, 'file', path, version ?? null] as const,
  history: (kind: ArtifactKind, slug: string) => ['artifacts', kind, slug, 'history'] as const,
  /**
   * `pendingId` names the pending version a `to=pending` diff is read for: a replaced pending
   * version then never answers from the cache for its successor.
   */
  diff: (
    kind: ArtifactKind,
    slug: string,
    from: number,
    to: number | 'pending',
    pendingId?: string,
  ) => ['artifacts', kind, slug, 'diff', from, to, pendingId ?? null] as const,
  /** `pendingId` as in `diff`. */
  checks: (kind: ArtifactKind, slug: string, version: number | 'pending', pendingId?: string) =>
    ['artifacts', kind, slug, 'checks', version, pendingId ?? null] as const,
  folders: ['folders'] as const,
  folderList: (status: ListStatus) => ['folders', status] as const,
  reviews: ['reviews'] as const,
  skillSet: ['skill-set'] as const,
  choices: ['skill-set', 'choices'] as const,
  baselines: ['baselines'] as const,
  access: (kind: ArtifactKind, slug: string, q: AccessQuery) =>
    ['artifacts', kind, slug, 'access', q.folder ?? null, q.user ?? null] as const,
  baselineCheck: (skill: string | null, access: AccessInput) =>
    ['baselines', 'check', skill, access] as const,
};

/** `folder`: as if the artifact were in that folder; `user`: also about one person. */
interface AccessQuery {
  folder?: string | undefined;
  user?: string | undefined;
}

interface Enabled {
  enabled?: boolean;
}

const LIST_PAGE = 20;

/**
 * A list read page by page, the next one on demand (`fetchNextPage`): for showing artifacts. The
 * server applies the filters, so they cover the whole catalog. What needs every artifact uses
 * `useAllActiveArtifacts`.
 */
export const useArtifactPages = (kind: ArtifactKind, q: ArtifactListQuery) =>
  useInfiniteQuery({
    queryKey: artifactKeys.list(kind, q),
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam }) =>
      // A search is one page, as long as the server lets it be.
      api.get(
        listPath(kind, q, q.q?.trim() ? {} : { limit: LIST_PAGE, cursor: pageParam }),
        ArtifactList,
      ),
    getNextPageParam: (last) => last.nextCursor,
  });

/** The active artifacts from a page (the first without `cursor`) to the last. */
async function activeFrom(kind: ArtifactKind, cursor?: string): Promise<ArtifactSummary[]> {
  const path = listPath(kind, { status: 'active' }, { limit: MAX_ARTIFACTS_LIMIT, cursor });
  const { artifacts, nextCursor } = await api.get(path, ArtifactList);
  return nextCursor === undefined
    ? artifacts
    : [...artifacts, ...(await activeFrom(kind, nextCursor))];
}

/** Every active artifact of the kind, all pages read: for pickers that filter in the browser. */
export const useAllActiveArtifacts = (kind: ArtifactKind, { enabled = true }: Enabled = {}) =>
  useQuery({
    queryKey: artifactKeys.allActive(kind),
    enabled,
    queryFn: () => activeFrom(kind),
  });

export const useArtifact = (kind: ArtifactKind, slug: string) =>
  useQuery({
    queryKey: artifactKeys.view(kind, slug),
    queryFn: () => api.get(artifactPath(kind, slug), ArtifactView),
  });

export const useVersion = (
  kind: ArtifactKind,
  slug: string,
  n: number,
  { enabled = true }: Enabled = {},
) =>
  useQuery({
    queryKey: artifactKeys.version(kind, slug, n),
    enabled,
    queryFn: () => api.get(versionPath(kind, slug, n), VersionView),
  });

export const useArtifactText = (
  kind: ArtifactKind,
  slug: string,
  path: string,
  version: number | undefined,
  { enabled = true }: Enabled = {},
) =>
  useQuery({
    queryKey: artifactKeys.file(kind, slug, path, version),
    enabled,
    queryFn: () => api.getText(fileUrl(kind, slug, path, version)),
  });

export const useHistory = (kind: ArtifactKind, slug: string, { enabled = true }: Enabled = {}) =>
  useQuery({
    queryKey: artifactKeys.history(kind, slug),
    enabled,
    queryFn: () => api.get(artifactPath(kind, slug, 'history'), z.array(VersionView)),
  });

export const useDiff = (
  kind: ArtifactKind,
  slug: string,
  from: number,
  to: number | 'pending',
  { enabled = true, pendingId }: Enabled & { pendingId?: string | undefined } = {},
) =>
  useQuery({
    queryKey: artifactKeys.diff(kind, slug, from, to, pendingId),
    enabled,
    queryFn: () => api.get(diffPath(kind, slug, from, to), z.array(FileDiff)),
  });

export const useChecks = (
  kind: ArtifactKind,
  slug: string,
  version: number | 'pending',
  { pendingId }: { pendingId?: string | undefined } = {},
) =>
  useQuery({
    queryKey: artifactKeys.checks(kind, slug, version, pendingId),
    queryFn: () => api.get(checksPath(kind, slug, version), ContentChecks),
  });

export const useFolders = (status: ListStatus = 'active', { enabled = true }: Enabled = {}) =>
  useQuery({
    enabled,
    queryKey: artifactKeys.folderList(status),
    queryFn: () => api.get(`/api/folders?status=${status}`, z.array(FolderView)),
  });

export const useReviews = ({ enabled = true }: Enabled = {}) =>
  useQuery({
    enabled,
    queryKey: artifactKeys.reviews,
    queryFn: () => api.get('/api/reviews', z.array(ReviewItem)),
  });

export const readSkillSet = () => api.get('/api/skill-set', z.array(SkillSetEntry));

export const useSkillSet = ({ enabled = true }: Enabled = {}) =>
  useQuery({ queryKey: artifactKeys.skillSet, enabled, queryFn: readSkillSet });

export const readChoices = () => api.get('/api/skill-set/choices', SkillSetChoices);

export const useChoices = ({ enabled = true }: Enabled = {}) =>
  useQuery({ queryKey: artifactKeys.choices, enabled, queryFn: readChoices });

export const useBaselines = ({ enabled = true }: Enabled = {}) =>
  useQuery({
    queryKey: artifactKeys.baselines,
    enabled,
    queryFn: () => api.get('/api/baselines', z.array(Baseline)),
  });

/**
 * Who may see an artifact and why (admins only). Always read again when shown: people, groups and
 * baselines change without any change of the artifact.
 */
export const useArtifactAccess = (
  kind: ArtifactKind,
  slug: string,
  q: AccessQuery = {},
  { enabled = true }: Enabled = {},
) =>
  useQuery({
    queryKey: artifactKeys.access(kind, slug, q),
    enabled,
    staleTime: 0,
    queryFn: () => {
      const params = new URLSearchParams();
      if (q.folder !== undefined) params.set('folder', q.folder);
      if (q.user !== undefined) params.set('user', q.user);
      const qs = params.toString();
      const path = `${artifactPath(kind, slug)}/access`;
      return api.get(qs ? `${path}?${qs}` : path, ArtifactAccess);
    },
  });

/** Whom a baseline with this access would not reach (admins only); nothing is saved. */
export const useBaselineCheck = (skill: string | null, access: AccessInput) =>
  useQuery({
    queryKey: artifactKeys.baselineCheck(skill, access),
    enabled:
      skill !== null &&
      (access.kind === 'all' || access.groups.length + (access.users?.length ?? 0) > 0),
    staleTime: 0,
    queryFn: () => api.post(`/api/baselines/${seg(skill ?? '')}/check`, { access }, BaselineCheck),
  });
