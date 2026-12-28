import type { ArtifactSummary, SkillSetChoices, SkillSetEntry } from '@mcp/contracts';
import { FolderIcon, LockIcon, PlusIcon, type LucideIcon } from 'lucide-react';
import type { ReactNode, RefObject } from 'react';
import { Link } from 'react-router';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { PANEL_ROW } from '@/components/Panel.tsx';
import { StatusLabel } from '@/components/StatusLabel.tsx';
import { Badge } from '@/components/ui/badge';
import { VisibleText } from '@/components/VisibleText.tsx';
import { formatDateTime, formatShortDate } from '@/lib/format.ts';
import { visibleText } from '@/lib/hiddenText.ts';
import { cn } from '@/lib/utils.ts';
import { reasonsOf, removable } from '@/skillset/reasons.ts';
import { useMySkill } from '@/skillset/useMySkill.ts';
import { strings } from '@/strings.ts';
import { artifactUrl } from './kinds.ts';

const t = strings.artifacts.list;

/** What the person's agents get by themselves, as far as the page has it. */
export interface MySet {
  set: SkillSetEntry[];
  choices: SkillSetChoices;
  /** Of the latest answers: only then it says what they do not get. */
  known: boolean;
}

/** Why there is no button here. */
function Held({ icon: Icon, children }: { icon: LucideIcon; children: ReactNode }) {
  return (
    <span className="inline-flex min-w-0 items-center gap-1.5 text-[0.8125rem] font-[550] text-muted-foreground md:max-w-72">
      <Icon aria-hidden className="size-[15px] shrink-0" />
      <span className="min-w-0 wrap-anywhere">{children}</span>
    </span>
  );
}

/** Whether the person's agents get the skill, and the way to change it. */
function InMySet({
  slug,
  name,
  mine: { set, choices, known },
  heir,
}: {
  slug: string;
  name: string;
  mine: MySet;
  heir: RefObject<HTMLElement | null>;
}) {
  const { add, remove, busy } = useMySkill();
  const entry = set.find((e) => e.slug === slug);
  if (!entry && !known) return null;
  const reasons = entry && reasonsOf(entry, choices);
  if (entry && reasons && !removable(reasons)) {
    return reasons.includes('required') ? (
      <Held icon={LockIcon}>{t.mine.required}</Held>
    ) : (
      <Held icon={FolderIcon}>
        <VisibleText text={t.mine.from(entry.folder.name)} />
      </Held>
    );
  }
  const shown = visibleText(name);
  return (
    <div className="flex flex-wrap items-center gap-x-3.5 gap-y-1">
      {entry && <StatusLabel tone="success">{t.mine.get}</StatusLabel>}
      {/* One button for both, so that it keeps the focus when it changes. */}
      <HandOverButton
        heir={heir}
        variant={entry ? 'ghost' : 'outline'}
        aria-label={entry ? t.mine.removeAria(shown) : t.mine.addAria(shown)}
        disabled={busy}
        focusableWhenDisabled
        onClick={() => void (entry ? remove : add)(slug)}
      >
        {!entry && <PlusIcon aria-hidden />}
        {entry ? t.mine.remove : t.mine.add}
      </HandOverButton>
    </div>
  );
}

/** One skill or subagent of a list. `mine` is only for skills: agents get no subagents. */
export function ArtifactRow({
  item: { kind, slug, name, description, status, folder, version, hasPending, updatedAt },
  mine,
  heir,
}: {
  item: ArtifactSummary;
  mine: MySet | undefined;
  /** Takes the focus of a button that goes. */
  heir: RefObject<HTMLElement | null>;
}) {
  const active = status === 'active';
  // The server has no name for what has neither a published version nor one that waits.
  const title = name || slug;
  return (
    <li className={cn(PANEL_ROW, 'not-first:border-t max-md:flex-wrap')}>
      <div className="min-w-0 flex-1 wrap-anywhere max-md:basis-full">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <Link
            to={artifactUrl(kind, slug)}
            className="font-semibold underline-offset-4 hover:underline"
          >
            <VisibleText text={title} />
          </Link>
          {!active && <Badge variant="secondary">{strings.artifacts.archivedBadge}</Badge>}
          {version === null &&
            (active && hasPending ? (
              <Badge variant="warning">{t.waits}</Badge>
            ) : (
              <Badge variant="outline">{t.notPublished}</Badge>
            ))}
        </div>
        <p className="text-muted-foreground">
          <VisibleText text={description} />
        </p>
        <div className="mt-1 flex flex-wrap gap-x-2.5 text-[0.8125rem] text-muted-foreground">
          <span>
            <VisibleText text={folder.name} />
          </span>
          {version !== null && <span>{t.version(version)}</span>}
          <span>
            {t.updated}{' '}
            <time dateTime={updatedAt} title={formatDateTime(updatedAt)}>
              {formatShortDate(updatedAt)}
            </time>
          </span>
        </div>
      </div>
      {mine && active && version !== null && (
        <InMySet slug={slug} name={title} mine={mine} heir={heir} />
      )}
    </li>
  );
}
