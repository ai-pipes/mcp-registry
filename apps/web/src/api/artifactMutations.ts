import {
  ArtifactVersionResponse,
  FolderView,
  type ArtifactKind,
  type CreateFolderRequest,
  type FolderPolicy,
  type MoveArtifactRequest,
  type RestoreVersionRequest,
  type SetBaselineRequest,
  type UpdateFolderRequest,
} from '@mcp/contracts';
import { useMutation, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { artifactKeys, artifactPath } from './artifacts.ts';
import { api } from './client.ts';
import { isApiError } from './errors.ts';

/**
 * Any artifact change can move lists, folder counts, the review queue, the skill set and the
 * baselines (whose rows name artifacts). `decided` is the id of a version that waits no more: what was
 * read of it as the waiting one is not asked for again, as there is none.
 */
export async function invalidateArtifacts(client: QueryClient, decided?: string): Promise<void> {
  await Promise.all([
    client.invalidateQueries({
      queryKey: artifactKeys.all,
      predicate: ({ queryKey }) => decided === undefined || !queryKey.includes(decided),
    }),
    client.invalidateQueries({ queryKey: artifactKeys.folders }),
    client.invalidateQueries({ queryKey: artifactKeys.reviews }),
    client.invalidateQueries({ queryKey: artifactKeys.skillSet }),
    client.invalidateQueries({ queryKey: artifactKeys.baselines }),
  ]);
}

function useArtifactMutation<V, R>(
  fn: (v: V) => Promise<R>,
  decided?: (v: V) => string,
  onRefused?: (client: QueryClient, error: Error, v: V) => void,
) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: (_, v) => invalidateArtifacts(client, decided?.(v)),
    onError: (error, v) => onRefused?.(client, error, v),
  });
}

const seg = encodeURIComponent;

export const useCreateArtifact = (kind: ArtifactKind) =>
  useArtifactMutation((form: FormData) =>
    api.upload('POST', artifactPath(kind), form, ArtifactVersionResponse),
  );

export const usePublishVersion = (kind: ArtifactKind, slug: string) =>
  useArtifactMutation((form: FormData) =>
    api.upload('PUT', artifactPath(kind, slug), form, ArtifactVersionResponse),
  );

export const useRestoreVersion = (kind: ArtifactKind, slug: string) =>
  useArtifactMutation((body: RestoreVersionRequest) =>
    api.post(artifactPath(kind, slug, 'restore'), body, ArtifactVersionResponse),
  );

export const useSetArtifactArchived = (kind: ArtifactKind, slug: string) =>
  useArtifactMutation((archived: boolean) =>
    api.post(artifactPath(kind, slug, archived ? 'archive' : 'unarchive')),
  );

export const useMoveArtifact = (kind: ArtifactKind, slug: string) =>
  useArtifactMutation((body: MoveArtifactRequest) =>
    api.post(artifactPath(kind, slug, 'move'), body),
  );

/**
 * A decision on the version that waits. A refusal means that something has changed: all of it is read
 * again, without waiting for it.
 */
export const useReview = (kind: ArtifactKind, slug: string) =>
  useArtifactMutation(
    ({
      action,
      versionId,
      note,
    }: {
      action: 'approve' | 'reject';
      versionId: string;
      note?: string;
    }) =>
      api.post(
        artifactPath(kind, slug, action),
        note?.trim() ? { versionId, note } : { versionId },
        ArtifactVersionResponse,
      ),
    ({ versionId }) => versionId,
    (client, error, { versionId }) => {
      const gone = isApiError(error) && error.code === 'no_pending';
      void invalidateArtifacts(client, gone ? versionId : undefined);
    },
  );

export const useCreateFolder = () =>
  useArtifactMutation((body: CreateFolderRequest) => api.post('/api/folders', body, FolderView));

export const useUpdateFolder = (slug: string) =>
  useArtifactMutation((body: UpdateFolderRequest) =>
    api.put(`/api/folders/${seg(slug)}`, body, FolderView),
  );

/** `revision` is that of the folder as it was seen; an earlier server gives none. */
const policyPath = (slug: string, revision: number | undefined) =>
  `/api/folders/${seg(slug)}/policy${revision === undefined ? '' : `?revision=${revision}`}`;

export const useSetFolderPolicy = (slug: string) =>
  useArtifactMutation(
    ({ policy, revision }: { policy: FolderPolicy; revision?: number | undefined }) =>
      api.put(policyPath(slug, revision), policy, FolderView),
  );

export const useClearFolderPolicy = (slug: string) =>
  useArtifactMutation(({ revision }: { revision?: number | undefined }) =>
    api.deleteJson(policyPath(slug, revision), FolderView),
  );

export const useSetFolderArchived = (slug: string) =>
  useArtifactMutation((archived: boolean) =>
    api.post(
      `/api/folders/${seg(slug)}/${archived ? 'archive' : 'unarchive'}`,
      undefined,
      FolderView,
    ),
  );

export interface SubscriptionChange {
  action: 'subscribe' | 'unsubscribe';
  skill?: string;
  folder?: string;
}

/** The request alone: whoever calls it makes the skill set out of date. */
export const changeSubscription = ({ action, skill, folder }: SubscriptionChange) =>
  api.post(`/api/skill-set/${action}`, {
    ...(skill ? { skill } : {}),
    ...(folder ? { folder } : {}),
  });

/** The request alone, as `changeSubscription`. */
export const changeHidden = ({ slug, hidden }: { slug: string; hidden: boolean }) =>
  api.put(`/api/skill-set/hidden/${seg(slug)}`, { hidden });

function useBaselineMutation<V>(fn: (v: V) => Promise<void>, slugOf: (v: V) => string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: async (_, v) => {
      await Promise.all([
        client.invalidateQueries({ queryKey: artifactKeys.baselines }),
        client.invalidateQueries({ queryKey: artifactKeys.skillSet }),
        // They also say who gets the skill.
        client.invalidateQueries({ queryKey: artifactKeys.accesses('skill', slugOf(v)) }),
      ]);
    },
  });
}

export const useSetBaseline = () =>
  useBaselineMutation(
    ({ slug, body }: { slug: string; body: SetBaselineRequest }) =>
      api.put(`/api/baselines/${seg(slug)}`, body),
    ({ slug }) => slug,
  );

export const useRemoveBaseline = () =>
  useBaselineMutation(
    (slug: string) => api.delete(`/api/baselines/${seg(slug)}`),
    (slug) => slug,
  );
