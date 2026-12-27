import { CreateTokenResponse, type CreateTokenRequest } from '@mcp/contracts';
import { useMutation, useQueryClient, type QueryKey } from '@tanstack/react-query';
import { useId, useState, type FormEvent } from 'react';
import { api } from '@/api/client.ts';
import { isApiError } from '@/api/errors.ts';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Button } from '@/components/ui/button';
import { DialogFooter } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { strings } from '@/strings.ts';

const t = strings.tokens;

/**
 * `POST <path>` (`CreateTokenRequest` -> `CreateTokenResponse`). The plaintext token must not sit
 * in the shared MutationCache (it would outlive the dialog), so the result goes to `onCreated`
 * and the mutation itself holds no data; `gcTime: 0` drops the finished mutation as soon as
 * nothing observes it.
 */
export function useCreateToken(
  path: string,
  listKey: QueryKey,
  onCreated: (created: CreateTokenResponse) => void,
) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (body: CreateTokenRequest): Promise<void> => {
      onCreated(await api.post(path, body, CreateTokenResponse));
    },
    gcTime: 0,
    // Not returned: the list refresh must not keep the mutation pending (and the dialog stuck).
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: listKey });
    },
  });
}

/**
 * The name and the lifetime of a new token. The request is the dialog's (`create`): it decides
 * whether the dialog may close.
 */
export function TokenForm({
  create,
  onCancel,
}: {
  create: ReturnType<typeof useCreateToken>;
  /** Without it there is no "Cancel". */
  onCancel?: () => void;
}) {
  const nameId = useId();
  const errorId = `${nameId}-error`;
  const daysId = `${nameId}-days`;
  const daysErrorId = `${daysId}-error`;
  const [name, setName] = useState('');
  const [nameError, setNameError] = useState(false);
  const [days, setDays] = useState('');
  const [daysError, setDaysError] = useState<string | null>(null);

  function submit(e: FormEvent) {
    e.preventDefault();
    if (name.trim() === '') {
      setNameError(true);
      return;
    }
    setNameError(false);
    const trimmed = days.trim();
    if (trimmed === '') {
      setDaysError(null);
      create.mutate({ name: name.trim() });
      return;
    }
    const value = Number(trimmed);
    if (!/^\d+$/.test(trimmed) || !Number.isSafeInteger(value) || value < 1) {
      setDaysError(t.daysInvalid);
      return;
    }
    setDaysError(null);
    create.mutate({ name: name.trim(), days: value });
  }

  // The server alone knows the maximum (`API_TOKEN_MAX_DAYS`): its 422 text goes under the field.
  const serverDaysError =
    create.isError &&
    isApiError(create.error) &&
    create.error.status === 422 &&
    create.error.message.startsWith('days:')
      ? create.error.message
      : null;
  const shownDaysError = daysError ?? serverDaysError;

  return (
    <form className="flex flex-col gap-4" noValidate onSubmit={submit}>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={nameId}>{t.name}</Label>
        <Input
          id={nameId}
          value={name}
          maxLength={100}
          placeholder={t.namePlaceholder}
          aria-invalid={nameError || undefined}
          aria-describedby={nameError ? errorId : undefined}
          onChange={(e) => setName(e.target.value)}
        />
        {nameError && (
          <p id={errorId} className="text-sm text-destructive">
            {t.nameRequired}
          </p>
        )}
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={daysId}>{t.days}</Label>
        <Input
          id={daysId}
          value={days}
          inputMode="numeric"
          placeholder={t.daysPlaceholder}
          aria-invalid={shownDaysError !== null || undefined}
          aria-describedby={shownDaysError !== null ? daysErrorId : undefined}
          onChange={(e) => {
            setDays(e.target.value);
            setDaysError(null);
            if (create.isError) create.reset();
          }}
        />
        {shownDaysError !== null && (
          <p id={daysErrorId} className="text-sm text-destructive">
            {shownDaysError}
          </p>
        )}
      </div>
      {create.isError && serverDaysError === null && <ErrorAlert error={create.error} />}
      <DialogFooter>
        {onCancel && (
          <Button type="button" variant="outline" disabled={create.isPending} onClick={onCancel}>
            {strings.confirm.cancel}
          </Button>
        )}
        <Button type="submit" disabled={create.isPending}>
          {create.isPending ? t.submitting : t.submit}
        </Button>
      </DialogFooter>
    </form>
  );
}
