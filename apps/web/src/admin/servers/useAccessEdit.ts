import type { ServerView } from '@mcp/contracts';
import { useMutation } from '@tanstack/react-query';
import { useRef, useState } from 'react';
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
  /** Which one it is: each is announced anew. */
  n: number;
}

/** What is chosen in Access and not saved yet. The page holds it: it outlives a look at another tab. */
export function useAccessEdit(server: ServerView) {
  const { sending, contest, overwrite, undo, set, ...part } = useServerPart(server, ACCESS);
  const { value, dirty, base, changed } = part;
  const [problem, setProblem] = useState<Problem | null>(null);
  const problems = useRef(0);
  const tell = (found: Omit<Problem, 'n'>) => {
    problems.current += 1;
    setProblem({ ...found, n: problems.current });
  };
  const savePart = useSavePart(server.slug);
  const refresh = useRefreshServers();

  const { mutate, isPending: saving } = useMutation({
    mutationFn: ({ from, value: chosen }: { from: ServerView; value: AccessValue }) =>
      savePart(from, {
        ...ACCESS,
        value: chosen,
        body: (latest) => ({ ...bodyOf(latest), access: accessInputOf(chosen) }),
      }),
    onSuccess: (outcome) => {
      switch (outcome.is) {
        case 'saved':
          notify.success(t.saved);
          break;
        // What was sent is not there: the same access, when it comes, is somebody else's.
        case 'changed':
          sending(undefined);
          break;
        case 'contested':
          sending(undefined);
          contest();
          break;
        case 'unanswered':
          tell({ title: t.notConfirmed, text: t.notStored });
          break;
        case 'unread':
          if (outcome.stored === 'maybe') {
            tell({ title: t.notConfirmed, text: t.notKnown });
          } else {
            sending(undefined);
            tell({ title: t.notSaved, text: t.conflictUnread });
          }
          break;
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
    if (changed) overwrite();
    sending(value);
    mutate({ from, value });
  }

  return {
    ...part,
    saving,
    // Under the bar only what is wrong in a field: the bar says the rest.
    problem: dirty && (!changed || problem?.fields) ? problem : null,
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
