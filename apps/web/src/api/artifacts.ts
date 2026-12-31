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
import { queryOptions, useInfiniteQuery, useQuery, type QueryClient } from '@tanstack/react-query';
import { z } from 'zod';
import { api } from './client.ts';
import { ApiError, isApiError } from './errors.ts';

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

const rejectedPath = (kind: ArtifactKind, slug: string, id: string) =>
  `${artifactPath(kind, slug)}/diff?from=0&to=rejected&id=${seg(id)}`;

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
  /** The text of the person's own rejected version. */
  rejected: (kind: ArtifactKind, slug: string, id: string | undefined) =>
    ['artifacts', kind, slug, 'rejected', id ?? null] as const,
  /** `pendingId` as in `diff`. */
  checks: (kind: ArtifactKind, slug: string, version: number | 'pending', pendingId?: string) =>
    ['artifacts', kind, slug, 'checks', version, pendingId ?? null] as const,
  folders: ['folders'] as const,
  folderList: (status: ListStatus) => ['folders', status] as const,
  reviews: ['reviews'] as const,
  skillSet: ['skill-set'] as const,
  choices: ['skill-set', 'choices'] as const,
  baselines: ['baselines'] as const,
  /** Every answer about who may see the artifact. */
  accesses: (kind: ArtifactKind, slug: string) => ['artifacts', kind, slug, 'access'] as const,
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

interface Again {
  /** Ask again when a component begins to use it, however fresh the answer that is there. */
  again?: boolean;
}

const onMount = ({ again }: Again) => (again ? { refetchOnMount: 'always' as const } : {});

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

export const useArtifact = (kind: ArtifactKind, slug: string, again: Again = {}) =>
  useQuery({
    ...onMount(again),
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

/** As a refusal it is not tried again: the page goes on with what the artifact is now. */
const replaced = () => new ApiError(409, 'replaced', 'Another version waits for review now');

/**
 * Puts a newer answer about the artifact into the cache, unless it is a late one: versions only grow,
 * so an answer with a lower one was read before what is there.
 */
async function keepView(client: QueryClient, view: ArtifactView): Promise<void> {
  const queryKey = artifactKeys.view(view.kind, view.slug);
  const cached = client.getQueryData<ArtifactView>(queryKey);
  if ((cached?.version ?? 0) > (view.version ?? 0)) return;
  // A read that began earlier must not bring the previous one back.
  await client.cancelQueries({ queryKey, exact: true });
  client.setQueryData(queryKey, view);
}

/** The artifact as it is now. When it is not there, its own query has to say so, and this throws `gone`. */
async function readView(
  client: QueryClient,
  kind: ArtifactKind,
  slug: string,
  gone: unknown,
): Promise<ArtifactView> {
  try {
    return await api.get(artifactPath(kind, slug), ArtifactView);
  } catch (error) {
    if (!isApiError(error) || error.status !== 404) throw error;
    await client.invalidateQueries({ queryKey: artifactKeys.view(kind, slug), exact: true });
    throw gone;
  }
}

/**
 * What `read` answers about the version that waits. The server answers for the one that waits at
 * that moment and does not say which, so the artifact is read again after it. When another one
 * waits by then, or none, the answer is dropped. The artifact in the cache follows what was read.
 */
async function readWaiting<T>(
  client: QueryClient,
  kind: ArtifactKind,
  slug: string,
  pendingId: string,
  read: () => Promise<T>,
): Promise<T> {
  const [answer] = await Promise.allSettled([read()]);
  // A 404 of the artifact would mean a version here.
  const view = await readView(client, kind, slug, replaced());
  const same = view.pending?.id === pendingId;
  const cached = client.getQueryData<ArtifactView>(artifactKeys.view(kind, slug));
  if (!same || view.version !== cached?.version) await keepView(client, view);
  if (!same) throw replaced();
  if (answer.status === 'rejected') throw answer.reason;
  return answer.value;
}

interface Pending {
  /** Which pending version is meant. */
  pendingId?: string | undefined;
  /** Only an answer that is surely about that version (`readWaiting`), under a key of its own. */
  confirm?: boolean | undefined;
}

/** The query of what is said about a version. */
const ofVersion = <T>(
  kind: ArtifactKind,
  slug: string,
  { pendingId, confirm = false }: Pending,
  queryKey: readonly unknown[],
  read: () => Promise<T>,
) =>
  confirm && pendingId !== undefined
    ? queryOptions({
        queryKey: [...queryKey, 'confirmed'],
        queryFn: ({ client }) => readWaiting(client, kind, slug, pendingId, read),
      })
    : queryOptions({ queryKey: [...queryKey], queryFn: read });

export const useDiff = (
  kind: ArtifactKind,
  slug: string,
  from: number,
  to: number | 'pending',
  { enabled = true, ...pending }: Enabled & Pending = {},
) =>
  useQuery({
    enabled,
    ...ofVersion(
      kind,
      slug,
      pending,
      artifactKeys.diff(kind, slug, from, to, pending.pendingId),
      () => api.get(diffPath(kind, slug, from, to), z.array(FileDiff)),
    ),
  });

/**
 * The text of the person's own rejected version, as its diff from nothing. The request names the
 * version, so the answer is about no other one. A 404 says that it is not the last rejected one any
 * more: the artifact in the cache then is what it has become.
 */
export const useRejectedText = (
  { kind, slug, rejected }: ArtifactView,
  { enabled = true }: Enabled = {},
) =>
  useQuery({
    queryKey: artifactKeys.rejected(kind, slug, rejected?.id),
    enabled: enabled && rejected !== undefined,
    queryFn: async ({ client }) => {
      try {
        return await api.get(rejectedPath(kind, slug, rejected?.id ?? ''), z.array(FileDiff));
      } catch (error) {
        if (isApiError(error) && error.status === 404) {
          await keepView(client, await readView(client, kind, slug, error));
        }
        throw error;
      }
    },
  });

export const useChecks = (
  kind: ArtifactKind,
  slug: string,
  version: number | 'pending',
  pending: Pending = {},
) =>
  useQuery(
    ofVersion(
      kind,
      slug,
      pending,
      artifactKeys.checks(kind, slug, version, pending.pendingId),
      () => api.get(checksPath(kind, slug, version), ContentChecks),
    ),
  );

export const useFolders = (
  status: ListStatus = 'active',
  { enabled = true, ...again }: Enabled & Again = {},
) =>
  useQuery({
    ...onMount(again),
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
