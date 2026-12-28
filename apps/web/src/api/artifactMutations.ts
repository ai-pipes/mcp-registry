import {
  ArtifactVersionResponse,
  FolderView,
  type ArtifactKind,
  type CreateFolderRequest,
  type FolderPolicy,
  type RestoreVersionRequest,
  type SetBaselineRequest,
  type UpdateFolderRequest,
} from '@mcp/contracts';
import { useMutation, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { artifactKeys, artifactPath } from './artifacts.ts';
import { api } from './client.ts';

/**
 * Any artifact change can move lists, folder counts, the review queue, the skill set and the
 * baselines (whose rows name artifacts).
 */
export async function invalidateArtifacts(client: QueryClient): Promise<void> {
  await Promise.all([
    client.invalidateQueries({ queryKey: artifactKeys.all }),
    client.invalidateQueries({ queryKey: artifactKeys.folders }),
    client.invalidateQueries({ queryKey: artifactKeys.reviews }),
    client.invalidateQueries({ queryKey: artifactKeys.skillSet }),
    client.invalidateQueries({ queryKey: artifactKeys.baselines }),
  ]);
}

function useArtifactMutation<V, R>(fn: (v: V) => Promise<R>) {
  const client = useQueryClient();
  return useMutation({ mutationFn: fn, onSuccess: () => invalidateArtifacts(client) });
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
  useArtifactMutation((folder: string) => api.post(artifactPath(kind, slug, 'move'), { folder }));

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
  );

export const useCreateFolder = () =>
  useArtifactMutation((body: CreateFolderRequest) => api.post('/api/folders', body, FolderView));

export const useUpdateFolder = (slug: string) =>
  useArtifactMutation((body: UpdateFolderRequest) =>
    api.put(`/api/folders/${seg(slug)}`, body, FolderView),
  );

export const useSetFolderPolicy = (slug: string) =>
  useArtifactMutation((body: FolderPolicy) =>
    api.put(`/api/folders/${seg(slug)}/policy`, body, FolderView),
  );

export const useClearFolderPolicy = (slug: string) =>
  useArtifactMutation(() => api.deleteJson(`/api/folders/${seg(slug)}/policy`, FolderView));

export const useSetFolderArchived = (slug: string) =>
  useArtifactMutation((archived: boolean) =>
    api.post(
      `/api/folders/${seg(slug)}/${archived ? 'archive' : 'unarchive'}`,
      undefined,
      FolderView,
    ),
  );

function useSkillSetMutation<V>(fn: (v: V) => Promise<void>) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: () => client.invalidateQueries({ queryKey: artifactKeys.skillSet }),
  });
}

interface SubscriptionChange {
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

export const useSubscription = () => useSkillSetMutation(changeSubscription);

export const useSetHidden = () => useSkillSetMutation(changeHidden);

function useBaselineMutation<V>(fn: (v: V) => Promise<void>) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: async () => {
      await Promise.all([
        client.invalidateQueries({ queryKey: artifactKeys.baselines }),
        client.invalidateQueries({ queryKey: artifactKeys.skillSet }),
      ]);
    },
  });
}

export const useSetBaseline = () =>
  useBaselineMutation(({ slug, body }: { slug: string; body: SetBaselineRequest }) =>
    api.put(`/api/baselines/${seg(slug)}`, body),
  );

export const useRemoveBaseline = () =>
  useBaselineMutation((slug: string) => api.delete(`/api/baselines/${seg(slug)}`));
