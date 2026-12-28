import { BotIcon, CopyIcon } from 'lucide-react';
import { useRef, useState } from 'react';
import { Button } from '@/components/ui/button';
import { AgentChoice } from '@/components/AgentChoice.tsx';
import { WholeWords } from '@/components/WholeWords.tsx';
import type { AgentKind } from '@/lib/agents.ts';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';

const t = strings.artifacts.list;

/** Codex's own agents: the CLI refuses a subagent with such a name (`codexBuiltins` there). */
const CODEX_OWN = new Set(['default', 'explorer', 'worker']);

const installs = (slugs: string[], option = '') =>
  slugs[0] && `skills-registry subagent install ${slugs[0]}${option}`;

/** The command with the name of one of `slugs`, if there is one for the agent, and what to know. */
const HOW: Record<AgentKind, { command: (slugs: string[]) => string | undefined; hint: string }> = {
  claude: { command: (slugs) => installs(slugs), hint: t.installsInto('.claude/agents') },
  codex: {
    command: (slugs) =>
      installs(
        slugs.filter((slug) => !CODEX_OWN.has(slug)),
        ' -a codex',
      ),
    hint: t.installsIntoCodex,
  },
  opencode: {
    command: (slugs) => installs(slugs, ' -a opencode'),
    hint: t.installsInto('.opencode/agents'),
  },
  // It reads the folder of Claude Code.
  cursor: { command: (slugs) => installs(slugs), hint: t.installsForCursor },
  other: { command: () => undefined, hint: t.noInstaller },
};

function Command({ command }: { command: string }) {
  const text = useRef<HTMLElement>(null);
  const [failed, setFailed] = useState(false);

  async function copy() {
    try {
      // `clipboard` is undefined outside secure contexts, which the try turns into a failure.
      await navigator.clipboard.writeText(command);
      setFailed(false);
      notify.success(strings.copy.copied);
    } catch {
      if (text.current) window.getSelection()?.selectAllChildren(text.current);
      setFailed(true);
    }
  }

  return (
    <div className="flex items-center gap-2.5">
      <div className="min-w-0 flex-1">
        <p>
          {t.install}{' '}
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
        onClick={() => void copy()}
      >
        <CopyIcon aria-hidden />
      </Button>
    </div>
  );
}

/**
 * How to install a subagent, with the name of one of `slugs`: agents do not
 * get them through the gateway.
 */
export function InstallCommand({ slugs }: { slugs: string[] }) {
  const [agent, setAgent] = useState<AgentKind>('claude');
  const { command: commandFor, hint } = HOW[agent];
  const command = commandFor(slugs);
  return (
    <div className="flex gap-2.5 rounded-xl bg-brand-muted px-4.5 py-3.5">
      {/* On a phone the choice of the agent takes its room. */}
      <BotIcon aria-hidden className="mt-2.75 size-4.5 shrink-0 text-brand-text max-md:hidden" />
      <div className="flex min-w-0 flex-1 flex-col gap-2">
        <AgentChoice agent={agent} onChange={setAgent} />
        {/* Of one agent and command only: what the button said about another goes with it. */}
        {command && <Command key={`${agent} ${command}`} command={command} />}
        <p className="text-[0.8125rem] text-muted-foreground">
          <WholeWords text={hint} />
        </p>
      </div>
    </div>
  );
}
