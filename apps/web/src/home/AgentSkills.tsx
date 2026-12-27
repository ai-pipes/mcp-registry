import type { SkillSetEntry } from '@mcp/contracts';
import { useRef, type RefObject } from 'react';
import { Link } from 'react-router';
import { useSkillSet } from '@/api/artifacts.ts';
import { artifactUrl } from '@/artifacts/kinds.ts';
import { HandOverLink } from '@/components/HandOverLink.tsx';
import { Panel, PANEL_ALERT, PANEL_ROW, PanelEmpty, PanelLoading } from '@/components/Panel.tsx';
import { PartAlert } from '@/components/PartAlert.tsx';
import { Badge } from '@/components/ui/badge';
import { buttonVariants } from '@/components/ui/button';
import { VisibleText } from '@/components/VisibleText.tsx';
import { useLoaded } from '@/lib/useLoaded.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';

const t = strings.home.skills;

const SHOWN = 5;

function Skill({
  skill: { slug, name, description, required },
  heir,
}: {
  skill: SkillSetEntry;
  heir: RefObject<HTMLElement | null>;
}) {
  return (
    <li className="border-t">
      <HandOverLink
        heir={heir}
        to={artifactUrl('skill', slug)}
        className={cn(PANEL_ROW, 'hover:bg-muted')}
      >
        <div className="min-w-0 flex-1 wrap-anywhere">
          <p className="font-semibold">
            <VisibleText text={name} />
          </p>
          <p className="line-clamp-2 text-[0.8125rem] text-muted-foreground">
            <VisibleText text={description} />
          </p>
        </div>
        {required && <Badge variant="outline">{t.required}</Badge>}
      </HandOverLink>
    </li>
  );
}

/** The first of the skills that the person's agents get. */
export function AgentSkills({
  page,
}: {
  /** Takes the focus when this part goes. */
  page: RefObject<HTMLElement | null>;
}) {
  const panel = useRef<HTMLElement>(null);
  const set = useLoaded(useSkillSet());
  const count = set.known?.length ?? 0;
  return (
    <Panel
      ref={panel}
      heir={page}
      title={t.title}
      action={
        <Link to="/my-skills" className={buttonVariants({ variant: 'outline', size: 'sm' })}>
          {count > SHOWN ? t.all(count) : t.mine}
        </Link>
      }
    >
      <PartAlert
        part={set}
        failed={t.failed}
        stale={t.stale}
        heir={panel}
        className={PANEL_ALERT}
      />
      {set.loading && <PanelLoading />}
      {set.known?.length === 0 && <PanelEmpty title={t.empty} hint={t.emptyHint} />}
      {set.data && set.data.length > 0 && (
        <ul role="list">
          {set.data.slice(0, SHOWN).map((skill) => (
            <Skill key={skill.slug} skill={skill} heir={panel} />
          ))}
        </ul>
      )}
    </Panel>
  );
}
