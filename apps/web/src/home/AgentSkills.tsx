import type { SkillSetEntry } from '@mcp/contracts';
import { useRef } from 'react';
import { Link } from 'react-router';
import { useSkillSet } from '@/api/artifacts.ts';
import { artifactUrl } from '@/artifacts/kinds.ts';
import { Badge } from '@/components/ui/badge';
import { buttonVariants } from '@/components/ui/button';
import { VisibleText } from '@/components/VisibleText.tsx';
import { useLoaded } from '@/lib/useLoaded.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';
import { Panel, PANEL_ROW, PanelEmpty, PanelLoading } from './Panel.tsx';
import { PartAlert } from './PartAlert.tsx';

const t = strings.home.skills;

const SHOWN = 5;

function Skill({ skill: { slug, name, description, required } }: { skill: SkillSetEntry }) {
  return (
    <li className="border-t">
      <Link to={artifactUrl('skill', slug)} className={cn(PANEL_ROW, 'hover:bg-muted')}>
        <div className="min-w-0 flex-1 wrap-anywhere">
          <p className="font-medium">{name}</p>
          <p className="line-clamp-2 text-[0.8125rem] text-muted-foreground">
            <VisibleText text={description} />
          </p>
        </div>
        {required && <Badge variant="secondary">{t.required}</Badge>}
      </Link>
    </li>
  );
}

/** The first of the skills that the person's agents get. */
export function AgentSkills() {
  const panel = useRef<HTMLElement>(null);
  const set = useLoaded(useSkillSet());
  const count = set.data?.length ?? 0;
  return (
    <Panel
      ref={panel}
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
        className="mx-4 mb-5 w-auto md:mx-6"
      />
      {set.loading && <PanelLoading />}
      {set.data && count === 0 && <PanelEmpty title={t.empty} hint={t.emptyHint} />}
      {set.data && count > 0 && (
        <ul>
          {set.data.slice(0, SHOWN).map((skill) => (
            <Skill key={skill.slug} skill={skill} />
          ))}
        </ul>
      )}
    </Panel>
  );
}
