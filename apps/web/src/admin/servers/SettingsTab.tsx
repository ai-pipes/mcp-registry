import type { ServerView } from '@mcp/contracts';
import { useEffect, useRef, type FormEvent, type RefObject } from 'react';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Field } from '@/components/Field.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { CARD } from '@/components/Panel.tsx';
import { Button } from '@/components/ui/button';
import { Textarea } from '@/components/ui/textarea';
import { VisibleText } from '@/components/VisibleText.tsx';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { ChangedMeanwhile } from './ChangedMeanwhile.tsx';
import { differing, SETTINGS, type FieldErrors, type FormState } from './formModel.ts';
import { LimitFields, NewToolsField } from './LimitFields.tsx';
import { SettingsPart } from './SettingsPart.tsx';
import { SignInFields } from './SignInFields.tsx';
import { TextField } from './TextField.tsx';
import { TurnOff } from './TurnOff.tsx';
import { useShowProblem } from './useProblem.ts';
import type { SettingsEdit } from './useSettingsEdit.ts';

const t = strings.servers.page.settings;
const f = strings.form;

const NO_ERRORS: FieldErrors = {};

const secretTexts = ({ kind }: FormState) => t.secret[kind === 'oauth_user' ? 'oauth' : 'shared'];

/** The bar with the buttons, which stays in sight while there is something to save. */
function SaveBar({ edit, heir }: { edit: SettingsEdit; heir: RefObject<HTMLElement | null> }) {
  const { value, dirty, saving, changed, problem, moved } = edit;
  const stays = dirty || saving;
  let state = problem ? '' : t.clean;
  if (dirty) state = changed ? t.decide : t.unsaved;
  if (dirty && !changed && problem?.secretNotSent) state = secretTexts(value).notSent;
  if (!changed && moved) state = t.secret[moved].notSent;
  if (saving) state = strings.common.saving;
  return (
    <div
      data-slot={stays ? 'save-bar' : undefined}
      className={cn(
        CARD,
        'flex flex-wrap items-center justify-end gap-x-2.5 gap-y-2 px-4 py-3 md:px-6',
        stays && 'sticky bottom-3 z-10 shadow-lg',
      )}
    >
      <p
        role="status"
        className={cn('min-w-0 flex-1 text-muted-foreground', stays && 'max-md:basis-full')}
      >
        {state}
      </p>
      {dirty && !changed && (
        <HandOverButton
          heir={heir}
          type="button"
          size="default"
          variant="ghost"
          disabled={saving}
          focusableWhenDisabled
          onClick={edit.undo}
        >
          {t.undo}
        </HandOverButton>
      )}
      {/* It goes off under the press, and may have the focus. */}
      <Button type="submit" disabled={!dirty || saving || changed !== null} focusableWhenDisabled>
        {t.save}
      </Button>
    </div>
  );
}

/** The settings of a server with its secret, and the way to turn it off. */
export function SettingsTab({
  server,
  edit,
  heir,
}: {
  server: ServerView;
  edit: SettingsEdit;
  heir: RefObject<HTMLElement | null>;
}) {
  const { value, base, changed, saving, problem, change } = edit;
  const errors = problem?.fields ?? NO_ERRORS;
  const form = useRef<HTMLFormElement>(null);
  const message = useRef<HTMLDivElement>(null);
  useShowProblem(problem, form, message);

  // After a press of "Save settings" the change of somebody else is shown; nobody who types is moved.
  const waits = changed !== null && !saving;
  useEffect(() => {
    if (waits && form.current?.lastElementChild?.contains(document.activeElement)) {
      message.current?.scrollIntoView?.({ block: 'nearest' });
    }
  }, [waits]);

  // The bar of somebody else's change has no room for a second title.
  const ofSecret = changed && problem?.about === 'secret' ? problem.title : undefined;
  const notSent =
    problem?.secretNotSent || (changed && edit.moved) ? secretTexts(value).notSent : undefined;
  const told = ofSecret ?? notSent;
  const lost = told && `${told}. ${t.enterSecretAgain}`;
  const differs = changed ? differing(SETTINGS.read(base), SETTINGS.read(changed)) : [];

  function submit(e: FormEvent) {
    e.preventDefault();
    edit.save();
  }

  return (
    <div className="flex max-w-[760px] flex-col gap-4">
      <form
        ref={form}
        tabIndex={-1}
        aria-label={strings.servers.page.tabs.settings}
        noValidate
        onSubmit={submit}
        className="flex flex-col gap-4 outline-none"
      >
        <SettingsPart title={t.about}>
          <TextField
            label={f.name}
            error={errors.name}
            maxLength={100}
            value={value.name}
            onChange={(name) => change({ name })}
          />
          <Field label={f.description} hint={f.descriptionHint} error={errors.description}>
            {({ id, invalid, describedBy }) => (
              <Textarea
                id={id}
                value={value.description}
                maxLength={500}
                aria-invalid={invalid}
                aria-describedby={describedBy}
                onChange={(e) => change({ description: e.target.value })}
              />
            )}
          </Field>
          <TextField
            label={f.url}
            hint={f.urlHint}
            error={errors.url}
            value={value.url}
            onChange={(url) => change({ url })}
          />
        </SettingsPart>
        <SettingsPart title={f.signIn}>
          <SignInFields
            f={value}
            server={server}
            errors={errors}
            onChange={change}
            secretCleared={edit.secretCleared}
            secretLost={edit.moved ? t.secret[edit.moved].movedMeanwhile : undefined}
            refusal={problem?.n}
          />
        </SettingsPart>
        <SettingsPart title={t.limits}>
          <LimitFields f={value} errors={errors} onChange={change} />
          <NewToolsField f={value} onChange={change} hint={f.newToolsHint} />
        </SettingsPart>
        <div ref={message} className="flex flex-col gap-4 empty:hidden">
          {waits && (
            <ChangedMeanwhile onOverwrite={edit.saveOver} onDrop={edit.undo} heir={form}>
              {differs.length > 0 ? t.differs(differs) : t.savedAgain}
              {lost && ` ${lost}`}
            </ChangedMeanwhile>
          )}
          {!changed && problem && (problem.title !== undefined || lost) && (
            <ErrorAlert
              title={problem.title ?? t.notSaved}
              message={
                <VisibleText
                  text={[problem.text, lost].filter((text) => text !== undefined).join(' ')}
                />
              }
              failures={problem.n}
            />
          )}
        </div>
        <SaveBar edit={edit} heir={form} />
      </form>
      <TurnOff server={server} heir={heir} />
    </div>
  );
}
