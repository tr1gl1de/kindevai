import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { useTranslation } from "react-i18next";
import type { Artifact } from "../../api/types";
import { buttonClass, Button } from "../../ui/Button";
import { formatBytes } from "../../ui/format";
import { artifactUrl, CSV_PREVIEW_ROWS, useCanLink, fetchArtifact, IMAGE_PREVIEW_BYTES, TEXT_PREVIEW_BYTES } from "./api";
import { parseCsv } from "./csv";
import { DeleteArtifactButton } from "./DeleteArtifact";
import { DownloadLink, kindName, ShareButton } from "./FileCard";
import { KindIcon, previewKind } from "./kinds";
import { MarkdownView } from "./markdown";
import { ShareLinks } from "./ShareLinks";
import "./artifacts.css";
import { RelativeTime } from "../../ui/RelativeTime";

/**
 * The preview of one artifact (KIN-135) in a modal dialog: markdown rendered without HTML, CSV as a table of at most
 * 1,000 rows, text and JSON as monospace (first 1 MiB), images from a blob URL, PDFs framed from the inline URL with a
 * new-tab and download fallback (Chromium may refuse a PDF under the download's sandbox CSP), anything else as details
 * with a download. Escape or Close closes it; focus returns to the button that opened it.
 */
export function ArtifactPreview({ taskId, a, opener, share, canDelete = false, onClose }: {
  taskId: string;
  a: Artifact;
  opener?: HTMLElement | null;
  /** Open with the share-link section shown (the card's Share button). */
  share?: boolean;
  /** The caller is the Owner: Delete (with a confirmation) closes the preview once the file is gone (KIN-159). */
  canDelete?: boolean;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const canLink = useCanLink(taskId, a.id);
  const [sharing, setSharing] = useState(Boolean(share));
  const id = useId();
  const ref = useRef<HTMLDivElement>(null);
  const closeRef = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    const host = ref.current?.closest(".dialog-backdrop");
    const others = [...document.body.children].filter((el) => el !== host && !el.hasAttribute("inert"));
    others.forEach((el) => el.setAttribute("inert", ""));
    closeRef.current?.focus();
    const onKey = (e: KeyboardEvent) => {
      // A confirmation opened over the preview handles its own keys.
      if (document.querySelector('[role="alertdialog"]')) return;
      if (e.key === "Escape") onClose();
      if (e.key !== "Tab") return;
      const items = [...(ref.current?.querySelectorAll<HTMLElement>("a[href], button:not([disabled]), iframe, [tabindex='0']") ?? [])];
      const first = items[0];
      const last = items[items.length - 1];
      if (!first || !last) return;
      if (e.shiftKey && document.activeElement === first) {
        e.preventDefault();
        last.focus();
      } else if (!e.shiftKey && document.activeElement === last) {
        e.preventDefault();
        first.focus();
      }
    };
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("keydown", onKey);
      others.forEach((el) => el.removeAttribute("inert"));
      if (opener?.isConnected) opener.focus();
    };
  }, [onClose, opener]);

  return createPortal(
    <div className="dialog-backdrop">
      {/* oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- same modal pattern as ConfirmDialog (inert page, own focus trap) */}
      <div ref={ref} role="dialog" aria-modal="true" aria-labelledby={`${id}-title`} className="dialog artifact-dialog">
        <div className="artifact-dialog-head">
          <span className={`file-card-icon file-kind-${a.kind}`}>
            <KindIcon kind={a.kind} />
          </span>
          <h2 id={`${id}-title`} className="artifact-dialog-title">
            {a.name}
          </h2>
          <Button ref={closeRef} variant="ghost" size="sm" onClick={onClose}>
            {t("artifacts.close")}
          </Button>
        </div>
        <div className="artifact-dialog-body">
          {canLink && sharing && <ShareLinks taskId={taskId} a={a} />}
          <Body key={a.id} taskId={taskId} a={a} />
        </div>
        <div className="dialog-actions">
          {canLink ? (
            <Button aria-expanded={sharing} onClick={() => setSharing((v) => !v)}>
              {t("artifacts.share")}
            </Button>
          ) : (
            <ShareButton taskId={taskId} a={a} size="md" />
          )}
          <DownloadLink taskId={taskId} a={a} size="md" variant="secondary" />
          {canDelete && <DeleteArtifactButton taskId={taskId} a={a} size="md" anchor={opener} onDeleted={onClose} />}
        </div>
      </div>
    </div>,
    document.body,
  );
}

function Body({ taskId, a }: { taskId: string; a: Artifact }) {
  const kind = previewKind(a.kind, a.inline);
  if (kind === "image" && a.size > IMAGE_PREVIEW_BYTES) return <Details a={a} tooLarge />;
  switch (kind) {
    case "pdf":
      return <PdfPreview taskId={taskId} a={a} />;
    case "none":
      return <Details a={a} />;
    default:
      return <Loaded taskId={taskId} a={a} kind={kind} />;
  }
}

type Load = { state: "loading" } | { state: "error" } | { state: "text"; text: string } | { state: "image"; url: string };

