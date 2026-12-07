import type { TFunction } from "i18next";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { Artifact } from "../../api/types";
import { buttonClass, Button } from "../../ui/Button";
import { errorMessage } from "../../ui/errors";
import { formatBytes, formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { artifactUrl, fetchArtifact } from "./api";
import { DeleteArtifactButton } from "./DeleteArtifact";
import { KindIcon } from "./kinds";
import "./artifacts.css";

/**
 * Whether this device can share a file through its share sheet (Web Share API level 2): the way to share when the
 * caller may not create share links (KIN-133); with neither, no Share button is shown.
 */
export function canShareFiles(): boolean {
  try {
    return typeof navigator.share === "function" && typeof navigator.canShare === "function" &&
      navigator.canShare({ files: [new File([""], "probe.txt", { type: "text/plain" })] });
  } catch {
    return false;
  }
}

export const kindName = (t: TFunction, a: Artifact) => t(`artifacts.kinds.${a.kind}`);

/** Download link styled as a button; the file name is part of its accessible name. */
export function DownloadLink({ taskId, a, size = "sm", variant = "ghost" }: {
  taskId: string;
  a: Artifact;
  size?: "sm" | "md";
  variant?: "ghost" | "secondary";
}) {
  const { t } = useTranslation();
  return (
    <a href={artifactUrl(taskId, a)} download={a.name} className={buttonClass(variant, size)}
      aria-label={t("artifacts.downloadName", { name: a.name })}>
      {t("artifacts.download")}
    </a>
  );
}

/** Shares the file itself (fetched, then handed to the share sheet); a cancelled sheet is not an error. */
export function ShareButton({ taskId, a, size = "sm" }: { taskId: string; a: Artifact; size?: "sm" | "md" }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const [busy, setBusy] = useState(false);
  if (!canShareFiles()) return null;
  const share = async () => {
    setBusy(true);
    try {
      const blob = await fetchArtifact(artifactUrl(taskId, a), new AbortController().signal);
      const file = new File([blob], a.name, { type: a.contentType || blob.type });
      await navigator.share({ files: [file], title: a.name });
    } catch (e) {
      if (!(e instanceof DOMException && e.name === "AbortError")) notify(t("artifacts.shareFailed", { reason: errorMessage(t, e) }));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Button variant="ghost" size={size} loading={busy} aria-label={t("artifacts.shareName", { name: a.name })}
      onClick={() => void share()}>
      {t("artifacts.share")}
    </Button>
  );
}

/**
 * One artifact as a card (KIN-135): kind icon, name, size, kind and time, then Preview, Download, — where the device
 * can — Share, and the Owner's Delete. The name is untrusted and rendered as text only.
 */
export function FileCard({ taskId, a, headingLevel = 3, canLink, canDelete = false, onPreview }: {
  taskId: string;
  a: Artifact;
  headingLevel?: 3 | 4;
  /** The caller may create share links: Share opens the preview at its share section. */
  canLink: boolean;
  /** The caller is the Owner (the list's canDelete): a Delete with a confirmation (KIN-159). */
  canDelete?: boolean;
  onPreview: (a: Artifact, opener: HTMLElement, share?: boolean) => void;
}) {
  const { t, i18n } = useTranslation();
  const H = `h${headingLevel}` as const;
  return (
    <div className="file-card">
      <span className={`file-card-icon file-kind-${a.kind}`}>
        <KindIcon kind={a.kind} />
      </span>
      <div className="file-card-main">
        <H className="file-card-name">{a.name}</H>
        <p className="file-card-meta">
          {formatBytes(a.size, i18n.language)} · {kindName(t, a)} ·{" "}
          <time dateTime={a.createdAt}>{formatDateTime(a.createdAt, i18n.language)}</time>
        </p>
        <div className="file-card-actions">
          <Button variant="secondary" size="sm" aria-label={t("artifacts.previewName", { name: a.name })}
            onClick={(e) => onPreview(a, e.currentTarget)}>
            {t("artifacts.preview")}
          </Button>
          <DownloadLink taskId={taskId} a={a} />
          {canLink ? (
            <Button variant="ghost" size="sm" aria-label={t("artifacts.shareName", { name: a.name })}
              onClick={(e) => onPreview(a, e.currentTarget, true)}>
              {t("artifacts.share")}
            </Button>
          ) : (
            <ShareButton taskId={taskId} a={a} />
          )}
          {canDelete && <DeleteArtifactButton taskId={taskId} a={a} />}
        </div>
      </div>
    </div>
  );
}
