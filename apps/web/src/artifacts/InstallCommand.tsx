import { BotIcon, CopyIcon } from 'lucide-react';
import { useRef, useState } from 'react';
import { Button } from '@/components/ui/button';
import { WholeWords } from '@/components/WholeWords.tsx';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { AgentChoice } from '@/tokens/AgentChoice.tsx';

const t = strings.artifacts.list;

/** The agents the client CLI installs subagents for (`subagent.Targets` there). */
const AGENTS = ['claude', 'codex', 'opencode'] as const;
type Agent = (typeof AGENTS)[number];

const OPTION: Record<Agent, string> = { claude: '', codex: ' -a codex', opencode: ' -a opencode' };
const HINT: Record<Agent, string> = {
  claude: t.installsInto('.claude/agents'),
  codex: t.installsIntoCodex,
  opencode: t.installsInto('.opencode/agents'),
};

/** Codex's own agents: the CLI refuses a subagent with such a name (`codexBuiltins` there). */
const CODEX_OWN = new Set(['default', 'explorer', 'worker']);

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
 * How to install a subagent, with the name of the first of `slugs` that the agent takes: agents do not
 * get them through the gateway.
 */
export function InstallCommand({ slugs }: { slugs: string[] }) {
  const [agent, setAgent] = useState<Agent>('claude');
  const slug = slugs.find((name) => agent !== 'codex' || !CODEX_OWN.has(name));
  const command = `skills-registry subagent install ${slug}${OPTION[agent]}`;
  return (
    <div className="flex gap-2.5 rounded-xl bg-brand-muted px-4.5 py-3.5">
      {/* On a phone the choice of the agent takes its room, to stay in one line. */}
      <BotIcon aria-hidden className="mt-2.75 size-4.5 shrink-0 text-brand-text max-md:hidden" />
      <div className="flex min-w-0 flex-1 flex-col gap-2">
        <AgentChoice look="segments" agents={AGENTS} agent={agent} onChange={setAgent} />
        {/* Of one command only: what the button said about another goes with it. */}
        {slug !== undefined && <Command key={command} command={command} />}
        <p className="text-[0.8125rem] text-muted-foreground">
          <WholeWords text={HINT[agent]} />
        </p>
      </div>
    </div>
  );
}
