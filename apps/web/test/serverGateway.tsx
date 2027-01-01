import {
  SetSecretRequest,
  SetStatusRequest,
  UpdateServerRequest,
  type AdminTool,
  type AuthInput,
  type ServerView,
} from '@mcp/contracts';
import { screen, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import type { ReactNode } from 'react';
import { ServerPage } from '@/admin/servers/ServerPage.tsx';
import { queryKeys } from '@/api/queries.ts';
import { serverView, userSummary } from './fixtures.ts';
import { errorResponse, server } from './msw/handlers.ts';
import { renderWithApp } from './setup.ts';

export const ANNA = '11111111-1111-4111-8111-111111111111';
export const PATH = '/api/servers/gitea';
const SOMEONE = 'Someone else changed this server meanwhile';

/** Where the secret of a server goes: the gateway clears it when this changes. */
function destination({ auth, url }: { auth: AuthInput; url: string }) {
  if (auth.kind === 'shared_secret') return ['shared', url].join(' ');
  if (auth.kind !== 'oauth_user') return auth.kind;
  const { tokenUrl, revokeUrl, clientId } = auth.oauth;
  return ['oauth', tokenUrl, revokeUrl, clientId].join(' ');
}

/** The page of a server over a gateway that keeps it and refuses an edit of another version. */
export function mountServer({
  view = {},
  tools = [],
  search,
  beside,
}: {
  view?: Partial<ServerView>;
  tools?: AdminTool[];
  search: string;
  /** What else of the product is on the screen. */
  beside?: ReactNode;
}) {
  const sent: UpdateServerRequest[] = [];
  /** What was asked for, in turn. */
  const log: string[] = [];
  const gateway = {
    view: serverView({ version: 0, lastSyncAt: '2026-12-24T10:00:00Z', ...view }),
    /** What somebody else does, or the gateway itself. */
    change: (over: Partial<ServerView>) => {
      const { version } = gateway.view;
      gateway.view = {
        ...gateway.view,
        ...(version !== undefined && { version: version + 1 }),
        ...over,
      };
    },
    save: ({ version, ...fields }: UpdateServerRequest) => {
      if (version !== undefined && version !== gateway.view.version) {
        return errorResponse(409, 'server_conflict', 'server "gitea" was changed meanwhile');
      }
      const moved = destination(fields) !== destination(gateway.view);
      gateway.change({ ...fields, ...(moved && { secretSet: false }) });
      return HttpResponse.json(gateway.view);
    },
  };
  server.use(
    http.get('/api/groups/known', () => HttpResponse.json(['dev', 'ops'])),
    http.get('/api/groups', () => HttpResponse.json([])),
    http.get('/api/users', () => HttpResponse.json([userSummary({ id: ANNA })])),
    http.get(PATH, () => {
      log.push('read');
      return HttpResponse.json(gateway.view);
    }),
    http.get(`${PATH}/tools`, () => HttpResponse.json(tools)),
    http.post(`${PATH}/status`, async ({ request }) => {
      gateway.change(SetStatusRequest.parse(await request.json()));
      return new HttpResponse(null, { status: 204 });
    }),
    http.put(`${PATH}/secret`, async ({ request }) => {
      log.push('secret');
      const { secret } = SetSecretRequest.parse(await request.json());
      gateway.change({ secretSet: secret !== null });
      return new HttpResponse(null, { status: 204 });
    }),
    http.put(PATH, async ({ request }) => {
      log.push('settings');
      const body = UpdateServerRequest.parse(await request.json());
      sent.push(body);
      return gateway.save(body);
    }),
  );
  const app = renderWithApp(
    [
      { path: '/admin/servers/:slug', element: [beside, <ServerPage key="page" />] },
      { path: '/admin/servers', element: <h1>The list</h1> },
    ],
    { route: `/admin/servers/gitea${search}` },
  );
  const refresh = () => app.queryClient.invalidateQueries({ queryKey: queryKeys.servers });
  return { ...app, gateway, sent, log, refresh };
}
export type ServerApp = ReturnType<typeof mountServer>;

/** Answers the next edits of the server in turn; then the gateway does. */
export const answerPut = (...answers: (() => Response)[]) => {
  const left = [...answers];
  server.use(http.put(PATH, () => left.shift()?.()));
};

export const isOff = (button: HTMLElement) =>
  button.getAttribute('aria-disabled') === 'true' || button.hasAttribute('disabled');

/** What tells of somebody else's change. */
export const changedBar = async () => {
  const alert = (await screen.findByText(SOMEONE)).closest<HTMLElement>('[role="alert"]');
  return within(alert!);
};
export const noChangedBar = () => screen.queryByText(SOMEONE) === null;

export const tabLink = (name: RegExp | string) =>
  within(screen.getByRole('navigation', { name: 'Parts of the server' })).getByRole('link', {
    name,
  });
