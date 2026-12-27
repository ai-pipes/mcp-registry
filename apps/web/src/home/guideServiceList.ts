import { signInExpired, type Service } from '../tools/services.ts';

/** Services that wait for a sign-in, at once in the list. */
const SHOWN = 6;

export const needsSignIn = ({ state }: Service) => state === 'missing' || signInExpired(state);

export interface ServiceList {
  rows: Service[];
  /** Some service needs a sign-in. */
  waiting: boolean;
  /** Services that need a sign-in and are not in the rows. */
  more: number;
  /** Services with the person's own sign-in that are not in the rows. */
  alsoConnected: Service[];
  /** They need no sign-in; one without tools is of no use yet. */
  free: Service[];
}

/** The slugs that need a sign-in, expired ones first: the order of the list for as long as it is shown. */
export const signInOrder = (services: Service[]): string[] => [
  ...services.filter(({ state }) => signInExpired(state)).map(({ slug }) => slug),
  ...services.filter(({ state }) => state === 'missing').map(({ slug }) => slug),
];

/**
 * What step 2 lists: up to six services that need a sign-in, and those that were signed in to since
 * `order` was made, in their places. Services connected before fill what is left.
 */
export function serviceList(services: Service[], order: string[]): ServiceList {
  const at = new Map(order.map((slug, i) => [slug, i]));
  const place = ({ slug }: Service) => at.get(slug) ?? order.length;
  const listed = services
    .filter((s) => needsSignIn(s) || (s.state === 'ready' && at.has(s.slug)))
    .toSorted((a, b) => place(a) - place(b));
  const waiting = listed.filter(needsSignIn);
  const shown = new Set(waiting.slice(0, SHOWN));
  const rows = listed.filter((s) => shown.has(s) || s.state === 'ready');
  const before = services.filter((s) => s.state === 'ready' && !at.has(s.slug));
  const room = Math.max(0, SHOWN - rows.length);
  return {
    rows: [...rows, ...before.slice(0, room)],
    waiting: waiting.length > 0,
    more: waiting.length - shown.size,
    alsoConnected: before.slice(room),
    free: services.filter(({ state, tools }) => state === 'shared' && tools?.length !== 0),
  };
}
