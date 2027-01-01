import type { ServerView } from '@mcp/contracts';
import { StatusLabel, type StatusLabelProps } from '@/components/StatusLabel.tsx';
import { strings } from '@/strings.ts';
import { serverState, type ServerState } from './serverList.ts';

const TONES: Record<ServerState, StatusLabelProps['tone']> = {
  working: 'success',
  needsKey: 'destructive',
  failed: 'destructive',
  needsSignIn: 'warning',
  notUpdated: 'muted',
  off: 'muted',
};

export function ServerStateLabel({ server }: { server: ServerView }) {
  const state = serverState(server);
  return <StatusLabel tone={TONES[state]}>{strings.servers.list.states[state]}</StatusLabel>;
}
