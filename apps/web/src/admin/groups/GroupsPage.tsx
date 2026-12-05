import { LocalGroup, type LocalGroup as LocalGroupType } from '@mcp/contracts';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { PlusIcon } from 'lucide-react';
import { useId, useState, type FormEvent } from 'react';
import { api } from '@/api/client.ts';
import { isApiError } from '@/api/errors.ts';
import { queryKeys, useGroups } from '@/api/queries.ts';
import { PeoplePicker } from '@/admin/users/PeoplePicker.tsx';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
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
import { Skeleton } from '@/components/ui/skeleton';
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

const t = strings.groups;

/** A refused name: invalid (422) or taken (409 `group_exists`); the server's text goes under the field. */
function refusedName(error: unknown): string | undefined {
  if (!isApiError(error)) return undefined;
  return error.status === 422 || error.code === 'group_exists' ? error.message : undefined;
}

/** "New group": a `local:` name. */
function CreateGroupDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const id = useId();
  const hintId = `${id}-hint`;
  const errorId = `${id}-error`;
  const [name, setName] = useState('');
  const [empty, setEmpty] = useState(false);
  const client = useQueryClient();
  const create = useMutation({
    mutationFn: (body: { name: string }) => api.post('/api/groups', body, LocalGroup),
    onSuccess: () => {
      notify.success(t.createdToast);
      return client.invalidateQueries({ queryKey: queryKeys.groups });
    },
  });
  const refused = create.isError ? refusedName(create.error) : undefined;
  const message = empty ? t.nameRequired : (refused ?? '');

  function change(next: boolean) {
    if (create.isPending) return;
    onOpenChange(next);
    if (!next) {
      setName('');
      setEmpty(false);
      create.reset();
    }
  }

  function submit(e: FormEvent) {
    e.preventDefault();
    if (name.trim() === '') {
      setEmpty(true);
      return;
    }
    setEmpty(false);
    create.mutate({ name: name.trim() }, { onSuccess: () => change(false) });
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
            <Label htmlFor={id}>{t.name}</Label>
            <Input
              id={id}
              value={name}
              maxLength={100}
              autoComplete="off"
              placeholder={t.namePlaceholder}
              aria-invalid={message !== '' || undefined}
              aria-describedby={message !== '' ? `${errorId} ${hintId}` : hintId}
              onChange={(e) => setName(e.target.value)}
            />
            {message !== '' && (
              <p id={errorId} className="text-sm text-destructive">
                {message}
              </p>
            )}
            <p id={hintId} className="text-sm text-muted-foreground">
              {t.nameHint}
            </p>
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

/** The members of one group, edited as a whole list (`PUT /api/groups/:id/members`). */
function MembersDialog({ group, onClose }: { group: LocalGroupType; onClose: () => void }) {
  const id = useId();
  const errorId = `${id}-error`;
  const [members, setMembers] = useState(() => group.members.map((m) => m.id));
  const client = useQueryClient();
  const save = useMutation({
    mutationFn: (userIds: string[]) =>
      api.put(`/api/groups/${encodeURIComponent(group.id)}/members`, { userIds }),
    onSuccess: () => {
      notify.success(t.membersSavedToast);
      return client.invalidateQueries({ queryKey: queryKeys.groups });
    },
  });
  const refused = save.isError && isApiError(save.error) && save.error.status === 422;

  function submit(e: FormEvent) {
    e.preventDefault();
    save.mutate(members, { onSuccess: onClose });
  }

  return (
    <Dialog open onOpenChange={(next) => !next && !save.isPending && onClose()}>
      <DialogContent showCloseButton={false}>
        <DialogHeader>
          <DialogTitle>{t.membersTitle(group.name)}</DialogTitle>
          <DialogDescription>{t.membersHint}</DialogDescription>
        </DialogHeader>
        <form className="flex flex-col gap-4" noValidate onSubmit={submit}>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={id}>{t.members}</Label>
            <PeoplePicker
              id={id}
              value={members}
              onChange={setMembers}
              invalid={refused || undefined}
              describedBy={refused ? errorId : undefined}
            />
            {refused && (
              <p id={errorId} className="text-sm text-destructive">
                {save.error.message}
              </p>
            )}
          </div>
          {save.isError && !refused && <ErrorAlert error={save.error} />}
          <DialogFooter>
            <Button type="button" variant="outline" disabled={save.isPending} onClick={onClose}>
              {strings.confirm.cancel}
            </Button>
            <Button type="submit" disabled={save.isPending}>
              {save.isPending ? t.savingMembers : t.saveMembers}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function useDeleteGroup() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.delete(`/api/groups/${encodeURIComponent(id)}`),
    onSuccess: () => {
      notify.success(t.deletedToast);
      return client.invalidateQueries({ queryKey: queryKeys.groups });
    },
  });
}

/** `/admin/groups`: the local groups, their members, creating and deleting them. */
export function GroupsPage() {
  const groups = useGroups();
  const remove = useDeleteGroup();
  const [creating, setCreating] = useState(false);
  const [editing, setEditing] = useState<LocalGroupType | null>(null);

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h1 className="text-2xl font-semibold">{t.title}</h1>
        <Button onClick={() => setCreating(true)}>
          <PlusIcon aria-hidden />
          {t.create}
        </Button>
      </div>
      <p className="text-sm text-muted-foreground">{t.hint}</p>
      {groups.isPending ? (
        <Skeleton className="h-24 w-full" />
      ) : groups.isError ? (
        <ErrorAlert error={groups.error} />
      ) : groups.data.length === 0 ? (
        <p className="text-muted-foreground">{t.empty}</p>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t.columns.name}</TableHead>
              <TableHead>{t.columns.members}</TableHead>
              <TableHead className="text-right">{t.columns.actions}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {groups.data.map((g) => (
              <TableRow key={g.id}>
                <TableCell className="font-mono text-sm">{g.name}</TableCell>
                <TableCell className="whitespace-normal">
                  {g.members.length === 0 ? (
                    <span className="text-sm text-muted-foreground">{t.noMembers}</span>
                  ) : (
                    <div className="flex flex-wrap gap-1">
                      {g.members.map((m) => (
                        <Badge key={m.id} variant={m.kind === 'service' ? 'outline' : 'secondary'}>
                          {m.name}
                        </Badge>
                      ))}
                    </div>
                  )}
                </TableCell>
                <TableCell className="text-right">
                  <div className="flex justify-end gap-2">
                    <Button variant="outline" size="sm" onClick={() => setEditing(g)}>
                      {t.editMembers}
                    </Button>
                    <ConfirmDialog
                      trigger={
                        <Button variant="outline" size="sm">
                          {t.delete}
                        </Button>
                      }
                      title={t.deleteTitle(g.name)}
                      description={t.deleteDescription}
                      confirmLabel={t.delete}
                      destructive
                      onConfirm={() => remove.mutateAsync(g.id)}
                    />
                  </div>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      <CreateGroupDialog open={creating} onOpenChange={setCreating} />
      {editing && <MembersDialog group={editing} onClose={() => setEditing(null)} />}
    </div>
  );
}
