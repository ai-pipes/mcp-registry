import type { QueryClient } from '@tanstack/react-query';

/** JSON leaves out what an error says. */
const withErrors = (_key: string, held: unknown) =>
  held instanceof Error ? Object.assign({ text: String(held), cause: held.cause }, held) : held;

/** Everything both caches hold, to look for a secret in. */
export const cached = (client: QueryClient) =>
  JSON.stringify(
    [
      client
        .getQueryCache()
        .getAll()
        .map((q) => [q.queryKey, q.state]),
      client
        .getMutationCache()
        .getAll()
        .map((m) => m.state),
    ],
    withErrors,
  );
