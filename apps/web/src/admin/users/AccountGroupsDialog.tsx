import type { SetGroupsRequest, UserSummary } from '@mcp/contracts';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import type { FormEvent, RefObject } from 'react';
import { api } from '@/api/client.ts';
import { isApiError } from '@/api/errors.ts';
import { queryKeys } from '@/api/queries.ts';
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
import { VisibleText } from '@/components/VisibleText.tsx';
import { useReturnFocus } from '@/lib/focus.ts';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { AccountGroupsField, useAccountGroups } from './AccountGroupsField.tsx';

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

function GroupsForm({
  account,
  save,
  onClose,
}: {
  account: UserSummary;
  save: ReturnType<typeof useSetGroups>;
  onClose: () => void;
}) {
  const edit = useAccountGroups(account.groups, () => {
    if (save.isError) save.reset();
  });
  const refused = isApiError(save.error) && save.error.status === 422 ? save.error.message : '';

  function submit(e: FormEvent) {
    e.preventDefault();
    const groups = edit.take();
    if (groups !== undefined) save.mutate({ groups }, { onSuccess: onClose });
  }

  return (
    <form className="flex min-w-0 flex-col gap-4" noValidate onSubmit={submit}>
      <AccountGroupsField edit={edit} hint={t.groupsDialogHint} refused={refused} />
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
