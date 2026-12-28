import type { Baseline } from '@mcp/contracts';
import { useMemo, useRef, useState, type FormEvent, type RefObject } from 'react';
import { useSetBaseline } from '@/api/artifactMutations.ts';
import { useAllActiveArtifacts, useBaselineCheck } from '@/api/artifacts.ts';
import { isApiError } from '@/api/errors.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { UnreachedWarnings } from '@/artifacts/UnreachedWarnings.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Field } from '@/components/Field.tsx';
import { Button } from '@/components/ui/button';
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
} from '@/components/ui/combobox';
import { Label } from '@/components/ui/label';
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group';
import { Sheet, SheetContent, SheetHeader, SheetTitle } from '@/components/ui/sheet';
import { VisibleText } from '@/components/VisibleText.tsx';
import { useReturnFocus } from '@/lib/focus.ts';
import { notify } from '@/lib/notify.ts';
import { useLeaveGuard } from '@/lib/useLeaveGuard.tsx';
import type { Loaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { AccessFieldset } from '../access/AccessFieldset.tsx';
import {
  accessFieldOf,
  accessInputOf,
  accessValueOf,
  type AccessValue,
} from '../access/accessModel.ts';

const t = strings.teamSkills.sheet;

interface Errors {
  skill?: string | undefined;
  groups?: string;
  users?: string;
  form?: string | undefined;
}

/** Where a refusal belongs: the access lists, the skill, or the form alert. */
function errorsOf(error: unknown): Errors {
  if (!isApiError(error)) return { form: artifactErrorText(error) };
  const sub = /^access\.(groups|users)(?:\.\d+)?: (.*)$/s.exec(error.message);
  if (error.code === 'invalid_request' && sub) {
    return sub[1] === 'users' ? { users: sub[2] ?? '' } : { groups: sub[2] ?? '' };
  }
  const field = accessFieldOf(error.code, error.message);
  if (field) return { [field]: error.message };
  if (error.code === 'not_found') return { skill: error.message };
  return { form: artifactErrorText(error) };
}

interface Settings {
  access: AccessValue;
  mode: Baseline['mode'];
}

/** What to begin with: the settings of a skill that is given out, else groups and people not named yet. */
const settingsOf = (given: Baseline | undefined): Settings => ({
  access: accessValueOf(given?.access ?? { kind: 'groups', groups: [] }),
  mode: given?.mode ?? 'default',
});

/** Whether both give a skill to the same people on the same terms. */
function sameSettings(...both: Pick<Baseline, 'access' | 'mode'>[]): boolean {
  const [a, b] = both.map(({ access, mode }) =>
    JSON.stringify(access.kind === 'all' ? [mode] : [mode, access.groups, access.users ?? []]),
  );
  return a === b;
}

function SkillPicker({
  value,
  onChange,
  given,
  error,
}: {
  value: string | null;
  onChange: (skill: string | null) => void;
  /** What is given out already, when that is known. */
  given: Baseline[] | undefined;
  error: string | undefined;
}) {
  const skills = useAllActiveArtifacts('skill');
  let none: string = t.skillNone;
  if (skills.isError) none = artifactErrorText(skills.error);
  else if (skills.data === undefined) none = strings.common.loading;
  return (
    <Field label={t.skill} error={error}>
      {({ id, invalid, describedBy }) => (
        <Combobox
          items={(skills.data ?? []).map((s) => s.slug)}
          value={value}
          onValueChange={(skill: string | null, { isCanceled }) => {
            if (isCanceled) return;
            if (skill !== value) onChange(skill);
          }}
          onInputValueChange={(text, details) => {
            // Escape with the list closed would clear the skill. Here it closes the panel.
            if (details.reason === 'escape-key' && text === '' && value !== null) {
              details.cancel();
              details.allowPropagation();
            }
          }}
        >
          <ComboboxInput
            id={id}
            placeholder={t.skillPlaceholder}
            aria-invalid={invalid}
            aria-describedby={describedBy}
          />
          <ComboboxContent>
            <ComboboxEmpty>{none}</ComboboxEmpty>
            <ComboboxList>
              {(slug: string) => (
                <ComboboxItem key={slug} value={slug}>
                  {slug}{' '}
                  {given?.some((b) => b.skill === slug) && (
                    <span className="text-[0.8125rem] text-muted-foreground">{t.givenMark}</span>
                  )}
                </ComboboxItem>
              )}
            </ComboboxList>
          </ComboboxContent>
        </Combobox>
      )}
    </Field>
  );
}

function GiveOutForm({
  skill: fixed,
  given,
  save,
  onClose,
}: {
  skill: string | undefined;
  given: Loaded<Baseline[]>;
  save: ReturnType<typeof useSetBaseline>;
  onClose: () => void;
}) {
  const [picked, setPicked] = useState<string | null>(null);
  const skill = fixed ?? picked;
  // Whose settings are shown: an emptied field does not change them.
  const [last, setLast] = useState<string | null>(null);
  const subject = fixed ?? last;
  const row = given.data?.find((b) => b.skill === subject);
  // The last there was: another administrator may stop giving the skill while this is open.
  const [seen, setSeen] = useState(row);
  if (row && row !== seen) setSeen(row);
  const latest = row ?? seen;
  const start = useMemo(() => settingsOf(latest), [latest]);
  // Null until something is changed: until then the latest settings show. Afterwards a refresh does
  // not undo the change; `from` is what it began from, undefined when that was not given out.
  const [edited, setEdited] = useState<(Settings & { from: Baseline | undefined }) | null>(null);
  const { access, mode } = edited ?? start;
  const edit = (patch: Partial<Settings>) =>
    setEdited((before) => ({ ...(before ?? { ...start, from: latest }), ...patch }));
  const [errors, setErrors] = useState<Errors>({});
  // A group still being typed is not judged yet. A failed check only leaves the warning out.
  const check = useBaselineCheck(skill, accessInputOf({ ...access, groupsDraft: '' }));
  const guard = useLeaveGuard({ dirty: edited !== null, doneRef: useRef(false) });

  function choose(next: string | null) {
    setPicked(next);
    setErrors({});
    if (next === null || next === last) return;
    setLast(next);
    const its = given.data?.find((b) => b.skill === next);
    setSeen(its);
    // What was entered here is for any skill; the settings of one that is given out are its own.
    if (its || (edited ? edited.from : latest)) setEdited(null);
  }

  function noteOf(): string | undefined {
    if (skill === null) return undefined;
    // Without the latest list nobody can tell whether the skill is in it.
    if (given.known === undefined) return fixed === undefined ? t.maybeGiven : t.maybeStale;
    if (!row) return seen && t.notGiven;
    if (edited && !sameSettings(row, { access: accessInputOf(access), mode })) {
      if (!edited.from) return t.givenMeanwhile;
      if (!sameSettings(row, edited.from)) return t.changed;
    }
    return fixed === undefined ? t.given : undefined;
  }
  const gone = given.known !== undefined && !row;
  const already = fixed === undefined ? skill !== null && row !== undefined : !gone;
  const now = { note: noteOf(), submit: already ? t.save : t.give };
  // The list has the skill before the panel closes: that is not what "already" is about.
  const [sent, setSent] = useState(now);
  const shown = save.isPending || save.isSuccess ? sent : now;

  async function submit(e: FormEvent) {
    e.preventDefault();
    const input = accessInputOf(access);
    const nobody = input.kind === 'groups' && input.groups.length === 0 && !input.users?.length;
    setErrors({
      ...(skill === null && { skill: t.skillRequired }),
      ...(nobody && { groups: t.whoRequired }),
    });
    if (skill === null || nobody) return;
    setSent(now);
    try {
      await save.mutateAsync({ slug: skill, body: { access: input, mode } });
      notify.success(t.saved);
      onClose();
    } catch (error) {
      setErrors(errorsOf(error));
    }
  }

  // The skill has a field only while it is chosen here.
  const formError = errors.form ?? (fixed === undefined ? undefined : errors.skill);
  return (
    <form className="flex flex-col gap-6" noValidate onSubmit={(e) => void submit(e)}>
      {fixed === undefined && (
        <SkillPicker value={picked} onChange={choose} given={given.known} error={errors.skill} />
      )}
      {/* There before its text, or a screen reader may not tell it. Empty, it takes no room. */}
      <div role="status" className="empty:absolute">
        {shown.note && <p className="rounded-xl bg-muted px-4.5 py-3.5">{shown.note}</p>}
      </div>
      <AccessFieldset
        legend={t.who}
        idPrefix="give-out"
        value={access}
        onChange={(next) => {
          edit({ access: next });
          // What was refused is no longer what is here.
          setErrors(({ skill: ofSkill, form }) => ({ skill: ofSkill, form }));
        }}
        errors={{ groups: errors.groups, users: errors.users }}
      />
      {check.isSuccess && (
        <UnreachedWarnings folder={check.data.folder.name} unreached={check.data.unreached} />
      )}
      <fieldset className="flex flex-col gap-3">
        <legend className="mb-1 text-sm font-medium">{t.remove}</legend>
        <RadioGroup
          value={mode}
          onValueChange={(v) => (v === 'default' || v === 'required') && edit({ mode: v })}
        >
          <Label className="font-normal">
            <RadioGroupItem value="default" />
            {t.may}
          </Label>
          <Label className="font-normal">
            <RadioGroupItem value="required" />
            {t.cannot}
          </Label>
        </RadioGroup>
      </fieldset>
      {formError !== undefined && <ErrorAlert message={formError} />}
      <div className="flex flex-wrap justify-end gap-2.5">
        <Button type="button" variant="outline" disabled={save.isPending} onClick={onClose}>
          {strings.confirm.cancel}
        </Button>
        <Button
          type="submit"
          // Saving what nobody changed here could undo what another administrator has changed.
          disabled={save.isPending || (fixed !== undefined && edited === null && !gone)}
        >
          {save.isPending ? t.saving : shown.submit}
        </Button>
      </div>
      {guard}
    </form>
  );
}

/**
 * Who gets a skill, and whether they may remove it. Without `skill` it is chosen here. The state is
 * of one opening: the page gives each its own `key`.
 */
export function GiveOutSheet({
  skill,
  given,
  open,
  heir,
  onClose,
}: {
  skill: string | undefined;
  given: Loaded<Baseline[]>;
  open: boolean;
  /** Takes the focus when the button that opened the panel is gone. */
  heir: RefObject<HTMLElement | null>;
  onClose: () => void;
}) {
  const save = useSetBaseline();
  const finalFocus = useReturnFocus(open, heir);
  return (
    <Sheet
      open={open}
      onOpenChange={(next) => {
        if (!next && !save.isPending) onClose();
      }}
    >
      <SheetContent
        finalFocus={finalFocus}
        className="gap-0 overflow-y-auto data-[side=right]:w-full max-sm:data-[side=right]:border-l-0 data-[side=right]:sm:max-w-[480px]"
      >
        <SheetHeader className="pr-16">
          <SheetTitle className="wrap-anywhere">
            <VisibleText text={skill === undefined ? t.title : t.titleOf(skill)} />
          </SheetTitle>
        </SheetHeader>
        <div className="px-[26px] pb-[26px]">
          <GiveOutForm skill={skill} given={given} save={save} onClose={onClose} />
        </div>
      </SheetContent>
    </Sheet>
  );
}
