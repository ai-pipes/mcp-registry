import type { BridgeStatus } from '@mcp/contracts';
import { describe, expect, it } from 'vite-plus/test';
import { bridgePollInterval } from './queries.ts';

const need = { server: 'extractor', agentId: 'a', skills: ['s'], approved: true };
const settled: BridgeStatus = {
  configured: true,
  usable: true,
  agentId: 'a',
  thumbprint: 't',
  state: 'active',
  cardStatus: 'published',
  problem: null,
  needs: [need],
};

describe('bridgePollInterval', () => {
  it('does not poll without a bridge', () => {
    expect(bridgePollInterval(undefined)).toBe(false);
    expect(bridgePollInterval({ ...settled, configured: false })).toBe(false);
  });

  it.each<[string, Partial<BridgeStatus>]>([
    ['the registration is pending', { state: 'pending' }],
    ['the card is pending', { cardStatus: 'pending' }],
    ['a need waits for approval', { needs: [need, { ...need, approved: false }] }],
  ])('polls every 5 s while %s', (_, change) => {
    expect(bridgePollInterval({ ...settled, ...change })).toBe(5000);
  });

  // Slowly, not never: a server added later gets its need by an event.
  it('slows down once the bridge is active and every need is approved', () => {
    expect(bridgePollInterval(settled)).toBe(60_000);
  });
});
