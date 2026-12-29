import { BotIcon, CopyIcon } from 'lucide-react';
import { useRef, useState } from 'react';
import { Button } from '@/components/ui/button';
import { AgentChoice } from '@/components/AgentChoice.tsx';
import { WholeWords } from '@/components/WholeWords.tsx';
import type { AgentKind } from '@/lib/agents.ts';
import { notify } from '@/lib/notify.ts';
import { useCopy } from '@/lib/useCopy.ts';
import { strings } from '@/strings.ts';

const t = strings.artifacts.list;

// The CLI refuses a subagent with the name of an agent that Codex or Cursor has itself:
// `codexBuiltins` and `cursorBuiltins` there.
const CODEX_OWN = new Set(['default', 'explorer', 'worker']);
const CURSOR_OWN = new Set(
  (
    'bash bestofnrunner browser browseruse bugbot ciinvestigator claudecodetutor computeruse ' +
    'computerusev2 coordinator cursorblamelearning cursorguide debug explore generalpurpose ' +
    'grindswarm mediareview pastconversationexplorer proofverifier securityreview shell ' +
    'videoreview vmsetuphelper watchvideo worker'
  ).split(' '),
);
/** Cursor compares names without hyphens and such an ending. */
const cursorName = (slug: string) =>
  slug.replaceAll('-', '').replace(/(.)(?:subagenttype|subagent|agent|mode|type)$/, '$1');

interface Subagent {
  slug: string;
  /** null: every tool. */
  tools: string[] | null;
}

/** Why the CLI refuses a subagent for an agent: `CodexRefusal` and `CursorRefusal` there. */
function refusal(agent: AgentKind, { slug, tools }: Subagent): string | undefined {
  if (agent === 'codex') {
    if (tools !== null) return t.codexTools;
    if (CODEX_OWN.has(slug)) return t.codexName(slug);
  }
  if (agent === 'cursor') {
    if (tools !== null) return t.cursorTools;
    if (CURSOR_OWN.has(cursorName(slug))) return t.cursorName(slug);
  }
  return undefined;
}

/** The end of the command, and where the file goes; an agent without an installer has neither. */
const INSTALLER: Record<AgentKind, { option: string; into: string } | null> = {
  claude: { option: '', into: t.installsInto('.claude/agents') },
  codex: { option: ' -a codex', into: t.installsIntoCodex },
  opencode: { option: ' -a opencode', into: t.installsInto('.opencode/agents') },
  cursor: { option: ' -a cursor', into: t.installsInto('.cursor/agents') },
  other: null,
};

/** What an agent takes, for a list where the tools of the subagents are not known. */
const TAKES: Partial<Record<AgentKind, string>> = { codex: t.codexTakes, cursor: t.cursorTakes };

const commandOf = (slug: string, option: string) =>
  `skills-registry subagent install ${slug}${option}`;

interface Instructions {
  command?: string | undefined;
  /** What to know, one sentence or more each. */
  hints: (string | undefined)[];
}

function forOne(agent: AgentKind, subagent: Subagent): Instructions {
  const installer = INSTALLER[agent];
  if (!installer) return { hints: [t.noInstallerForThis] };
  const refused = refusal(agent, subagent);
  if (refused !== undefined) return { hints: [refused] };
  // Which tools OpenCode knows is left to the CLI: `openCodePermission` there.
  const mayRefuse = agent === 'opencode' && subagent.tools !== null && subagent.tools.length > 0;
  return {
    command: commandOf(subagent.slug, installer.option),
    hints: [installer.into, mayRefuse ? t.opencodeTools : undefined],
  };
}

/** With the name of the first one that the agent can take. */
function forList(agent: AgentKind, slugs: string[]): Instructions {
  const installer = INSTALLER[agent];
  if (!installer) return { hints: [t.noInstaller] };
  const slug = slugs.find((s) => refusal(agent, { slug: s, tools: null }) === undefined);
  return {
    command: slug && commandOf(slug, installer.option),
    hints: [installer.into, TAKES[agent]],
  };
}

function Command({ label, command }: { label: string; command: string }) {
  const text = useRef<HTMLElement>(null);
  const { copy, failed } = useCopy(command, () => {
    if (text.current) window.getSelection()?.selectAllChildren(text.current);
  });

  async function onCopy() {
    if (await copy()) notify.success(strings.copy.copied);
  }

  return (
    <div className="flex items-center gap-2.5">
      <div className="min-w-0 flex-1">
        <p>
          {label}{' '}
          <code ref={text} className="font-mono text-[0.8125rem]">
            <WholeWords text={command} />
          </code>
        </p>
        <p role="status" className="text-[0.8125rem] empty:absolute">
          {failed && strings.copy.failed}
        </p>
      </div>
      <Button
        variant="ghost"
        size="icon"
        aria-label={t.copyCommand}
        title={t.copyCommand}
        onClick={() => void onCopy()}
      >
        <CopyIcon aria-hidden />
      </Button>
    </div>
  );
}

type Props = { slugs: string[] } | { subagent: Subagent };

/**
 * How to install a subagent, as agents do not get them through the gateway: `subagent`, or one of
 * `slugs` as an example.
 */
export function InstallCommand(props: Props) {
  const [agent, setAgent] = useState<AgentKind>('claude');
  const one = 'subagent' in props;
  const { command, hints } = one ? forOne(agent, props.subagent) : forList(agent, props.slugs);
  return (
    <div className="flex gap-2.5 rounded-xl bg-brand-muted px-4.5 py-3.5">
      {/* On a phone the choice of the agent takes its room. */}
      <BotIcon aria-hidden className="mt-2.75 size-4.5 shrink-0 text-brand-text max-md:hidden" />
      <div className="flex min-w-0 flex-1 flex-col gap-2">
        <AgentChoice agent={agent} onChange={setAgent} />
        {/* Of one command only: what the button said about another goes with it. */}
        {command && (
          <Command key={command} label={one ? t.installThis : t.install} command={command} />
        )}
        <p className="text-[0.8125rem] text-muted-foreground">
          <WholeWords text={hints.filter(Boolean).join(' ')} />
        </p>
      </div>
    </div>
  );
}
