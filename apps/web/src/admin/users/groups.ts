import { isApiError } from '@/api/errors.ts';

/**
 * The field a refused service-account body (422) is about, with the server's text: `groups` when
 * the text is about a group (`groups: ...`, "a group name has ...", "... at most 50 groups"), else
 * `name` (`name: ...`, "service account name must ..."). Anything else is not a field's.
 */
export function refusedField(
  error: unknown,
): { field: 'name' | 'groups'; message: string } | undefined {
  if (!isApiError(error) || error.status !== 422) return undefined;
  const field = /group/i.test(error.message) ? 'groups' : 'name';
  return { field, message: error.message };
}
