import { useId, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { CopyButton } from "./CopyButton";

/**
 * A block of code in the agent's words (KIN-429): its language over it and a button that copies it, as in Claude and
 * Cursor. The button is described by the language, so several "Copy code" buttons of one answer tell apart (KIN-187).
 * `children` is the drawn code (Markdown's <code>); `code` is the plain text that is copied.
 */
export function CodeBlock({ language, code, children }: { language?: string; code: string; children: ReactNode }) {
  const { t } = useTranslation();
  const id = useId();
  return (
    <div className="code-block">
      <div className="code-block-head">
        <span id={id} className="code-block-language">{language || t("chat.code")}</span>
        <CopyButton text={code} size="sm" variant="ghost" label={t("chat.copyCode")} failedHint={t("chat.copyFailed")} describedBy={id} />
      </div>
      {/* A long line scrolls inside the block; the keyboard can scroll it too (WCAG 2.1.1). */}
      {/* oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- a region that scrolls must take the keyboard (axe scrollable-region-focusable) */}
      <pre tabIndex={0}>{children}</pre>
    </div>
  );
}
