import type { ReactNode } from 'react';
import { CopyField } from '@/components/CopyField.tsx';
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
export function AgentSetup({ agent, token }: { agent: AgentKind; token?: string }): ReactNode {
  const address = useGatewayAddress();
  if (agent === 'claude' || agent === 'codex') {
    return (
      <>
        <p>{token === undefined ? t.commandBrowser[agent] : t.commandToken[agent]}</p>
        {agent === 'codex' && token !== undefined && (
          <CopyField key="variable" label={t.variable} value={exportToken(token)} />
        )}
        {/* Of one agent only: what the button said about the other's command goes with it. */}
        <CopyField
          key={agent}
          label={strings.tokens.connectCommand}
          value={connectCommand(agent, address, token)}
        />
      </>
    );
  }
  const where = t.settingsOf[agent];
  return (
    <>
      <p>{token === undefined ? t.addressBrowser(where) : t.addressToken(where)}</p>
      <CopyField key="address" label={t.address} value={address} />
      {token !== undefined && (
        <CopyField key="header" label={t.header} value={authorizationHeader(token)} />
      )}
    </>
  );
}
