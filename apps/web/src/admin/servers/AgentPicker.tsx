import { useRegistryAgents } from '@/api/queries.ts';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { Field } from '@/components/Field.tsx';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { VisibleText } from '@/components/VisibleText.tsx';
import { strings } from '@/strings.ts';

const t = strings.form;

interface Props {
  agentId: string;
  /** The agent of a server cannot change: it is shown, not picked. */
  fixed: boolean;
  error: string | undefined;
  onChange: (agentId: string) => void;
}

function Picker({ agentId, error, onChange }: Omit<Props, 'fixed'>) {
  const agents = useRegistryAgents();
  const list = agents.data?.agents ?? [];
  const items = list.map((a) => ({ value: a.id, label: a.label }));
  return (
    <>
      {agents.isError && <ErrorAlert error={agents.error} />}
      <Field label={t.agent} hint={t.agentHint} error={error}>
        {({ id, invalid, describedBy }) => (
          <Select
            value={agentId === '' ? null : agentId}
            onValueChange={(v) => onChange(String(v))}
            items={items}
          >
            <SelectTrigger
              id={id}
              className="w-full"
              aria-invalid={invalid}
              aria-describedby={describedBy}
            >
              <SelectValue placeholder={t.agentPlaceholder} />
            </SelectTrigger>
            <SelectContent>
              {list.map((a) => (
                <SelectItem key={a.id} value={a.id} disabled={!a.acceptsDelegated}>
                  <VisibleText text={a.acceptsDelegated ? a.label : t.agentNotDelegated(a.label)} />
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        )}
      </Field>
    </>
  );
}

/** The agent of an `a2a` server. */
export function AgentPicker({ fixed, ...props }: Props) {
  if (!fixed) return <Picker {...props} />;
  return (
    <p className="flex gap-2 text-sm">
      <span className="text-muted-foreground">{t.agent}</span>
      <span className="font-mono break-all">{props.agentId}</span>
    </p>
  );
}
