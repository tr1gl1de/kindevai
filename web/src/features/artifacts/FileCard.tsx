import type { TFunction } from "i18next";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import type { Artifact } from "../../api/types";
import { BareButton, Button, buttonClass } from "../../ui/Button";
import { errorMessage } from "../../ui/errors";
import { formatBytes } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { artifactUrl, fetchArtifact, type FileSource } from "./api";
import { DeleteArtifactDialog } from "./DeleteArtifact";
import { KindIcon } from "./kinds";
import "./artifacts.css";
import { RelativeTime } from "../../ui/RelativeTime";
import { Menu, type MenuItem } from "../../ui/Menu";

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
export function DownloadLink({ source, a, size = "sm", variant = "ghost" }: {
  source: FileSource;
  a: Artifact;
  size?: "sm" | "md";
  variant?: "ghost" | "secondary";
}) {
  const { t } = useTranslation();
  return (
    <a href={artifactUrl(source, a)} download={a.name} className={buttonClass(variant, size)}
      aria-label={t("artifacts.downloadName", { name: a.name })}>
      {t("artifacts.download")}
    </a>
  );
}

/** Shares the file itself (fetched, then handed to the share sheet); a cancelled sheet is not an error. */
function useShareFile(source: FileSource, a: Artifact) {
  const { t } = useTranslation();
  const notify = useNotify();
  const [busy, setBusy] = useState(false);
  const share = async () => {
    setBusy(true);
    try {
      const blob = await fetchArtifact(artifactUrl(source, a), new AbortController().signal);
      const file = new File([blob], a.name, { type: a.contentType || blob.type });
      await navigator.share({ files: [file], title: a.name });
    } catch (e) {
      if (!(e instanceof DOMException && e.name === "AbortError")) notify(t("artifacts.shareFailed", { reason: errorMessage(t, e) }));
    } finally {
      setBusy(false);
    }
  };
  return { busy, share };
}

/** The device's share sheet for the file, where it can share files; nothing otherwise. */
export function ShareButton({ source, a, size = "sm" }: { source: FileSource; a: Artifact; size?: "sm" | "md" }) {
  const { t } = useTranslation();
  const { busy, share } = useShareFile(source, a);
  if (!canShareFiles()) return null;
  return (
    <Button variant="ghost" size={size} loading={busy} aria-label={t("artifacts.shareName", { name: a.name })}
      onClick={() => void share()}>
      {t("artifacts.share")}
    </Button>
  );
}

/**
 * One artifact as a card (KIN-135): kind icon, name, size, kind and time. KIN-186: one visible action, Download; the
 * name opens the preview (KIN-195: its accessible name stays the file name, "Preview" is its description); Share (where possible) and the Owner's Delete, which confirms first, sit in its "…" menu.
 * The name is untrusted and rendered as text only.
 */
export function FileCard({ source, a, headingLevel = 3, canLink = false, canDelete = false, onPreview }: {
  source: FileSource;
  a: Artifact;
  headingLevel?: 3 | 4;
  /** The caller may create share links: Share opens the preview at its share section. */
  canLink?: boolean;
  /** The caller is the Owner (the list's canDelete): a Delete with a confirmation (KIN-159). */
  canDelete?: boolean;
  onPreview: (a: Artifact, opener: HTMLElement, share?: boolean) => void;
}) {
  const { t, i18n } = useTranslation();
  const { share } = useShareFile(source, a);
  const [deleting, setDeleting] = useState<HTMLElement | null>(null);
  const H = `h${headingLevel}` as const;
  const previewId = useId();
  // The menu puts focus back on its button before an item runs: that button is where a dialog returns to.
  const opener = () => document.activeElement as HTMLElement;
  const items: MenuItem[] = [];
  if (canLink) items.push({ id: "share", label: t("artifacts.share"), onSelect: () => onPreview(a, opener(), true) });
  else if (canShareFiles()) items.push({ id: "share", label: t("artifacts.share"), onSelect: () => void share() });
  if (canDelete) items.push({ id: "delete", label: t("artifacts.delete"), danger: true, onSelect: () => setDeleting(opener()) });
  return (
    <div className="file-card">
      <span className={`file-card-icon file-kind-${a.kind}`}>
        <KindIcon kind={a.kind} />
      </span>
      <div className="file-card-main">
        {/* KIN-195: the heading (and its button) is named by the file name alone; opening the preview is described. */}
        <H className="file-card-name">
          <BareButton className="file-card-open" aria-describedby={previewId}
            onClick={(e) => onPreview(a, e.currentTarget)}>
            {a.name}
          </BareButton>
        </H>
        <span id={previewId} hidden>
          {t("artifacts.preview")}
        </span>
        <p className="file-card-meta">
          {formatBytes(a.size, i18n.language)} · {kindName(t, a)} ·{" "}
          <RelativeTime iso={a.createdAt} />
        </p>
        <div className="row file-card-actions">
          <DownloadLink source={source} a={a} variant="secondary" />
          {items.length > 0 && <Menu label={t("artifacts.moreActions", { name: a.name })} items={items} />}
        </div>
      </div>
      {deleting && typeof source === "string" && <DeleteArtifactDialog taskId={source} a={a} anchor={deleting} onClose={() => setDeleting(null)} />}
    </div>
  );
}
