import { BridgeStatus } from '@mcp/contracts';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState, type FormEvent } from 'react';
import { api } from '@/api/client.ts';
import { isApiError } from '@/api/errors.ts';
import { queryKeys, useBridge } from '@/api/queries.ts';
import { ConfirmDialog } from '@/components/ConfirmDialog.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Field } from '@/components/Field.tsx';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Skeleton } from '@/components/ui/skeleton';
import { VisibleText } from '@/components/VisibleText.tsx';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';

const t = strings.ecosystem;

function RegisterForm() {
  const [agentId, setAgentId] = useState('');
  const [missing, setMissing] = useState(false);
  const client = useQueryClient();
  const register = useMutation({
    mutationFn: (id: string) => api.post('/api/ecosystem/bridge', { agentId: id }, BridgeStatus),
    onSuccess: (status) => {
      notify.success(t.bridgeRegisteredToast);
      client.setQueryData(queryKeys.bridge, status);
    },
    onError: () => client.invalidateQueries({ queryKey: queryKeys.bridge }),
  });
  // A refusal that says what to change is told under the field.
  const refused =
    isApiError(register.error) && register.error.status === 422 ? register.error.message : '';

  function submit(e: FormEvent) {
    e.preventDefault();
    const id = agentId.trim();
    setMissing(id === '');
    if (id !== '') register.mutate(id);
  }

  return (
    <form className="flex flex-col gap-4" noValidate onSubmit={submit}>
      <Field
        label={t.bridgeAgentLabel}
        hint={t.bridgeAgentHint}
        error={missing ? t.bridgeAgentRequired : refused || undefined}
      >
        {({ id, invalid, describedBy }) => (
          <Input
            id={id}
            value={agentId}
            autoComplete="off"
            spellCheck={false}
            aria-invalid={invalid}
            aria-describedby={describedBy}
            onChange={(e) => setAgentId(e.target.value)}
          />
        )}
      </Field>
      {register.isError && refused === '' && <ErrorAlert error={register.error} />}
      <Button type="submit" className="self-start" disabled={register.isPending}>
        {register.isPending ? t.bridgeRegistering : t.bridgeRegister}
      </Button>
    </form>
  );
}

function RemoveButton() {
  const client = useQueryClient();
  async function remove() {
    await api.delete('/api/ecosystem/bridge');
    notify.success(t.bridgeRemovedToast);
    await client.invalidateQueries({ queryKey: queryKeys.bridge });
  }
  return (
    <ConfirmDialog
      trigger={
        <Button variant="outline" className="self-start">
          {t.bridgeRemove}
        </Button>
      }
      title={t.bridgeRemoveTitle}
      description={t.bridgeRemoveDescription}
      confirmLabel={t.bridgeRemove}
      destructive
      onConfirm={remove}
    />
  );
}

function Needs({ needs }: { needs: BridgeStatus['needs'] }) {
  if (needs.length === 0) return <p className="text-sm">{t.bridgeNoNeeds}</p>;
  return (
    <ul className="flex flex-col gap-2 text-sm">
      {needs.map((n) => (
        <li key={n.server} className="flex flex-wrap items-center gap-2">
          <span className="font-mono text-xs">{n.server}</span>
          <span className="break-all">
            <VisibleText text={n.skills.join(', ')} />
          </span>
          <Badge variant={n.approved ? 'outline' : 'secondary'}>
            {n.approved ? t.bridgeNeedApproved : t.bridgeNeedWaiting}
          </Badge>
        </li>
      ))}
    </ul>
  );
}

function Registered({ bridge }: { bridge: BridgeStatus }) {
  const { agentId, thumbprint, state, cardStatus, needs } = bridge;
  return (
    <>
      {state === 'pending' && thumbprint !== null && (
        <p role="status" className="text-sm break-all">
          {t.bridgeWaiting(thumbprint)}
        </p>
      )}
      <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
        <dt className="text-muted-foreground">{t.bridgeAgentLabel}</dt>
        <dd className="font-mono break-all">{agentId}</dd>
        <dt className="text-muted-foreground">{t.bridgeThumbprint}</dt>
        <dd className="font-mono break-all">{thumbprint}</dd>
        {state !== null && (
          <>
            <dt className="text-muted-foreground">{t.bridgeState}</dt>
            <dd>{t.bridgeStates[state]}</dd>
          </>
        )}
        <dt className="text-muted-foreground">{t.bridgeCard}</dt>
        <dd>{cardStatus === null ? t.bridgeCardNotSent : t.bridgeCardStatuses[cardStatus]}</dd>
      </dl>
      <h3 className="text-sm font-medium">{t.bridgeNeeds}</h3>
      <Needs needs={needs} />
      <RemoveButton />
    </>
  );
}

/**
 * The gateway's own agent in the registry. Without a bridge it is offered only while the link
 * stands (`linked`); a bridge there is stays in sight, to be removed.
 */
export function BridgeSection({ linked }: { linked: boolean }) {
  const bridge = useBridge();
  const data = bridge.data;
  if (data !== undefined && !data.configured && !linked) return null;
  return (
    <section className="flex flex-col gap-3">
      <h2 className="text-lg font-medium">{t.bridgeTitle}</h2>
      <p className="text-sm text-muted-foreground">{t.bridgeHint}</p>
      {bridge.isError && <ErrorAlert error={bridge.error} />}
      {data === undefined ? (
        !bridge.isError && <Skeleton className="h-24 w-full" />
      ) : (
        <>
          {data.problem !== null && (
            <ErrorAlert message={t.bridgeProblems[data.problem] ?? data.problem} />
          )}
          {data.configured ? <Registered bridge={data} /> : <RegisterForm />}
        </>
      )}
    </section>
  );
}
