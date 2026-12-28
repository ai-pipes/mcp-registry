import { describe, expect, it } from 'vite-plus/test';
import { PersonServers } from './servers.ts';

const server = {
  slug: 'gitea',
  name: 'Gitea',
  status: 'active',
  access: { kind: 'groups', groups: ['dev'] },
  allowed: true,
  reasons: [{ kind: 'group', group: 'dev' }],
  tools: 1,
  toolCount: 2,
};

describe('PersonServers', () => {
  it.each([
    ['a server they can use', {}],
    ['a server closed to them', { allowed: false, reasons: [], tools: 0 }],
    [
      'a disabled server whose access lets them in',
      { status: 'disabled', allowed: false, reasons: [{ kind: 'everyone' }], tools: 0 },
    ],
  ])('takes %s', (_, part) => {
    const answer = [{ ...server, ...part }];
    expect(PersonServers.parse(answer)).toEqual(answer);
  });

  it('refuses a reason it does not know', () => {
    const answer = [{ ...server, reasons: [{ kind: 'luck' }] }];
    expect(PersonServers.safeParse(answer).success).toBe(false);
  });
});
