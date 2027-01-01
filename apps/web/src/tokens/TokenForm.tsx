import { CreateTokenResponse, type CreateTokenRequest } from '@mcp/contracts';
import type { QueryKey } from '@tanstack/react-query';
import { useRef, useState, type FormEvent } from 'react';
import { api } from '@/api/client.ts';
import { Field } from '@/components/Field.tsx';
import { Button } from '@/components/ui/button';
import { DialogFooter } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { strings } from '@/strings.ts';
import { refusalOf, TokenFailure, useNewToken, useRefusal } from './newToken.tsx';

const t = strings.tokens;

/** `POST <path>` (`CreateTokenRequest` -> `CreateTokenResponse`). */
export function useCreateToken(
  path: string,
  listKey: QueryKey,
  onCreated: (created: CreateTokenResponse) => void,
  open: boolean,
) {
  return useNewToken(
    (body: CreateTokenRequest) => api.post(path, body, CreateTokenResponse),
    listKey,
    onCreated,
    open,
  );
}

/** Nothing for the longest lifetime; null when it is no whole number from 1. */
function daysOf(typed: string): number | undefined | null {
  if (typed === '') return undefined;
  const days = Number(typed);
  return /^\d+$/.test(typed) && Number.isSafeInteger(days) && days >= 1 ? days : null;
}

/**
 * The name and the lifetime of a new token. The request is the dialog's (`create`): it decides
 * whether the dialog may close.
 */
export function TokenForm({
  create,
  onCancel,
  maybeCreated,
}: {
  create: ReturnType<typeof useCreateToken>;
  /** Without it there is no "Cancel". */
  onCancel?: () => void;
  /** After a lost answer, where there is no list of tokens to check. */
  maybeCreated?: string | undefined;
}) {
  const nameInput = useRef<HTMLInputElement>(null);
  const daysInput = useRef<HTMLInputElement>(null);
  const [name, setName] = useState('');
  const [days, setDays] = useState('');
  const [errors, setErrors] = useState<{ name?: string | undefined; days?: string | undefined }>(
    {},
  );

  // The server alone knows the maximum (`API_TOKEN_MAX_DAYS`).
  const refused = refusalOf(create.error, 'days');
  const said = useRefusal(refused, daysInput);

  function submit(e: FormEvent) {
    e.preventDefault();
    const named = name.trim();
    const lifetime = daysOf(days.trim());
    setErrors({
      name: named === '' ? t.nameRequired : undefined,
      days: lifetime === null ? t.daysInvalid : undefined,
    });
    if (named === '') nameInput.current?.focus();
    else if (lifetime === null) daysInput.current?.focus();
    else create.mutate({ name: named, ...(lifetime !== undefined && { days: lifetime }) });
  }

  return (
    <form className="flex flex-col gap-5" noValidate onSubmit={submit}>
      <Field label={t.name} hint={t.nameHint} error={errors.name}>
        {({ id, invalid, describedBy }) => (
          <Input
            ref={nameInput}
            id={id}
            value={name}
            maxLength={100}
            placeholder={t.namePlaceholder}
            aria-invalid={invalid}
            aria-describedby={describedBy}
            onChange={(e) => {
              setName(e.target.value);
              setErrors({ ...errors, name: undefined });
            }}
          />
        )}
      </Field>
      <Field label={t.days} hint={t.daysHint} error={errors.days ?? refused}>
        {({ id, invalid, describedBy }) => (
          <Input
            ref={daysInput}
            id={id}
            value={days}
            inputMode="numeric"
            aria-invalid={invalid}
            aria-describedby={describedBy}
            onChange={(e) => {
              setDays(e.target.value);
              setErrors({ ...errors, days: undefined });
              if (refused !== undefined) create.reset();
            }}
          />
        )}
      </Field>
      {create.isError && refused === undefined && (
        <TokenFailure error={create.error} title={t.createFailed} maybeCreated={maybeCreated} />
      )}
      <p role="status" className="sr-only">
        {said}
      </p>
      <DialogFooter>
        {onCancel && (
          <Button type="button" variant="outline" disabled={create.isPending} onClick={onCancel}>
            {strings.confirm.cancel}
          </Button>
        )}
        <Button type="submit" disabled={create.isPending} focusableWhenDisabled>
          {create.isPending ? t.submitting : t.submit}
        </Button>
      </DialogFooter>
    </form>
  );
}
