import type { CallOutcome } from '@mcp/contracts';
import type { StatusLabelProps } from '@/components/StatusLabel.tsx';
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
