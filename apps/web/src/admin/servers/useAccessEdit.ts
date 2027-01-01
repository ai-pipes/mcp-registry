import type { ServerView } from '@mcp/contracts';
import { useMutation } from '@tanstack/react-query';
import { useState } from 'react';
import {
  accessErrorsOf,
  accessInputOf,
  accessValueOf,
  isNobody,
  type AccessErrors,
  type AccessValue,
} from '@/admin/access/accessModel.ts';
import { sameAccess } from '@/artifacts/accessText.ts';
import { isApiError } from '@/api/errors.ts';
import { describeError } from '@/components/ErrorAlert.tsx';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import { bodyOf } from './formModel.ts';
import { useSavePart } from './saveServer.ts';
import { useRefreshServers } from './serverActions.ts';
import { useServerPart, type PartOf } from './useServerPart.ts';

const t = strings.servers.page.access;

const ACCESS: PartOf<AccessValue> = {
  read: ({ access }) => accessValueOf(access),
  same: (a, b) => sameAccess(accessInputOf(a), accessInputOf(b)),
};

interface Problem {
  fields?: Omit<AccessErrors, 'form'>;
  title?: string;
  text?: string;
  /** Which one in a row: each puts the focus into its field. */
  n: number;
}

/** What is chosen in Access and not saved yet. The page holds it: it outlives a look at another tab. */
export function useAccessEdit(server: ServerView) {
  const { sending, contest, overwrite, undo, set, ...part } = useServerPart(server, ACCESS);
  const { value, dirty, base, changed } = part;
  const [problem, setProblem] = useState<Problem | null>(null);
  const tell = (found: Omit<Problem, 'n'>) =>
    setProblem((before) => ({ ...found, n: (before?.n ?? 0) + 1 }));
  const savePart = useSavePart(server.slug);
  const refresh = useRefreshServers();

  const { mutate, isPending: saving } = useMutation({
    mutationFn: ({ from, value: chosen }: { from: ServerView; value: AccessValue }) =>
      savePart(from, {
        ...ACCESS,
        value: chosen,
        body: (latest) => ({ ...bodyOf(latest), access: accessInputOf(chosen) }),
      }),
    onSuccess: ({ is, ...rest }) => {
      if (is === 'saved') notify.success(t.saved);
      if (is === 'contested') contest();
      if (is === 'unanswered') tell({ title: t.noAnswer, text: t.notStored });
      if (is === 'unread') {
        const conflict = 'error' in rest && isApiError(rest.error) && rest.error.status === 409;
        tell(
          conflict
            ? { title: t.notSaved, text: t.conflictUnread }
            : { title: t.noAnswer, text: t.notKnown },
        );
      }
    },
    onError: (error) => {
      sending(undefined);
      const { form, ...fields } = accessErrorsOf(error);
      if (form === undefined) return tell({ fields });
      // The words of the server say which of the settings it does not take.
      const own = isApiError(error) && error.code.startsWith('invalid_');
      tell({ title: t.notSaved, text: own ? error.message : describeError(error) });
    },
    onSettled: () => void refresh(),
  });

  function save(from: ServerView) {
    if (saving) return;
    if (isNobody(accessInputOf(value)))
      return tell({ fields: { groups: strings.form.accessEmpty } });
    setProblem(null);
    if (from !== base) overwrite();
    sending(value);
    mutate({ from, value });
  }

  return {
    ...part,
    saving,
    // What was refused is no longer what is here.
    problem: dirty && !changed ? problem : null,
    set: (next: AccessValue) => {
      setProblem(null);
      set(next);
    },
    undo: () => {
      setProblem(null);
      undo();
    },
    save: () => {
      if (dirty && !changed) save(base);
    },
    saveOver: () => {
      if (changed) save(changed);
    },
  };
}

export type AccessEdit = ReturnType<typeof useAccessEdit>;