/** Fetches the preview's bytes: text kinds up to 1 MiB (a Range request), images whole as a blob URL. */
function usePreviewData(url: string, image: boolean, truncated: boolean): Load {
  const [load, setLoad] = useState<Load>({ state: "loading" });
  useEffect(() => {
    const ctl = new AbortController();
    let blobUrl: string | undefined;
    fetchArtifact(url, ctl.signal, image ? undefined : TEXT_PREVIEW_BYTES)
      .then(async (blob) => {
        if (image) {
          blobUrl = URL.createObjectURL(blob);
          setLoad({ state: "image", url: blobUrl });
        } else {
          const bytes = new Uint8Array(await blob.arrayBuffer());
          // A cut file may end inside a character: streaming decode drops the partial sequence instead of showing U+FFFD.
          setLoad({ state: "text", text: new TextDecoder("utf-8").decode(bytes, { stream: truncated }) });
        }
      })
      .catch(() => {
        if (!ctl.signal.aborted) setLoad({ state: "error" });
      });
    return () => {
      ctl.abort();
      if (blobUrl) URL.revokeObjectURL(blobUrl);
    };
  }, [url, image, truncated]);
  return load;
}

function Loaded({ taskId, a, kind }: { taskId: string; a: Artifact; kind: "markdown" | "csv" | "text" | "image" }) {
  const { t } = useTranslation();
  const load = usePreviewData(artifactUrl(taskId, a, true), kind === "image", a.size > TEXT_PREVIEW_BYTES);
  if (load.state === "loading") {
    return (
      <p className="muted" aria-live="polite">
        <span className="spinner" aria-hidden="true" /> {t("artifacts.loadingPreview")}
      </p>
    );
  }
  if (load.state === "error") return <p className="field-error" role="alert">{t("artifacts.previewFailed")}</p>;
  if (load.state === "image") return <img src={load.url} alt={a.name} className="artifact-image" />;
  const cut = a.size > TEXT_PREVIEW_BYTES && <p className="muted small">{t("artifacts.truncated")}</p>;
  let view: ReactNode;
  if (kind === "markdown") view = <MarkdownView text={load.text} />;
  else if (kind === "csv") view = <CsvTable text={load.text} cut={a.size > TEXT_PREVIEW_BYTES} />;
  else {
    view = (
      // oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- a scrollable preview must be reachable by keyboard (WCAG 2.1.1)
      <pre className="artifact-text" tabIndex={0} aria-label={t("artifacts.textPreview")}>
        {load.text}
      </pre>
    );
  }
  return (
    <>
      {cut}
      {view}
    </>
  );
}

function CsvTable({ text, cut }: { text: string; cut: boolean }) {
  const { t, i18n } = useTranslation();
  const csv = parseCsv(text, CSV_PREVIEW_ROWS);
  const [head, ...rows] = csv.rows;
  if (!head) return <p className="muted">{t("artifacts.emptyFile")}</p>;
  const n = (x: number) => new Intl.NumberFormat(i18n.language).format(x);
  return (
    <>
      {(csv.truncated || cut) && (
        <p className="muted small">
          {t(cut ? "artifacts.csvShownOfFirst" : "artifacts.csvShown", { shown: n(rows.length), total: n(csv.total - 1) })}
        </p>
      )}
      {/* oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- a scrollable table must be reachable by keyboard (WCAG 2.1.1) */}
      <section className="artifact-table-wrap" tabIndex={0} aria-label={t("artifacts.csvTable")}>
        <table className="artifact-table">
          <thead>
            <tr>
              {head.map((h, i) => (
                <th key={i} scope="col">{h}</th>
              ))}
            </tr>
          </thead>
          <tbody>
            {rows.map((r, i) => (
              <tr key={i}>
                {head.map((_, j) => (
                  <td key={j}>{r[j] ?? ""}</td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </section>
    </>
  );
}

function PdfPreview({ taskId, a }: { taskId: string; a: Artifact }) {
  const { t } = useTranslation();
  const url = artifactUrl(taskId, a, true);
  return (
    <>
      <iframe src={url} title={a.name} className="artifact-pdf" sandbox="" />
      <p className="muted small">
        {t("artifacts.pdfFallback")}{" "}
        <a href={url} target="_blank" rel="noopener noreferrer" className={buttonClass("ghost", "sm")}>
          {t("artifacts.openNewTab")}
        </a>
      </p>
    </>
  );
}

function Details({ a, tooLarge }: { a: Artifact; tooLarge?: boolean }) {
  const { t, i18n } = useTranslation();
  return (
    <>
      <p>{t(tooLarge ? "artifacts.tooLarge" : "artifacts.noPreview")}</p>
      <dl className="details artifact-details">
        <dt>{t("artifacts.type")}</dt>
        <dd>{kindName(t, a)}{a.contentType ? ` (${a.contentType})` : ""}</dd>
        <dt>{t("artifacts.size")}</dt>
        <dd>{formatBytes(a.size, i18n.language)}</dd>
        <dt>{t("artifacts.created")}</dt>
        <dd><RelativeTime iso={a.createdAt} /></dd>
        <dt>{t("artifacts.sha256")}</dt>
        <dd><code className="artifact-hash">{a.sha256}</code></dd>
      </dl>
    </>
  );
}
