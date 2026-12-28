import {
  UserSummary,
  type CreateServiceAccountRequest,
  type UserSummary as UserSummaryType,
} from '@mcp/contracts';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useId, useState, type FormEvent } from 'react';
import { useNavigate } from 'react-router';
import { api } from '@/api/client.ts';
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
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { AccountGroupsField, useAccountGroups } from './AccountGroupsField.tsx';
import { refusedField } from './groups.ts';
import { personPath } from './people.ts';

const t = strings.serviceAccounts;

function useCreateServiceAccount() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (body: CreateServiceAccountRequest) =>
      api.post('/api/users/service-accounts', body, UserSummary),
    onSuccess: (created) => {
      notify.success(t.createdToast);
      // The account's page reads the list: put the account in it before the page opens (otherwise
      // the page says "not found" until the list is read again), then read it again.
      client.setQueryData<UserSummaryType[]>(queryKeys.users, (users) =>
        users === undefined ? users : [...users.filter((u) => u.id !== created.id), created],
      );
      void client.invalidateQueries({ queryKey: queryKeys.users });
    },
  });
}

function CreateForm({
  create,
  onClose,
}: {
  create: ReturnType<typeof useCreateServiceAccount>;
  onClose: () => void;
}) {
  const nameId = useId();
  const nameErrorId = `${nameId}-error`;
  const [name, setName] = useState('');
  const [nameError, setNameError] = useState(false);
  const navigate = useNavigate();
  // A refused name or group (422) is shown under its field.
  const refused = create.isError ? refusedField(create.error) : undefined;
  const nameMessage = nameError ? t.nameRequired : refused?.field === 'name' ? refused.message : '';
  const edit = useAccountGroups([], () => {
    if (create.isError && refused?.field !== 'name') create.reset();
  });

  function submit(e: FormEvent) {
    e.preventDefault();
    const groups = edit.take();
    setNameError(name.trim() === '');
    if (name.trim() === '' || groups === undefined) return;
    create.mutate(
      { name: name.trim(), groups },
      { onSuccess: (created) => void navigate(personPath(created)) },
    );
  }

  return (
    <form className="flex min-w-0 flex-col gap-4" noValidate onSubmit={submit}>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={nameId}>{t.name}</Label>
        <Input
          id={nameId}
          value={name}
          maxLength={100}
          placeholder={t.namePlaceholder}
          aria-invalid={nameMessage !== '' || undefined}
          aria-describedby={nameMessage !== '' ? nameErrorId : undefined}
          onChange={(e) => setName(e.target.value)}
        />
        {nameMessage !== '' && (
          <p id={nameErrorId} className="text-sm text-destructive">
            {nameMessage}
          </p>
        )}
      </div>
      <AccountGroupsField
        edit={edit}
        hint={t.groupsDescription}
        refused={refused?.field === 'groups' ? refused.message : ''}
      />
      {create.isError && refused === undefined && <ErrorAlert error={create.error} />}
      <DialogFooter>
        <Button type="button" variant="outline" disabled={create.isPending} onClick={onClose}>
          {strings.confirm.cancel}
        </Button>
        <Button type="submit" disabled={create.isPending}>
          {create.isPending ? t.submitting : t.submit}
        </Button>
      </DialogFooter>
    </form>
  );
}

/** "New service account": a name and its groups; on success the account's page opens. */
export function CreateServiceAccountDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const create = useCreateServiceAccount();

  function change(next: boolean) {
    if (create.isPending) return;
    onOpenChange(next);
    if (!next) create.reset();
  }

  return (
    <Dialog open={open} onOpenChange={change}>
      <DialogContent showCloseButton={false}>
        <DialogHeader>
          <DialogTitle>{t.createTitle}</DialogTitle>
          <DialogDescription>{t.hint}</DialogDescription>
        </DialogHeader>
        <CreateForm create={create} onClose={() => change(false)} />
      </DialogContent>
    </Dialog>
  );
}
