import type { ComponentType } from 'react';
import { CopyField, type CopyFieldProps } from '@/components/CopyField.tsx';
import { WholeWords } from '@/components/WholeWords.tsx';
import type { AgentKind } from '@/lib/agents.ts';
import { SETUP, useGatewayAddress } from './connect.ts';

/** What to give the agent: with `token`, or without it for a sign-in through the browser. */
export function AgentSetup({
  agent,
  token,
  field: Field = CopyField,
  onCopied,
}: {
  agent: AgentKind;
  token?: string;
  /** Shows each value with its copy button. */
  field?: ComponentType<CopyFieldProps>;
  onCopied?: (value: string) => void;
}) {
  const address = useGatewayAddress();
  const ways = SETUP[agent];
  const { text, fields } = token === undefined ? ways.browser(address) : ways.token(address, token);
  return (
    <>
      <p>
        <WholeWords text={text} />
      </p>
      {fields.map(({ label, value }) => (
        // Of one agent only: what the button said about the other's value goes with it.
        <Field
          key={`${agent} ${label}`}
          label={label}
          value={value}
          onCopied={() => onCopied?.(value)}
        />
      ))}
    </>
  );
}
