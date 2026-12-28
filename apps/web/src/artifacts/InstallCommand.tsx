import { BotIcon, CopyIcon } from 'lucide-react';
import { useRef, useState } from 'react';
import { Button } from '@/components/ui/button';
import { WholeWords } from '@/components/WholeWords.tsx';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';

const t = strings.artifacts.list;

/** How to install a subagent, with the name of one: agents do not get them through the gateway. */
export function InstallCommand({ slug }: { slug: string }) {
  const command = `skills-registry subagent install ${slug}`;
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
    <div className="flex items-center gap-2.5 rounded-xl bg-brand-muted px-4.5 py-3.5">
      <BotIcon aria-hidden className="size-4.5 shrink-0 text-brand-text" />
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
