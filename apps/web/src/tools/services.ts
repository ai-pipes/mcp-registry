import type { CatalogServer, CatalogTool, ConnectionSummary } from '@mcp/contracts';

/**
 * Whether the person's agents can use a service: `shared` needs no sign-in of their own, `unknown`
 * means that the connections are not loaded.
 */
export type ServiceState = ConnectionSummary['status'] | 'shared' | 'unknown';

/**
 * Only an expired sign-in waits for the person, on Home and as the number in the menu. A service
 * they never connected is a choice.
 */
export const signInExpired = (state: ServiceState) => state === 'expired';

export interface Service {
  slug: string;
  name: string;
  description: string;
  /** Undefined: not known, because the catalog is not loaded or has no row for the service. */
  tools: CatalogTool[] | undefined;
  state: ServiceState;
  authKind?: ConnectionSummary['authKind'];
}

/**
 * The catalog and the connections as one list, in the order of the catalog; connections without a
 * catalog row (the two answers are read at different times) come after it. A catalog service
 * without a connection is `shared`.
 */
export function toServices(
  catalog: CatalogServer[] | undefined,
  connections: ConnectionSummary[] | undefined,
): Service[] {
  const own = new Map(connections?.map((c) => [c.server, c]));
  const listed = (catalog ?? []).map(({ slug, name, description, tools }) => {
    const connection = own.get(slug);
    own.delete(slug);
    const state: ServiceState = connection?.status ?? (connections ? 'shared' : 'unknown');
    const service: Service = { slug, name, description, tools, state };
    if (connection) service.authKind = connection.authKind;
    return service;
  });
  const unlisted = [...own.values()].map((c): Service => ({
    slug: c.server,
    name: c.name,
    description: '',
    tools: undefined,
    state: c.status,
    authKind: c.authKind,
  }));
  return [...listed, ...unlisted];
}

/** The filter of the list: any, ready to use, or waiting for a sign-in. */
export type Show = '' | 'ready' | 'need';

/** A service of unknown state is in every filter: nothing says that it does not belong there. */
const shownBy: Record<Exclude<Show, ''>, readonly ServiceState[]> = {
  ready: ['ready', 'shared', 'unknown'],
  need: ['missing', 'expired', 'unknown'],
};

export interface Found {
  service: Service;
  /** The tools to list: those the search found, or all of the service's. */
  tools: CatalogTool[] | undefined;
  /** The search found tools, so the service opens. */
  matched: boolean;
}

/** Field by field, so that a query never matches across two of them. */
function has(q: string, ...fields: (string | null)[]): boolean {
  return fields.some((field) => field?.toLowerCase().includes(q));
}

/** The slug at the start of a ref is the service's text: alone it finds the service, not its tools. */
function hasTool(q: string, slug: string, { ref, title, description }: CatalogTool): boolean {
  const own = slug.toLowerCase().includes(q) ? ref.slice(slug.length + 1) : ref;
  return has(q, own, title, description);
}

export function findServices(services: Service[], q: string, show: Show): Found[] {
  const query = q.trim().toLowerCase();
  const kept = show ? services.filter((s) => shownBy[show].includes(s.state)) : services;
  return kept.flatMap((service): Found[] => {
    const all = { service, tools: service.tools, matched: false };
    if (!query) return [all];
    const hits = service.tools?.filter((t) => hasTool(query, service.slug, t));
    if (hits?.length) return [{ service, tools: hits, matched: true }];
    return has(query, service.name, service.slug, service.description) ? [all] : [];
  });
}

/** What a tool may do to the data behind it. */
export type ToolKind = 'reads' | 'changes' | 'deletes';

/** A tool that does not say it only reads may change data. */
export function toolKind({ annotations }: CatalogTool): ToolKind {
  if (annotations.destructiveHint === true) return 'deletes';
  return annotations.readOnlyHint === true ? 'reads' : 'changes';
}
