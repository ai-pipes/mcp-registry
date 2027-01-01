import type { ServerView } from '@mcp/contracts';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useRef, useState } from 'react';
import { api } from '@/api/client.ts';
import { isApiError } from '@/api/errors.ts';
import { queryKeys } from '@/api/queries.ts';
import { describeError } from '@/components/ErrorAlert.tsx';
import { visibleText } from '@/lib/hiddenText.ts';
import { notify } from '@/lib/notify.ts';
import { strings } from '@/strings.ts';
import {
  bodyOf,
  build,
  secretMoves,
  secretResetReason,
  serverErrorField,
  SETTINGS,
  type FieldErrors,
  type FormState,
  type Settings,
} from './formModel.ts';
import { isConflict, isRefusal, toldOf, useReadServer, useSavePart } from './saveServer.ts';
import { useRefreshServers } from './serverActions.ts';
import { useProblem } from './useProblem.ts';
import { useServerPart } from './useServerPart.ts';

const t = strings.servers.page.settings;

interface Problem {
  /** One of the settings is over once they are saved; one of the secret is not. */
  about: 'settings' | 'secret';
  fields?: FieldErrors | undefined;
  title?: string;
  text?: string;
  /** The secret that was typed is gone from its field and was not sent. */
  secretNotSent?: boolean;
}

/** A secret that is typed and not sent yet. */
interface Typed {
  text: string;
  /** The server as the page showed it when the typing began: it was meant for that one. */
  over: ServerView;
}

const isOwn = (error: unknown) => isApiError(error) && error.code.startsWith('invalid_');

/** What the server has against the settings: under a field of theirs, else over the button. */
function refusalOf(error: unknown): Pick<Problem, 'fields' | 'title' | 'text'> {
  const found = isApiError(error) ? serverErrorField(error.code, error.message) : undefined;
  // The prefix and the access have no fields here.
  if (found && !['slug', 'groups', 'users'].includes(found.field)) {
    return { fields: { [found.field]: visibleText(found.text) } };
  }
  const text = isOwn(error) && isApiError(error) ? error.message : describeError(error);
  return { title: t.notSaved, text };
}

/** Why the secret was refused. It is not in the text: no answer of the server repeats it. */
function secretRefusal(error: unknown): string {
  if (isConflict(error)) return t.sameMoment;
  if (!isOwn(error) || !isApiError(error)) return describeError(error);
  return visibleText(serverErrorField(error.code, error.message)?.text ?? error.message);
}

/**
 * The settings as they are typed and not saved yet, and the secret beside them. The page holds both:
 * they outlive a look at another tab. The secret is sent apart, after the settings, for they say
 * where it goes; no part of the edit and no request but its own ever holds it.
 */
