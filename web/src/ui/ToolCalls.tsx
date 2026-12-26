import { useContext } from "react";
import { useTranslation } from "react-i18next";
import type { ToolCall, ToolCalls } from "../api/types";
import { ActivityFold, FoldedOutput, InFold } from "./ActivityFold";

/** More calls than this fold under one row that names how many: one quiet line for a group (KIN-677). */
export const TOOL_CALLS_SHOWN = 1;

/** A JSON input set out over lines as an editor would; anything else (a command, an input cut off) as it came. */
function readable(input: string): string {
  const s = input.trim();
  if (!s.startsWith("{") && !s.startsWith("[")) return input;
  try {
    return JSON.stringify(JSON.parse(s), null, 2);
  } catch {
    return input;
  }
}

/** One call: the tool, what it worked on, how it ended and how long it took; its input and output open under it. */
function ToolCallRow({ call }: { call: ToolCall }) {
  const { t } = useTranslation();
  return (
    <ActivityFold kind="tool" title={call.tool} summary={call.summary} status={call.status} durationMs={call.durationMs}>
      {call.input && <FoldedOutput text={readable(call.input)} label={t("chat.tools.input")} />}
      {call.output ? (
        <FoldedOutput text={call.output} label={t("chat.output")} />
      ) : (
        call.status !== "running" && call.durationMs !== undefined && <p className="muted small tool-call-empty">{t("chat.tools.noOutput")}</p>
      )}
    </ActivityFold>
  );
}

function Rows({ tools }: { tools: ToolCalls }) {
  const { t } = useTranslation();
  return (
    <>
      {tools.earlier && <p className="muted small tool-calls-earlier">{t("chat.tools.earlier")}</p>}
      <ul className="plain-list tool-calls" aria-label={t("chat.tools.list")}>
        {tools.calls.map((c, i) => (
          <li key={`${c.id ?? ""}-${i}`}><ToolCallRow call={c} /></li>
        ))}
      </ul>
    </>
  );
}

/**
 * The tool calls of an agent's turn (KIN-497), as in an IDE's agent panel: a quiet row per call (ActivityFold
 * kind="tool"), what it was given and what it gave back folded under it (FoldedOutput). More than TOOL_CALLS_SHOWN fold
 * under one row naming how many, how many of them failed and the newest, which spins while a call runs; inside a fold that
 * names them already they are rows at once. Every string is the runner's untrusted text: shown as text, never as markup.
 */
export function ToolCallList({ tools }: { tools: ToolCalls | undefined }) {
  const { t } = useTranslation();
  const folded = useContext(InFold);
  const calls = tools?.calls ?? [];
  if (!tools || calls.length === 0) return null;
  if (folded || (calls.length <= TOOL_CALLS_SHOWN && !tools.earlier)) return <div className="tool-call-group"><Rows tools={tools} /></div>;
  const last = calls[calls.length - 1]!;
  const failed = calls.filter((c) => c.status === "failed").length;
  return (
    <div className="tool-call-group">
      <ActivityFold kind="tool" title={[t("chat.tools.used", { count: calls.length }), failed > 0 && t("chat.tools.failed", { n: failed })].filter(Boolean).join(", ")}
        summary={[last.tool, last.summary].filter(Boolean).join(" ")}
        status={calls.some((c) => c.status === "running") ? "running" : undefined}>
        <Rows tools={tools} />
      </ActivityFold>
    </div>
  );
}
