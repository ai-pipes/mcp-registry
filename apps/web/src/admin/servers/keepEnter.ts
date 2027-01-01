import type { KeyboardEvent } from 'react';

/**
 * For what stands around the pickers of groups and people in a form: Enter there picks, and once more
 * in the empty field it must not send the form. The pickers have dealt with the key by then.
 */
export function keepEnter(e: KeyboardEvent) {
  const picker = e.target instanceof HTMLInputElement && e.target.role === 'combobox';
  if (e.key === 'Enter' && picker) e.preventDefault();
}
