import type { FolderView } from '@mcp/contracts';
import { useFolders } from '@/api/artifacts.ts';
import { sameContents } from './folderContents.ts';
import { sameRules } from './policyModel.ts';

export type RulesCheck = 'same' | 'rules' | 'contents' | 'unknown';

/**
 * Asks the server whether the folder is still what is on the screen: its rules and, where a change
 * opens what is in it (`opens`), how much that is. Another administrator may have closed it since,
 * or somebody may have published into it. What is on its way at the same moment is not seen.
 */
export function useRulesNow(folder: FolderView): (opens: boolean) => Promise<RulesCheck> {
  const { refetch } = useFolders('all');
  return async (opens) => {
    const { data, isSuccess } = await refetch();
    if (!isSuccess) return 'unknown';
    const now = data.find(({ slug }) => slug === folder.slug);
    if (!now || !sameRules(now.policy, folder.policy)) return 'rules';
    return opens && !sameContents(now.counts, folder.counts) ? 'contents' : 'same';
  };
}
