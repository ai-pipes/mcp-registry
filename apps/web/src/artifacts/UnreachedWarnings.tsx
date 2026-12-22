import type { Unreached } from '@mcp/contracts';
import { strings } from '@/strings.ts';
import { Warning } from './Warning.tsx';

const t = strings.artifactAccess;

/** Whom a baseline does not reach because they do not see the skill's folder; nothing when it reaches all. */
export function UnreachedWarnings({ folder, unreached }: { folder: string; unreached: Unreached }) {
  return (
    <>
      {unreached.everyone && <Warning>{t.unreachedEveryone(folder)}</Warning>}
      {unreached.groups.length > 0 && (
        <Warning>{t.unreachedGroups(folder, unreached.groups)}</Warning>
      )}
      {unreached.people.length > 0 && (
        <Warning>
          {t.unreachedPeople(
            folder,
            unreached.people.map((p) => p.name || p.id),
          )}
        </Warning>
      )}
    </>
  );
}
