import { ServerView } from '@mcp/contracts';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { PlusIcon, TriangleAlertIcon, XIcon } from 'lucide-react';
import { useId, useState, type FormEvent } from 'react';
import { api } from '@/api/client.ts';
import { isApiError } from '@/api/errors.ts';
import { queryKeys } from '@/api/queries.ts';
import { CopyField } from '@/components/CopyField.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group';
import { Textarea } from '@/components/ui/textarea';
import { AccessFieldset } from '@/admin/access/AccessFieldset.tsx';
import { Field } from '@/components/Field.tsx';
import { AgentPicker } from './AgentPicker.tsx';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import {
  AUTH_KINDS,
  accessOf,
  build,
  hasPersonalCredentials,
  initialState,
  isAuthKind,
  secretResetReason,
  serverErrorField,
  type FieldErrors,
  type FieldName,
  type FormState,
  withAccess,
  withServerKind,
} from './formModel.ts';

const t = strings.form;

/** Where an OAuth provider sends the browser back (the server's redirect_uri). */
const callbackUrl = () => `${window.location.origin}/api/connections/callback`;

export interface ServerFormProps {
  /** Present when editing; absent when creating. */
  server?: ServerView;
  onSaved: (server: ServerView) => void;
}

/** Create / edit form of an upstream server (auth mode decides the fields shown). */
export function ServerForm({ server, onSaved }: ServerFormProps) {
  const editing = server !== undefined;
  const formId = useId();
  const client = useQueryClient();
  const [f, setF] = useState<FormState>(() => initialState(server));
  const [errors, setErrors] = useState<FieldErrors>({});
  const [formError, setFormError] = useState<unknown>(null);
  // Set after a save that made the server clear the stored secret: it must be entered again.
  const [secretCleared, setSecretCleared] = useState(false);
  const set = <K extends keyof FormState>(key: K, value: FormState[K]) =>
    setF((prev) => ({ ...prev, [key]: value }));

  const save = useMutation({
    mutationFn: async ({
      body,
      secret,
    }: {
      body: Record<string, unknown>;
      secret: string | undefined;
    }) => {
      if (!server) return api.post('/api/servers', body, ServerView);
      const base = `/api/servers/${encodeURIComponent(server.slug)}`;
      const updated = await api.put(base, body, ServerView);
      if (secret !== undefined) await api.put(`${base}/secret`, { secret });
      return updated;
    },
    onSuccess: async (saved, { secret }) => {
      // `saved` is the PUT's answer: a secret entered in the same save is set right after it.
      // (a change of auth kind has its own warning; this notice is about the address)
      setSecretCleared(
        editing &&
          server.auth.kind === f.kind &&
          server.secretSet &&
          !saved.secretSet &&
          secret === undefined,
      );
      setF((prev) => ({ ...prev, secret: '' })); // a typed secret is never kept after saving
      await client.invalidateQueries({ queryKey: queryKeys.servers });
      await client.invalidateQueries({ queryKey: queryKeys.server(saved.slug) });
      notify.success(editing ? strings.servers.saved : strings.servers.created);
      onSaved(saved);
    },
    onError: async (e) => {
      if (server) {
        // The server PUT may have succeeded before /secret failed: show the real state.
        await client.invalidateQueries({ queryKey: queryKeys.server(server.slug) });
        await client.invalidateQueries({ queryKey: queryKeys.tools(server.slug) });
      }
      if (isApiError(e)) {
        const mapped = serverErrorField(e.code, e.message);
        // An agent's form has no address or auth fields to put a message under.
        if (mapped && !(f.serverKind === 'a2a' && ['url', 'kind'].includes(mapped.field))) {
          setErrors({ [mapped.field]: mapped.text });
          return;
        }
        if (e.code.startsWith('invalid_')) {
          setFormError(e.message);
          return;
        }
      }
      setFormError(e);
    },
  });

  function submit(e: FormEvent) {
    e.preventDefault();
    setFormError(null);
    setSecretCleared(false);
    const built = build(f, editing ? 'edit' : 'create');
    if (!built.ok) {
      setErrors(built.errors);
      return;
    }
    setErrors({});
    save.mutate({ body: built.body, secret: built.secret });
  }

  const err = (name: FieldName) => errors[name];
  const agent = f.serverKind === 'a2a';
  const hasSecret = !agent && (f.kind === 'shared_secret' || f.kind === 'oauth_user');
  const kindChanged = editing && server.auth.kind !== f.kind;
  const secretStored = editing && server.secretSet && !kindChanged;
  const resetReason = f.secret === '' ? secretResetReason(server, f) : null;
  const text = (
    name: Exclude<
      keyof FormState,
      | 'params'
      | 'hideNewTools'
      | 'openToEcosystem'
      | 'kind'
      | 'serverKind'
      | 'accessKind'
      | 'groups'
      | 'groupsDraft'
      | 'users'
    >,
    label: string,
    opts: { hint?: string; type?: string; disabled?: boolean; maxLength?: number } = {},
  ) => (
    <Field label={label} hint={opts.hint} error={err(name)}>
      {({ id, invalid, describedBy }) => (
        <Input
          id={id}
          type={opts.type ?? 'text'}
          autoComplete="off"
          value={f[name]}
          maxLength={opts.maxLength ?? 2048}
          disabled={opts.disabled}
          aria-invalid={invalid}
          aria-describedby={describedBy}
          onChange={(e) => set(name, e.target.value)}
        />
      )}
    </Field>
  );

  return (
    <form className="flex max-w-2xl flex-col gap-5" noValidate onSubmit={submit}>
      {formError !== null && (
        <ErrorAlert
          title={t.errorTitle}
          {...(typeof formError === 'string' ? { message: formError } : { error: formError })}
        />
      )}
      {!editing && (
        <fieldset className="flex flex-col gap-3">
          <legend className="mb-1 text-sm font-medium">{t.serverKind}</legend>
          <RadioGroup
            value={f.serverKind}
            onValueChange={(v) =>
              (v === 'mcp' || v === 'a2a') && setF((prev) => withServerKind(prev, v))
            }
          >
            {(['mcp', 'a2a'] as const).map((kind) => (
              <div key={kind} className="flex items-center gap-2">
                <RadioGroupItem value={kind} aria-label={t.serverKinds[kind]} />
                <span className="text-sm">{t.serverKinds[kind]}</span>
              </div>
            ))}
          </RadioGroup>
        </fieldset>
      )}
      {text('slug', t.slug, { hint: t.slugHint, disabled: editing, maxLength: 64 })}
      {text('name', t.name, { maxLength: 100 })}
      <Field label={t.description} error={err('description')}>
        {({ id, invalid, describedBy }) => (
          <Textarea
            id={id}
            value={f.description}
            maxLength={500}
            aria-invalid={invalid}
            aria-describedby={describedBy}
            onChange={(e) => set('description', e.target.value)}
          />
        )}
      </Field>
      {agent ? (
        <AgentPicker
          agentId={f.agentId}
          fixed={editing}
          error={err('agentId')}
          onChange={(id) => set('agentId', id)}
        />
      ) : (
        <>
          {text('url', t.url, { hint: t.urlHint })}

          <fieldset className="flex flex-col gap-3">
            <legend className="mb-1 text-sm font-medium">{t.authKind}</legend>
            <RadioGroup
              value={f.kind}
              onValueChange={(v) => isAuthKind(v) && set('kind', v)}
              aria-invalid={err('kind') ? true : undefined}
            >
              {AUTH_KINDS.map((kind) => (
                <div key={kind} className="flex items-center gap-2">
                  <RadioGroupItem value={kind} aria-label={strings.servers.authKind[kind]} />
                  <span className="text-sm">{strings.servers.authKind[kind]}</span>
                </div>
              ))}
            </RadioGroup>
            {err('kind') && <p className="text-sm text-destructive">{err('kind')}</p>}
            {kindChanged && server.secretSet && (
              <p role="status" className="flex items-start gap-2 text-sm text-destructive">
                <TriangleAlertIcon aria-hidden className="mt-0.5 size-4 shrink-0" />
                {t.secretResetWarning}
              </p>
            )}
          </fieldset>

          {f.kind !== 'none' && (
            <>
              {text('header', t.header, { maxLength: 100 })}
              {text('template', t.template, { hint: t.templateHint, maxLength: 500 })}
            </>
          )}

          {f.kind === 'oauth_user' && (
            <>
              <div className="flex flex-col gap-1.5">
                <CopyField label={t.callbackUrl} value={callbackUrl()} />
                <p className="text-sm text-muted-foreground">{t.callbackUrlHint}</p>
              </div>
              {text('authorizeUrl', t.authorizeUrl)}
              {text('tokenUrl', t.tokenUrl)}
              {text('revokeUrl', t.revokeUrl)}
              {text('clientId', t.clientId, { maxLength: 500 })}
              {text('scopes', t.scopes, { hint: t.scopesHint })}
              <fieldset className="flex flex-col gap-2">
                <legend className="text-sm font-medium">{t.extraParams}</legend>
                <p className="text-sm text-muted-foreground">{t.extraParamsHint}</p>
                {f.params.map((p, i) => (
                  <div key={i} className="flex gap-2">
                    <Input
                      aria-label={t.paramKey(i + 1)}
                      value={p.key}
                      maxLength={100}
                      onChange={(e) =>
                        set(
                          'params',
                          f.params.map((x, j) => (j === i ? { ...x, key: e.target.value } : x)),
                        )
                      }
                    />
                    <Input
                      aria-label={t.paramValue(i + 1)}
                      value={p.value}
                      maxLength={1000}
                      onChange={(e) =>
                        set(
                          'params',
                          f.params.map((x, j) => (j === i ? { ...x, value: e.target.value } : x)),
                        )
                      }
                    />
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon"
                      aria-label={t.removeParam(i + 1)}
                      onClick={() =>
                        set(
                          'params',
                          f.params.filter((_, j) => j !== i),
                        )
                      }
                    >
                      <XIcon aria-hidden />
                    </Button>
                  </div>
                ))}
                <div>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => set('params', [...f.params, { key: '', value: '' }])}
                  >
                    <PlusIcon aria-hidden />
                    {t.addParam}
                  </Button>
                </div>
              </fieldset>
            </>
          )}

          {hasSecret && (
            <Field
              label={f.kind === 'oauth_user' ? t.clientSecret : t.sharedSecret}
              hint={secretStored ? t.secretKeepHint : undefined}
              error={err('secret')}
            >
              {({ id, invalid, describedBy }) => (
                <div className="flex items-center gap-2">
                  <Input
                    id={id}
                    type="password"
                    autoComplete="new-password"
                    value={f.secret}
                    maxLength={4096}
                    aria-invalid={invalid}
                    aria-describedby={describedBy}
                    onChange={(e) => set('secret', e.target.value)}
                  />
                  {secretStored && <Badge variant="secondary">{t.secretSet}</Badge>}
                </div>
              )}
            </Field>
          )}
          {f.kind === 'oauth_user' &&
            f.clientId.trim() !== '' &&
            f.secret === '' &&
            !secretStored &&
            !secretCleared && (
              <p role="status" className="flex items-start gap-2 text-sm text-destructive">
                <TriangleAlertIcon aria-hidden className="mt-0.5 size-4 shrink-0" />
                {t.clientSecretMissing}
              </p>
            )}
          {hasSecret && resetReason !== null && (
            <p role="status" className="flex items-start gap-2 text-sm text-destructive">
              <TriangleAlertIcon aria-hidden className="mt-0.5 size-4 shrink-0" />
              {resetReason === 'url' ? t.secretResetOnUrl : t.secretResetOnOauth}
            </p>
          )}
          {hasSecret && secretCleared && (
            <p role="status" className="flex items-start gap-2 text-sm text-destructive">
              <TriangleAlertIcon aria-hidden className="mt-0.5 size-4 shrink-0" />
              {t.secretClearedAfterSave}
            </p>
          )}
        </>
      )}

      {agent && <p className="text-sm text-muted-foreground">{t.agentAccessHint}</p>}
      <AccessFieldset
        legend={t.access}
        groupsOnly={agent}
        idPrefix={`${formId}-access`}
        value={accessOf(f)}
        onChange={(v) => setF((prev) => withAccess(prev, v))}
        errors={{ groups: err('groups'), users: err('users') }}
      />

      <Field label={t.newTools} hint={editing ? t.newToolsHint : t.newToolsHintCreate}>
        {({ id, describedBy }) => (
          <Checkbox
            id={id}
            aria-describedby={describedBy}
            checked={f.hideNewTools}
            onCheckedChange={(on) => setF((prev) => ({ ...prev, hideNewTools: on }))}
          />
        )}
      </Field>

      {!agent && (
        <Field
          label={strings.serverOpenToEcosystem}
          hint={
            hasPersonalCredentials(f.kind)
              ? strings.serverOpenToEcosystemPersonal
              : strings.serverOpenToEcosystemHint
          }
        >
          {({ id, describedBy }) => (
            <Checkbox
              id={id}
              aria-describedby={describedBy}
              disabled={hasPersonalCredentials(f.kind)}
              checked={f.openToEcosystem && !hasPersonalCredentials(f.kind)}
              onCheckedChange={(on) => setF((prev) => ({ ...prev, openToEcosystem: on }))}
            />
          )}
        </Field>
      )}

      {text('timeoutMs', t.timeoutMs, { type: 'number' })}
      {text('dailyLimit', t.dailyLimit, { type: 'number', hint: t.dailyLimitHint })}

      <div>
        <Button type="submit" disabled={save.isPending}>
          {save.isPending ? strings.common.saving : strings.common.save}
        </Button>
      </div>
    </form>
  );
}
