import { useContext, useState } from "react";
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
function ToolCallRow({ call, onOpenChange }: { call: ToolCall; onOpenChange: (open: boolean) => void }) {
  const { t } = useTranslation();
  return (
    <ActivityFold kind="tool" title={call.tool} summary={call.summary} status={call.status} durationMs={call.durationMs} onOpenChange={onOpenChange}>
      {call.input && <FoldedOutput text={readable(call.input)} label={t("chat.tools.input")} />}
      {call.output ? (
        <FoldedOutput text={call.output} label={t("chat.output")} />
      ) : (
        call.status !== "running" && call.durationMs !== undefined && <p className="muted small tool-call-empty">{t("chat.tools.noOutput")}</p>
      )}
    </ActivityFold>
  );
}

function Rows({ tools, onOpenChange }: { tools: ToolCalls; onOpenChange: (open: boolean) => void }) {
  const { t } = useTranslation();
  return (
    <>
      {tools.earlier && <p className="muted small tool-calls-earlier">{t("chat.tools.earlier")}</p>}
      <ul className="plain-list tool-calls" aria-label={t("chat.tools.list")}>
        {tools.calls.map((c, i) => (
          <li key={`${c.id ?? ""}-${i}`}><ToolCallRow call={c} onOpenChange={onOpenChange} /></li>
        ))}
      </ul>
    </>
  );
}

/**
 * The tool calls of an agent's turn (KIN-497), as in an IDE's agent panel: a quiet row per call (ActivityFold
 * kind="tool"), what it was given and what it gave back folded under it (FoldedOutput). More than TOOL_CALLS_SHOWN fold
 * under one row naming how many, how many of them failed and the newest, which spins while a call runs; inside a fold that
 * names them already they are rows at once. The group opens by itself when a call failed and nothing runs any more, and when
 * it takes in a row the reader is at; after that it is as the reader puts it. The tree is the same with one call and with
 * many, so an open row and the focus outlive the second call. Every string is the runner's untrusted text: shown as text,
 * never as markup.
 */
export function ToolCallList({ tools }: { tools: ToolCalls | undefined }) {
  const { t } = useTranslation();
  const folded = useContext(InFold);
  const calls = tools?.calls ?? [];
  const grouped = !folded && (calls.length > TOOL_CALLS_SHOWN || (calls.length > 0 && !!tools?.earlier));
  const failed = calls.filter((c) => c.status === "failed").length;
  const running = calls.some((c) => c.status === "running");
  const warns = grouped && failed > 0 && !running;
  const [open, setOpen] = useState(warns);
  const [warned, setWarned] = useState(warns);
  const [wasGrouped, setWasGrouped] = useState(grouped);
  // Before there is a group: the reader opened the row, or has the focus in it.
  const [reading, setReading] = useState({ row: false, focus: false });
  if (warns && !warned) {
    setWarned(true);
    setOpen(true);
  }
  if (grouped !== wasGrouped) {
    setWasGrouped(grouped);
    if (grouped && (reading.row || reading.focus)) setOpen(true);
  }
  if (!tools || calls.length === 0) return null;
  const last = calls[calls.length - 1]!;
  return (
    // oxlint-disable-next-line jsx-a11y/no-static-element-interactions -- only notes that the focus is inside
    <div className="tool-call-group"
      onFocus={() => {
        if (!grouped) setReading((r) => ({ ...r, focus: true }));
      }}
      onBlur={(e) => {
        if (!grouped && !e.currentTarget.contains(e.relatedTarget)) setReading((r) => ({ ...r, focus: false }));
      }}>
      <ActivityFold kind="tool" bare={!grouped} title={t("chat.tools.used", { count: calls.length })}
        failed={grouped && failed > 0 ? t("chat.tools.failed", { n: failed }) : undefined}
        summary={[last.tool, last.summary].filter(Boolean).join(" ")}
        status={!grouped ? undefined : running ? "running" : failed > 0 ? "failed" : undefined}
        open={open} onOpenChange={setOpen}>
        <Rows tools={tools} onOpenChange={(row) => {
          if (!grouped) setReading((r) => ({ ...r, row }));
        }} />
      </ActivityFold>
    </div>
  );
}
