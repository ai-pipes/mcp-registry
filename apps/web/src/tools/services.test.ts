import type { CatalogServer, CatalogTool, ConnectionSummary } from '@mcp/contracts';
import { describe, expect, it } from 'vite-plus/test';
import {
  findServices,
  toolKind,
  toServices,
  type Found,
  type Service,
  type ServiceState,
  type Show,
  type ToolKind,
} from './services.ts';

const tool = (ref: string, over: Partial<CatalogTool> = {}): CatalogTool => ({
  ref,
  title: null,
  description: '',
  annotations: {},
  ...over,
});

const server = (slug: string, over: Partial<CatalogServer> = {}): CatalogServer => ({
  slug,
  name: slug,
  description: '',
  tools: [],
  ...over,
});

const connection = (
  slug: string,
  status: ConnectionSummary['status'],
  authKind: ConnectionSummary['authKind'] = 'oauth_user',
): ConnectionSummary => ({ server: slug, name: `${slug} account`, authKind, status });

const service = (slug: string, state: ServiceState, over: Partial<Service> = {}): Service => ({
  slug,
  name: slug,
  description: '',
  tools: [],
  state,
  ...over,
});

const slugs = (found: Found[]) => found.map((f) => f.service.slug);

describe('toServices', () => {
  it('takes the order and the texts from the catalog and the state from the connections', () => {
    const tools = [tool('gitlab.list')];
    const services = toServices(
      [server('gitlab', { name: 'GitLab', description: 'Code', tools }), server('jira')],
      [connection('jira', 'expired', 'pat_user'), connection('gitlab', 'ready')],
    );
    expect(services).toEqual([
      {
        slug: 'gitlab',
        name: 'GitLab',
        description: 'Code',
        tools,
        state: 'ready',
        authKind: 'oauth_user',
      },
      {
        slug: 'jira',
        name: 'jira',
        description: '',
        tools: [],
        state: 'expired',
        authKind: 'pat_user',
      },
    ]);
  });

  it('calls a service without a connection shared', () => {
    const services = toServices([server('docs')], []);
    expect(services).toEqual([service('docs', 'shared')]);
    expect(services[0]).not.toHaveProperty('authKind');
  });

  it('does not know the state while the connections are not loaded', () => {
    expect(toServices([server('docs')], undefined)).toEqual([service('docs', 'unknown')]);
  });

  it('keeps a connection without a catalog row, after the catalog, its tools not known', () => {
    const services = toServices([server('docs')], [connection('jira', 'missing')]);
    expect(services).toEqual([
      service('docs', 'shared'),
      {
        slug: 'jira',
        name: 'jira account',
        description: '',
        tools: undefined,
        state: 'missing',
        authKind: 'oauth_user',
      },
    ]);
  });

  it('takes the services from the connections while the catalog is not loaded', () => {
    const services = toServices(undefined, [
      connection('jira', 'ready'),
      connection('gitlab', 'missing', 'pat_user'),
    ]);
    expect(services.map((s) => [s.slug, s.state, s.authKind, s.tools])).toEqual([
      ['jira', 'ready', 'oauth_user', undefined],
      ['gitlab', 'missing', 'pat_user', undefined],
    ]);
  });

  it('has no services when neither answer is loaded', () => {
    expect(toServices(undefined, undefined)).toEqual([]);
  });
});

