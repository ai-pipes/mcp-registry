import { useId, type Ref } from 'react';
import { Label } from '@/components/ui/label';
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group';
import { strings } from '@/strings.ts';
import { AGENTS, type AgentKind } from './connect.ts';

const t = strings.connectAgent;

/** Which agent `AgentSetup` is for. */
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
    <fieldset ref={ref} className="flex flex-col gap-3">
      {/* The distance of a label to its field: the gap of the fieldset does not count for it. */}
      <legend id={id} className="mb-1.5 text-sm font-medium">
        {t.agent}
      </legend>
      <RadioGroup aria-labelledby={id} value={agent} onValueChange={onChange}>
        {AGENTS.map((kind) => (
          <Label key={kind} className="font-normal">
            <RadioGroupItem value={kind} />
            {t.agents[kind]}
          </Label>
        ))}
      </RadioGroup>
    </fieldset>
  );
}
