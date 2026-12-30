import type { AccessInput, AccessReason, ArtifactAccess } from '@mcp/contracts';
import { strings } from '@/strings.ts';

const t = strings.artifactAccess;

type People = ArtifactAccess['people'];

/** Who an access lists, by name; an unknown person shows as the id. */
export function whoText(
  access: AccessInput,
  people: People,
  everyone: string = t.everyone,
): string {
  if (access.kind === 'all') return everyone;
  const names = (access.users ?? []).map((id) => people.find((p) => p.id === id)?.name ?? id);
  return [
    access.groups.length > 0 ? t.groups(access.groups.join(', ')) : '',
    names.length > 0 ? t.people(names.join(', ')) : '',
  ]
    .filter((s) => s !== '')
    .join('. ');
}

/** The groups and people `after` lists and `now` does not; undefined when there are none. */
export function addedTo(now: AccessInput, after: AccessInput): AccessInput | undefined {
  if (now.kind === 'all' || after.kind === 'all') return undefined;
  const groups = after.groups.filter((g) => !now.groups.includes(g));
  const users = (after.users ?? []).filter((u) => !(now.users ?? []).includes(u));
  return groups.length + users.length === 0 ? undefined : { kind: 'groups', groups, users };
}

/** The reasons the server gave, in its order, as a sentence; empty without any. */
export function reasonsText(
  reasons: AccessReason[],
  texts: Record<'admin' | 'everyone' | 'named', string>,
): string {
  const text = reasons
    .map((r) => (r.kind === 'group' ? t.reasons.group(r.group ?? '') : texts[r.kind]))
    .join(', ');
  return text === '' ? '' : `${text.charAt(0).toUpperCase()}${text.slice(1)}.`;
}

type Kept = Pick<ArtifactAccess, 'status' | 'published'> & {
  folder: Pick<ArtifactAccess['folder'], 'status'>;
};

/** What keeps a skill from everybody's agents, the folder first; undefined when nothing does. */
export function keptFromAll(
  access: Kept,
): 'folderArchived' | 'archived' | 'unpublished' | undefined {
  if (access.folder.status === 'archived') return 'folderArchived';
  if (access.status === 'archived') return 'archived';
  return access.published ? undefined : 'unpublished';
}
