import type { AuditEntry } from '@mcp/contracts';
import { strings } from '../strings.ts';

const { actions, details, toolOf } = strings.overview.changes;

/** The records the page tells of. Sign-ins and what people do with their own accounts are none of them. */
export const CHANGE_ACTIONS: readonly string[] = Object.keys(actions);

type Meta = AuditEntry['meta'];
const count = (value: unknown) =>
  typeof value === 'number' ? value : Array.isArray(value) ? value.length : 0;
const isObject = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null;
/** Of a re-encryption: `servers` and `connections` each say how many secrets were left as they were. */
const failedIn = (part: unknown) => (isObject(part) ? count(part['failed']) : 0);

/** What a record says beyond its action; undefined when that is all. */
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
      const [added, changed, removed] = [meta['added'], meta['changed'], meta['removed']].map(
        count,
      );
      // Also written when only the protocol changed or a tool was left out.
      return added || changed || removed
        ? details.synced(added ?? 0, changed ?? 0, removed ?? 0)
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
    case 'group.members':
      return count(meta['added']) + count(meta['removed']) === 0 ? details.sameMembers : undefined;
    case 'artifact.create':
      return meta['version'] === undefined ? details.createdForReview(kind) : undefined;
    case 'artifact.restore':
      return meta['version'] === undefined ? details.restoredForReview(kind) : undefined;
    case 'secrets.rotate':
      return failedIn(meta['servers']) + failedIn(meta['connections']) > 0
        ? details.rotatedInPart
        : undefined;
    default:
      return undefined;
  }
}

/** The name of what a record is about, or null where only its id is known. */
function targetName(
  { action, target, actorId, meta }: AuditEntry,
  names: { servers: Map<string, string>; people: Map<string, string> },
): string | null {
  const serverName = (slug: string) => names.servers.get(slug) ?? slug;
  switch (action.split('.')[0] ?? '') {
    case 'server':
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
      return names.people.get(target ?? actorId ?? '') ?? null;
    case 'group':
    case 'scim':
      return typeof meta['name'] === 'string' ? meta['name'] : null;
    case 'folder':
      return target;
    case 'artifact':
      return target?.split('/')[1] ?? null;
    default:
      return null;
  }
}

/** A record of the audit log in words: what was done and, where that has a name, to what. */
export function changeText(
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
