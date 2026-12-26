/**
 * One of a few choices, side by side in a grey pill: the look only, as the `default` tabs of the kit.
 * What the choice means to a screen reader (a radio, a pressed button) is up to the component.
 */
export const segmentedList = 'flex w-fit items-center gap-0.5 rounded-4xl bg-muted p-[3px]';

/** The chosen one says so with `aria-pressed` or `aria-checked`. */
export const segment =
  'inline-flex cursor-pointer items-center justify-center rounded-4xl border border-transparent px-3.5 py-[5px] text-[0.9375rem] whitespace-nowrap text-muted-foreground transition-colors select-none hover:text-foreground focus-visible:z-10 aria-checked:border-border aria-checked:bg-card aria-checked:font-medium aria-checked:text-foreground aria-pressed:border-border aria-pressed:bg-card aria-pressed:font-medium aria-pressed:text-foreground';
