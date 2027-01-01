import { CreateTokenResponse } from '@mcp/contracts';
import { useMutation, useQueryClient, type QueryKey } from '@tanstack/react-query';
import { useRef } from 'react';
import { isAnswerLost, isApiError } from '@/api/errors.ts';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { visibleText } from '@/lib/hiddenText.ts';
import { strings } from '@/strings.ts';

const t = strings.tokens;

/**
 * A request that answers with the value of a token. The value must not sit in the shared
 * MutationCache (it would outlive the dialog), so it goes to `onCreated` and the mutation itself
 * holds no data; `gcTime: 0` drops the finished mutation as soon as nothing observes it.
 */
export function useNewToken<Variables>(
  request: (variables: Variables) => Promise<CreateTokenResponse>,
  listKey: QueryKey,
  onCreated: (created: CreateTokenResponse) => void,
) {
  const client = useQueryClient();
  // `isPending` is known only after the next render: a double press would make two tokens.
  const running = useRef(false);
  const mutation = useMutation({
    mutationFn: async (variables: Variables): Promise<void> => {
      onCreated(await request(variables));
    },
    gcTime: 0,
    // Not returned: the list refresh must not keep the mutation pending (and the dialog stuck).
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: listKey });
    },
    onError: (error) => {
      // The token may be there, and the person is sent to the list to see.
      if (isAnswerLost(error)) void client.invalidateQueries({ queryKey: listKey });
    },
    onSettled: () => {
      running.current = false;
    },
  });
  return {
    ...mutation,
    mutate: (variables: Variables) => {
      if (running.current) return;
      running.current = true;
      mutation.mutate(variables);
    },
  };
}

/** What the server says against the value of `field` (422), to be shown under it. */
export function refusalOf(error: unknown, field: string): string | undefined {
  const start = `${field}:`;
  if (!isApiError(error) || error.status !== 422 || !error.message.startsWith(start)) {
    return undefined;
  }
  const text = error.message.slice(start.length).trim();
  return visibleText(text.charAt(0).toUpperCase() + text.slice(1));
}

/** Why there is no value to show. After a lost answer there may be a token all the same. */
export function TokenFailure({ error, title }: { error: unknown; title: string }) {
  return isAnswerLost(error) ? (
    <ErrorAlert title={t.unanswered} message={t.maybeCreated} />
  ) : (
    <ErrorAlert title={title} error={error} />
  );
}
