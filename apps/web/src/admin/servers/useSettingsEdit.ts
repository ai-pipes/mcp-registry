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
import { latestOf, useServerPart } from './useServerPart.ts';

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
  what: SecretKind;
  /** The settings that were saved when the typing began. */
  over: FormState;
  /** The form as it was then. */
  seen: FormState;
}

type SecretKind = 'shared' | 'oauth';
const secretKindOf = ({ kind }: FormState): SecretKind =>
  kind === 'oauth_user' ? 'oauth' : 'shared';

/**
 * Whether a secret would go where nobody here meant it to, with the settings `value` over `now`:
 * somebody else has moved it since the typing began, and `value` is neither where it went then nor
 * what the person had before them.
 */
const strays = ({ over, seen }: Typed, now: FormState, value: FormState) =>
  secretMoves(over, now) !== null &&
  secretMoves(over, value) !== null &&
  secretMoves(seen, value) !== null;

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
  const { sending, stored, contest, overwrite, undo, set, ...part } = useServerPart(
    server,
    SETTINGS,
  );
  const { value, base, changed } = part;
  const [typed, setTyped] = useState<Typed | null>(null);
  // What was saved, or may have been, in a way that clears the secret.
  const [clearing, setClearing] = useState<FormState | null>(null);
  const { problem, tell, amend, clear } = useProblem<Problem>();
  const [saving, setSaving] = useState(false);
  // Which secret was dropped because somebody else changed where it goes.
  const [moved, setMoved] = useState<SecretKind | null>(null);
  const busy = useRef(false);
  const savePart = useSavePart(slug);
  const readServer = useReadServer(slug);
  const refresh = useRefreshServers();

  // The form follows an answer of the server by itself; what was typed for another place must not.
  const saved = SETTINGS.read(server);
  if (typed && !saving && secretMoves(saved, value) === null && strays(typed, saved, value)) {
    setTyped(null);
    setMoved(typed.what);
  }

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

  const words = t.secret[secretKindOf(value)];

  /** True when the settings are stored. */
  async function saveSettings(from: ServerView, body: Settings): Promise<boolean> {
    const secretNotSent = typed !== null;
    if (changed) overwrite();
    sending(value);
    if (secretResetReason(server, value) !== null) setClearing(value);
    try {
      const outcome = await settingsSave.mutateAsync({ from, chosen: value, body });
      if (outcome.is === 'saved') {
        stored(outcome.server);
        const over = SETTINGS.read(outcome.server);
        // What is typed by now was typed over this.
        setTyped((now) => (now && now !== typed ? { ...now, over } : now));
        return true;
      }
      const told = toldOf(outcome, { sending, contest }, t);
      if (told || secretNotSent) tell({ about: 'settings', ...told, secretNotSent });
    } catch (error) {
      sending(undefined);
      tell({ about: 'settings', ...refusalOf(error), secretNotSent });
    }
    return false;
  }

  /**
   * True when the secret is stored. It goes only when the server, read anew, sends it where the form
   * said: an answer about the settings may be older than somebody else's change.
   */
  async function sendSecret(
    { text: secret, what }: Typed,
    withSettings: boolean,
  ): Promise<boolean> {
    const read = await readServer().catch(() => null);
    // A newer answer may have come while this one was on its way.
    const shown = client.getQueryData<ServerView>(queryKeys.server(slug));
    const before = read && latestOf(shown, read);
    const strayed = before !== null && secretMoves(SETTINGS.read(before), value) !== null;
    if (strayed && before.auth.kind === value.kind) {
      const lost = t.secret[what].movedMeanwhile;
      const text = withSettings ? `${words.onlySettings}. ${lost}` : lost;
      tell({ about: 'secret', fields: { secret: text } });
      return false;
    }
    if (!before || strayed) {
      tell({
        about: 'secret',
        title: withSettings ? words.onlySettings : words.notSent,
        text: strayed ? t.movedMeanwhile : t.notRead,
      });
      return false;
    }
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
    // Also here, whatever has been drawn since.
    if (typed && strays(typed, SETTINGS.read(from), value)) {
      clear();
      setTyped(null);
      setMoved(typed.what);
      return;
    }
    const built = build({ ...value, secret: typed?.text ?? '' }, 'edit');
    if (!built.ok) return tell({ about: 'settings', fields: built.errors });
    clear();
    setMoved(null);
    busy.current = true;
    setSaving(true);
    const withSettings = part.dirty;
    try {
      if (withSettings && !(await saveSettings(from, built.body))) return;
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
      !saving &&
      clearing !== null &&
      !server.secretSet &&
      saved.kind === value.kind &&
      secretMoves(saved, clearing) === null,
    moved,
    change: ({ secret, ...settings }: Partial<FormState>) => {
      if (secret !== undefined) {
        setTyped((now) => {
          if (secret === '') return null;
          const began = now ?? { what: secretKindOf(value), over: saved, seen: value };
          return { ...began, text: secret };
        });
      }
      const again = secret !== undefined || settings.kind !== undefined;
      if (again) setMoved(null);
      if (Object.keys(settings).length > 0) set({ ...value, ...settings });
      // The error of a field goes with its next change, and all of them with another way to sign in.
      const changedField = (name: string) =>
        settings.kind !== undefined ||
        name in settings ||
        (name === 'secret' && secret !== undefined) ||
        (name === 'timeoutMs' && settings.timeoutSeconds !== undefined);
      amend(({ fields, ...before }) => {
        // What was told of a secret is over when it is typed again, or another one is asked for.
        if (again && before.about === 'secret') return null;
        const rest = again ? { ...before, secretNotSent: false } : before;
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
      setMoved(null);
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
