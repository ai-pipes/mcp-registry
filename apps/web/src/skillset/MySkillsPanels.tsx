import type { SkillSetChoices, SkillSetEntry } from '@mcp/contracts';
import { FolderIcon } from 'lucide-react';
import { useRef, type ReactNode, type RefObject } from 'react';
import { Link } from 'react-router';
import { useFolders } from '@/api/artifacts.ts';
import { artifactUrl } from '@/artifacts/kinds.ts';
import { HandOverButton } from '@/components/HandOverButton.tsx';
import { Panel, PanelLoading } from '@/components/Panel.tsx';
import { buttonVariants } from '@/components/ui/button';
import { VisibleText } from '@/components/VisibleText.tsx';
import { folderUrl } from '@/folders/folderList.ts';
import { useLoaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';
import { FollowButton } from './FollowButton.tsx';
import { removedByMe } from './reasons.ts';
import { useMySkill } from './useMySkill.ts';

const t = strings.skillSet.page;

type Heir = RefObject<HTMLElement | null>;

function PanelBody({ children }: { children: ReactNode }) {
  return <div className="flex flex-col gap-3 px-4 pb-5 md:px-6">{children}</div>;
}

const LINK = 'min-w-0 font-semibold underline-offset-4 wrap-anywhere hover:underline';
const HINT = 'text-[0.8125rem] text-muted-foreground';

/** The folders whose every skill the person's agents get. */
export function FollowedFolders({
  followed,
  set,
  known,
  heir,
}: {
  followed: string[];
  set: SkillSetEntry[] | undefined;
  /** `followed` is of the latest answer: only then nothing in it means that nothing is followed. */
  known: boolean;
  heir: Heir;
}) {
  const panel = useRef<HTMLElement>(null);
  const folders = useLoaded(useFolders('all'));
  const find = (slug: string) => {
    const folder = folders.data?.find((f) => f.slug === slug);
    if (folder) return folder;
    // The folders did not come. The set names those that have skills in it, and they are active; of
    // the others only the slug is known.
    const name = set?.find((entry) => entry.folder.slug === slug)?.folder.name;
    return name === undefined ? { slug, name: slug } : { slug, name, status: 'active' as const };
  };
  return (
    <Panel ref={panel} heir={heir} title={t.folders}>
      {folders.loading && !folders.retrying && followed.length > 0 ? (
        <PanelLoading />
      ) : (
        <PanelBody>
          {followed.length > 0 && (
            <ul role="list" className="flex flex-col gap-2">
              {followed.map(find).map((folder) => (
                <li key={folder.slug} className="flex min-h-8.5 items-center gap-2.5">
                  <FolderIcon aria-hidden className="size-4.5 shrink-0 text-muted-foreground" />
                  <div className="min-w-0 flex-1">
                    <Link to={folderUrl(folder)} className={LINK}>
                      <VisibleText text={folder.name} />
                    </Link>
                    {'status' in folder && folder.status === 'archived' && (
                      <p className={HINT}>{t.folderArchived}</p>
                    )}
                  </div>
                  <FollowButton slug={folder.slug} name={folder.name} following heir={panel} />
                </li>
              ))}
            </ul>
          )}
          {followed.length === 0 && known && (
            <p className="text-muted-foreground">{t.foldersNone}</p>
          )}
          <p className={HINT}>{t.foldersHint}</p>
          {followed.length === 0 && (
            <Link
              to="/folders"
              className={buttonVariants({
                variant: 'outline',
                size: 'sm',
                className: 'self-start',
              })}
            >
              {t.browseFolders}
            </Link>
          )}
        </PanelBody>
      )}
    </Panel>
  );
}

/** What the person took out of the set, and the way back. */
export function RemovedSkills({
  set,
  choices,
  known,
  heir,
}: {
  set: SkillSetEntry[];
  choices: SkillSetChoices;
  /** Both are of the latest answers: only then it says what the agents do not get. */
  known: boolean;
  heir: Heir;
}) {
  const panel = useRef<HTMLElement>(null);
  const { add, busy } = useMySkill();
  const removed = removedByMe(set, choices);
  if (removed.length === 0 && !known) return null;
  return (
    <Panel ref={panel} heir={heir} title={t.removed}>
      <PanelBody>
        {removed.length === 0 ? (
          <p className="text-muted-foreground">{t.removedNone}</p>
        ) : (
          <>
            <ul role="list" className="flex flex-col gap-2">
              {removed.map((slug) => (
                <li key={slug} className="flex min-h-8.5 items-center gap-2.5">
                  <div className="min-w-0 flex-1">
                    <Link to={artifactUrl('skill', slug)} className={LINK}>
                      <VisibleText text={slug} />
                    </Link>
                  </div>
                  {known && (
                    <HandOverButton
                      heir={panel}
                      variant="ghost"
                      aria-label={t.addAgainAria(slug)}
                      disabled={busy}
                      focusableWhenDisabled
                      onClick={() => void add(slug)}
                    >
                      {t.addAgain}
                    </HandOverButton>
                  )}
                </li>
              ))}
            </ul>
            <p className={HINT}>{t.removedHint}</p>
          </>
        )}
      </PanelBody>
    </Panel>
  );
}
