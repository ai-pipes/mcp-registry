import type { CallOutcome, UserSummary } from '@mcp/contracts';
import type { StatusLabelProps } from '@/components/StatusLabel.tsx';
import { LOCALE } from '@/lib/locale.ts';
import { strings } from '@/strings.ts';

const t = strings.calls;

// Only a colour: which calls did not work is the server's rule.
const TONES: Record<CallOutcome, StatusLabelProps['tone']> = {
  ok: 'success',
  upstream_error: 'destructive',
  timeout: 'destructive',
  transport_error: 'destructive',
  'denied:not_found': 'warning',
  'denied:invalid_arguments': 'warning',
  'denied:quota': 'warning',
  'denied:needs_connection': 'warning',
  'denied:expired': 'warning',
  input_required: 'muted',
  task: 'muted',
  cancelled: 'muted',
};

export const resultTone = (outcome: CallOutcome): StatusLabelProps['tone'] => TONES[outcome];

/** How long a call took; from a second on in seconds. */
export const duration = (ms: number): string =>
  ms < 1000 ? t.ms(ms) : t.seconds((ms / 1000).toFixed(1));

const same = (name: string) => name.toLocaleLowerCase(LOCALE);

/** Choices by name; a name that several of them have goes with the detail. */
export function tellApart(
  items: readonly { value: string; name: string; detail: string }[],
): { value: string; label: string }[] {
  const times = new Map<string, number>();
  for (const { name } of items) times.set(same(name), (times.get(same(name)) ?? 0) + 1);
  return items.map(({ value, name, detail }) => ({
    value,
    label: times.get(same(name)) === 1 ? name : t.withDetail(name, detail),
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
