import type { SetGroupsRequest, UserSummary } from '@mcp/contracts';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useId, useState, type FormEvent, type RefObject } from 'react';
import { api } from '@/api/client.ts';
import { isApiError } from '@/api/errors.ts';
import { queryKeys } from '@/api/queries.ts';
import { GroupsInput } from '@/admin/servers/GroupsInput.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Label } from '@/components/ui/label';
import { VisibleText } from '@/components/VisibleText.tsx';
import { useReturnFocus } from '@/lib/focus.ts';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';

const t = strings.serviceAccounts;

/** `PUT /api/users/:id/groups` replaces them all. */
function useSetGroups(id: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (body: SetGroupsRequest) =>
      api.put(`/api/users/${encodeURIComponent(id)}/groups`, body),
    onSuccess: () => {
      notify.success(t.groupsSavedToast);
      return client.invalidateQueries({ queryKey: queryKeys.users });
    },
  });
}

const isLocal = (group: string) => group.startsWith('local:');

function GroupsForm({
  account,
  save,
  onClose,
}: {
  account: UserSummary;
  save: ReturnType<typeof useSetGroups>;
  onClose: () => void;
}) {
  const id = useId();
  const hintId = `${id}-hint`;
  const errorId = `${id}-error`;
  // As they were at the opening: a refresh must not undo what was picked.
  const [groups, setGroups] = useState(account.groups);
  const [draft, setDraft] = useState('');
  const [localRefused, setLocalRefused] = useState(false);
  const refused = isApiError(save.error) && save.error.status === 422 ? save.error.message : '';
  const message = localRefused ? t.localGroup : refused;

  function edited() {
    setLocalRefused(false);
    if (save.isError) save.reset();
  }

  function submit(e: FormEvent) {
    e.preventDefault();
    const typed = draft.trim();
    const all = typed === '' || groups.includes(typed) ? groups : [...groups, typed];
    // The server would leave such a name out without a word.
    if (all.some(isLocal)) {
      setLocalRefused(true);
      return;
    }
    save.mutate({ groups: all }, { onSuccess: onClose });
  }

  return (
    <form className="flex min-w-0 flex-col gap-4" noValidate onSubmit={submit}>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={id}>{t.groups}</Label>
        <GroupsInput
          id={id}
          value={groups}
          onChange={(next) => {
            setGroups(next);
            edited();
          }}
          draft={draft}
          onDraftChange={(next) => {
            setDraft(next);
            edited();
          }}
          suggest={(group) => !isLocal(group)}
          invalid={message !== '' || undefined}
          describedBy={message !== '' ? `${hintId} ${errorId}` : hintId}
        />
        <p id={hintId} className="text-sm text-muted-foreground">
          {t.groupsDialogHint}
        </p>
        {message !== '' && (
          <p id={errorId} className="text-sm text-destructive">
            {message}
          </p>
        )}
      </div>
      {save.isError && refused === '' && <ErrorAlert error={save.error} />}
      <DialogFooter>
        <Button type="button" variant="outline" disabled={save.isPending} onClick={onClose}>
          {strings.confirm.cancel}
        </Button>
        <Button type="submit" disabled={save.isPending}>
          {save.isPending ? t.savingGroups : strings.common.save}
        </Button>
      </DialogFooter>
    </form>
  );
}

/** Changes the groups of a service account that are its own. */
export function AccountGroupsDialog({
  account,
  open,
  onOpenChange,
  page,
}: {
  account: UserSummary;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Takes the focus when the button that opened the dialog is gone. */
  page: RefObject<HTMLElement | null>;
}) {
  const save = useSetGroups(account.id);
  const finalFocus = useReturnFocus(open, page);

  function change(next: boolean) {
    if (save.isPending) return;
    onOpenChange(next);
    if (!next) save.reset();
  }

  return (
    <Dialog open={open} onOpenChange={change}>
      <DialogContent showCloseButton={false} finalFocus={finalFocus}>
        <DialogHeader>
          <DialogTitle>
            <VisibleText text={t.groupsTitle(account.name)} />
          </DialogTitle>
          <DialogDescription>{t.groupsDescription}</DialogDescription>
        </DialogHeader>
        <GroupsForm
          account={account}
          save={save}
          onClose={() => {
            onOpenChange(false);
            save.reset();
          }}
        />
      </DialogContent>
    </Dialog>
  );
}
