import type { FolderView } from '@mcp/contracts';
import { useFolders } from '@/api/artifacts.ts';
import { sameContents } from './folderContents.ts';
import { sameRules } from './policyModel.ts';

export type RulesCheck =
  /** `revision` came with what was compared, unless the server is an earlier one. */
  { found: 'same'; revision: number | undefined } | { found: 'rules' | 'contents' | 'unknown' };

/** Why a change was refused as decided on what is no longer there: more than the rules may change. */
export const whyOutdated = ({ found }: RulesCheck) => (found === 'same' ? 'folder' : found);

/**
 * Asks the server whether the folder is still what is on the screen: its rules and, where a change
 * opens what is in it (`opens`), how much that is. Another administrator may have closed it since,
 * or somebody may have published into it. What happens to the folder after this answer, the server
 * finds by the revision; what is published into it at that moment is not seen.
 */
export function useRulesNow(folder: FolderView): (opens: boolean) => Promise<RulesCheck> {
  const { refetch } = useFolders('all');
  return async (opens) => {
    const { data, isSuccess } = await refetch();
    if (!isSuccess) return { found: 'unknown' };
    const now = data.find(({ slug }) => slug === folder.slug);
    if (!now || !sameRules(now.policy, folder.policy)) return { found: 'rules' };
    if (opens && !sameContents(now.counts, folder.counts)) return { found: 'contents' };
    return { found: 'same', revision: now.revision };
  };
}
