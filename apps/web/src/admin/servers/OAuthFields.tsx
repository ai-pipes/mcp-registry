import { PlusIcon, XIcon } from 'lucide-react';
import { useId, useRef, type ReactNode } from 'react';
import { CopyField } from '@/components/CopyField.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { strings } from '@/strings.ts';
import { Fold } from './Fold.tsx';
import { isNameless, type FieldErrors, type FormState } from './formModel.ts';
import { TextField } from './TextField.tsx';

const t = strings.form;

/** Where an OAuth provider sends the browser back (the server's redirect_uri). */
const callbackUrl = () => `${window.location.origin}/api/connections/callback`;

interface OAuthFieldsProps {
  f: FormState;
  errors: FieldErrors;
  /** Another one with each refusal. */
  refusal: unknown;
  onChange: (patch: Partial<FormState>) => void;
}

function ExtraParams({ f: { params }, errors, onChange }: Omit<OAuthFieldsProps, 'refusal'>) {
  const id = useId();
  const group = useRef<HTMLFieldSetElement>(null);
  const error = errors.params;
  // Of the others when one lacks its name, nothing is wrong.
  const nameless = params.some(isNameless);
  const edit = (at: number, patch: Partial<(typeof params)[number]>) =>
    onChange({ params: params.map((param, i) => (i === at ? { ...param, ...patch } : param)) });
  return (
    <fieldset ref={group} tabIndex={-1} className="flex min-w-0 flex-col gap-2 outline-none">
      <legend className="mb-1.5 font-medium">{t.extraParams}</legend>
      <p id={`${id}-hint`} className="text-[0.8125rem] text-muted-foreground">
        {t.extraParamsHint}
      </p>
      {params.map(({ key, value }, i) => {
        const refused = error !== undefined && (!nameless || isNameless({ key, value }));
        return (
          <div key={i} className="flex gap-2">
            <Input
              aria-label={t.paramKey(i + 1)}
              aria-invalid={refused ? true : undefined}
              aria-describedby={refused ? `${id}-error` : `${id}-hint`}
              value={key}
              maxLength={100}
              onChange={(e) => edit(i, { key: e.target.value })}
            />
            <Input
              aria-label={t.paramValue(i + 1)}
              value={value}
              maxLength={1000}
              onChange={(e) => edit(i, { value: e.target.value })}
            />
            <HandOverButton
              heir={group}
              type="button"
              variant="ghost"
              size="icon"
              aria-label={t.removeParam(i + 1)}
              onClick={() => onChange({ params: params.filter((_, j) => j !== i) })}
            >
              <XIcon aria-hidden />
            </HandOverButton>
          </div>
        );
      })}
      {error && (
        <p id={`${id}-error`} className="text-sm text-destructive">
          {error}
        </p>
      )}
      <Button
        type="button"
        variant="outline"
        size="sm"
        className="self-start"
        onClick={() => onChange({ params: [...params, { key: '', value: '' }] })}
      >
        <PlusIcon aria-hidden />
        {t.addParam}
      </Button>
    </fieldset>
  );
}

/** The application at the service through which people sign in with their own accounts. */
export function OAuthFields({ secret, ...props }: OAuthFieldsProps & { secret: ReactNode }) {
  const { f, errors, refusal, onChange } = props;
  return (
    <>
      <div className="flex flex-col gap-2">
        <h3 className="font-semibold">{t.registerTitle}</h3>
        <p className="text-[0.8125rem] text-muted-foreground">{t.registerHint}</p>
        <CopyField label={t.callbackUrl} value={callbackUrl()} />
      </div>
      <h3 className="font-semibold">{t.copyTitle}</h3>
      <div className="grid items-start gap-4 md:grid-cols-2">
        <TextField
          label={t.clientId}
          error={errors.clientId}
          maxLength={500}
          value={f.clientId}
          onChange={(clientId) => onChange({ clientId })}
        />
        {secret}
      </div>
      <TextField
        label={t.authorizeUrl}
        hint={t.authorizeUrlHint}
        error={errors.authorizeUrl}
        value={f.authorizeUrl}
        onChange={(authorizeUrl) => onChange({ authorizeUrl })}
      />
      <TextField
        label={t.tokenUrl}
        hint={t.tokenUrlHint}
        error={errors.tokenUrl}
        value={f.tokenUrl}
        onChange={(tokenUrl) => onChange({ tokenUrl })}
      />
      <TextField
        label={t.scopes}
        hint={t.scopesHint}
        error={errors.scopes}
        value={f.scopes}
        onChange={(scopes) => onChange({ scopes })}
      />
      <Fold
        title={t.moreOauth}
        unusual={f.revokeUrl !== '' || f.params.length > 0}
        errors={errors}
        refusal={refusal}
        fields={['revokeUrl', 'params']}
      >
        <TextField
          label={t.revokeUrl}
          hint={t.revokeUrlHint}
          error={errors.revokeUrl}
          value={f.revokeUrl}
          onChange={(revokeUrl) => onChange({ revokeUrl })}
        />
        <ExtraParams f={f} errors={errors} onChange={onChange} />
      </Fold>
    </>
  );
}