export function useSettingsEdit(server: ServerView) {
  const { slug } = server;
  const client = useQueryClient();
  const { sending, contest, overwrite, undo, set, ...part } = useServerPart(server, SETTINGS);
  const { value, base, changed } = part;
  const [typed, setTyped] = useState<Typed | null>(null);
  // What was saved, or may have been, in a way that clears the secret.
  const [clearing, setClearing] = useState<FormState | null>(null);
  const { problem, tell, amend, clear } = useProblem<Problem>();
  const [saving, setSaving] = useState(false);
  const busy = useRef(false);
  const savePart = useSavePart(slug);
  const readServer = useReadServer(slug);
  const refresh = useRefreshServers();

  const settingsSave = useMutation({
    mutationFn: ({ from, chosen, body }: { from: ServerView; chosen: FormState; body: Settings }) =>
      savePart(from, {
        ...SETTINGS,
        value: chosen,
        body: (latest) => ({ ...bodyOf(latest), ...body }),
      }),
  });
  const secretSave = useMutation({
    mutationFn: (secret: string) =>
      api.put(`/api/servers/${encodeURIComponent(slug)}/secret`, { secret }),
    gcTime: 0, // it holds the secret; `sendSecret` resets it after the answer
  });

  const words = t.secret[value.kind === 'oauth_user' ? 'oauth' : 'shared'];

  /** True when the settings are stored. */
  async function saveSettings(from: ServerView, body: Settings): Promise<boolean> {
    const secretNotSent = typed !== null;
    if (changed) overwrite();
    sending(value);
    if (secretResetReason(server, value) !== null) setClearing(value);
    try {
      const outcome = await settingsSave.mutateAsync({ from, chosen: value, body });
      if (outcome.is === 'saved') return true;
      const told = toldOf(outcome, { sending, contest }, t);
      if (told || secretNotSent) tell({ about: 'settings', ...told, secretNotSent });
    } catch (error) {
      sending(undefined);
      tell({ about: 'settings', ...refusalOf(error), secretNotSent });
    }
    return false;
  }

  /** Whether the secret alone may go: the server is still the one it was typed for. */
  async function mayGo({ over }: Typed): Promise<boolean> {
    let text: string;
    try {
      const now = await readServer();
      if (secretMoves(over, SETTINGS.read(now)) === null) return true;
      text = t.movedMeanwhile;
    } catch {
      text = t.notRead;
    }
    tell({ about: 'secret', title: words.notSent, text });
    return false;
  }

  /** True when the secret is stored. */
  async function sendSecret({ text: secret }: Typed, withSettings: boolean): Promise<boolean> {
    let failure: { error: unknown } | null = null;
    try {
      await secretSave.mutateAsync(secret);
    } catch (error) {
      failure = { error };
    } finally {
      secretSave.reset();
    }
    // The secret has moved the version: what is saved next must not be made from the one before.
    const now = await readServer().catch(() => null);
    if (!failure) {
      setClearing(null);
      if (!now) {
        client.setQueryData<ServerView>(
          queryKeys.server(slug),
          (held) => held && { ...held, secretSet: true },
        );
      }
      return true;
    }
    if (isRefusal(failure.error)) {
      const title = withSettings ? words.onlySettings : words.notSaved;
      tell({
        about: 'secret',
        // The title too: the focus goes to the field, and the message may be out of sight from there.
        fields: { secret: `${title}: ${secretRefusal(failure.error)}` },
        title,
        text: now?.secretSet ? t.otherIsSaved : t.enterAgain,
      });
    } else {
      tell({
        about: 'secret',
        title: withSettings ? words.settingsAndMaybe : words.maybe,
        text: now && !now.secretSet ? words.noneSaved : words.notKnown,
      });
    }
    return false;
  }

  async function save(from: ServerView) {
    if (busy.current) return;
    const built = build({ ...value, secret: typed?.text ?? '' }, 'edit');
    if (!built.ok) return tell({ about: 'settings', fields: built.errors });
    clear();
    busy.current = true;
    setSaving(true);
    const withSettings = part.dirty;
    try {
      if (!(withSettings ? await saveSettings(from, built.body) : typed && (await mayGo(typed)))) {
        return;
      }
      if (typed && !(await sendSecret(typed, withSettings))) return;
      notify.success(withSettings ? t.saved : words.saved);
    } finally {
      // After any answer, but not what was typed since.
      setTyped((now) => (now === typed ? null : now));
      busy.current = false;
      setSaving(false);
      void refresh();
    }
  }

  const dirty = part.dirty || typed !== null;
  return {
    value: { ...value, secret: typed?.text ?? '' },
    base,
    changed,
    dirty,
    saving,
    problem: problem && (problem.about === 'secret' || dirty) ? problem : null,
    /** A save has cleared the secret of this server, and there is none since. */
    secretCleared:
      !saving && clearing !== null && !server.secretSet && secretMoves(server, clearing) === null,
    change: ({ secret, ...settings }: Partial<FormState>) => {
      if (secret !== undefined) {
        setTyped((now) => (secret === '' ? null : { text: secret, over: now?.over ?? server }));
      }
      if (Object.keys(settings).length > 0) set({ ...value, ...settings });
      // The error of a field goes with its next change, and all of them with another way to sign in.
      const changedField = (name: string) =>
        settings.kind !== undefined ||
        name in settings ||
        (name === 'secret' && secret !== undefined) ||
        (name === 'timeoutMs' && settings.timeoutSeconds !== undefined);
      amend(({ fields, ...rest }) => {
        const left: FieldErrors = Object.fromEntries(
          Object.entries(fields ?? {}).filter(([name]) => !changedField(name)),
        );
        const some = Object.keys(left).length > 0;
        if (!some && rest.title === undefined && !rest.secretNotSent) return null;
        return { ...rest, fields: some ? left : undefined };
      });
    },
    undo: () => {
      clear();
      setTyped(null);
      undo();
    },
    save: () => {
      if (dirty && !changed) void save(base);
    },
    saveOver: () => {
      if (changed) void save(changed);
    },
  };
}

export type SettingsEdit = ReturnType<typeof useSettingsEdit>;
