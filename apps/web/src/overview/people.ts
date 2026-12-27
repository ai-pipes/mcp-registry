import type { CallsSummary, UserSummary } from '@mcp/contracts';

const canCall = ({ disabled, accessSuspendedAt }: UserSummary) =>
  !disabled && accessSuspendedAt === null;

/** The people and the service accounts whose agents may call something now. */
export function activeUsers(users: UserSummary[]): { people: number; accounts: number } {
  const active = users.filter(canCall);
  const people = active.filter(({ kind }) => kind === 'person').length;
  return { people, accounts: active.length - people };
}

/** How many people have an agent that called something, of those who could. Both numbers leave out the same people. */
export function peopleUsing(
  users: UserSummary[],
  callers: CallsSummary['callers'],
): { using: number; of: number } {
  const people = new Set(
    users.filter((user) => user.kind === 'person' && canCall(user)).map(({ id }) => id),
  );
  return { using: callers.filter(({ userId }) => people.has(userId)).length, of: people.size };
}
