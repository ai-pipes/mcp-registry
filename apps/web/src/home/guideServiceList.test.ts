import { expect, it } from 'vite-plus/test';
import type { Service, ServiceState } from '../tools/services.ts';
import { serviceList, signInOrder } from './guideServiceList.ts';

const service = (slug: string, state: ServiceState): Service => ({
  slug,
  name: slug.toUpperCase(),
  description: '',
  tools: slug === 'n' ? [] : undefined,
  state,
});
const missing = (slugs: string) => slugs.split('').map((slug) => service(slug, 'missing'));
const slugs = (services: Service[]) => services.map(({ slug }) => slug).join('');
const text = (services: Service[], order: string[]) => {
  const { rows, waiting, more, alsoConnected, free } = serviceList(services, order);
  return { rows: slugs(rows), waiting, more, also: slugs(alsoConnected), free: slugs(free) };
};

it('expired sign-ins come first, those of before last, and shared services, but for one without tools, are apart', () => {
  const all = [
    service('r', 'ready'),
    service('m', 'missing'),
    service('s', 'shared'),
    service('n', 'shared'),
    service('e', 'expired'),
  ];
  expect(text(all, signInOrder(all))).toEqual({
    rows: 'emr',
    waiting: true,
    more: 0,
    also: '',
    free: 's',
  });
});

it('six that need a sign-in; what was connected in the meantime stays and gives its place away', () => {
  const all = [...missing('abcdefgh'), service('r', 'ready')];
  const order = signInOrder(all);
  expect(text(all, order)).toMatchObject({ rows: 'abcdef', more: 2, also: 'r' });
  const later = all.map((s) => (s.slug === 'b' ? service('b', 'ready') : s));
  expect(text(later, order)).toMatchObject({ rows: 'abcdefg', more: 1, also: 'r' });
});

it('a service that appears later comes last, one that goes leaves the list', () => {
  const order = signInOrder(missing('ab'));
  expect(text(missing('zb'), order).rows).toBe('bz');
});

it('nothing waits: the connected ones are still there', () => {
  const all = [service('r', 'ready'), service('s', 'shared')];
  expect(text(all, [])).toMatchObject({ rows: 'r', waiting: false, free: 's' });
});

it('a service of unknown state is in none of the lists', () => {
  expect(text([service('u', 'unknown')], [])).toEqual({
    rows: '',
    waiting: false,
    more: 0,
    also: '',
    free: '',
  });
});
