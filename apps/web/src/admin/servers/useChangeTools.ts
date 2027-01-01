import type { AccessInput } from '@mcp/contracts';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useRef } from 'react';
import { api } from '@/api/client.ts';
import { isAnswerLost } from '@/api/errors.ts';
import { queryKeys } from '@/api/queries.ts';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { BATCH_LIMIT } from './toolRules.ts';

const t = strings.tools;

export type ToolChange = { names: string[] } & (
  | { route: 'hidden'; body: { hidden: boolean } }
  | { route: 'access'; body: { access: AccessInput | null } }
);

/** A later request of a change failed: the tools of the ones before it are changed. */
export class PartlyChanged extends Error {
  override readonly name = 'PartlyChanged';
  /** The tools that are left. */
  readonly rest: string[];
  readonly total: number;
  /** No answer came: some of the rest may be changed as well. */
  readonly unsure: boolean;

  constructor(rest: string[], total: number, cause: unknown) {
    super('only some of the tools were changed', { cause });
    this.rest = rest;
    this.total = total;
    this.unsure = isAnswerLost(cause);
  }
}

/** One change of several tools: a request for every 500 of them, one after another. */
export function useChangeTools(slug: string) {
  const client = useQueryClient();
  // The failure whose rest is selected already: the person may have cleared it since.
  const told = useRef<Error | null>(null);
  const mutation = useMutation({
    mutationFn: ({ names, route, body }: ToolChange) => {
      const url = `/api/servers/${encodeURIComponent(slug)}/tools/${route}`;
      const sendFrom = async (start: number): Promise<void> => {
        const end = start + BATCH_LIMIT;
        try {
          await api.put(url, { tools: names.slice(start, end), ...body });
        } catch (error) {
          throw start === 0 ? error : new PartlyChanged(names.slice(start), names.length, error);
        }
        if (end < names.length) await sendFrom(end);
      };
      return sendFrom(0);
    },
    onSuccess: (_, { route }) => notify.success(route === 'hidden' ? t.hiddenSaved : t.accessSaved),
    // The servers too: they have the number of the tools that agents see.
    onSettled: () => client.invalidateQueries({ queryKey: queryKeys.servers }),
  });
  return { ...mutation, told };
}
