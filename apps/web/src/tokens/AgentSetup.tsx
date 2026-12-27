import type { ComponentType, ReactNode } from 'react';
import { CopyField, type CopyFieldProps } from '@/components/CopyField.tsx';
import { WholeWords } from '@/components/WholeWords.tsx';
import { strings } from '@/strings.ts';
import {
  authorizationHeader,
  connectCommand,
  exportToken,
  useGatewayAddress,
  type AgentKind,
} from './connect.ts';

const t = strings.connectAgent;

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
}): ReactNode {
  const address = useGatewayAddress();
  const field = (key: string, label: string, value: string) => (
    <Field key={key} label={label} value={value} onCopied={() => onCopied?.(value)} />
  );
  if (agent === 'claude' || agent === 'codex') {
    return (
      <>
        <p>
          <WholeWords text={(token === undefined ? t.commandBrowser : t.commandToken)[agent]} />
        </p>
        {agent === 'codex' &&
          token !== undefined &&
          field('variable', t.variable, exportToken(token))}
        {/* Of one agent only: what the button said about the other's command goes with it. */}
        {field(agent, strings.tokens.connectCommand, connectCommand(agent, address, token))}
      </>
    );
  }
  const where = t.settingsOf[agent];
  return (
    <>
      <p>
        <WholeWords text={(token === undefined ? t.addressBrowser : t.addressToken)(where)} />
      </p>
      {field('address', t.address, address)}
      {token !== undefined && field('header', t.header, authorizationHeader(token))}
    </>
  );
}
