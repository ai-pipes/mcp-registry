import type { FolderPolicy, FolderView } from '@mcp/contracts';
import { LayersIcon } from 'lucide-react';
import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type FormEvent,
  type ReactNode,
  type RefObject,
} from 'react';
import { useSetFolderPolicy } from '@/api/artifactMutations.ts';
import { useFolders } from '@/api/artifacts.ts';
import { isOutdated } from '@/api/errors.ts';
import { artifactErrorText } from '@/artifacts/errors.ts';
import { OpensAlert } from '@/artifacts/OpensAlert.tsx';
import { Bar } from '@/components/Bar.tsx';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Button } from '@/components/ui/button';
import { Sheet, SheetContent, SheetHeader, SheetTitle } from '@/components/ui/sheet';
import { VisibleText } from '@/components/VisibleText.tsx';
import { useReturnFocus } from '@/lib/focus.ts';
import { notify } from '@/lib/notify.ts';
import { useLeaveGuard } from '@/lib/useLeaveGuard.tsx';
import { useLoaded } from '@/lib/useLoaded.ts';
import { useStillHere } from '@/lib/useStillHere.ts';
import { strings } from '@/strings.ts';
import { AccessFieldset } from '../access/AccessFieldset.tsx';
import type { AccessValue } from '../access/accessModel.ts';
import { contentsOf, isEmpty, waitingText } from './folderContents.ts';
import {
  policyBodyOf,
  policyFormOf,
  refusalOf,
  sameRules,
  type PolicyErrors,
  type PolicyField,
  type PolicyForm,
} from './policyModel.ts';
import { useOpeningTick } from './useOpeningTick.ts';
import { useRulesNow } from './useRulesNow.ts';

const t = strings.folderRules;
const rules = strings.artifactAccess.rules;

/** There before what it says, or a screen reader may not tell it. Empty, it takes no room. */
function Told({ children }: { children: ReactNode }) {
  return (
    <div role="status" className="empty:absolute">
      {children}
    </div>
  );
}

interface FormProps {
  folder: FolderView;
  known: boolean;
  given: number | undefined;
  waiting: number | undefined;
  onClose: () => void;
  /** From the press of Save to its answer. */
  busy: boolean;
  onBusy: (busy: boolean) => void;
}

