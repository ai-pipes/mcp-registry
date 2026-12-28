import { Radio } from '@base-ui/react/radio';
import { useId, type Ref } from 'react';
import { segment, segmentedList } from '@/app/segmented.ts';
import { Label } from '@/components/ui/label';
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group';
import { cn } from '@/lib/utils.ts';
import { strings } from '@/strings.ts';

const t = strings.connectAgent;

/** Which agent the instructions beside it are for. */
export function AgentChoice<Kind extends keyof typeof t.agents>({
  agents,
  agent,
  onChange,
  look = 'list',
  ref,
}: {
  agents: readonly Kind[];
  agent: Kind;
  onChange: (agent: Kind) => void;
  /** `segments`: side by side in a pill, without a title in sight. */
  look?: 'list' | 'segments';
  ref?: Ref<HTMLFieldSetElement>;
}) {
  const id = useId();
  if (look === 'segments') {
    return (
      <fieldset ref={ref} className="min-w-0">
        <legend id={id} className="sr-only">
          {t.agent}
        </legend>
        <RadioGroup
          aria-labelledby={id}
          value={agent}
          onValueChange={onChange}
          className={cn(segmentedList, 'max-w-full max-md:flex-wrap max-md:rounded-lg')}
        >
          {agents.map((kind) => (
            // The label itself is the control, as in the choice of the theme.
            <Radio.Root key={kind} value={kind} className={cn(segment, 'max-md:px-2.75')}>
              {t.agents[kind]}
            </Radio.Root>
          ))}
        </RadioGroup>
      </fieldset>
    );
  }
  return (
    <fieldset ref={ref} className="flex flex-col gap-3">
      {/* The distance of a label to its field: the gap of the fieldset does not count for it. */}
      <legend id={id} className="mb-1.5 text-sm font-medium">
        {t.agent}
      </legend>
      <RadioGroup aria-labelledby={id} value={agent} onValueChange={onChange}>
        {agents.map((kind) => (
          <Label key={kind} className="font-normal">
            <RadioGroupItem value={kind} />
            {t.agents[kind]}
          </Label>
        ))}
      </RadioGroup>
    </fieldset>
  );
}
