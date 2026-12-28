interface Change {
  reason: string;
  cancel: () => void;
  allowPropagation: () => void;
}

/**
 * For the `onValueChange` of a combobox with chips. Escape with its list closed would take every
 * chip: it is refused here, and closes the dialog instead when there is one.
 */
export function keptOnEscape(change: Change): boolean {
  if (change.reason !== 'escape-key') return false;
  change.cancel();
  change.allowPropagation();
  return true;
}
