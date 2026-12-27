// Nothing from strings.ts here: it uses this module.
import { LOCALE } from './locale.ts';

const rules = new Intl.PluralRules(LOCALE);

/** English plural forms: 1 file, 2 files. */
interface PluralForms {
  one: string;
  other: string;
}

/** The form that agrees with `n`: 1 → `one`; 0, 2, 1.5 → `other`. */
export function plural(n: number, forms: PluralForms): string {
  return rules.select(n) === 'one' ? forms.one : forms.other;
}
