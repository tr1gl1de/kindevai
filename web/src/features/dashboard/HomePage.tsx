import { Suspense, useCallback, useContext, useState } from "react";
import { useTranslation } from "react-i18next";
import { useLocation, useNavigate } from "react-router";
import type { Me } from "../../api/types";
import { MainChatInPanelContext, canChat } from "../projectChat/panel";
import { useProjects } from "../projects/queries";
import { useTelegramLaunch } from "../telegram/TelegramContext";
import { Segmented } from "../../ui/Segmented";
import { Skeleton } from "../../ui/Skeleton";
import { useMediaQuery } from "../../ui/useMediaQuery";
import { ChunkErrorBoundary } from "../../app/ChunkErrorBoundary";
import { page } from "../../app/page";
import "./home.css";

const OverviewPage = page(() => import("./OverviewPage"), "OverviewPage", { core: true });
// KIN-657: the chat is not in the first load: only this frame of it is.
const OrchestratorChat = page(() => import("../projectChat/OrchestratorChat"), "OrchestratorChat");

type View = "chat" | "overview";
const key = (userId: string) => `kindevai.home.${userId}`;

function keptView(userId: string): View | null {
  try {
    const v = window.sessionStorage.getItem(key(userId));
    return v === "chat" || v === "overview" ? v : null;
  } catch {
    return null;
  }
}

/**
 * "/" (KIN-657). Where the shell's right panel holds the chat over all projects, it is the Overview. Elsewhere, for who
 * manages a project, the chat and the Overview stand side by side as two views: on a phone and in the Mini App the chat
 * comes first. The view last picked stays while the app is open.
 */
export function HomePage({ me }: { me: Me }) {
  return useContext(MainChatInPanelContext) ? <OverviewPage /> : <Home me={me} />;
}

function Home({ me }: { me: Me }) {
  const { t } = useTranslation();
  const telegram = useTelegramLaunch() !== null;
  const phone = useMediaQuery("(max-width: 1023.98px)") || telegram;
  const projects = useProjects();
  const [gone, setGone] = useState(false);
  // A way in may name the view: "All projects" from a project's chat (state), or a link with ?view=.
  const { state, search, hash, key: visit } = useLocation();
  const navigate = useNavigate();
  const asked = (state as { view?: unknown } | null)?.view === "chat" ? "chat" : new URLSearchParams(search).get("view");
  const [kept, setKept] = useState<View | null>(() => (asked === "chat" || asked === "overview" ? asked : keptView(me.id)));
  // The tab "Chat" pressed while "/" already stands.
  const [seen, setSeen] = useState(visit);
  if (visit !== seen) {
    setSeen(visit);
    if (asked === "chat" || asked === "overview") setKept(asked);
  }
  const pick = (next: View) => {
    setKept(next);
    // What a way in named is spent: left in the address it would beat this pick on a reload or on Back.
    const rest = new URLSearchParams(search);
    rest.delete("view");
    void navigate({ search: rest.toString(), hash }, { replace: true, state: null });
    try {
      window.sessionStorage.setItem(key(me.id), next);
    } catch {
      // storage blocked: the choice lasts while the page does
    }
  };
  const onUnavailable = useCallback(() => setGone(true), []);
  if (projects.isPending) return <Skeleton variant="page" />;
  if (gone || !projects.data?.some(canChat)) return <OverviewPage />;
  const view = kept ?? (phone ? "chat" : "overview");
  return (
    <>
      <Segmented hideLegend fill className="home-views" label={t("overview.home.label")} value={view} onChange={pick}
        options={[{ value: "chat", label: t("overview.home.chat") }, { value: "overview", label: t("overview.home.overview") }]} />
      {view === "overview" ? <OverviewPage /> : (
        <div className="home-chat">
          <h1 className="visually-hidden">{t("overview.home.chat")}</h1>
          <ChunkErrorBoundary>
            <Suspense fallback={<Skeleton variant="card" />}>
              <OrchestratorChat projectId={null} userId={me.id} screen onUnavailable={onUnavailable} />
            </Suspense>
          </ChunkErrorBoundary>
        </div>
      )}
    </>
  );
}
