import type { ArtifactView } from '@mcp/contracts';
import { FileIcon, TriangleAlertIcon } from 'lucide-react';
import { useRef, useState, type ReactNode, type RefObject } from 'react';
import { Link, useNavigate } from 'react-router';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { HandOverLink } from '@/components/HandOverLink.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { buttonVariants } from '@/components/ui/button';
import { focusAfterDialog, useReturnFocus } from '@/lib/focus.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { artifactUrl } from './kinds.ts';
import type { Numbered, Published } from './published.ts';
import { RestoreDialog } from './RestoreDialog.tsx';
import { useFolderRights } from './rights.ts';

const t = strings.artifacts.page;

const TONES = {
  warning: { icon: TriangleAlertIcon, ground: 'bg-warning-muted', color: 'text-warning' },
  info: { icon: FileIcon, ground: 'bg-brand-muted', color: 'text-brand-text' },
};

/** Across the page, under its title: what to know about it, and what can be done about that. */
export function Bar({
  tone = 'warning',
  title,
  children,
  actions,
}: {
  tone?: keyof typeof TONES;
  title?: string;
  children: ReactNode;
  /** At the end; on a phone under the text. */
  actions?: ReactNode;
}) {
  const { icon: Icon, ground, color } = TONES[tone];
  return (
    <div className={cn('flex gap-2.5 rounded-xl px-4.5 py-3.5', ground)}>
      <Icon aria-hidden className={cn('mt-0.5 size-4.5 shrink-0', color)} />
      <div className="flex min-w-0 flex-1 flex-col gap-2.5 md:flex-row md:items-start md:justify-between">
        <div className="min-w-0 wrap-anywhere">
          {title && <p className="font-semibold">{title}</p>}
          <p>{children}</p>
        </div>
        {actions && <div className="flex shrink-0 flex-wrap items-center gap-2.5">{actions}</div>}
      </div>
    </div>
  );
}

/** That the folder or the artifact itself is archived, the folder first: it holds the other. */
export function ArchiveBar({ view }: { view: ArtifactView }) {
  const { folder, canPublish } = useFolderRights(view.folder.slug);
  if (folder?.status === 'archived') {
    return (
      <Bar>
        <VisibleText text={t.folderArchived[view.kind](folder.name)} />
        {canPublish && ` ${t.folderFrozen}`}
      </Bar>
    );
  }
  return view.status === 'archived' ? <Bar>{t.archived[view.kind]}</Bar> : null;
}

/** What is published while an old version is shown, as far as that is known. */
function useCurrentText({ kind, status, folder: at }: ArtifactView, current: number): string {
  const { folder, folderActive } = useFolderRights(at.slug);
  if (status === 'archived') return t.oldArchived[kind];
  if (folder?.status === 'archived') return t.oldFolderArchived[kind];
  return kind === 'skill' && folderActive ? t.agentsGet(current) : t.currentIs(current);
}

/** One press of "Restore it", until the next one. */
interface Asking {
  id: number;
  version: Numbered;
  open: boolean;
}

/** Over an old version: which one it is, and the ways from it to the current one. */
export function OldVersionBar({
  view,
  version,
  heir,
}: {
  view: Published;
  /** null when the current one is shown: then there is no bar, only the question that may be closing. */
  version: Numbered | null;
  /** Takes the focus of the buttons, which go with the bar. */
  heir: RefObject<HTMLElement | null>;
}) {
  const { kind, slug, status } = view;
  const { canPublish, folderActive } = useFolderRights(view.folder.slug);
  const navigate = useNavigate();
  const text = useCurrentText(view, view.version);
  const [asked, setAsked] = useState<Asking | null>(null);
  const open = asked?.open === true;
  // Only its own: an earlier one may still wait for its answer.
  const close = ({ id }: Asking) =>
    setAsked((last) => (last?.id === id ? { ...last, open: false } : last));
  const restored = useRef(false);
  const back = useReturnFocus(open, heir);
  // The browser's Back leads away under an open question, which is about the version it was asked on.
  if (asked?.open && asked.version.number !== version?.number) close(asked);
  return (
    <>
      {version && (
        <Bar
          tone="info"
          title={t.oldVersion(version.number)}
          actions={
            <>
              <Link
                to={`${artifactUrl(kind, slug, 'diff')}?from=${version.number}&to=${view.version}`}
                className={buttonVariants({ variant: 'ghost', size: 'sm' })}
              >
                {t.changedSince}
              </Link>
              {canPublish && folderActive && status === 'active' && (
                <HandOverButton
                  heir={heir}
                  variant="outline"
                  onClick={() => {
                    restored.current = false;
                    setAsked({ id: (asked?.id ?? 0) + 1, version, open: true });
                  }}
                >
                  {t.restoreIt}
                </HandOverButton>
              )}
              <HandOverLink
                heir={heir}
                to={artifactUrl(kind, slug)}
                className={buttonVariants({ variant: 'outline', size: 'sm' })}
              >
                {t.toCurrent}
              </HandOverLink>
            </>
          }
        >
          {text}
        </Bar>
      )}
      {/* Outside the bar, which goes with the way to the current version, before the question has closed. */}
      {asked && (
        <RestoreDialog
          key={asked.id}
          artifact={view}
          version={asked.version}
          open={open}
          onOpenChange={(next) => {
            if (!next) close(asked);
          }}
          // The button may still be there for a moment, but it goes.
          finalFocus={() => (restored.current ? focusAfterDialog(null, heir) : back())}
          onRestored={() => {
            restored.current = true;
            void navigate(artifactUrl(kind, slug));
          }}
        />
      )}
    </>
  );
}
