import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { isApiError } from "../../../api/client";
import type { TaskState, YouTrackIssue } from "../../../api/types";
import { Button, buttonClass } from "../../../ui/Button";
import { Card } from "../../../ui/Card";
import { Radio, RadioGroup } from "../../../ui/Choice";
import { errorMessage, useShownData } from "../../../ui/errors";
import { ExternalLink } from "../../../ui/ExternalLink";
import { FormAlert } from "../../../ui/feedback";
import { FormDialog } from "../../../ui/FormDialog";
import { agentLabel } from "../../../ui/labels";
import { useNotify } from "../../../ui/notify";
import { Skeleton } from "../../../ui/Skeleton";
import { useIssueBlockers } from "../../blockers/api";
import { useTask } from "../../tasks/queries";
import { RepositoryField } from "../../tasks/RepositoryField";
import { PrBadges } from "../../tasks/workBadges";
import { HeldBy, TaskStateLine } from "../issue/AgentPanel";
import { newRequestKey } from "../../request/requestKey";
import { useRunChoices, useRunIssue } from "./api";
import { refused } from "../../../ui/stale";

const ended = (s: TaskState) => s === "COMPLETED" || s === "FAILED" || s === "CANCELLED";

/** The agent on an issue: start it, what it does now, who waits for whom, the task and its pull requests. */
/** The radio value of "as the project is set up" (agent ""); Radix wants a value that is not empty. */
const PROJECT_DEFAULT = "(project)";

export function RunAgent({ projectId, issue }: { projectId: string; issue: YouTrackIssue }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const { task } = issue;
  const held = useIssueBlockers(issue.id, !!task).data?.blockers.filter((b) => b.taskId === task?.id) ?? [];
  const prs = useTask(task?.id ?? "", !!task).data?.pullRequests ?? [];
  const active = !!task && !ended(task.state) && task.state !== "CREATED";
  const how = task?.state === "FAILED" ? "retry" : task && task.state !== "CREATED" ? "again" : "run";
  // The button goes away once the agent works: the focus it had moves to the task's state, not to the page.
  const state = useRef<HTMLOutputElement>(null);
  const started = useRef(false);
  useEffect(() => {
    if (!active || open || !started.current) return;
    started.current = false;
    if (!document.activeElement || document.activeElement === document.body) state.current?.focus();
  }, [active, open]);
  return (
    <Card title={t("issue.agentPanel")} className="issue-agent">
      <output ref={state} tabIndex={-1} className="row issue-task">
        {task && <TaskStateLine state={task.state} reason={task.blockReason} holds={held} />}
      </output>
      {task && (
        <p>
          <Link className={buttonClass(active ? "primary" : "secondary")} to={`/tasks/${encodeURIComponent(task.id)}`}>
            {t("issue.openTask")}
          </Link>
        </p>
      )}
      {held.length > 0 && (
        <div className="issue-blocked">
          <h3>{t("blockers.heldBy")}</h3>
          <ul className="plain-list touch-links">
            {held.map((b) => (
              <HeldBy key={b.id} b={b} issueKey={issue.id} />
            ))}
          </ul>
        </div>
      )}
      {prs.length > 0 && (
        <div className="youtrack-prs">
          <h3>{t("tasks.prsTitle")}</h3>
          <ul className="plain-list touch-links">
            {prs.map((p) => (
              <li key={`${p.repository} ${p.branch}`}>
                {p.url ? <ExternalLink href={p.url}>{t("tasks.prLink", { repository: p.repository, n: p.number ?? 0 })}</ExternalLink> : p.repository} <PrBadges p={p} />
              </li>
            ))}
          </ul>
        </div>
      )}
      {!active && (
        <>
          <Button variant="primary" onClick={() => setOpen(true)}>
            {t(`youtrackIssues.run_${how}`)}
          </Button>
          <p className="muted small">{t("youtrackIssues.runHint")}</p>
        </>
      )}
      {open && (
        <RunForm
          projectId={projectId}
          issue={issue}
          label={t(`youtrackIssues.run_${how}`)}
          onStarted={() => {
            started.current = true;
          }}
          onClose={() => setOpen(false)}
        />
      )}
    </Card>
  );
}

