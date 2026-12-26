// The API answers of the pages in the screenshot checks. The specs in e2e/visual send them, so
// every date is fixed and nothing here depends on the day of the run.
import {
  SYNC_NEEDS_CONNECTION,
  type ConnectionSummary,
  type MeResponse,
  type ReviewItem,
  type ServerView,
} from '@mcp/contracts';
import { artifactSummary, folderView, reviewItem, serverView } from '../test/fixtures.ts';

const UPDATED = '2026-12-25T18:12:00Z';
const TRIED = '2026-12-23T21:40:00Z';

const header = { header: 'Authorization', template: 'Bearer {secret}' };
const NO_SIGN_IN: ServerView['auth'] = { kind: 'none' };
const SHARED_KEY: ServerView['auth'] = { kind: 'shared_secret', ...header };
const OWN_TOKEN: ServerView['auth'] = { kind: 'pat_user', ...header };
const OWN_ACCOUNT: ServerView['auth'] = {
  kind: 'oauth_user',
  oauth: {
    authorizeUrl: 'https://id.example.com/authorize',
    tokenUrl: 'https://id.example.com/token',
    clientId: 'gateway',
    scopes: [],
  },
  ...header,
};

const groups = (...names: string[]) => ({ kind: 'groups' as const, groups: names });
const PEOPLE = ['00000000-0000-4000-8000-000000000001', '00000000-0000-4000-8000-000000000002'];

type Rest = Partial<ServerView>;

function working(name: string, auth: ServerView['auth'], toolCount: number, rest: Rest = {}) {
  const slug = name.toLowerCase().replaceAll(/[^a-z0-9]+/g, '-');
  return serverView({
    slug,
    name,
    description: '',
    url: `https://mcp-${slug}.example.com/mcp`,
    auth,
    toolCount,
    lastSyncAt: UPDATED,
    ...rest,
  });
}

/**
 * Two pages of servers. The first one has every state, every sign-in and what is hard to fit: a
 * name of 60 characters, 30 groups and an address without a host.
 */
export const SERVERS: ServerView[] = [
  working('GitLab', OWN_ACCOUNT, 48, { access: groups('developers') }),
  working('Jira', OWN_TOKEN, 5),
  working('Grafana', SHARED_KEY, 14, {
    access: { ...groups('developers', 'local:oncall'), users: PEOPLE },
  }),
  working('ClickHouse', SHARED_KEY, 3, { access: groups('analytics'), status: 'disabled' }),
  working('Confluence', OWN_ACCOUNT, 4, { lastSyncAt: TRIED, lastSyncError: 'timeout' }),
  working('Sentry', OWN_ACCOUNT, 3, {
    access: groups('developers'),
    lastSyncAt: TRIED,
    lastSyncError: SYNC_NEEDS_CONNECTION,
  }),
  working('DeepWiki', NO_SIGN_IN, 0, { lastSyncAt: null }),
  working('Customer support knowledge base and ticket search for a team', OWN_TOKEN, 1204, {
    url: 'https://knowledge-base.support.internal.example.com:8443/mcp',
    access: { ...groups(), users: PEOPLE.slice(0, 1) },
  }),
  working('Data warehouse', SHARED_KEY, 27, {
    access: groups(
      ...Array.from({ length: 30 }, (_, i) => `team-${String(i + 1).padStart(2, '0')}`),
    ),
  }),
  working('Old wiki', NO_SIGN_IN, 0, { url: 'oops', lastSyncAt: TRIED, lastSyncError: 'address' }),
  working('Notion', OWN_ACCOUNT, 19),
  working('Slack', OWN_ACCOUNT, 11),
  working('Figma', OWN_TOKEN, 6, { access: groups('design') }),
  working('Linear', OWN_ACCOUNT, 22, { access: groups('developers', 'design') }),
  working('PagerDuty', SHARED_KEY, 9, { access: groups('local:oncall') }),
  working('Kubernetes', SHARED_KEY, 31, { access: groups('platform') }),
  working('Terraform', OWN_TOKEN, 8, { access: groups('platform') }),
  working('Postgres', SHARED_KEY, 7, { access: groups('analytics', 'developers') }),
  working('Context7', NO_SIGN_IN, 2),
  working('Time', NO_SIGN_IN, 2),
  working('Stripe', OWN_TOKEN, 26, { access: groups('finance') }),
  working('HubSpot', OWN_ACCOUNT, 17, { access: groups('sales') }),
  working('Zendesk', OWN_ACCOUNT, 13, { access: groups('support') }),
  working('Miro', OWN_ACCOUNT, 10),
];

export const ADMIN: MeResponse = {
  userId: 'u1',
  name: 'Anna Petrova',
  role: 'admin',
  groups: ['mcp-admins'],
};
export const MEMBER: MeResponse = {
  userId: 'u2',
  name: 'Daniel Okafor',
  role: 'member',
  groups: ['developers'],
};

/** Services of a person, `waiting` of them not connected. */
export const connections = (waiting: number): ConnectionSummary[] =>
  Array.from({ length: waiting + 1 }, (_, i) => ({
    server: `service-${i}`,
    name: `Service ${i}`,
    authKind: 'oauth_user',
    status: i < waiting ? 'missing' : 'ready',
  }));

export const reviews = (count: number): ReviewItem[] =>
  Array.from({ length: count }, (_, i) =>
    reviewItem({ artifact: artifactSummary({ slug: `skill-${i}`, hasPending: true }) }),
  );

const PLATFORM = { slug: 'platform', name: 'Platform' };
/** Folders the person may publish to and does not review. */
export const FOLDERS = [folderView(), folderView({ ...PLATFORM, description: 'Infrastructure' })];

const skill = (name: string, description: string, version: number, rest = {}) =>
  artifactSummary({ slug: name, name, description, version, ...rest });
export const SKILLS = [
  skill('deploy-docker', 'Builds an image, rolls it out and checks that it answers', 4),
  skill('incident-report', 'Writes a report of an incident from the logs and the chat', 2),
  skill('postgres-migrations', 'Plans a migration that the previous version survives', 7, {
    folder: PLATFORM,
  }),
  skill('release-notes', 'Turns the merged changes into notes for the people who upgrade', 1),
];
