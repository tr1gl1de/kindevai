import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Icon } from "./Icon";
import { closedIcon } from "./icons";
import { Spinner } from "./Spinner";

/**
 * What the agent did on its way to an answer — its thinking, the tools and steps it used (KIN-429) — folded to one line
 * until opened, as in Claude and Cursor: the answer stays the main text. A native <details>: Enter and Space open it,
 * the browser tells a screen reader whether it is open. `summary`: the latest line, cut to the width; `live` while the
 * work goes on (a spinner beside the title, no motion with reduced motion).
 */
export function ActivityFold({ title, summary, live, children }: { title: string; summary?: string; live?: boolean; children: ReactNode }) {
  const { t } = useTranslation();
  return (
    <details className="activity-fold">
      <summary>
        <Icon of={closedIcon} size={16} className="activity-fold-chevron" />
        <span className="activity-fold-title">{title}</span>
        {live && (
          <>
            <Spinner size="sm" />
            <span className="visually-hidden">{t("chat.inProgress")}</span>
          </>
        )}
        {summary && <span className="activity-fold-summary">{summary}</span>}
      </summary>
      <div className="activity-fold-body">{children}</div>
    </details>
  );
}
