import type { ArtifactKind } from "../../api/types";

/** The preview a kind gets: the server serves these inline (text kinds as text/plain). */
export type PreviewKind = "markdown" | "csv" | "text" | "image" | "pdf" | "none";

export function previewKind(kind: ArtifactKind, inline: boolean): PreviewKind {
  if (!inline) return "none";
  switch (kind) {
    case "markdown":
    case "csv":
    case "image":
    case "pdf":
      return kind;
    case "text":
    case "json":
      return "text";
    default:
      return "none";
  }
}

/** A small line icon per kind (decorative: the kind is also written next to it). */
export function KindIcon({ kind }: { kind: ArtifactKind }) {
  const mark = (() => {
    switch (kind) {
      case "image":
        return (
          <>
            <circle cx="9" cy="11" r="1.5" />
            <path d="M6 18l4-4 3 3 2-2 3 3" />
          </>
        );
      case "csv":
        return <path d="M7 11h10M7 14h10M7 17h10M11 9v10" />;
      case "pdf":
        return <path d="M8 13h8M8 16h5" />;
      case "archive":
        return <path d="M12 3v2M12 7v2M12 11v2M10.5 15h3v3h-3z" />;
      case "markdown":
      case "text":
      case "json":
        return <path d="M8 11h8M8 14h8M8 17h5" />;
      default:
        return <circle cx="12" cy="14" r="2" />;
    }
  })();
  return (
    <svg viewBox="0 0 24 24" width="24" height="24" fill="none" stroke="currentColor" strokeWidth="1.5"
      strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" focusable="false">
      <path d="M6 3h8l4 4v14H6z" />
      <path d="M14 3v4h4" />
      {mark}
    </svg>
  );
}
