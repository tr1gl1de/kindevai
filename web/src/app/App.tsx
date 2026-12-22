import { Suspense, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Navigate, Route, Routes, useLocation, useParams } from "react-router";
import { useMe, useSetupStatus } from "../features/identity/api";
import { ErrorState } from "../ui/feedback";
import { useShownData } from "../ui/stale";
import { NotifyProvider } from "../ui/notify";
import { PageMotion } from "../ui/motion/PageMotion";
import { Skeleton } from "../ui/Skeleton";
import { AppShell } from "./AppShell";
import { DocumentTitle } from "./documentTitle";
import { navPageOf, navPath } from "./navigation";
import { page } from "./page";
import { ChunkErrorBoundary } from "./ChunkErrorBoundary";
import { StepUpHost } from "./StepUpHost";
import { StaleNotices } from "./StaleNotice";
import { tidyDrafts } from "../features/request/forget";
import { TelegramContext, useTelegramLaunch } from "../features/telegram/TelegramContext";
import { rememberSignedOut, SignedOut } from "../features/identity/signedOutGate";
import { startTarget, type TelegramLaunch } from "../features/telegram/webapp";
import { useWorkbenchFlag } from "../features/workbench/flag";
import { useMediaQuery } from "../ui/useMediaQuery";

const AcceptInvitePage = page(() => import("../features/identity/AcceptInvitePage"), "AcceptInvitePage");
const RecoverPage = page(() => import("../features/identity/RecoverPage"), "RecoverPage");
const SetupWizard = page(() => import("../features/identity/SetupWizard"), "SetupWizard");
const ForcedPasswordChange = page(() => import("../features/identity/ForcedPasswordChange"), "ForcedPasswordChange");
/**
 * The chunk error boundary resets on a new page; the tabs of one project page (KIN-160, `/projects/:id/<tab>`) are one
 * page, so switching tabs keeps it mounted (unsaved-changes guard, focus on the section heading). So are the pages of a
 * layout (KIN-271): its navigation stays on screen, and SectionPages resets the page inside it.
 */
const boundaryKey = (path: string) => {
  const item = navPageOf(path);
  if (item === "settings" && path !== navPath.settings) return "settings";
  if (/^\/(inbox|approvals|blockers|alerts)$/.test(path)) return item;
  return path.replace(/^(\/projects\/[^/]+)\/[^/]+$/, "$1");
};

