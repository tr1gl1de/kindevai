import type { TFunction } from "i18next";
import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { useLocation } from "react-router";
import type { Artifact, ArtifactGroup, ArtifactKind } from "../../api/types";
import { Card } from "../../ui/Card";
import { ContextPanelContent } from "../../ui/ContextPanelSlot";
import { EmptyState, ErrorState } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { Skeleton } from "../../ui/Skeleton";
import { fileHash } from "../telegram/webapp";
import { useArtifacts, useCanDelete, useCanLink } from "./api";
import { ArtifactPreview } from "./ArtifactPreview";
import { FileCard } from "./FileCard";
import "./artifacts.css";

const PLANNING = "planner_";

/** The file being previewed and the button that opened it (focus goes back there). */
export function usePreview() {
  const [open, setOpen] = useState<{ a: Artifact; opener: HTMLElement | null; share?: boolean } | null>(null);
  const show = useCallback((a: Artifact, opener: HTMLElement | null, share?: boolean) => setOpen({ a, opener, share }), []);
  const close = useCallback(() => setOpen(null), []);
  return { open, show, close };
}

/** The files of an AI answer in the plan chat, as cards. */
export function MessageArtifacts({ taskId, files }: { taskId: string; files: Artifact[] }) {
  const { t } = useTranslation();
  const p = usePreview();
  const canLink = useCanLink(taskId, files[0]?.id);
  const canDelete = useCanDelete(taskId);
  return (
    <>
      <ul className="file-cards" aria-label={t("artifacts.answerFiles")}>
        {files.map((a) => (
          <li key={a.id}>
            <FileCard taskId={taskId} a={a} headingLevel={4} canLink={canLink} canDelete={canDelete} onPreview={p.show} />
          </li>
        ))}
      </ul>
      {p.open && <ArtifactPreview taskId={taskId} a={p.open.a} opener={p.open.opener} share={p.open.share} canDelete={canDelete} onClose={p.close} />}
    </>
  );
}

/** The artifacts panel of a task in the shell's context panel (KIN-136 slot; after the page on phones and in Telegram). */
export function TaskArtifactsPanel({ taskId, stepTitles }: { taskId: string; stepTitles?: Record<string, string> }) {
  return (
    <ContextPanelContent>
      <ArtifactsPanel taskId={taskId} stepTitles={stepTitles} />
    </ContextPanelContent>
  );
}

/** All files of the task's attempts, newest attempt first, filterable by kind, each with preview and download. */
export function ArtifactsPanel({ taskId, stepTitles = {} }: { taskId: string; stepTitles?: Record<string, string> }) {
  const { t } = useTranslation();
  const q = useArtifacts(taskId);
  const [kind, setKind] = useState<ArtifactKind | "">("");
  const p = usePreview();
  const groups = q.data?.groups ?? [];
  const canLink = useCanLink(taskId, groups[0]?.artifacts[0]?.id);
  const canDelete = q.data?.canDelete === true;
  const kinds = [...new Set(groups.flatMap((g) => g.artifacts.map((a) => a.kind)))];
  // KIN-134: a Telegram link to a file (#file-<id>) opens its preview once, when the list has it.
  const hash = useLocation().hash;
  const linked = useRef(false);
  const { show } = p;
  const data = q.data;
  useEffect(() => {
    if (linked.current || !data || !hash.startsWith(fileHash(""))) return;
    const a = data.groups.flatMap((g) => g.artifacts).find((x) => fileHash(x.id) === hash);
    if (!a) return;
    linked.current = true;
    show(a, null);
  }, [hash, data, show]);
  const shown = groups
    .map((g) => ({ ...g, artifacts: kind ? g.artifacts.filter((a) => a.kind === kind) : g.artifacts }))
    .filter((g) => g.artifacts.length > 0);

  let body;
  if (q.isPending) body = <Skeleton variant="text" />;
  else if (q.isError) body = <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />;
  else if (groups.length === 0) {
    body = (
      <EmptyState title={t("artifacts.emptyTitle")} level={3}>
        <p className="muted small">{t("artifacts.emptyText")}</p>
      </EmptyState>
    );
  } else {
    body = (
      <>
        {kinds.length > 1 && (
          <div className="field artifact-filter">
            <label htmlFor={`artifact-kind-${taskId}`}>{t("artifacts.filter")}</label>
            <select id={`artifact-kind-${taskId}`} value={kind} onChange={(e) => setKind(e.target.value as ArtifactKind | "")}>
              <option value="">{t("artifacts.allKinds")}</option>
              {kinds.map((k) => (
                <option key={k} value={k}>
                  {t(`artifacts.kinds.${k}`)}
                </option>
              ))}
            </select>
          </div>
        )}
        {shown.map((g) => (
          <section key={`${g.stepId}/${g.fence}`} className="artifact-group" aria-label={groupLabel(t, g, stepTitles)}>
            <h3 className="artifact-group-title">{groupLabel(t, g, stepTitles)}</h3>
            <ul className="file-cards">
              {g.artifacts.map((a) => (
                <li key={a.id}>
                  <FileCard taskId={taskId} a={a} headingLevel={4} canLink={canLink} canDelete={canDelete} onPreview={p.show} />
                </li>
              ))}
            </ul>
          </section>
        ))}
      </>
    );
  }
  return (
    <Card title={t("artifacts.title")} className="artifacts-panel">
      {body}
      {p.open && <ArtifactPreview taskId={taskId} a={p.open.a} opener={p.open.opener} share={p.open.share} canDelete={canDelete} onClose={p.close} />}
    </Card>
  );
}

/** KIN-186: by the step's title (the latest execution's steps); an older execution's step by its attempt only, never by ID. */
function groupLabel(t: TFunction, g: ArtifactGroup, stepTitles: Record<string, string>): string {
  if (g.messageId || g.stepId.startsWith(PLANNING)) return t("artifacts.groupChat");
  const step = stepTitles[g.stepId];
  return step ? t("artifacts.groupStep", { step, attempt: g.fence }) : t("artifacts.groupAttempt", { attempt: g.fence });
}
