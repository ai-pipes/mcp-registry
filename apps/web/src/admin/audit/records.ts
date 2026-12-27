import type { AuditEntry } from '@mcp/contracts';
import { z } from 'zod';
import { strings } from '../../strings.ts';

const t = strings.audit;
const { actions, details, toolOf } = t;

type Meta = AuditEntry['meta'];
const isId = (value: unknown) => typeof value === 'string';
const isObject = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null;

/** Of a re-encryption: `servers` and `connections` count their secrets, `keyCheck` is a verdict. */
function rotation(meta: Meta): string | undefined {
  const some = (field: 'resealed' | 'failed') =>
    [meta['servers'], meta['connections']].some(
      (part) => isObject(part) && Number(part[field]) > 0,
    );
  if (!some('failed') && meta['keyCheck'] !== 'unreadable') return undefined;
  const done = some('resealed') || meta['keyCheck'] === 'resealed';
  return done ? details.rotatedInPart : details.rotationTried;
}

/**
 * What a record says beyond its action; undefined when that is all, also when a field it would rest on
 * is missing or of another type.
 */
function detail(action: string, meta: Meta, kind: string): string | undefined {
  switch (action) {
    case 'server.status':
      if (meta['status'] === 'active') return details.turnedOn;
      return meta['status'] === 'disabled' ? details.turnedOff : undefined;
    case 'server.new_tools':
      if (meta['to'] === 'hide') return details.newToolsHidden;
      return meta['to'] === 'show' ? details.newToolsShown : undefined;
    case 'server.sync': {
      if (meta['error'] !== undefined) return details.syncFailed;
      const { added, changed, removed } = meta;
      if (typeof added !== 'number' || typeof changed !== 'number' || typeof removed !== 'number') {
        return undefined;
      }
      // Also written when only the protocol changed or a tool was left out.
      return added || changed || removed
        ? details.synced(added, changed, removed)
        : details.syncUnchanged;
    }
    case 'tool.access':
      return meta['to'] === null ? details.toolOpened : undefined;
    case 'user.create':
      return meta['via'] === 'oidc' ? details.firstSignIn : undefined;
    case 'user.provision':
      return meta['created'] === false ? details.provisionedAgain : undefined;
    case 'user.disable':
      // One action for both: an administrator's "enable" is written as this one too.
      return meta['disabled'] === false ? actions['user.enable'] : undefined;
    case 'user.role_changed':
      return details.roles[String(meta['to'])];
    case 'group.members': {
      const lists = [meta['added'], meta['removed']];
      return lists.every((ids) => Array.isArray(ids) && ids.length === 0)
        ? details.sameMembers
        : undefined;
    }
    // A version has its number once it is published, before that only an id.
    case 'artifact.create':
      return isId(meta['versionId']) ? details.createdForReview(kind) : undefined;
    case 'artifact.restore':
      return isId(meta['versionId']) ? details.restoredForReview(kind) : undefined;
    case 'secrets.rotate':
      return rotation(meta);
    case 'secrets.key_check_reset':
      return meta['removed'] === false ? details.noKeyCheck : undefined;
    case 'audit.verified': {
      // `problems` counts the records that are not sealed yet too, and those alone are no failure. What
      // could not be checked is in neither count, so nothing is said of a log without problems.
      const { problems, unsealed } = meta;
      return typeof problems === 'number' && typeof unsealed === 'number' && problems > unsealed
        ? details.problemsFound
        : undefined;
    }
    // An administrator for a service account; without `for` and `userId` it is one's own.
    case 'token.create':
      return isId(meta['for']) ? details.tokenForAccount : undefined;
    case 'connection.connect':
      return isId(meta['userId']) ? details.connectedAccount : undefined;
    case 'connection.pat_saved':
      return isId(meta['userId']) ? details.savedForAccount : undefined;
    case 'connection.disconnect':
      // With `via` it is the gateway's doing, for an account of any kind.
      if (meta['via'] === 'user_disabled') return details.disconnectedDisabled;
      return meta['via'] === undefined && isId(meta['userId'])
        ? details.disconnectedAccount
        : undefined;
    default:
      return undefined;
  }
}

