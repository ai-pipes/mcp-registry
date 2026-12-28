import { useId, useState } from 'react';
import { GroupsInput } from '@/admin/servers/GroupsInput.tsx';
import { Label } from '@/components/ui/label';
import { strings } from '@/strings.ts';

const t = strings.serviceAccounts;

/** As the server judges it: in any case, and with blanks around. */
const isLocal = (group: string) => group.trim().toLowerCase().startsWith('local:');

/** The groups of a service account while they are edited. `onEdit`: a refusal no longer fits. */
export function useAccountGroups(initial: string[], onEdit: () => void) {
  // As they were at the opening: a refresh must not undo what was picked.
  const [groups, setGroups] = useState(initial);
  const [draft, setDraft] = useState('');
  const [localRefused, setLocalRefused] = useState(false);

  function edited() {
    setLocalRefused(false);
    onEdit();
  }

  return {
    groups,
    draft,
    localRefused,
    pick: (next: string[]) => {
      setGroups(next);
      edited();
    },
    type: (next: string) => {
      setDraft(next);
      edited();
    },
    /** All to save, with what was typed and not added; undefined when the field refuses one. */
    take: (): string[] | undefined => {
      const typed = draft.trim();
      const all = typed === '' || groups.includes(typed) ? groups : [...groups, typed];
      // The server refuses such a name as well: here it takes no request, and the text says where to go.
      const refused = all.some(isLocal);
      setLocalRefused(refused);
      return refused ? undefined : all;
    },
  };
}

export function AccountGroupsField({
  edit,
  hint,
  refused,
}: {
  edit: ReturnType<typeof useAccountGroups>;
  hint: string;
  /** What the server says about the groups; empty when nothing. */
  refused: string;
}) {
  const id = useId();
  const hintId = `${id}-hint`;
  const errorId = `${id}-error`;
  const message = edit.localRefused ? t.localGroup : refused;
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={id}>{t.groups}</Label>
      <GroupsInput
        id={id}
        value={edit.groups}
        onChange={edit.pick}
        draft={edit.draft}
        onDraftChange={edit.type}
        suggest={(group) => !isLocal(group)}
        invalid={message !== '' || undefined}
        describedBy={message !== '' ? `${hintId} ${errorId}` : hintId}
      />
      <p id={hintId} className="text-sm text-muted-foreground">
        {hint}
      </p>
      {message !== '' && (
        <p id={errorId} className="text-sm text-destructive">
          {message}
        </p>
      )}
    </div>
  );
}
