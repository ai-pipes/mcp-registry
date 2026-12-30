import {
  UserSummary,
  type CreateServiceAccountRequest,
  type UserSummary as UserSummaryType,
} from '@mcp/contracts';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { PlusIcon } from 'lucide-react';
import { useId, useState, type FormEvent } from 'react';
import { Link, useNavigate } from 'react-router';
import { AgentStateBadge } from '@/admin/ecosystem/AgentStateBadge.tsx';
import { api } from '@/api/client.ts';
import { queryKeys } from '@/api/queries.ts';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Badge } from '@/components/ui/badge';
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
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { parseGroups, refusedField } from './groups.ts';

const t = strings.serviceAccounts;

/** The page of one service account. */
function serviceAccountPath(id: string): string {
  return `/admin/service-accounts/${encodeURIComponent(id)}`;
}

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

/** "New service account": a name and its groups; on success the account's page opens. */
function CreateServiceAccountDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const nameId = useId();
  const nameErrorId = `${nameId}-error`;
  const groupsId = `${nameId}-groups`;
  const groupsHintId = `${groupsId}-hint`;
  const groupsErrorId = `${groupsId}-error`;
  const [name, setName] = useState('');
  const [nameError, setNameError] = useState(false);
  const [groups, setGroups] = useState('');
  const create = useCreateServiceAccount();
  const navigate = useNavigate();
  // A refused name or group (422) is shown under its field.
  const refused = create.isError ? refusedField(create.error) : undefined;
  const nameMessage = nameError ? t.nameRequired : refused?.field === 'name' ? refused.message : '';
  const groupsMessage = refused?.field === 'groups' ? refused.message : '';

  function change(next: boolean) {
    if (create.isPending) return;
    onOpenChange(next);
    if (!next) {
      setName('');
      setNameError(false);
      setGroups('');
      create.reset();
    }
  }

  function submit(e: FormEvent) {
    e.preventDefault();
    if (name.trim() === '') {
      setNameError(true);
      return;
    }
    setNameError(false);
    create.mutate(
      { name: name.trim(), groups: parseGroups(groups) },
      { onSuccess: (created) => void navigate(serviceAccountPath(created.id)) },
    );
  }

  return (
    <Dialog open={open} onOpenChange={change}>
      <DialogContent showCloseButton={false}>
        <DialogHeader>
          <DialogTitle>{t.createTitle}</DialogTitle>
          <DialogDescription>{t.hint}</DialogDescription>
        </DialogHeader>
        <form className="flex flex-col gap-4" noValidate onSubmit={submit}>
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
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={groupsId}>{t.groups}</Label>
            <Input
              id={groupsId}
              value={groups}
              placeholder={t.groupsPlaceholder}
              aria-invalid={groupsMessage !== '' || undefined}
              aria-describedby={
                groupsMessage !== '' ? `${groupsHintId} ${groupsErrorId}` : groupsHintId
              }
              onChange={(e) => setGroups(e.target.value)}
            />
            <p id={groupsHintId} className="text-sm text-muted-foreground">
              {t.groupsHint}
            </p>
            {groupsMessage !== '' && (
              <p id={groupsErrorId} className="text-sm text-destructive">
                {groupsMessage}
              </p>
            )}
          </div>
          {create.isError && refused === undefined && <ErrorAlert error={create.error} />}
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              disabled={create.isPending}
              onClick={() => change(false)}
            >
              {strings.confirm.cancel}
            </Button>
            <Button type="submit" disabled={create.isPending}>
              {create.isPending ? t.submitting : t.submit}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

/** The service accounts on `/admin/users`: a table and the button that creates one. */
export function ServiceAccountsSection({ accounts }: { accounts: UserSummaryType[] }) {
  const [open, setOpen] = useState(false);
  return (
    <section aria-labelledby="service-accounts-title" className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 id="service-accounts-title" className="text-xl font-semibold">
          {t.title}
        </h2>
        <Button onClick={() => setOpen(true)}>
          <PlusIcon aria-hidden />
          {t.create}
        </Button>
      </div>
      <p className="text-sm text-muted-foreground">{t.hint}</p>
      {accounts.length === 0 ? (
        <p className="text-muted-foreground">{t.empty}</p>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t.columns.name}</TableHead>
              <TableHead>{t.columns.sub}</TableHead>
              <TableHead>{t.columns.groups}</TableHead>
              <TableHead>{t.columns.status}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {accounts.map((a) => (
              <TableRow key={a.id}>
                <TableCell className="font-medium">
                  <Link
                    className="underline-offset-4 hover:underline"
                    to={serviceAccountPath(a.id)}
                  >
                    {a.name}
                  </Link>
                </TableCell>
                <TableCell className="font-mono text-xs">{a.sub}</TableCell>
                <TableCell className="whitespace-normal text-xs">
                  {a.groups.length > 0 ? (
                    a.groups.join(', ')
                  ) : (
                    <span className="text-muted-foreground">{t.noGroups}</span>
                  )}
                </TableCell>
                <TableCell>
                  <div className="flex flex-wrap gap-1">
                    <Badge variant={a.disabled ? 'secondary' : 'outline'}>
                      {a.disabled ? strings.users.disabled : strings.users.active}
                    </Badge>
                    {a.ecosystemManaged === true && (
                      <Badge variant="outline">{t.ecosystemManagedBadge}</Badge>
                    )}
                    <AgentStateBadge state={a.ecosystemState} />
                  </div>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      <CreateServiceAccountDialog open={open} onOpenChange={setOpen} />
    </section>
  );
}
