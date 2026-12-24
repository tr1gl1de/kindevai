import type { TFunction } from "i18next";
import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { useLocation } from "react-router";
import type { Artifact, ArtifactGroup, ArtifactKind } from "../../api/types";
import { Card } from "../../ui/Card";
import { ContextPanelContent } from "../../ui/ContextPanelSlot";
import { SelectField } from "../../ui/Field";
import { ErrorState } from "../../ui/feedback";
import { errorMessage, useShownData } from "../../ui/errors";
import { closeWhenRefused } from "../../ui/refusal";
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
      <ul className="plain-list stack file-cards" aria-label={t("artifacts.answerFiles")}>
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
export function TaskArtifactsPanel({ taskId, stepTitles, flat }: { taskId: string; stepTitles?: Record<string, string>; flat?: boolean }) {
  return (
    <ContextPanelContent>
      <ArtifactsPanel taskId={taskId} stepTitles={stepTitles} flat={flat} />
    </ContextPanelContent>
  );
}

/** All files of the task's attempts, newest attempt first, filterable by kind, each with preview and download. */
export function ArtifactsPanel({ taskId, stepTitles = {}, flat }: { taskId: string; stepTitles?: Record<string, string>; flat?: boolean }) {
  const { t } = useTranslation();
  const q = useArtifacts(taskId);
  const [kind, setKind] = useState<ArtifactKind | "">("");
  const p = usePreview();
  const data = useShownData(q);
  closeWhenRefused(q, p.open !== null, p.close);
  const groups = data?.groups ?? [];
  const canLink = useCanLink(taskId, groups[0]?.artifacts[0]?.id);
  const canDelete = data?.canDelete === true;
  const kinds = [...new Set(groups.flatMap((g) => g.artifacts.map((a) => a.kind)))];
  // KIN-134: a Telegram link to a file (#file-<id>) opens its preview once, when the list has it.
  const hash = useLocation().hash;
  const linked = useRef(false);
  const { show } = p;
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

  // Nothing is added here by hand: without a file there is no section. Once it had one it stays, so deleting the last
  // one does not drop the focus on the page's body.
  const [had, setHad] = useState(false);
  if (groups.length > 0 && !had) setHad(true);
  if (q.isPending || (data && groups.length === 0 && !had)) return null;

  let body;
  if (!data) body = <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />;
  else {
    body = (
      <>
        {kinds.length > 1 && (
          <div className="artifact-filter">
            <SelectField label={t("artifacts.filter")} measure="full" value={kind} onChange={(e) => setKind(e.target.value as ArtifactKind | "")}>
              <option value="">{t("artifacts.allKinds")}</option>
              {kinds.map((k) => (
                <option key={k} value={k}>
                  {t(`artifacts.kinds.${k}`)}
                </option>
              ))}
            </SelectField>
          </div>
        )}
        {shown.map((g) => (
          <section key={`${g.stepId}/${g.fence}`} className="artifact-group" aria-label={groupLabel(t, g, stepTitles)}>
            <h3 className="artifact-group-title">{groupLabel(t, g, stepTitles)}</h3>
            <ul className="plain-list stack file-cards">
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
    <Card title={t("artifacts.title")} flat={flat} className="artifacts-panel">
      {body}
      {p.open && <ArtifactPreview taskId={taskId} a={p.open.a} opener={p.open.opener} share={p.open.share} canDelete={canDelete} onClose={p.close} />}
    </Card>
  );
}

/** A group's caption: the step's title (never its ID, KIN-184), or just the attempt for a step of an earlier run. */
function groupLabel(t: TFunction, g: ArtifactGroup, stepTitles: Record<string, string>): string {
  if (g.messageId || g.stepId.startsWith(PLANNING)) return t("artifacts.groupChat");
  const title = stepTitles[g.stepId];
  return title ? t("artifacts.groupStep", { step: title, attempt: g.fence }) : t("artifacts.groupAttempt", { attempt: g.fence });
}
