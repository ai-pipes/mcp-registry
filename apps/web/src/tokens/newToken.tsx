import { CreateTokenResponse } from '@mcp/contracts';
import { useMutation, useQueryClient, type QueryKey } from '@tanstack/react-query';
import { useEffect, useLayoutEffect, useRef, useState, type RefObject } from 'react';
import { isAnswerLost, isApiError } from '@/api/errors.ts';
import { ErrorAlert } from '@/components/ErrorAlert.tsx';
import { visibleText } from '@/lib/hiddenText.ts';
import { strings } from '@/strings.ts';

const t = strings.tokens;

/**
 * A request that answers with the value of a token. The value must not sit in the shared
 * MutationCache (it would outlive the dialog), so it goes to `onCreated` and the mutation itself
 * holds no data; `gcTime: 0` drops the finished mutation as soon as nothing observes it.
 *
 * `open` is that of the dialog. Its form is still on the page while it fades out, and sends nothing
 * then; a value that was asked for in another opening is dropped, or the next one would show it.
 */
export function useNewToken<Variables>(
  request: (variables: Variables) => Promise<CreateTokenResponse>,
  listKey: QueryKey,
  onCreated: (created: CreateTokenResponse) => void,
  open: boolean,
) {
  const client = useQueryClient();
  // `isPending` is known only after the next render: a double press would make two tokens.
  const running = useRef(false);
  const opening = useRef<object | null>(null);
  const askedIn = useRef<object | null>(null);
  useLayoutEffect(() => {
    opening.current = open ? {} : null;
    return () => {
      opening.current = null;
    };
  }, [open]);
  const mutation = useMutation({
    mutationFn: async (variables: Variables): Promise<void> => {
      const created = await request(variables);
      if (opening.current !== null && opening.current === askedIn.current) onCreated(created);
    },
    gcTime: 0,
    networkMode: 'always', // a token asked for offline must not be made later by itself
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
      if (running.current || opening.current === null) return;
      running.current = true;
      askedIn.current = opening.current;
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

/**
 * Brings the focus to the refused field, which tells the refusal. Answers what a live region has to
 * say instead: the focus was there already, or the person is elsewhere on the page by now.
 */
export function useRefusal(
  refused: string | undefined,
  input: RefObject<HTMLInputElement | null>,
): string {
  const [said, setSaid] = useState('');
  useEffect(() => {
    const field = input.current;
    const at = document.activeElement;
    const moves = refused !== undefined && at !== field && field?.form?.contains(at) === true;
    if (moves) field.focus();
    setSaid(moves ? '' : (refused ?? ''));
  }, [refused, input]);
  return said;
}

/** Why there is no value to show. After a lost answer there may be a token all the same. */
export function TokenFailure({
  error,
  title,
  maybeCreated = t.maybeCreated,
}: {
  error: unknown;
  title: string;
  /** Where to look for it. */
  maybeCreated?: string | undefined;
}) {
  return isAnswerLost(error) ? (
    <ErrorAlert title={t.unanswered} message={maybeCreated} />
  ) : (
    <ErrorAlert title={title} error={error} />
  );
}
