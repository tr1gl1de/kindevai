import { Fragment } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { UncoveredProject } from "../../api/types";
import { useMe } from "../identity/api";
import { clip, own } from "./text";

const WHY = {
  no_runner: "projectChat.main.uncovered.no_runner",
  no_agent: "projectChat.main.uncovered.no_agent",
  other_machine: "projectChat.main.uncovered.other_machine",
} as const;

/** KIN-657/653: the projects the last answer of the chat over all projects could not cover, why, and what to do. */
export function Uncovered({ list }: { list: UncoveredProject[] }) {
  const { t } = useTranslation();
  const owner = useMe(false).data?.role === "owner";
  const reasons = [...new Set(list.map((u) => u.reason))];
  // One way out, at the end of the first line that a machine would help with.
  const fix = owner ? reasons.find((r) => r !== "other_machine") : undefined;
  return (
    <div className="stack chat-uncovered" data-testid="chat-uncovered">
      {reasons.map((reason) => (
        <p key={reason} className="chat-plain-text small">
          {t("projectChat.main.uncovered.title")}{" "}
          {list.filter((u) => u.reason === reason).map((u, i) => (
            <Fragment key={u.projectId}>
              {i > 0 && ", "}
              <Link className="tap-link chat-task-link" to={`/projects/${encodeURIComponent(u.projectId)}/chat`}>{clip(u.name, 80)}</Link>
            </Fragment>
          ))}
          {" — "}
          {t(own(WHY, reason) ? WHY[own(WHY, reason)!] : "projectChat.main.uncovered.unknown")}
          {reason === fix && <>{" "}<Link className="tap-link" to="/machines">{t("projectChat.main.machines")}</Link></>}
        </p>
      ))}
    </div>
  );
}
