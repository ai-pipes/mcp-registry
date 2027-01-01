import type { ServerView } from '@mcp/contracts';
import { useMutation } from '@tanstack/react-query';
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
import { toldOf, useSavePart } from './saveServer.ts';
import { useRefreshServers } from './serverActions.ts';
import { useProblem } from './useProblem.ts';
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
}

/** What is chosen in Access and not saved yet. The page holds it: it outlives a look at another tab. */
export function useAccessEdit(server: ServerView) {
  const { sending, stored, contest, overwrite, undo, set, ...part } = useServerPart(server, ACCESS);
  const { value, dirty, base, changed } = part;
  const { problem, tell, clear } = useProblem<Problem>();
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
      if (outcome.is === 'saved') {
        stored(outcome.server);
        return notify.success(t.saved);
      }
      const told = toldOf(outcome, { sending, contest }, t);
      if (told) tell(told);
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
    clear();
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
      clear();
      set(next);
    },
    undo: () => {
      clear();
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
