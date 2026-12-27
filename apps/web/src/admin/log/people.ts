import type { UserSummary } from '@mcp/contracts';
import { queryKeys } from '@/api/queries.ts';
import { LOCALE } from '@/lib/locale.ts';
import { useGone } from '@/lib/useGone.ts';
import type { Loaded } from '@/lib/useLoaded.ts';
import { strings } from '@/strings.ts';

const same = (name: string) => name.toLocaleLowerCase(LOCALE);

/** Choices by name; a name that several of them have goes with the detail. */
export function tellApart(
  items: readonly { value: string; name: string; detail: string }[],
): { value: string; label: string }[] {
  const times = new Map<string, number>();
  for (const { name } of items) times.set(same(name), (times.get(same(name)) ?? 0) + 1);
  return items.map(({ value, name, detail }) => ({
    value,
    label: times.get(same(name)) === 1 ? name : strings.log.withDetail(name, detail),
  }));
}

/** People and service accounts as the choices of a filter, by name. A service account has no email. */
export function peopleOptions(
  users: readonly UserSummary[],
): { value: string; label: string; keywords: string }[] {
  const labels = tellApart(
    users.map(({ id, name, email, sub }) => ({ value: id, name, detail: email ?? sub })),
  );
  return users
    .map(({ email, sub }, i) => ({
      ...labels[i]!,
      keywords: email === null ? sub : `${email} ${sub}`,
    }))
    .toSorted((a, b) => a.label.localeCompare(b.label, LOCALE));
}

/** The people for the filter and the rows of a log, also those who are not in the list of people. */
export function useLogPeople(
  users: Loaded<UserSummary[]>,
  {
    chosen,
    ids,
    answeredAt,
  }: {
    /** In the filter; empty for anyone. */
    chosen: string;
    /** In the rows. */
    ids: readonly string[];
    /** When the rows came. */
    answeredAt: number;
  },
) {
  const options = peopleOptions(users.data ?? []);
  const names = new Map(options.map(({ value, label }) => [value, label]));
  const missing = (id: string) => id !== '' && !names.has(id);
  const gone = useGone(users, {
    queryKey: queryKeys.users,
    answeredAt,
    missing: missing(chosen) || ids.some(missing),
  });
  const nameOf = (id: string) => names.get(id) ?? (gone ? strings.overview.removedPerson : id);
  /** Tells apart those who have no name. */
  const titleOf = (id: string) => (missing(id) ? id : undefined);
  // From the address, so most likely mistyped: that somebody was removed only a row can tell.
  if (missing(chosen)) options.unshift({ value: chosen, label: chosen, keywords: chosen });
  return { options, names, gone, nameOf, titleOf };
}
