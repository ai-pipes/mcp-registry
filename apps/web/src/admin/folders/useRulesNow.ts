import type { FolderView } from '@mcp/contracts';
import { useFolders } from '@/api/artifacts.ts';
import { sameState } from '@/artifacts/sameState.ts';
import { sameContents } from './folderContents.ts';
import { sameRules } from './policyModel.ts';

/** `folder`: something else of it, for instance that it was restored. */
export type RulesCheck = 'same' | 'rules' | 'contents' | 'folder' | 'unknown';

/**
 * Asks the server whether the folder is still what is on the screen: the folder itself and, where a
 * change opens what is in it (`opens`), how much that is. Another administrator may have closed it
 * since, or somebody may have published into it. A change of the folder after this answer the server
 * finds by the revision that was on the screen; what is published into it then is not seen.
 */
export function useRulesNow(folder: FolderView): (opens: boolean) => Promise<RulesCheck> {
  const { refetch } = useFolders('all');
  return async (opens) => {
    const { data, isSuccess } = await refetch();
    if (!isSuccess) return 'unknown';
    const now = data.find(({ slug }) => slug === folder.slug);
    if (!now || !sameRules(now.policy, folder.policy)) return 'rules';
    if (opens && !sameContents(now.counts, folder.counts)) return 'contents';
    return sameState(now, folder) ? 'same' : 'folder';
  };
}