// The start page: its strings are in the core catalogue (src/i18n/core.ts), so it does not wait for the rest.
const OverviewPage = page(() => import("../features/dashboard/OverviewPage"), "OverviewPage", { core: true });
const ProjectPage = page(() => import("../features/projects/ProjectPage"), "ProjectPage");
const ProjectsPage = page(() => import("../features/projects/ProjectsPage"), "ProjectsPage");
const AccountPage = page(() => import("../features/identity/AccountPage"), "AccountPage");
const SecurityPage = page(() => import("../features/identity/SecurityPage"), "SecurityPage");
const UsersPage = page(() => import("../features/identity/UsersPage"), "UsersPage");
const AuditPage = page(() => import("../features/audit/AuditPage"), "AuditPage");
const ReviewPage = page(() => import("../features/audit/ReviewPage"), "ReviewPage"); // KIN-199
const ApprovalPage = page(() => import("../features/approvals/ApprovalPage"), "ApprovalPage");
const ApprovalsPage = page(() => import("../features/approvals/ApprovalsPage"), "ApprovalsPage");
const TaskPage = page(() => import("../features/tasks/TaskPage"), "TaskPage");
const RevisionPage = page(() => import("../features/tasks/RevisionPage"), "RevisionPage");
const BoardPage = page(() => import("../features/tracker/board/BoardPage"), "BoardPage"); // KIN-245
const BoardRedirectPage = page(() => import("../features/tracker/board/BoardPage"), "BoardRedirectPage");
const BlockersPage = page(() => import("../features/blockers/BlockersPage"), "BlockersPage"); // KIN-247
const QueuesPage = page(() => import("../features/queues/QueuesPage"), "QueuesPage");
const IssuePage = page(() => import("../features/tracker/issue/IssuePage"), "IssuePage"); // KIN-246
const TasksPage = page(() => import("../features/tasks/TasksPage"), "TasksPage");
const AlertsPage = page(() => import("../features/alerts/AlertsPage"), "AlertsPage");
const MachinesPage = page(() => import("../features/machines/MachinesPage"), "MachinesPage"); // KIN-275
const MachinePage = page(() => import("../features/machines/MachinePage"), "MachinePage");
const OldMachineAddress = page(() => import("../features/machines/OldMachineAddress"), "OldMachineAddress");
const AddServerPage = page(() => import("../features/servers/AddServerPage"), "AddServerPage");
const GHRunnersPage = page(() => import("../features/ghRunners/GHRunnersPage"), "GHRunnersPage"); // KIN-219
const GHRunnerPage = page(() => import("../features/ghRunners/GHRunnerPage"), "GHRunnerPage");
const GHDeployPage = page(() => import("../features/ghRunners/DeployPage"), "DeployPage"); // KIN-220
const ServerPolicyPage = page(() => import("../features/ghRunners/ServerPolicyPage"), "ServerPolicyPage"); // KIN-220
const NetworkPage = page(() => import("../features/network/NetworkPage"), "NetworkPage");
const AgentsPage = page(() => import("../features/agents/AgentsPage"), "AgentsPage");
const StoragePage = page(() => import("../features/runners/StoragePage"), "StoragePage");
const IntegrationsPage = page(() => import("../features/integrations/IntegrationsPage"), "IntegrationsPage");
const MaintenancePage = page(() => import("../features/maintenance/MaintenancePage"), "MaintenancePage");
const SetupGuidePage = page(() => import("../features/setup/SetupGuidePage"), "SetupGuidePage");
const InboxLayout = page(() => import("../features/inbox/InboxLayout"), "InboxLayout"); // KIN-274
const InboxPage = page(() => import("../features/inbox/InboxPage"), "InboxPage");
const SettingsPage = page(() => import("../features/settings/SettingsPage"), "SettingsPage");
const SettingsLayout = page(() => import("../features/settings/SettingsLayout"), "SettingsLayout");
// KIN-391: the hybrid shell, an opt-in preview (KIN-401); its own chunk, so the first visit does not carry it.
const Workbench = page(() => import("../features/workbench/Workbench"), "Workbench");
const TaskDesk = page(() => import("../features/workbench/TaskDesk"), "TaskDesk"); // KIN-393: the task without code
const TaskChatRoute = page(() => import("../features/taskChat/TaskChatScreen"), "TaskChatRoute"); // KIN-428: the task chat as a screen
const TalkScreen = page(() => import("../features/workbench/TalkScreen"), "TalkScreen"); // KIN-395: the talk as a screen
const PageNotFound = page(() => import("./PageNotFound"), "PageNotFound");
const LinkConfirmPage = page(() => import("../features/telegram/LinkConfirmPage"), "LinkConfirmPage");
const StartRedirect = page(() => import("../features/telegram/StartRedirect"), "StartRedirect", { core: true }); // KIN-249
const TelegramWebLoginPage = page(() => import("../features/telegram/TelegramWebLoginPage"), "TelegramWebLoginPage");
const TelegramSettingsPage = page(() => import("../features/telegram/TelegramSettingsPage"), "TelegramSettingsPage");

/**
 * The talk as a screen where there is no right panel to hold it (narrower than 1024 px, whatever the frame); where there
 * is one, its address leads to the task (KIN-395, KIN-399).
 */
function TalkRoute({ userId }: { userId: string }) {
  const wide = useMediaQuery("(min-width: 1024px)");
  const tg = useTelegramLaunch();
  return wide && !tg ? <Navigate to=".." relative="path" replace /> : <TalkScreen userId={userId} />;
}

/** Shown while a page's chunk or the signed-in user loads: a page-shaped skeleton, never a focusable "Loading…". */
const Waiting = () => (
  <main id="main" className="center">
    <Skeleton variant="page" />
  </main>
);

