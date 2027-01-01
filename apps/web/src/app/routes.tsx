import { Navigate, Outlet, type RouteObject } from 'react-router';
import { RequireAdmin, RequireAuth } from '@/auth/RequireAuth.tsx';
import { AuthProvider } from '@/auth/AuthProvider.tsx';
import { LinkLogin } from '@/auth/LinkLogin.tsx';
import { AuditPage } from '@/admin/audit/AuditPage.tsx';
import { CallsPage } from '@/admin/calls/CallsPage.tsx';
import { FolderPage } from '@/admin/folders/FolderPage.tsx';
import { TeamSkillsPage } from '@/admin/teamSkills/TeamSkillsPage.tsx';
import { GroupsPage } from '@/admin/groups/GroupsPage.tsx';
import { AddServerPage } from '@/admin/servers/AddServerPage.tsx';
import { ServerPage } from '@/admin/servers/ServerPage.tsx';
import { ServersPage } from '@/admin/servers/ServersPage.tsx';
import { PersonPage } from '@/admin/users/PersonPage.tsx';
import { ServiceAccountPage } from '@/admin/users/ServiceAccountPage.tsx';
import { ServiceAccountsPage } from '@/admin/users/ServiceAccountsPage.tsx';
import { UsersPage } from '@/admin/users/UsersPage.tsx';
import { AccessPage } from '@/artifacts/AccessPage.tsx';
import { ArtifactPage } from '@/artifacts/ArtifactPage.tsx';
import { DiffPage } from '@/artifacts/DiffPage.tsx';
import { HistoryPage } from '@/artifacts/HistoryPage.tsx';
import { ArtifactListPage } from '@/artifacts/ArtifactListPage.tsx';
import { ReviewPage } from '@/reviews/ReviewPage.tsx';
import { ReviewsPage } from '@/reviews/ReviewsPage.tsx';
import { EmptyState } from '@/components/EmptyState.tsx';
import { FoldersPage } from '@/folders/FoldersPage.tsx';
import { HomePage } from '@/home/HomePage.tsx';
import { MySkillsPage } from '@/skillset/MySkillsPage.tsx';
import { ConnectionsRedirect } from '@/tools/ConnectionsRedirect.tsx';
import { ToolsPage } from '@/tools/ToolsPage.tsx';
import { OverviewPage } from '@/overview/OverviewPage.tsx';
import { EditorPage } from '@/editor/EditorPage.tsx';
import { ConsentPage } from '@/oauth/ConsentPage.tsx';
import { OAuthErrorPage } from '@/oauth/OAuthErrorPage.tsx';
import { SubagentEditorPage } from '@/subagents/SubagentEditorPage.tsx';
import { TokensPage } from '@/tokens/TokensPage.tsx';
import { useTheme } from '@/lib/theme.ts';
import { strings } from '@/strings.ts';
import { Layout } from './Layout.tsx';

/** Around every page, with a session or without: one place keeps an open page in step with the theme. */
function Root() {
  useTheme();
  return (
    <AuthProvider>
      <LinkLogin />
    </AuthProvider>
  );
}

/**
 * `/` is Home, the page after a sign-in. Everything sits behind `RequireAuth` (a signed-out visitor
 * sees the login page at the same URL, so `/?loginError=` from the OIDC callback lands on it);
 * `/admin/**` and the access pages are additionally behind `RequireAdmin` (members get "Access denied" and no menu items).
 */
export const routes: RouteObject[] = [
  {
    element: <Root />,
    children: [
      // `/login#link=<code>` is handled by LinkLogin; without a fragment there is nothing to do here.
      { path: 'login', element: <Navigate to="/" replace /> },
      // The server's refusals before any sign-in (`/consent/error?code=`): no session needed.
      { path: 'consent/error', element: <OAuthErrorPage /> },
      {
        element: <RequireAuth />,
        children: [
          { path: 'consent', element: <ConsentPage /> },
          {
            element: <Layout />,
            children: [
              { index: true, element: <HomePage /> },
              { path: 'catalog', element: <ToolsPage /> },
              { path: 'skills', element: <ArtifactListPage kind="skill" /> },
              { path: 'skills/new', element: <EditorPage /> },
              { path: 'skills/:slug', element: <ArtifactPage kind="skill" /> },
              { path: 'skills/:slug/edit', element: <EditorPage /> },
              { path: 'skills/:slug/history', element: <HistoryPage kind="skill" /> },
              { path: 'skills/:slug/diff', element: <DiffPage kind="skill" /> },
              { path: 'subagents', element: <ArtifactListPage kind="subagent" /> },
              { path: 'subagents/new', element: <SubagentEditorPage /> },
              { path: 'subagents/:slug', element: <ArtifactPage kind="subagent" /> },
              { path: 'subagents/:slug/edit', element: <SubagentEditorPage /> },
              { path: 'subagents/:slug/history', element: <HistoryPage kind="subagent" /> },
              { path: 'subagents/:slug/diff', element: <DiffPage kind="subagent" /> },
              {
                element: (
                  <RequireAdmin>
                    <Outlet />
                  </RequireAdmin>
                ),
                children: [
                  { path: 'skills/:slug/access', element: <AccessPage kind="skill" /> },
                  { path: 'subagents/:slug/access', element: <AccessPage kind="subagent" /> },
                ],
              },
              { path: 'folders', element: <FoldersPage /> },
              { path: 'my-skills', element: <MySkillsPage /> },
              { path: 'reviews', element: <ReviewsPage /> },
              { path: 'reviews/:kind/:slug', element: <ReviewPage /> },
              { path: 'connections', element: <ConnectionsRedirect /> },
              { path: 'tokens', element: <TokensPage /> },
              {
                path: 'admin',
                element: (
                  <RequireAdmin>
                    <Outlet />
                  </RequireAdmin>
                ),
                children: [
                  { index: true, element: <OverviewPage /> },
                  { path: 'folders/new', element: <FolderPage /> },
                  { path: 'folders/:slug', element: <FolderPage /> },
                  { path: 'servers', element: <ServersPage /> },
                  { path: 'servers/new', element: <AddServerPage /> },
                  { path: 'servers/:slug', element: <ServerPage /> },
                  { path: 'users', element: <UsersPage /> },
                  { path: 'users/:id', element: <PersonPage /> },
                  { path: 'service-accounts', element: <ServiceAccountsPage /> },
                  { path: 'service-accounts/:id', element: <ServiceAccountPage /> },
                  { path: 'groups', element: <GroupsPage /> },
                  { path: 'baselines', element: <TeamSkillsPage /> },
                  { path: 'calls', element: <CallsPage /> },
                  { path: 'audit', element: <AuditPage /> },
                ],
              },
              { path: '*', element: <EmptyState title={strings.access.notFound} /> },
            ],
          },
        ],
      },
    ],
  },
];