/** Both choices are optional: the project's own settings stand first. A tool that cannot be used says why. */
function RunForm({ projectId, issue, label, onStarted, onClose }: { projectId: string; issue: YouTrackIssue; label: string; onStarted: () => void; onClose: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const choices = useRunChoices(projectId);
  const offered = useShownData(choices);
  const run = useRunIssue(projectId, issue.id);
  const [repository, setRepository] = useState("");
  const [agent, setAgent] = useState("");
  const agentGroup = useRef<HTMLFieldSetElement>(null);
  const [wrong, setWrong] = useState<{ repository?: string; agent?: string; form?: string }>({});
  // One key for this form's run (KIN-397): a retry after a lost answer gets the task the first try started.
  const [requestKey] = useState(newRequestKey);
  // What was chosen may go away while the form is open: the choice falls back, and the list says why.
  const chosen = offered?.agents.find((a) => a.agent === agent)?.available === false ? "" : agent;

  const submit = async () => {
    setWrong({});
    try {
      const r = await run.mutateAsync({ repository, agent: chosen, requestKey });
      onStarted();
      notify(t(r.active ? "youtrackIssues.runActive" : r.planned ? "youtrackIssues.runStarted" : "youtrackIssues.runWaits", { key: issue.id }));
      onClose();
    } catch (e) {
      // A field that went wrong: the count in the form's alert, the reason next to the field (ux.md, GOV.UK / WAI).
      const summary = t("form.summary", { count: 1 });
      if (isApiError(e, "validation") && e.field === "repository") setWrong({ repository: t("youtrackIssues.repositoryGone"), form: summary });
      else if (isApiError(e, "validation") && e.field === "agent") {
        setWrong({ agent: t("youtrackIssues.agentGone"), form: summary });
        agentGroup.current?.focus(); // hands the focus to an option, which reads the reason as its group's description
        void choices.refetch();
      } else setWrong({ form: isApiError(e, "planner_unavailable") ? t("issue.err_planner") : errorMessage(t, e) });
    }
  };

  return (
    <FormDialog
      title={t("youtrackIssues.runTitle", { key: issue.id })}
      saveLabel={label}
      dirty={repository !== "" || agent !== ""}
      saving={run.isPending}
      error={wrong.form}
      onSubmit={() => void submit()}
      onClose={onClose}
    >
      <p>{t(offered?.plans === false ? "youtrackIssues.runTextMember" : "youtrackIssues.runText")}</p>
      <RepositoryField projectId={projectId} value={repository} error={wrong.repository} onChange={setRepository} />
      {choices.isPending ? (
        <Skeleton variant="text" />
      ) : offered ? (
        <RadioGroup legend={t("youtrackIssues.tool")} hint={t("youtrackIssues.toolHint")} error={wrong.agent} name="agent" ref={agentGroup}
          value={chosen || PROJECT_DEFAULT} onValueChange={(v) => setAgent(v === PROJECT_DEFAULT ? "" : v)}>
          <Radio value={PROJECT_DEFAULT}>
            {t("youtrackIssues.toolDefault")}
          </Radio>
          {offered.agents.map((a) => (
            <Radio key={a.agent} value={a.agent} disabled={!a.available} note={a.reason && t(`youtrackIssues.tool_${a.reason}`)}>
              {agentLabel(t, a.agent)}
            </Radio>
          ))}
        </RadioGroup>
      ) : refused(choices.error) ? (
        <FormAlert message={errorMessage(t, choices.error)} />
      ) : (
        <p className="muted">{t("youtrackIssues.toolUnknown")}</p>
      )}
    </FormDialog>
  );
}
