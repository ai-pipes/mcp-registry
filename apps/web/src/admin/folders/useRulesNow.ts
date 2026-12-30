import type { FolderView } from '@mcp/contracts';
import { useFolders } from '@/api/artifacts.ts';
import { sameRules } from './policyModel.ts';

export type RulesCheck = 'same' | 'changed' | 'unknown';

/**
 * Asks the server whether the folder still has the rules that are on the screen. What a change of
 * them does is judged from those, and it may open the folder to everyone: another administrator may
 * have closed it since they were read. A change that is on its way at the same moment is not seen.
 */
export function useRulesNow(folder: FolderView): () => Promise<RulesCheck> {
  const { refetch } = useFolders('all');
  return async () => {
    const { data, isSuccess } = await refetch();
    if (!isSuccess) return 'unknown';
    const now = data.find(({ slug }) => slug === folder.slug);
    return sameRules(now?.policy, folder.policy) ? 'same' : 'changed';
  };
}