/** The only `scim.*` record about a person. */
const REFUSED_CHANGE = 'scim.change_refused';

/** The name of what a record is about, or null where only its id is known. */
function targetName(
  { action, target, actorId, meta }: AuditEntry,
  names: { servers: Map<string, string>; people: Map<string, string> },
): string | null {
  const serverName = (slug: string) => names.servers.get(slug) ?? slug;
  const said = (field: string) => {
    const name = meta[field];
    return typeof name === 'string' && name !== '' ? name : null;
  };
  if (action === REFUSED_CHANGE) return names.people.get(target ?? '') ?? null;
  switch (action.split('.')[0] ?? '') {
    case 'server':
    case 'connection':
      return target && serverName(target);
    case 'tool': {
      // `<server>.<tool>`: the name of a tool may have dots of its own.
      const dot = target?.indexOf('.') ?? -1;
      if (!target || dot < 0) return null;
      return toolOf(serverName(target.slice(0, dot)), target.slice(dot + 1));
    }
    case 'user':
    case 'auth':
      // A sign-in that restores the access has no target: it is about the person who signed in.
      return (
        names.people.get(target ?? (action === 'auth.access_restored' ? actorId : null) ?? '') ??
        null
      );
    case 'group':
    case 'scim':
    case 'token':
      return said('name');
    case 'oauth':
      return said('clientName');
    case 'audit':
      return said('sink');
    case 'folder':
    case 'skillset':
      return target;
    case 'artifact':
      return target?.split('/')[1] ?? null;
    default:
      return null;
  }
}

/** The ids of the people a record names: who did it and, in the records about people, whom it is about. */
export function peopleOf({ action, actorId, target }: AuditEntry): string[] {
  const ofPerson = /^(user|auth)\./.test(action) || action === REFUSED_CHANGE;
  const about = ofPerson && z.uuid().safeParse(target).success ? target : null;
  return [actorId, about].filter((id) => id !== null);
}

/** A record of the audit log in words: what was done and, where that has a name, to what. */
export function recordText(
  entry: AuditEntry,
  names: { servers: Map<string, string>; people: Map<string, string> },
): { what: string; target: string | null } {
  const kinds: Partial<Record<string, { one: string }>> = strings.artifacts.kinds;
  const prefix = entry.target?.split('/')[0] ?? '';
  const kind = kinds[prefix]?.one ?? kinds['skill']!.one;
  const texts: Partial<Record<string, string | ((kind: string) => string)>> = actions;
  const text = texts[entry.action] ?? entry.action;
  return {
    what: detail(entry.action, entry.meta, kind) ?? (typeof text === 'string' ? text : text(kind)),
    target: targetName(entry, names),
  };
}

/**
 * Records of attempts that were refused: without an actor they are not the gateway's own doing. The
 * details may still tell who it was, as the `sub` of a refused sign-in.
 */
const UNKNOWN_ACTOR = new Set([
  'auth.login_failed',
  'auth.token_ip_locked',
  'scim.token_ip_locked',
]);

/**
 * Who did what a record tells; the name is null for a person whose name is not known. `gone`: who is
 * not among the people was removed.
 */
export function actorOf(
  { action, actorId, via }: AuditEntry,
  people: Map<string, string>,
  gone: boolean,
): { name: string | null; person: boolean } {
  if (actorId === null) {
    if (UNKNOWN_ACTOR.has(action)) return { name: t.unknownActor, person: false };
    return { name: via === 'scim' ? t.identityProvider : t.system, person: false };
  }
  return {
    name: people.get(actorId) ?? (gone ? strings.overview.removedPerson : null),
    person: true,
  };
}
