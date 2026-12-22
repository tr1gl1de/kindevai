import { createContext, useId, useLayoutEffect, useRef, useState, type RefObject, type UIEvent } from "react";
import { useTranslation } from "react-i18next";
import { useLocation, useMatch } from "react-router";
import type { TaskDetail } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Segmented } from "../../ui/Segmented";
import { useTaskDecisions } from "../decisions/api";
import { useProject, useProjects } from "../projects/api";
import { canChat } from "../projectChat/panel";
import { taskChatHash } from "../telegram/webapp";
import { useKept } from "./useKept";

/** True while the task's talk is mounted but hidden behind the project's chat: the page speaks for its decisions then. */
export const TalkHiddenContext = createContext(false);

/** Which conversation the right panel shows beside a task. */
export type TalkSide = "project" | "task";
const isSide = (v: unknown): v is TalkSide => v === "project" || v === "task";

/** Closer to the end than this, a list is at its end and follows what is added (as ui/MessageList). */
const NEAR_PX = 48;

/**
 * KIN-579: what the right panel talks about. On a project's pages it is the project's chat, for those who manage it. On a
 * task's pages they choose between that chat and the talk about the task (the task first; the choice is remembered per
 * person); everyone else has the task's talk only. A link to the task's talk (`#chat`, `/talk`) shows the task until the
 * person chooses again, and leaves what they remember alone. `shown`: the panel is on screen.
 */
export function useRightTalk({ userId, taskId, task, taskPending, projectId, shown }: {
  userId: string; taskId: string | null; task?: TaskDetail; taskPending: boolean; projectId: string | null; shown: boolean;
}) {
  const [kept, setKept] = useKept<TalkSide>("rightTalk", userId, "task", isSide);
  const location = useLocation();
  const talkAddress = useMatch("/tasks/:id/talk");
  const linked = taskId !== null && (location.hash === taskChatHash || talkAddress !== null);
  const [link, setLink] = useState<{ key: string; task: string | null }>({ key: "", task: null });
  if (linked && link.key !== location.key) setLink({ key: location.key, task: taskId });
  const forced = taskId !== null && link.task === taskId;
  if (link.task !== null && link.task !== taskId) setLink({ key: link.key, task: null });

  // While the next task loads, the project of the last one stays: its chat is not taken down and put back.
  const own = task?.task.projectId ?? null;
  const [last, setLast] = useState<string | null>(null);
  if (own !== null && own !== last) setLast(own);
  const chatProject = taskId === null ? projectId : own ?? (taskPending ? last : null);
  const project = useProject(chatProject ?? "", chatProject !== null);
  // The list of projects, mostly read already, knows the role too: the switch is then there with the task, not after it.
  const listed = useProjects().data?.find((p) => p.id === chatProject);
  const info = project.data ?? listed;
  const manages = chatProject !== null && !!info && canChat(info);
  const switchable = taskId !== null && manages;
  const wanted: TalkSide = forced ? "task" : kept;
  const side: TalkSide = taskId === null ? "project" : switchable ? wanted : "task";
  // Not yet known whether there is a choice here: the task's talk waits, so it is not drawn and then pushed down by the
  // switch, and one who last talked with the project types nothing into it by mistake.
  const undecided = taskId !== null && !switchable &&
    (chatProject === null ? wanted === "project" && taskPending : !info && project.errorUpdateCount === 0);

  // The project's chat is read when first shown, and then stays while its project does: words and place are kept.
  const [opened, setOpened] = useState<string | null>(null);
  const showChat = manages && (side === "project" || opened === chatProject);
  if (shown && showChat && opened !== chatProject) setOpened(chatProject);
  if (opened !== null && (!shown || chatProject === null)) setOpened(null);

  return {
    side,
    switchable,
    undecided,
    chatProject: showChat ? chatProject : null,
    projectName: info?.name ?? "",
    /** A project's page whose rights are not read yet: nothing else stands in the panel for that moment. */
    projectPending: taskId === null && projectId !== null && !info && project.isPending,
    /** Whether the project's page shows the chat (the page then offers no "Chat" button). */
    onProjectPage: taskId === null && manages,
    /** The task's talk is on screen nowhere: the page speaks for its decisions. */
    taskTalkHidden: shown && (side === "project" || undecided),
    pick: (next: TalkSide) => {
      setKept(next);
      setLink({ key: location.key, task: null });
    },
  };
}

/**
 * The head of the panel beside a task: the choice, and under it whom the words go to. The task's open decisions are
 * counted on its segment while the project is shown; the page's own cards say them aloud.
 */
export function TalkSwitch({ side, onPick, projectName, task }: {
  side: TalkSide; onPick: (side: TalkSide) => void; projectName: string; task?: TaskDetail;
}) {
  const { t } = useTranslation();
  const who = useId();
  return (
    <div className="wb-talk-head">
      <Segmented hideLegend label={t("workbench.talkWith")} describedBy={who} value={side} onChange={onPick}
        options={[
          { value: "project", label: t("workbench.talkSideProject") },
          { value: "task", label: <>{t("workbench.talkSideTask")}{side === "project" && task && <Waiting d={task} />}</> },
        ]} />
      <h2 id={who} className="wb-talk-who">
        {side === "project" ? t("workbench.talkToProject", { name: projectName }) : t("workbench.talkToTask")}
      </h2>
    </div>
  );
}

const LIVE = ["READY", "AWAITING_APPROVAL", "RUNNING", "VERIFYING", "BLOCKED"];

function Waiting({ d }: { d: TaskDetail }) {
  const { t } = useTranslation();
  const q = useTaskDecisions(d.task.id, LIVE.includes(d.task.state));
  const count = q.data?.decisions.filter((x) => x.state === "open").length ?? 0;
  if (count === 0) return null;
  return (
    <>
      <span className="visually-hidden">, {t("workbench.talkDecisions", { count })}</span>
      <Badge tone="warning" className="nav-count" aria-hidden="true">{count}</Badge>
    </>
  );
}

/**
 * The place each conversation was scrolled to, kept while it is hidden: a browser may forget the scroll of what is not
 * drawn. A list that was at its end goes to the end again, with what came meanwhile.
 */
export function useKeptPlaces(side: TalkSide, project: RefObject<HTMLDivElement | null>, task: RefObject<HTMLDivElement | null>) {
  const places = useRef(new Map<Element, { top: number; end: boolean }>());
  const restored = useRef(side);
  useLayoutEffect(() => {
    if (restored.current === side) return;
    restored.current = side;
    const shown = (side === "project" ? project : task).current;
    for (const [el, at] of places.current) {
      if (!el.isConnected) places.current.delete(el);
      else if (shown?.contains(el)) el.scrollTop = at.end ? el.scrollHeight : at.top;
    }
  });
  return (e: UIEvent) => {
    const el = e.target as Element;
    places.current.set(el, { top: el.scrollTop, end: el.scrollHeight - el.scrollTop - el.clientHeight < NEAR_PX });
  };
}
