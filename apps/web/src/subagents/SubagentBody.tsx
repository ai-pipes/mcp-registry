import { Fragment, type ComponentProps } from 'react';
import { Link } from 'react-router';
import { InstallCommand } from '@/artifacts/InstallCommand.tsx';
import { artifactUrl } from '@/artifacts/kinds.ts';
import { Facts } from '@/components/Facts.tsx';
import { CARD } from '@/components/Panel.tsx';
import { VisibleText } from '@/components/VisibleText.tsx';
import { cn } from '@/lib/utils.ts';
import { SkillFiles } from '@/skills/SkillFiles.tsx';
import { strings } from '@/strings.ts';
import { subagentFields } from './fields.ts';

const t = strings.subagent;

/** A version of a subagent: how to install it, what it runs with, and its text. */
export function SubagentBody({
  fields,
  installable,
  ...files
}: ComponentProps<typeof SkillFiles> & {
  fields: Record<string, unknown>;
  /** The installer takes this version. */
  installable: boolean;
}) {
  const { tools, model, skills } = subagentFields(fields);
  return (
    <>
      {installable && <InstallCommand subagent={{ slug: files.slug, tools }} />}
      <section aria-label={t.settings} className={cn(CARD, 'px-4 py-5 text-sm md:px-6')}>
        <Facts
          facts={[
            [t.model, t.models[model]],
            [
              t.tools,
              tools === null
                ? t.allTools
                : tools.length === 0
                  ? t.noTools
                  : tools.map((tool, i) => (
                      <Fragment key={tool}>
                        {i > 0 && ', '}
                        <code className="font-mono text-[0.8125rem]">
                          <VisibleText text={tool} />
                        </code>
                      </Fragment>
                    )),
            ],
            [
              t.skills,
              skills.length === 0
                ? t.noSkills
                : skills.map((skill, i) => (
                    <Fragment key={skill}>
                      {i > 0 && ', '}
                      <Link
                        to={artifactUrl('skill', skill)}
                        className="font-medium text-brand-text underline-offset-4 hover:underline"
                      >
                        <VisibleText text={skill} />
                      </Link>
                    </Fragment>
                  )),
            ],
          ]}
        />
      </section>
      <SkillFiles {...files} />
    </>
  );
}