describe('findServices', () => {
  const states = (['ready', 'shared', 'missing', 'expired', 'unknown'] as const).map((s) =>
    service(s, s),
  );

  it.each<[Show, string[]]>([
    ['', ['ready', 'shared', 'missing', 'expired', 'unknown']],
    ['ready', ['ready', 'shared', 'unknown']],
    ['need', ['missing', 'expired', 'unknown']],
  ])('filters by "%s"', (show, expected) => {
    expect(slugs(findServices(states, '', show))).toEqual(expected);
  });

  const list = tool('gl.list_issues', { title: 'Browse tickets', description: 'Of a project' });
  const merge = tool('gl.merge', { description: 'Accepts a merge request' });
  const gitlab = service('gl', 'ready', {
    name: 'GitLab',
    description: 'Source code',
    tools: [list, merge],
  });
  const wiki = service('wiki', 'shared', { name: 'Wiki', tools: [tool('wiki.read')] });
  const all = [gitlab, wiki];

  it.each(['', '   '])('gives every service with all its tools for the query "%s"', (q) => {
    expect(findServices(all, q, '')).toEqual([
      { service: gitlab, tools: gitlab.tools, matched: false },
      { service: wiki, tools: wiki.tools, matched: false },
    ]);
  });

  it.each([
    ['ref', '  LIST_Issues '],
    ['title', 'browse TICK'],
    ['description', 'of a Project'],
  ])("narrows to the tools found by a tool's %s", (_field, q) => {
    expect(findServices(all, q, '')).toEqual([{ service: gitlab, tools: [list], matched: true }]);
  });

  it.each([
    ['name', ' gitLAB'],
    ['description', 'source CODE'],
  ])("keeps all tools when only the service's %s matches", (_field, q) => {
    expect(findServices(all, q, '')).toEqual([
      { service: gitlab, tools: gitlab.tools, matched: false },
    ]);
  });

  it("finds a service by its slug when no tool's text has it", () => {
    const hub = service('hub-7', 'ready', { name: 'Hub', tools: [merge] });
    expect(findServices([hub, wiki], 'HUB-7', '')).toEqual([
      { service: hub, tools: hub.tools, matched: false },
    ]);
  });

  it('opens a service for its slug only when the query goes on into the name of a tool', () => {
    const issues = tool('gitlab.list_issues');
    const project = tool('gitlab.create_project');
    const own = tool('gitlab.gitlab_version');
    const code = service('gitlab', 'ready', { name: 'Code', tools: [issues, project] });
    const everything = { service: code, tools: code.tools, matched: false };
    expect(findServices([code], 'GitLab', '')).toEqual([everything]);
    expect(findServices([code], 'gitlab.li', '')).toEqual([
      { service: code, tools: [issues], matched: true },
    ]);
    expect(findServices([code], 'list_', '')).toEqual([
      { service: code, tools: [issues], matched: true },
    ]);
    // The tool's own name has it too.
    const named = service('gitlab', 'ready', { name: 'Code', tools: [issues, own] });
    expect(findServices([named], 'gitlab', '')).toEqual([
      { service: named, tools: [own], matched: true },
    ]);
  });

  it('lists only the tools that match when the text of the service matches too', () => {
    const search = tool('gl.search', { description: 'Finds source files' });
    const code = service('gl', 'ready', { description: 'Source code', tools: [merge, search] });
    expect(findServices([code], 'source', '')).toEqual([
      { service: code, tools: [search], matched: true },
    ]);
  });

  it.each(['gitlab source', 'gl source', 'list_issues browse', 'tickets of a'])(
    'does not match "%s" across two fields',
    (q) => {
      expect(findServices(all, q, '')).toEqual([]);
    },
  );

  it('searches a service whose tools are not known, and leaves them not known', () => {
    const jira = service('jira', 'missing', { tools: undefined });
    expect(findServices([jira], 'jir', '')).toEqual([
      { service: jira, tools: undefined, matched: false },
    ]);
    expect(findServices([jira], '', '')[0]?.tools).toBeUndefined();
    expect(findServices([jira], 'merge', '')).toEqual([]);
  });

  it('applies the search and the filter together', () => {
    expect(findServices(all, 'wiki', 'need')).toEqual([]);
    expect(slugs(findServices(all, 'wiki', 'ready'))).toEqual(['wiki']);
  });
});

describe('toolKind', () => {
  it.each<[CatalogTool['annotations'], ToolKind]>([
    [{ destructiveHint: true }, 'deletes'],
    [{ destructiveHint: true, readOnlyHint: true }, 'deletes'],
    [{ readOnlyHint: true }, 'reads'],
    [{ readOnlyHint: true, destructiveHint: false }, 'reads'],
    [{ readOnlyHint: false }, 'changes'],
    [{}, 'changes'],
  ])('reads %o as %s', (annotations, kind) => {
    expect(toolKind(tool('a.b', { annotations }))).toBe(kind);
  });
});
