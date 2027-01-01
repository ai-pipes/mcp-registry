import { ServerView, type CreateServerRequest } from '@mcp/contracts';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useRef, useState } from 'react';
import type { AccessValue } from '@/admin/access/accessModel.ts';
import { api } from '@/api/client.ts';
import { isAnswerLost, isApiError, isNotFound } from '@/api/errors.ts';
import { queryKeys } from '@/api/queries.ts';
import { useAuth } from '@/auth/AuthProvider.tsx';
import { describeError } from '@/components/ErrorAlert.tsx';
import { visibleText } from '@/lib/hiddenText.ts';
import { notify } from '@/lib/notify.ts';
import { useStillHere } from '@/lib/useStillHere.ts';
import { strings } from '@/strings.ts';
import { errorsOf, newServer, prefixFrom, stepOf, STEPS, type Step } from './addServer.ts';
import {
  build,
  serverErrorField,
  withAccess,
  type FieldErrors,
  type FieldName,
  type FormState,
} from './formModel.ts';
import { isRefusal } from './saveServer.ts';
import { useRefreshServers } from './serverActions.ts';
import { useProblem } from './useProblem.ts';

const t = strings.servers.add;

interface Problem {
  fields?: FieldErrors | undefined;
  title?: string;
  text?: string;
  /** The prefix under which there is a server now, which may be the one that was sent. */
  there?: string;
}

interface Entry {
  f: FormState;
  /** The person has written a prefix, or emptied it: it no longer follows the name. */
  ownPrefix: boolean;
  /** Only the one who adds it, whatever is chosen in `f`. */
  onlyMe: boolean;
}

type SecretKind = 'shared' | 'oauth';
const secretKindOf = ({ kind }: FormState): SecretKind | null => {
  if (kind === 'oauth_user') return 'oauth';
  return kind === 'shared_secret' ? 'shared' : null;
};

const START: Entry = { f: newServer(), ownPrefix: false, onlyMe: true };

/** The fields a change of the form deals with. */
function dealtWith(patch: Partial<FormState>, ownPrefix: boolean) {
  const names = new Set(Object.keys(patch));
  if (names.has('name') && !ownPrefix) names.add('slug');
  if (names.has('timeoutSeconds')) names.add('timeoutMs');
  // Another way to sign in has other fields.
  return (name: FieldName) => names.has(name) || (names.has('kind') && stepOf(name) === 'signIn');
}

/** Whether there is a server with this prefix; undefined when nobody could say. */
const isThere = (slug: string): Promise<boolean | undefined> =>
  api.get(`/api/servers/${encodeURIComponent(slug)}`, ServerView).then(
    () => true,
    (e: unknown) => (isNotFound(e) ? false : undefined),
  );

/** Why the server was not added, or may not have been. */
async function explain(
  error: unknown,
  slug: string,
  { wasThere, unconfirmed }: { wasThere: boolean; unconfirmed: boolean },
): Promise<Problem> {
  const maybeOurs = { text: t.there(slug), there: slug };
  if (isRefusal(error) && isApiError(error)) {
    if (unconfirmed && error.code === 'server_exists') return { title: t.notAdded, ...maybeOurs };
    const found = serverErrorField(error.code, error.message);
    if (found) return { fields: { [found.field]: visibleText(found.text) } };
    const own = error.code.startsWith('invalid_');
    return { title: t.notAdded, text: own ? error.message : describeError(error) };
  }
  const there = await isThere(slug);
  if (there && wasThere && !unconfirmed) return { fields: { slug: strings.form.slugTaken } };
  if (there) return { title: t.notConfirmed, ...maybeOurs };
  if (there === undefined) return { title: t.notConfirmed, text: t.notKnown };
  if (isAnswerLost(error)) return { title: t.notConfirmed, text: t.notThere(slug) };
  return { title: t.notAdded, text: describeError(error) };
}

/**
 * A new server as it is typed, over three steps, and its one request. The secret is in that request,
 * and in the form only until its answer.
 */
