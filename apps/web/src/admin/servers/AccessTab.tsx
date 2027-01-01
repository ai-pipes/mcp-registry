import type { AccessInput, AdminTool, ServerView } from '@mcp/contracts';
import { TriangleAlertIcon } from 'lucide-react';
import { useEffect, useId, useRef, type FormEvent, type RefObject } from 'react';
import { AccessFieldset } from '@/admin/access/AccessFieldset.tsx';
import { useKnownGroups, useUsers } from '@/api/queries.ts';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { HandOverLink } from '@/components/HandOverLink.tsx';
import { CARD, Part, PANEL_TITLE } from '@/components/Panel.tsx';
import { Button, buttonVariants } from '@/components/ui/button';
import { VisibleText } from '@/components/VisibleText.tsx';
import { put, useAddress } from '@/lib/address.ts';
import { useLoaded } from '@/lib/useLoaded.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { ChangedMeanwhile } from './ChangedMeanwhile.tsx';
import { serverPath } from './serverList.ts';
import { ServerPersonCheck } from './ServerPersonCheck.tsx';
import { hasOwnAccess } from './toolList.ts';
import type { AccessEdit } from './useAccessEdit.ts';

const t = strings.servers.page.access;

type Heir = RefObject<HTMLElement | null>;

const SECTION = cn(CARD, 'flex flex-col gap-4 px-4 py-5 md:px-6');

/** Under the groups that are picked: those nobody is known to be in. They can be saved. */
function UnknownGroups({ picked }: { picked: string[] }) {
  const { known } = useLoaded(useKnownGroups());
  const unknown = known ? picked.filter((group) => !known.includes(group)) : [];
  return (
    // There before its text, or a screen reader may not tell it. Empty, it takes no room.
    <div role="status" className="empty:absolute">
      {unknown.length > 0 && (
        <p className="flex items-start gap-2 text-[0.8125rem] wrap-anywhere text-warning">
          <TriangleAlertIcon aria-hidden className="mt-0.5 size-4 shrink-0" />
          <span>
            <VisibleText text={t.knowsNobody(unknown)} />
          </span>
        </p>
      )}
    </div>
  );
}

/** All the names, however many: what was changed must not be among those left out. */
function NowOpenTo({ access }: { access: AccessInput }) {
  const people = useUsers().data ?? [];
  const names =
    access.kind === 'all'
      ? [t.everyone]
      : [
          ...access.groups,
          ...(access.users ?? []).map((id) => people.find((user) => user.id === id)?.name || id),
        ];
  return <VisibleText text={t.nowOpenTo(names)} />;
}

function AccessForm({ server, edit }: { server: ServerView; edit: AccessEdit }) {
  const { value, set, dirty, changed, saving, problem } = edit;
  const title = useId();
  const section = useRef<HTMLElement>(null);
  // Not at a return to the tab, which shows an earlier refusal again.
  const told = useRef(problem);
  useEffect(() => {
    if (told.current === problem) return;
    told.current = problem;
    if (problem?.fields) {
      section.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
    }
  }, [problem]);

  function submit(e: FormEvent) {
    e.preventDefault();
    edit.save();
  }

  return (
    <section
      ref={section}
      aria-labelledby={title}
      tabIndex={-1}
      // Not a control: it only holds the place of what goes from it.
      className={cn(SECTION, 'outline-none')}
    >
      <div>
        <h2 id={title} className={cn(PANEL_TITLE, 'wrap-anywhere')}>
          <VisibleText text={t.title(server.name)} />
        </h2>
        <p className="mt-1 text-muted-foreground">{t.hint}</p>
      </div>
      <form className="flex flex-col gap-4" noValidate onSubmit={submit}>
        <AccessFieldset
          legend={t.legend}
          legendHidden
          allLabel={t.all}
          groupsLabel={t.some}
          idPrefix="server-access"
          value={value}
          onChange={set}
          errors={problem?.fields}
          groupsNote={<UnknownGroups picked={value.groups} />}
        />
        <p className="text-[0.8125rem] text-muted-foreground">{t.admins}</p>
        {changed && !saving && (
          <ChangedMeanwhile onOverwrite={edit.saveOver} onDrop={edit.undo} heir={section}>
            <NowOpenTo access={changed.access} />
          </ChangedMeanwhile>
        )}
        {problem?.text !== undefined && (
          <ErrorAlert
            title={problem.title}
            message={<VisibleText text={problem.text} />}
            failures={problem.n}
          />
        )}
        <div className="flex flex-wrap gap-2.5">
          {/* It goes off under the press, and may have the focus. */}
          <Button
            type="submit"
            disabled={!dirty || saving || changed !== null}
            focusableWhenDisabled
          >
            {saving ? strings.common.saving : t.save}
          </Button>
          {dirty && !changed && (
            <HandOverButton
              heir={section}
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
        </div>
      </form>
    </section>
  );
}

function OwnAccess({ slug, count, heir }: { slug: string; count: number; heir: Heir }) {
  const title = useId();
  const part = useRef<HTMLElement>(null);
  return (
    <Part ref={part} heir={heir} aria-labelledby={title} className={SECTION}>
      <div>
        <h2 id={title} className={PANEL_TITLE}>
          {t.own(count)}
        </h2>
        <p className="mt-1 text-muted-foreground">{t.ownHint}</p>
      </div>
      <HandOverLink
        heir={heir}
        to={`${serverPath(slug)}?rule=own`}
        className={cn(buttonVariants({ variant: 'outline', size: 'sm' }), 'self-start')}
      >
        {t.showOwn(count)}
      </HandOverLink>
    </Part>
  );
}

/** Who can use a server, and the check of one person; `?user=<id>` is the person. */
export function AccessTab({
  server,
  edit,
  tools,
  heir,
}: {
  server: ServerView;
  edit: AccessEdit;
  /** The tools, when they are not out of date. */
  tools: AdminTool[] | undefined;
  heir: Heir;
}) {
  const { params, change } = useAddress();
  const own = tools?.filter(hasOwnAccess).length ?? 0;
  return (
    <div className="grid items-start gap-6 lg:grid-cols-[minmax(0,1fr)_19.5rem]">
      <div className="flex min-w-0 flex-col gap-4">
        <AccessForm server={server} edit={edit} />
        {own > 0 && <OwnAccess slug={server.slug} count={own} heir={heir} />}
      </div>
      <ServerPersonCheck
        server={server}
        user={params.get('user') || undefined}
        onUser={(id) =>
          change((p) => put(p, 'user', id ?? ''), { replace: true, preventScrollReset: true })
        }
        unsaved={edit.dirty}
      />
    </div>
  );
}