/** One opening of the panel. */
function RulesForm({ folder, known, given, waiting, onClose, busy, onBusy }: FormProps) {
  const root = useRef<HTMLFormElement>(null);
  const save = useSetFolderPolicy(folder.slug);
  const check = useRulesNow(folder);
  // The page has the folder already, perhaps from before somebody else changed it.
  const latest = useLoaded(useFolders('all', { again: true }));
  // The folder has its new rules before the panel closes: until then this shows what was asked.
  const [sent, setSent] = useState<FolderView | null>(null);
  const { policy, ownPolicy, status, counts } = sent ?? folder;
  const [opened] = useState(policy);
  const start = useMemo(() => policyFormOf(policy), [policy]);
  // Null until something is changed: until then the latest rules show. Afterwards a refresh does not
  // undo the change; `from` is what it began from.
  const [edited, setEdited] = useState<{
    form: PolicyForm;
    from: FolderPolicy | undefined;
  } | null>(null);
  const form = edited?.form ?? start;
  const [errors, setErrors] = useState<PolicyErrors>({});
  const [refusals, setRefusals] = useState(0);
  const [formError, setFormError] = useState<{ title?: string; text: string } | null>(null);
  const stillHere = useStillHere();
  const guard = useLeaveGuard({ dirty: edited !== null, doneRef: useRef(false) });

  // Rules that are not known count as closed.
  const opens = form.visibility.kind === 'all' && policy?.visibility.kind !== 'all';
  const { ticked, gone: tickGone, tick } = useOpeningTick(opens, counts);
  const archived = status === 'archived';
  const contents = contentsOf(counts);
  const nothing = isEmpty(counts);
  const text = known || sent ? t.opens : t.opensBefore;
  const says = nothing ? text.empty : text.with(...contents);
  const off =
    busy ||
    (opens && !ticked) ||
    // Saving what nobody changed here could undo what another administrator has changed.
    (edited === null && ownPolicy === true);

  // The panel is long: the first field that was refused may be out of sight.
  useEffect(() => {
    if (refusals === 0) return;
    root.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
  }, [refusals]);

  function refuse(found: PolicyErrors) {
    setErrors(found);
    setRefusals((n) => n + 1);
  }

  function edit(field: PolicyField, patch: Partial<PolicyForm>) {
    setEdited((before) => ({
      form: { ...(before?.form ?? start), ...patch },
      from: before ? before.from : policy,
    }));
    // What was refused is no longer what is here.
    setErrors((before) => {
      const left = { ...before };
      delete left[field];
      return left;
    });
    setFormError(null);
  }

  function noteOf(): string | undefined {
    if (sent) return undefined;
    if (edited && !sameRules(edited.from, policy)) {
      const mine = policyBodyOf(form);
      return mine.ok && sameRules(mine.body, policy) ? undefined : t.changed;
    }
    if (!edited && !sameRules(opened, policy)) return t.changedShown;
    return latest.failure ? t.stale : undefined;
  }
  const note = noteOf();

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (off) return;
    setFormError(null);
    const built = policyBodyOf(form);
    if (!built.ok) {
      refuse(built.errors);
      if (built.form !== undefined) setFormError({ text: built.form });
      return;
    }
    setErrors({});
    onBusy(true);
    try {
      const now = await check(opens);
      if (!stillHere()) return;
      if (now !== 'same') {
        if (now === 'rules' || now === 'folder') tick(false);
        setFormError({ title: t.notSaved.title, text: t.notSaved[now] });
        return;
      }
      setSent(folder);
      await save.mutateAsync({ policy: built.body, revision: folder.revision });
      notify.success(t.saved);
      onClose();
    } catch (error) {
      if (isOutdated(error)) {
        const why = await check(opens);
        setSent(null);
        tick(false);
        setFormError({
          title: t.notSaved.title,
          text: t.notSaved[why === 'same' ? 'folder' : why],
        });
        return;
      }
      setSent(null);
      const refused = refusalOf(error, form);
      if (refused) refuse(refused);
      else setFormError({ text: artifactErrorText(error) });
    } finally {
      onBusy(false);
    }
  }

  return (
    <form
      ref={root}
      tabIndex={-1}
      className="flex flex-col gap-6 outline-none"
      noValidate
      onSubmit={(e) => void submit(e)}
    >
      <Told>{note && <p className="rounded-xl bg-muted px-4.5 py-3.5">{note}</p>}</Told>
      <AccessFieldset
        legend={rules.sees}
        idPrefix="rules-visibility"
        allLabel={rules.canSignIn}
        groupsLabel={t.onlySome}
        groupsHint={t.seesHint}
        value={form.visibility}
        onChange={(visibility) => {
          edit('visibility', { visibility });
          tick(false);
        }}
        errors={errors.visibility}
      />
      <Told>{tickGone && <p className="rounded-xl bg-muted px-4.5 py-3.5">{t.tickGone}</p>}</Told>
      {opens && (
        <OpensAlert
          title={nothing ? t.opensTitleEmpty : t.opensTitle}
          text={says}
          label={nothing ? t.confirmEmpty : t.confirm}
          confirmed={ticked}
          onConfirmed={(on) => {
            tick(on);
            setFormError(null);
          }}
          heir={root}
        />
      )}
      <Told>
        {form.visibility.kind === 'groups' && given !== 0 && (
          <Bar tone="info" icon={LayersIcon}>
            {t.given(given)}
          </Bar>
        )}
      </Told>
      <AccessFieldset
        legend={rules.publishes.folder}
        idPrefix="rules-publishers"
        allLabel={rules.whoSees}
        groupsLabel={t.onlySome}
        groupsHint={t.publishesHint}
        value={form.publishers}
        onChange={(publishers) => edit('publishers', { publishers })}
        errors={errors.publishers}
      />
      <Told>
        {form.visibility.kind === 'groups' && form.publishers.kind === 'all' && (
          <Bar>{archived ? t.openPublishersArchived : t.openPublishers}</Bar>
        )}
      </Told>
      <AccessFieldset
        legend={rules.approves}
        idPrefix="rules-reviewers"
        nobody={{
          label: rules.nobody,
          selected: form.review === 'none',
          onSelect: () => edit('reviewers', { review: 'none' }),
        }}
        allLabel={rules.whoSees}
        allHint={t.approvesAllHint}
        groupsLabel={t.onlySome}
        groupsHint={t.approvesSomeHint}
        value={form.reviewers}
        onChange={(reviewers: AccessValue) =>
          edit('reviewers', { reviewers, review: reviewers.kind === 'all' ? 'everyone' : 'some' })
        }
        errors={errors.reviewers}
      />
      <Told>
        {policy?.review === 'required' && form.review === 'none' && (
          <Bar>{waitingText(waiting)}</Bar>
        )}
      </Told>
      {formError !== null && (
        <ErrorAlert title={formError.title} message={<VisibleText text={formError.text} />} />
      )}
      <div className="flex flex-wrap justify-end gap-2.5">
        <Button type="button" variant="outline" disabled={busy} onClick={onClose}>
          {strings.confirm.cancel}
        </Button>
        {/* It goes off under the press, and may have the focus. */}
        <Button type="submit" disabled={off} focusableWhenDisabled>
          {busy ? t.saving : t.save}
        </Button>
      </div>
      {guard}
    </form>
  );
}

/**
 * Changes the rules of a folder: who sees it, who publishes into it, who approves changes. Saving
 * gives the folder rules of its own. The state is of one opening: the page gives each its own `key`.
 */
export function RulesSheet({
  folder,
  known,
  open,
  onClose,
  heir,
  given,
  waiting,
}: {
  /** As the page has it now, not as it was at the opening. */
  folder: FolderView;
  /** The folder is not out of date. */
  known: boolean;
  open: boolean;
  onClose: () => void;
  /** Takes the focus when the button that opened the panel is gone. */
  heir: RefObject<HTMLElement | null>;
  /** How many skills of the folder are given out; undefined: not known. */
  given: number | undefined;
  /** How many versions wait for review in the folder; undefined: not known. */
  waiting: number | undefined;
}): ReactNode {
  const [busy, setBusy] = useState(false);
  const finalFocus = useReturnFocus(open, heir);
  return (
    <Sheet
      open={open}
      onOpenChange={(next) => {
        if (!next && !busy) onClose();
      }}
    >
      <SheetContent
        finalFocus={finalFocus}
        className="gap-0 overflow-y-auto data-[side=right]:w-full max-sm:data-[side=right]:border-l-0 data-[side=right]:sm:max-w-[480px]"
      >
        <SheetHeader className="pr-16">
          <SheetTitle className="wrap-anywhere">
            <VisibleText text={t.titleOf(folder.name)} />
          </SheetTitle>
        </SheetHeader>
        <div className="px-[26px] pb-[26px]">
          <RulesForm
            folder={folder}
            known={known}
            given={given}
            waiting={waiting}
            onClose={onClose}
            busy={busy}
            onBusy={setBusy}
          />
        </div>
      </SheetContent>
    </Sheet>
  );
}
