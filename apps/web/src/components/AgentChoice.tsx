import { Radio } from '@base-ui/react/radio';
import { useId, type Ref } from 'react';
import { segment, segmentedList } from '@/app/segmented.ts';
import { RadioGroup } from '@/components/ui/radio-group';
import { AGENTS, type AgentKind } from '@/lib/agents.ts';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';

const t = strings.agentChoice;

/** Which agent the instructions beside it are for: every agent, everywhere in the same look. */
export function AgentChoice({
  agent,
  onChange,
  ref,
}: {
  agent: AgentKind;
  onChange: (agent: AgentKind) => void;
  ref?: Ref<HTMLFieldSetElement>;
}) {
  const id = useId();
  return (
    // The width comes from outside: a container has none of its own, and a parent may not stretch it.
    <fieldset ref={ref} className="@container w-full min-w-0">
      <legend id={id} className="sr-only">
        {t.label}
      </legend>
      <RadioGroup
        aria-labelledby={id}
        value={agent}
        onValueChange={onChange}
        // Closer together in a dialog, and on a phone in two lines.
        className={cn(segmentedList, 'max-w-full flex-wrap @max-[460px]:rounded-lg')}
      >
        {AGENTS.map((kind) => (
          // The label itself is the control, as in the choice of the theme.
          <Radio.Root key={kind} value={kind} className={cn(segment, '@max-[540px]:px-2')}>
            {t.agents[kind]}
          </Radio.Root>
        ))}
      </RadioGroup>
    </fieldset>
  );
}