export function useAddServer(onAdded: (server: ServerView) => void) {
  const me = useAuth().me?.userId ?? '';
  const client = useQueryClient();
  const refresh = useRefreshServers();
  const stillHere = useStillHere();
  const [entry, setEntry] = useState(START);
  const [step, setStep] = useState<Step>('address');
  const [reached, setReached] = useState(0);
  const { problem, tell, amend, clear } = useProblem<Problem>();
  const [adding, setAdding] = useState(false);
  const busy = useRef(false);
  // The prefixes of earlier attempts that may have added the server after all.
  const unconfirmed = useRef(new Set<string>());
  // The secrets that were sent in vain and are gone from their fields, until the person goes on without.
  const [lost, setLost] = useState<readonly SecretKind[]>([]);
  const { f, onlyMe } = entry;
  const secretKind = secretKindOf(f);
  const secretLost = f.secret === '' && secretKind && lost.includes(secretKind) ? secretKind : null;

  const post = useMutation({
    mutationFn: (body: CreateServerRequest) => api.post('/api/servers', body, ServerView),
    gcTime: 0, // it holds the secret; `send` resets it after the answer
  });

  const built = () =>
    build(
      onlyMe ? withAccess(f, { kind: 'groups', groups: [], groupsDraft: '', users: [me] }) : f,
      'create',
    );

  /** The error of a field goes with its next change, and what is told of an attempt with its prefix. */
  const drop = (dealt: (name: FieldName) => boolean) =>
    amend((before) => {
      const fields = errorsOf(before.fields ?? {}, (name) => !dealt(name));
      if (before.title !== undefined && !dealt('slug')) return { ...before, fields };
      return fields ? { fields } : null;
    });

  /** Shows the errors at the first step that has one. */
  function refuse(fields: FieldErrors) {
    const own = fields.users ?? fields.groups;
    // The choice "only me" has no field to put it under.
    if (onlyMe && own !== undefined) return tell({ title: t.notAdded, text: own });
    const first = STEPS.find((name) => errorsOf(fields, (field) => stepOf(field) === name));
    if (first) setStep(first);
    tell({ fields });
  }

  async function send(body: CreateServerRequest) {
    // As the list had it before: a server is never removed, so this one cannot be the new one.
    const wasThere =
      client
        .getQueryData<ServerView[]>(queryKeys.servers)
        ?.some(({ slug }) => slug === body.slug) ?? false;
    busy.current = true;
    setAdding(true);
    let failure: { error: unknown } | null = null;
    try {
      const server = await post.mutateAsync(body);
      client.setQueryData(queryKeys.server(server.slug), server);
      notify.success(t.added(visibleText(server.name)));
      if (stillHere()) onAdded(server);
    } catch (error) {
      failure = { error };
    }
    // At once: what follows may ask the gateway again.
    post.reset();
    setEntry((now) => ({ ...now, f: { ...now.f, secret: '' } }));
    let found: Problem | null = null;
    if (failure) {
      const { slug } = body;
      const earlier = unconfirmed.current.has(slug);
      found = await explain(failure.error, slug, { wasThere, unconfirmed: earlier });
      if (!isRefusal(failure.error) && !wasThere) unconfirmed.current.add(slug);
    }
    busy.current = false;
    // Together with the end of it: nothing on the page takes the focus before.
    setAdding(false);
    if (found) {
      if (f.secret !== '' && secretKind) setLost((before) => [...before, secretKind]);
      if (found.fields) refuse(found.fields);
      else tell(found);
    }
    void refresh();
  }

  return {
    f,
    onlyMe,
    step,
    /** How many steps have been done, or can be gone back to. */
    reached,
    adding,
    problem,
    secretLost,
    // Not by `ownPrefix`: a prefix that was typed and deleted is nothing to lose.
    dirty: onlyMe !== START.onlyMe || JSON.stringify(f) !== JSON.stringify(START.f),
    change: (patch: Partial<FormState>) => {
      setEntry(({ f: before, ownPrefix, ...rest }) => {
        const own = ownPrefix || patch.slug !== undefined;
        const follows = !own && patch.name !== undefined;
        const slug = follows ? { slug: prefixFrom(patch.name ?? '') } : {};
        return { ...rest, ownPrefix: own, f: { ...before, ...patch, ...slug } };
      });
      drop(dealtWith(patch, entry.ownPrefix));
    },
    chooseMe: () => {
      // The errors of the groups and people go out of sight, and at a return `chooseAccess` drops them.
      setEntry((now) => ({ ...now, onlyMe: true }));
    },
    chooseAccess: (value: AccessValue) => {
      setEntry((now) => ({ ...now, onlyMe: false, f: withAccess(now.f, value) }));
      drop((name) => name === 'groups' || name === 'users');
    },
    goTo: (to: Step) => {
      if (!busy.current) setStep(to);
    },
    /** On to the next step, or the server is added. */
    next: () => {
      if (busy.current) return;
      const result = built();
      const errors = result.ok ? {} : result.errors;
      const at = STEPS.indexOf(step);
      const following = STEPS[at + 1];
      if (following) {
        const fields = errorsOf(errors, (field) => stepOf(field) === step);
        if (fields) return tell({ fields });
        clear();
        // Whoever goes on from the empty field has read that it is empty.
        if (step === 'signIn' && secretLost) {
          setLost((before) => before.filter((kind) => kind !== secretLost));
        }
        setStep(following);
        return setReached(Math.max(reached, at + 1));
      }
      if (secretLost) return refuse({ secret: t.secretAgain, ...errors });
      if (!result.ok) return refuse(result.errors);
      clear();
      void send(result.body);
    },
  };
}

export type AddServer = ReturnType<typeof useAddServer>;
