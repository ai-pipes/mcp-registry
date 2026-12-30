import { EcosystemStatus, type EcosystemStatus as Status } from '@mcp/contracts';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useId, useRef, useState, type FormEvent } from 'react';
import { api } from '@/api/client.ts';
import { isApiError } from '@/api/errors.ts';
import { queryKeys } from '@/api/queries.ts';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { describeError, ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Skeleton } from '@/components/ui/skeleton';
import { VisibleText } from '@/components/VisibleText.tsx';
import { formatDateTime } from '@/lib/format.ts';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { BridgeSection } from './BridgeSection.tsx';

const t = strings.ecosystem;

/** How often a standing link is read again: its state and last feed success move on their own. */
const REFRESH_MS = 5000;

function useEcosystemStatus() {
  return useQuery({
    queryKey: queryKeys.ecosystem,
    queryFn: () => api.get('/api/ecosystem', EcosystemStatus),
    refetchInterval: (query) => (query.state.data?.source ? REFRESH_MS : false),
  });
}

const isConflict = (error: unknown) => isApiError(error) && error.status === 409;

/** The link string field. The string holds a one-time code: it is dropped as soon as it is sent. */
function LinkForm() {
  const id = useId();
  const hintId = `${id}-hint`;
  const errorId = `${id}-error`;
  const [text, setText] = useState('');
  const [missing, setMissing] = useState(false);
  // Not a mutation variable: those stay in the mutation cache.
  const sending = useRef('');
  const client = useQueryClient();
  const link = useMutation({
    mutationFn: () => {
      const value = sending.current;
      sending.current = '';
      return api.post('/api/ecosystem/link', { link: value }, EcosystemStatus);
    },
    onSuccess: (status) => {
      notify.success(t.linkedToast);
      client.setQueryData(queryKeys.ecosystem, status);
    },
    // A refusal may mean someone else linked meanwhile. Then this form goes away: a 409 is
    // told in a toast, which stays.
    onError: (error) => {
      if (isConflict(error)) notify.error(describeError(error));
      return client.invalidateQueries({ queryKey: queryKeys.ecosystem });
    },
  });
  const refused = isApiError(link.error) && link.error.status === 422 ? link.error.message : '';
  const message = missing ? t.linkRequired : refused;

  function submit(e: FormEvent) {
    e.preventDefault();
    const value = text.trim();
    setMissing(value === '');
    if (value === '') return;
    sending.current = value;
    setText('');
    link.mutate();
  }

  return (
    <form className="flex flex-col gap-4" noValidate onSubmit={submit}>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={id}>{t.ecosystemLinkLabel}</Label>
        <Input
          id={id}
          value={text}
          autoComplete="off"
          spellCheck={false}
          aria-invalid={message !== '' || undefined}
          aria-describedby={message !== '' ? `${hintId} ${errorId}` : hintId}
          onChange={(e) => setText(e.target.value)}
        />
        <p id={hintId} className="text-sm text-muted-foreground">
          {t.ecosystemLinkHint}
        </p>
        {message !== '' && (
          <p id={errorId} className="text-sm text-destructive">
            {message}
          </p>
        )}
      </div>
      {link.isError && refused === '' && !isConflict(link.error) && (
        <ErrorAlert error={link.error} />
      )}
      <Button type="submit" className="self-start" disabled={link.isPending}>
        {link.isPending ? t.linking : t.link}
      </Button>
    </form>
  );
}

function UnlinkButton() {
  const client = useQueryClient();
  const unlink = useMutation({
    mutationFn: () => api.post('/api/ecosystem/unlink', undefined, EcosystemStatus),
    onSuccess: (status) => {
      notify.success(t.unlinkedToast);
      client.setQueryData(queryKeys.ecosystem, status);
      // The agents' states shown on the users list may change with the link.
      return client.invalidateQueries({ queryKey: queryKeys.users });
    },
  });
  return (
    <ConfirmDialog
      trigger={
        <Button variant="outline" className="self-start">
          {t.ecosystemUnlink}
        </Button>
      }
      title={t.unlinkTitle}
      description={t.unlinkDescription}
      confirmLabel={t.ecosystemUnlink}
      destructive
      onConfirm={() => unlink.mutateAsync()}
    />
  );
}

function LinkDetails({ status, state }: { status: Status; state: NonNullable<Status['state']> }) {
  const { lastSuccessAt } = status.feed;
  return (
    <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
      <dt className="text-muted-foreground">{t.status}</dt>
      <dd>{t.states[state]}</dd>
      {status.resourceName !== null && (
        <>
          <dt className="text-muted-foreground">{t.resource}</dt>
          <dd className="break-all">
            <VisibleText text={status.resourceName} />
          </dd>
        </>
      )}
      {status.issuer !== null && (
        <>
          <dt className="text-muted-foreground">{t.registry}</dt>
          <dd className="break-all">
            <VisibleText text={status.issuer} />
          </dd>
        </>
      )}
      <dt className="text-muted-foreground">{t.lastFeedSuccess}</dt>
      <dd>
        {lastSuccessAt === null ? (
          strings.common.never
        ) : (
          <time dateTime={lastSuccessAt}>{formatDateTime(lastSuccessAt)}</time>
        )}
      </dd>
    </dl>
  );
}

function EcosystemLink({ status }: { status: Status }) {
  const { source, state } = status;
  const byEnv = source === 'env';
  const standing = state !== null && state !== 'unlinked';
  return (
    <>
      {byEnv && <p>{t.ecosystemConfiguredByEnv}</p>}
      {state === 'refused' && <ErrorAlert message={t.refused} />}
      {standing && <LinkDetails status={status} state={state} />}
      {!byEnv && (standing ? <UnlinkButton /> : <LinkForm />)}
      {source === 'link' && <BridgeSection linked={state === 'linked'} />}
    </>
  );
}

/** `/admin/ecosystem`: the gateway's link to an agents registry. */
export function EcosystemPage() {
  const status = useEcosystemStatus();
  let body;
  if (status.data !== undefined) body = <EcosystemLink status={status.data} />;
  else if (status.isError) body = <ErrorAlert error={status.error} />;
  else body = <Skeleton className="h-32 w-full" />;
  return (
    <div className="mx-auto flex w-full max-w-5xl flex-col gap-4">
      <h1 className="text-2xl font-semibold">{t.ecosystemTitle}</h1>
      {body}
    </div>
  );
}
