import type { ServerView } from '@mcp/contracts';
import { Fragment, useId, type KeyboardEvent } from 'react';
import { RadioChoice } from '@/components/RadioChoice.tsx';
import { Badge } from '@/components/ui/badge';
import { RadioGroup } from '@/components/ui/radio-group';
import { strings } from '@/strings.ts';
import { Fold } from './Fold.tsx';
import {
  AUTH_KINDS,
  DEFAULT_HEADER,
  isAuthKind,
  secretResetReason,
  type FieldErrors,
  type FormState,
} from './formModel.ts';
import { Notice } from './Notice.tsx';
import { OAuthFields } from './OAuthFields.tsx';
import { TextField } from './TextField.tsx';

const t = strings.form;

interface SignInFieldsProps {
  f: FormState;
  /** The server as it is saved now; absent for a new one. */
  server?: ServerView;
  errors: FieldErrors;
  onChange: (patch: Partial<FormState>) => void;
  /** A save has cleared the secret, and none is saved since. */
  secretCleared: boolean;
  /** What became of a secret that was typed here, when it did not go. */
  secretLost?: string | undefined;
  /** Another one with each refusal; by default `errors` is. */
  refusal?: unknown;
}

function SecretField({
  f,
  server,
  errors,
  onChange,
  secretCleared,
  secretLost,
}: SignInFieldsProps) {
  const oauth = f.kind === 'oauth_user';
  const texts = oauth ? t.clientSecret : t.sharedKey;
  const typed = f.secret !== '';
  const kept = server?.secretSet === true && server.auth.kind === f.kind;
  const moves = kept && !typed && secretResetReason(server, f) !== null;
  return (
    <div className="flex flex-col gap-1.5">
      <TextField
        type="password"
        autoComplete="new-password"
        label={texts.label}
        labelNote={kept && <Badge variant="success">{t.secretSet}</Badge>}
        hint={kept && !moves ? `${t.secretKeepHint} ${texts.hint}` : texts.hint}
        error={errors.secret}
        maxLength={4096}
        value={f.secret}
        onChange={(secret) => onChange({ secret })}
      />
      {oauth && !kept && !typed && !secretCleared && f.clientId.trim() !== '' && (
        <p className="text-[0.8125rem] text-muted-foreground">{t.clientSecretMissing}</p>
      )}
      <Notice>{secretLost}</Notice>
      <Notice>
        {moves ? texts.cleared : secretCleared && !kept && !typed && texts.wasCleared}
      </Notice>
    </div>
  );
}

// The arrow keys move between the choices, and must go on moving the cursor in a field under one.
const keepKeys = (e: KeyboardEvent) => e.stopPropagation();

/** How people sign in to a server: the choice, and under it what that way needs. */
export function SignInFields(props: SignInFieldsProps) {
  const { f, server, errors, onChange, secretLost, refusal = errors } = props;
  const errorId = useId();
  const choices = strings.servers.list.signIn;
  const clears = secretResetReason(server, f) === 'kind';
  const sent = f.kind === 'shared_secret' ? t.sent.key : t.sent.token;
  const secret = <SecretField {...props} />;
  const hasSecret = f.kind === 'oauth_user' || f.kind === 'shared_secret';
  return (
    <fieldset className="flex min-w-0 flex-col gap-3">
      <legend className="sr-only">{t.signIn}</legend>
      <Notice>
        {clears && (server?.auth.kind === 'oauth_user' ? t.kindClearsSecret : t.kindClearsKey)}
      </Notice>
      <Notice>{!hasSecret && secretLost}</Notice>
      <RadioGroup
        aria-label={t.signIn}
        value={f.kind}
        // What is typed is the secret of the other way.
        onValueChange={(kind) => isAuthKind(kind) && onChange({ kind, secret: '' })}
        aria-invalid={errors.kind ? true : undefined}
        aria-describedby={errors.kind ? errorId : undefined}
        className="gap-4"
      >
        {AUTH_KINDS.map((kind) => (
          <Fragment key={kind}>
            <RadioChoice value={kind} label={choices[kind]} hint={t.signInHints[kind]} />
            {kind === f.kind && kind !== 'none' && (
              <div
                role="group"
                aria-label={choices[kind]}
                onKeyDown={keepKeys}
                className="ml-2 flex min-w-0 flex-col gap-4 border-l-2 pb-1 pl-4 md:pl-5"
              >
                {kind === 'oauth_user' && (
                  <OAuthFields
                    f={f}
                    errors={errors}
                    refusal={refusal}
                    onChange={onChange}
                    secret={secret}
                  />
                )}
                {kind === 'shared_secret' && secret}
                <Fold
                  title={sent.title}
                  unusual={
                    f.header !== DEFAULT_HEADER.header || f.template !== DEFAULT_HEADER.template
                  }
                  errors={errors}
                  refusal={refusal}
                  fields={['header', 'template']}
                >
                  <div className="grid items-start gap-4 md:grid-cols-2">
                    <TextField
                      label={t.header}
                      error={errors.header}
                      maxLength={100}
                      value={f.header}
                      onChange={(header) => onChange({ header })}
                    />
                    <TextField
                      label={t.template}
                      hint={sent.hint}
                      error={errors.template}
                      maxLength={500}
                      value={f.template}
                      onChange={(template) => onChange({ template })}
                    />
                  </div>
                </Fold>
              </div>
            )}
          </Fragment>
        ))}
      </RadioGroup>
      {errors.kind && (
        <p id={errorId} className="text-sm text-destructive">
          {errors.kind}
        </p>
      )}
    </fieldset>
  );
}