/**
 * Gate: setup wizard → sign-in → application, with loading and error states for each step. Inside the Telegram
 * Mini App (telegram launch data present) sign-in uses Telegram, and startapp links open the invitation or the
 * Link Telegram confirmation first.
 */
export function App({ telegram = null }: { telegram?: TelegramLaunch | null }) {
  return (
    <TelegramContext.Provider value={telegram}>
      <StaleNotices>
        <NotifyProvider>
          <StepUpHost />
          {!telegram && <DocumentTitle />}
          <ChunkErrorBoundary>
            <Suspense fallback={<Waiting />}>
              <Gate />
            </Suspense>
          </ChunkErrorBoundary>
        </NotifyProvider>
      </StaleNotices>
    </TelegramContext.Provider>
  );
}

function Gate() {
  const { t } = useTranslation();
  const setup = useSetupStatus();
  const me = useMe(setup.data?.setupRequired === false);
  // KIN-574: what was read once stays when reading it again fails; signed out is an answer too.
  useShownData(setup); // old answers are marked as such
  useShownData(me);
  const who = me.data?.id;
  useEffect(() => tidyDrafts(who), [who]); // KIN-369: however they signed in
  useEffect(() => rememberSignedOut(me.data), [me.data]); // KIN-605
  const location = useLocation();
  const tg = useTelegramLaunch();
  const [startDone, setStartDone] = useState(false);
  // KIN-391/395: the hybrid behind its flag. From 1024 px outside Telegram the workbench; on phones and in the Mini App the
  // classic frame with its bottom bar, and the same screens one at a time: list, task, talk.
  const hybrid = useWorkbenchFlag();
  // The frame is chosen by the width the app opened at, never swapped while it runs: a page that crosses 1024 px (a window
  // resized, a tablet turned) keeps its state, and each frame lays itself out for any width (KIN-399).
  const [desktop] = useState(() => typeof window.matchMedia === "function" && window.matchMedia("(min-width: 1024px)").matches);
  const target = tg && !startDone ? startTarget(tg.startParam) : null;

  // Invitation links are for people without an account: no setup or session checks apply.
  if (location.pathname === "/invite") return <AcceptInvitePage />;
  // Telegram Login returns here (KIN-148); the page signs in or links, then leaves.
  if (location.pathname === "/login/telegram" && !tg) return <TelegramWebLoginPage />;
  // Owner recovery links (printed by `ai-platform recover-owner`) are for an Owner who cannot sign in.
  if (location.pathname === "/recover") return <RecoverPage />;
  if (tg && target?.kind === "invite")
    return <AcceptInvitePage telegramToken={target.token} onDone={() => setStartDone(true)} />;
  if (tg && target?.kind === "link") return <LinkConfirmPage initData={tg.initData} onDone={() => setStartDone(true)} />;

  if (setup.isPending || (setup.data?.setupRequired === false && me.isPending)) {
    return <Waiting />;
  }
  const failed = setup.isError && !setup.data ? setup : me.isError && me.data === undefined ? me : null;
  if (failed) {
    return (
      <main id="main" className="center">
        <ErrorState message={t("app.unreachable")} onRetry={() => void failed.refetch()} />
      </main>
    );
  }
  if (setup.data?.setupRequired) return <SetupWizard />;
  if (!me.data) return <SignedOut initData={tg?.initData} fallback={<Waiting />} />;
  if (me.data.mustChangePassword) return <ForcedPasswordChange />;
  if (target) return <StartRedirect target={target} onDone={() => setStartDone(true)} />;

  const pageId = boundaryKey(location.pathname);
  // A new person gets their own remembered panels and tabs (key).
  const ide = hybrid && desktop && !tg;
  const Shell = ide ? Workbench : AppShell;
  return (
    <Shell key={me.data.id} me={me.data}>
      <PageMotion id={pageId}>
        <ChunkErrorBoundary key={pageId}>
          <Suspense fallback={<Skeleton variant="page" />}>
            <Routes>
              <Route path="/" element={<OverviewPage />} />
              <Route path="/projects" element={<ProjectsPage me={me.data} />} />
              <Route path="/projects/:id" element={<ProjectPage me={me.data} />} />
              <Route path="/projects/:id/:tab" element={<ProjectPage me={me.data} />} />
              <Route path="/projects/:id/board" element={<BoardPage me={me.data} />} />
              <Route path="/projects/:id/youtrack/:issue" element={<BoardPage me={me.data} />} />
              <Route path="/board" element={<BoardRedirectPage isOwner={me.data.role === "owner"} />} />
              <Route path="/issues/:key" element={<IssuePage me={me.data} />} />
              <Route path="/tasks" element={<TasksPage />} />
              <Route path="/tasks/:id" element={hybrid ? <TaskDesk isOwner={me.data.role === "owner"} /> : <TaskPage isOwner={me.data.role === "owner"} />} />
              {/* The workbench has the talk in its right panel: there the address leads to the task. */}
              {/* KIN-401: the classic view has the task's page for the talk's address (a link kept from the preview). */}
              <Route path="/tasks/:id/talk" element={hybrid ? <TalkRoute userId={me.data.id} /> : <TaskTalkAddress />} />
              {/* KIN-428: the task chat as a screen of its own on a phone and in the Mini App; elsewhere it is the task's tab. */}
              <Route path="/tasks/:id/chat" element={<TaskChatRoute hybrid={hybrid} />} />
              <Route path="/tasks/:id/plan/revisions/:n" element={<RevisionPage />} />
              <Route element={<InboxLayout />}>
                <Route path="/inbox" element={<InboxPage />} />
                <Route path="/approvals" element={<ApprovalsPage />} />
                <Route path="/blockers" element={<BlockersPage />} />
                <Route path="/alerts" element={<AlertsPage />} />
              </Route>
              <Route path="/queues" element={<QueuesPage />} />
              <Route path="/approvals/:id" element={<ApprovalPage />} />
              <Route path="/account/security" element={<SecurityPage />} />
              <Route path="/account/notifications" element={<AccountPage />} />
              <Route path="/account/password" element={<Navigate to="/account/security" replace />} />
              {me.data.role === "owner" && (
                <>
                  <Route path="/machines" element={<MachinesPage />} />
                  <Route path="/machines/add" element={<AddServerPage />} />
                  <Route path="/machines/:id" element={<MachinePage />} />
                  <Route path="/machines/:id/policy" element={<ServerPolicyPage />} />
                  <Route path="/servers/*" element={<OldMachineAddress />} />
                  <Route path="/runners/*" element={<OldMachineAddress />} />
                  <Route path="/github-runners" element={<GHRunnersPage />} />
                  <Route path="/github-runners/new" element={<GHDeployPage />} />
                  <Route path="/github-runners/:id" element={<GHRunnerPage />} />
                  <Route path="/agents" element={<AgentsPage />} />
                  <Route path="/settings" element={<SettingsPage />} />
                  {/* The sections keep the addresses they had before the hub: bookmarks, the docs and GitHub's return. */}
                  <Route element={<SettingsLayout />}>
                    <Route path="/setup" element={<SetupGuidePage />} />
                    <Route path="/integrations/github?/callback?" element={<IntegrationsPage />} />
                    <Route path="/settings/telegram" element={<TelegramSettingsPage />} />
                    <Route path="/users" element={<UsersPage />} />
                    <Route path="/network" element={<NetworkPage />} />
                    <Route path="/infrastructure/storage" element={<StoragePage />} />
                    <Route path="/settings/maintenance" element={<MaintenancePage />} />
                    <Route path="/audit" element={<AuditPage />} />
                    <Route path="/audit/review" element={<ReviewPage />} />
                  </Route>
                </>
              )}
              <Route path="*" element={<PageNotFound isOwner={me.data.role === "owner"} />} />
            </Routes>
          </Suspense>
        </ChunkErrorBoundary>
      </PageMotion>
    </Shell>
  );
}

/** The talk's address in the classic view: the task's page, where its work is (KIN-401). */
function TaskTalkAddress() {
  const { id = "" } = useParams();
  const { search, hash } = useLocation();
  return <Navigate to={{ pathname: `/tasks/${encodeURIComponent(id)}`, search, hash }} replace />;
}
