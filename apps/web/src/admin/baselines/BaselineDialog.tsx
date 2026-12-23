import type { Baseline } from '@mcp/contracts';
import { useState, type FormEvent } from 'react';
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
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from '@/components/ui/dialog';
import { Label } from '@/components/ui/label';
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { AccessFieldset } from '../access/AccessFieldset.tsx';
import { accessFieldOf, accessInputOf, accessValueOf } from '../access/accessModel.ts';

const t = strings.baselines;

interface Errors {
  skill?: string;
  groups?: string;
  users?: string;
  form?: string;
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

function BaselineForm({
  baseline,
  onDone,
}: {
  baseline?: Baseline | undefined;
  onDone: () => void;
}) {
  const save = useSetBaseline();
  const skills = useAllActiveArtifacts('skill', { enabled: baseline === undefined });
  const [skill, setSkill] = useState<string | null>(baseline?.skill ?? null);
  const [access, setAccess] = useState(() => accessValueOf(baseline?.access));
  const [mode, setMode] = useState<Baseline['mode']>(baseline?.mode ?? 'default');
  const [errors, setErrors] = useState<Errors>({});
  // A group still being typed is not judged yet. A failed check only leaves the warning out.
  const check = useBaselineCheck(skill, accessInputOf({ ...access, groupsDraft: '' }));

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (skill === null) {
      setErrors({ skill: t.skillRequired });
      return;
    }
    setErrors({});
    try {
      await save.mutateAsync({ slug: skill, body: { access: accessInputOf(access), mode } });
      notify.success(t.saved);
      onDone();
    } catch (error) {
      setErrors(errorsOf(error));
    }
  }

  return (
    <form className="flex flex-col gap-5" noValidate onSubmit={(e) => void submit(e)}>
      {errors.form !== undefined && <ErrorAlert message={errors.form} />}
      {baseline ? (
        <div
          role="group"
          aria-labelledby="baseline-skill-label"
          aria-describedby={errors.skill === undefined ? undefined : 'baseline-skill-error'}
          className="flex flex-col gap-1"
        >
          <span id="baseline-skill-label" className="text-sm font-medium">
            {t.skill}
          </span>
          <span className="font-mono text-sm">{baseline.skill}</span>
          {errors.skill !== undefined && (
            <p id="baseline-skill-error" className="text-sm text-destructive">
              {errors.skill}
            </p>
          )}
        </div>
      ) : (
        <Field label={t.skill} id="baseline-skill" error={errors.skill}>
          {({ id, invalid, describedBy }) => (
            <Combobox
              items={(skills.data ?? []).map((s) => s.slug)}
              value={skill}
              onValueChange={(v: string | null) => setSkill(v)}
            >
              <ComboboxInput
                id={id}
                placeholder={t.skillPlaceholder}
                aria-invalid={invalid}
                aria-describedby={describedBy}
              />
              <ComboboxContent>
                <ComboboxEmpty>
                  {skills.isError ? artifactErrorText(skills.error) : t.skillNone}
                </ComboboxEmpty>
                <ComboboxList>
                  {(slug: string) => (
                    <ComboboxItem key={slug} value={slug}>
                      {slug}
                    </ComboboxItem>
                  )}
                </ComboboxList>
              </ComboboxContent>
            </Combobox>
          )}
        </Field>
      )}
      <AccessFieldset
        legend={t.access}
        idPrefix="baseline-access"
        value={access}
        onChange={setAccess}
        errors={{ groups: errors.groups, users: errors.users }}
      />
      {check.data !== undefined && (
        <UnreachedWarnings folder={check.data.folder.name} unreached={check.data.unreached} />
      )}
      <fieldset className="flex flex-col gap-3">
        <legend className="mb-1 text-sm font-medium">{t.mode}</legend>
        <RadioGroup
          value={mode}
          onValueChange={(v) => (v === 'default' || v === 'required') && setMode(v)}
        >
          <Label className="font-normal">
            <RadioGroupItem value="default" />
            {t.modeDefault}
          </Label>
          <p className="ml-6 text-sm text-muted-foreground">{t.defaultHint}</p>
          <Label className="font-normal">
            <RadioGroupItem value="required" />
            {t.modeRequired}
          </Label>
          <p className="ml-6 text-sm text-muted-foreground">{t.requiredHint}</p>
        </RadioGroup>
      </fieldset>
      <DialogFooter>
        <Button type="submit" disabled={save.isPending}>
          {save.isPending ? t.saving : t.save}
        </Button>
      </DialogFooter>
    </form>
  );
}

/** Adds a baseline (no `baseline`) or edits one; the skill of an existing baseline is fixed. */
export function BaselineDialog({ baseline }: { baseline?: Baseline }) {
  const [open, setOpen] = useState(false);
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger
        render={
          <Button variant={baseline ? 'outline' : 'default'}>{baseline ? t.edit : t.add}</Button>
        }
      />
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{baseline ? t.dialogEdit(baseline.skill) : t.dialogAdd}</DialogTitle>
        </DialogHeader>
        <BaselineForm baseline={baseline} onDone={() => setOpen(false)} />
      </DialogContent>
    </Dialog>
  );
}
