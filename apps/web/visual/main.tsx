// The entry of the screenshot checks: the providers of src/main.tsx around single pages, without
// the app's menu, sign-in or server; under /shell the app itself. Never part of a product build.
// Must stay first, as in src/main.tsx: turns Zod JIT off before @mcp/contracts creates its schemas.
import '@/zod-config.ts';
import { CSPProvider } from '@base-ui/react/csp-provider';
import { QueryClientProvider } from '@tanstack/react-query';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import {
  createBrowserRouter,
  Navigate,
  Outlet,
  RouterProvider,
  type RouteObject,
} from 'react-router';
import { AuditPage } from '@/admin/audit/AuditPage.tsx';
import { CallsPage } from '@/admin/calls/CallsPage.tsx';
import { FolderPage } from '@/admin/folders/FolderPage.tsx';
import { GroupsPage } from '@/admin/groups/GroupsPage.tsx';
import { AddServerPage } from '@/admin/servers/AddServerPage.tsx';
import { ServerPage } from '@/admin/servers/ServerPage.tsx';
import { ServersPage } from '@/admin/servers/ServersPage.tsx';
import { TeamSkillsPage } from '@/admin/teamSkills/TeamSkillsPage.tsx';
import { PersonPage } from '@/admin/users/PersonPage.tsx';
import { ServiceAccountPage } from '@/admin/users/ServiceAccountPage.tsx';
import { ServiceAccountsPage } from '@/admin/users/ServiceAccountsPage.tsx';
import { UsersPage } from '@/admin/users/UsersPage.tsx';
import { createQueryClient } from '@/api/queryClient.ts';
import { routes } from '@/app/routes.tsx';
import { AccessPage } from '@/artifacts/AccessPage.tsx';
import { ArtifactListPage } from '@/artifacts/ArtifactListPage.tsx';
import { ArtifactPage } from '@/artifacts/ArtifactPage.tsx';
import { DiffPage } from '@/artifacts/DiffPage.tsx';
import { HistoryPage } from '@/artifacts/HistoryPage.tsx';
import { AuthProvider } from '@/auth/AuthProvider.tsx';
import { LinkLogin } from '@/auth/LinkLogin.tsx';
import { RequireAuth } from '@/auth/RequireAuth.tsx';
import { Toaster } from '@/components/Toaster.tsx';
import { EditorPage } from '@/editor/EditorPage.tsx';
import { FoldersPage } from '@/folders/FoldersPage.tsx';
import { HomePage } from '@/home/HomePage.tsx';
import { applyTheme } from '@/lib/theme.ts';
import { ConsentPage } from '@/oauth/ConsentPage.tsx';
import { OAuthErrorPage } from '@/oauth/OAuthErrorPage.tsx';
import { OverviewPage } from '@/overview/OverviewPage.tsx';
import { ReviewPage } from '@/reviews/ReviewPage.tsx';
import { ReviewsPage } from '@/reviews/ReviewsPage.tsx';
import { MySkillsPage } from '@/skillset/MySkillsPage.tsx';
import { SubagentEditorPage } from '@/subagents/SubagentEditorPage.tsx';
import { TokensPage } from '@/tokens/TokensPage.tsx';
import { ToolsPage } from '@/tools/ToolsPage.tsx';
import { Gallery } from './Gallery.tsx';
import { OpenPopup } from './OpenPopup.tsx';
import './visual.css';

const root = document.getElementById('root');
if (!root) throw new Error('#root is missing in index.html');

applyTheme();

const SHELL = '/shell';

/** The room a page has in the app. */
const frame = (
  <div className="mx-auto max-w-[1180px] px-6 py-10 max-md:px-4">
    <Outlet />
  </div>
);

// A page is added under its real path.
const pages: RouteObject[] = [
  {
    element: frame,
    children: [
      { path: '/gallery', element: <Gallery /> },
      { path: '/admin', element: <OverviewPage /> },
      { path: '/admin/servers', element: <ServersPage /> },
      { path: '/admin/servers/:slug', element: <ServerPage /> },
      { path: '/admin/calls', element: <CallsPage /> },
      { path: '/admin/audit', element: <AuditPage /> },
      { path: '/admin/users', element: <UsersPage /> },
      { path: '/admin/service-accounts', element: <ServiceAccountsPage /> },
      { path: '/admin/groups', element: <GroupsPage /> },
      { path: '/admin/baselines', element: <TeamSkillsPage /> },
      { path: '/catalog', element: <ToolsPage /> },
      { path: '/skills', element: <ArtifactListPage kind="skill" /> },
      { path: '/subagents', element: <ArtifactListPage kind="subagent" /> },
      { path: '/my-skills', element: <MySkillsPage /> },
    ],
  },
  {
    // They ask who the person is, or for the address of the gateway, which comes with that. Who is
    // signed out gets the sign-in page in their place; that one and the next two have no frame.
    element: (
      <AuthProvider>
        <LinkLogin />
      </AuthProvider>
    ),
    children: [
      { path: '/login', element: <Navigate to="/" replace /> },
      { path: '/consent/error', element: <OAuthErrorPage /> },
      {
        element: <RequireAuth />,
        children: [
          { path: '/consent', element: <ConsentPage /> },
          {
            element: frame,
            children: [
              { path: '/', element: <HomePage /> },
              { path: '/tokens', element: <TokensPage /> },
              { path: '/folders', element: <FoldersPage /> },
              { path: '/skills/new', element: <EditorPage /> },
              { path: '/skills/:slug/edit', element: <EditorPage /> },
              { path: '/skills/:slug', element: <ArtifactPage kind="skill" /> },
              { path: '/skills/:slug/access', element: <AccessPage kind="skill" /> },
              { path: '/skills/:slug/history', element: <HistoryPage kind="skill" /> },
              { path: '/skills/:slug/diff', element: <DiffPage kind="skill" /> },
              { path: '/subagents/:slug/edit', element: <SubagentEditorPage /> },
              { path: '/subagents/:slug', element: <ArtifactPage kind="subagent" /> },
              { path: '/subagents/:slug/access', element: <AccessPage kind="subagent" /> },
              { path: '/reviews', element: <ReviewsPage /> },
              { path: '/reviews/:kind/:slug', element: <ReviewPage /> },
              { path: '/admin/servers/new', element: <AddServerPage /> },
              { path: '/admin/folders/new', element: <FolderPage /> },
              { path: '/admin/folders/:slug', element: <FolderPage /> },
              { path: '/admin/users/:id', element: <PersonPage /> },
              { path: '/admin/service-accounts/:id', element: <ServiceAccountPage /> },
            ],
          },
        ],
      },
    ],
  },
  // Framed by the gallery: one open popup in a window of its own.
  { path: '/gallery/open/:name', element: <OpenPopup /> },
];

// The app reads its addresses without the prefix, so its menu is the real one: /shell/skills.
const router = window.location.pathname.startsWith(`${SHELL}/`)
  ? createBrowserRouter(routes, { basename: SHELL })
  : createBrowserRouter(pages);

const queryClient = createQueryClient();

createRoot(root).render(
  <StrictMode>
    <CSPProvider disableStyleElements>
      <QueryClientProvider client={queryClient}>
        <RouterProvider router={router} />
        <Toaster />
      </QueryClientProvider>
    </CSPProvider>
  </StrictMode>,
);
