import type { ArtifactKind } from "../../api/types";
import { Icon, type IconNode } from "../../ui/Icon";
import { archiveFileIcon, fileIcon, imageFileIcon, tableFileIcon, textFileIcon } from "../../ui/icons";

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

const KIND_ICON: Partial<Record<ArtifactKind, IconNode>> = {
  image: imageFileIcon, csv: tableFileIcon, archive: archiveFileIcon, pdf: textFileIcon, markdown: textFileIcon, text: textFileIcon, json: textFileIcon,
};

/** Decorative: the kind is also written next to it. */
export const KindIcon = ({ kind }: { kind: ArtifactKind }) => <Icon of={KIND_ICON[kind] ?? fileIcon} size={24} />;
