import { StatusLabel, type StatusLabelProps } from '@/components/StatusLabel.tsx';
import { strings } from '@/strings.ts';
import type { ServiceState } from './services.ts';

const TONES: Record<Exclude<ServiceState, 'unknown'>, StatusLabelProps['tone']> = {
  ready: 'success',
  expired: 'warning',
  missing: 'muted',
  shared: 'success',
};

/** Whether a service works for the person, in words; nothing while that is not known. */
export function StateLabel({ state }: { state: ServiceState }) {
  if (state === 'unknown') return null;
  return <StatusLabel tone={TONES[state]}>{strings.catalog.states[state]}</StatusLabel>;
}
