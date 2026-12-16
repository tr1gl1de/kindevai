import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import { isApiError } from "../../api/client";
import type { EffectiveAgentSettings, AgentSettingsLayer } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Card, Section } from "../../ui/Card";
import { Checkbox } from "../../ui/Choice";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { DataTable, type Column } from "../../ui/DataTable";
import { FieldGroup } from "../../ui/FieldGroup";
import { Intro } from "../../ui/Intro";
import { EmptyState, ErrorState, FormAlert, Loading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { useAgentSettings, useApproveWidening, useRevokeWidening } from "./agentSettingsApi";
import "./agents.css";

type Repo = EffectiveAgentSettings["repositories"][number];
type Runner = EffectiveAgentSettings["runners"][number];

const short = (h: string) => h.slice(0, 12);

/** The approval's own refusals say what to do; anything else as usual. */
function approveError(t: TFunction, err: unknown): string {
  if (isApiError(err, "settings_changed")) return t("agentSettings.err_settings_changed");
  if (isApiError(err, "line_not_dropped")) return t("agentSettings.err_line_not_dropped");
  return errorMessage(t, err);
}

/**
 * The agent settings a project's agents run with (KIN-425): per repository what its committed settings narrow and which
 * of its allow lines were dropped (the machine does not grant them), the Owner's approval of chosen lines for exactly
 * the file's content, and each runner's machine layer. Owner and project admins see it; only the Owner approves.
 * Repository lines are untrusted text: shown as code, never interpreted.
 */
export function AgentSettingsPanel({ projectId }: { projectId: string }) {
  const { t } = useTranslation();
  const q = useAgentSettings(projectId);
  if (q.isError) return <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />;
  if (!q.data) return <Loading />;
  const v = q.data;
  return (
    <Section title={t("agentSettings.title")}>
      <Intro text={t("agentSettings.intro")} more={t("agentSettings.introMore")} />
      {v.repositories.length === 0 && v.runners.length === 0 ? (
        <EmptyState title={t("agentSettings.emptyTitle")} mood="none" level={3}>
          <p>{t("agentSettings.emptyText")}</p>
        </EmptyState>
      ) : (
        <div className="agent-settings">
          {v.repositories.map((r) => (
            <RepositoryCard key={r.repository} projectId={projectId} r={r} canApprove={v.canApprove} />
          ))}
          <Machines runners={v.runners} />
        </div>
      )}
    </Section>
  );
}

/** A list of permission lines as code, or nothing. */
function Lines({ label, lines }: { label: string; lines: string[] }) {
  if (lines.length === 0) return null;
  return (
    <div className="agent-settings-lines">
      <h4>{label}</h4>
      <ul>
        {lines.map((l) => (
          <li key={l}>
            <code>{l}</code>
          </li>
        ))}
      </ul>
    </div>
  );
}

function RepositoryCard({ projectId, r, canApprove }: { projectId: string; r: Repo; canApprove: boolean }) {
  const { t, i18n } = useTranslation();
  const claude = r.files.find((f) => f.path === ".claude/settings.json");
  const codexNarrows = r.repo.codexSandbox === "read-only" || r.repo.codexNetwork === false;
  const narrows = r.repo.deny.length + r.repo.ask.length > 0 || codexNarrows;
  const codexDropped = [
    r.repo.codexSandbox && r.repo.codexSandbox !== "read-only" ? t("agentSettings.codexSandbox", { mode: r.repo.codexSandbox }) : "",
    r.repo.codexNetwork === true ? t("agentSettings.codexNetworkOn") : "",
  ].filter(Boolean);
  const a = r.approval;
  return (
    <Card title={r.repository} headingLevel={3}>
      <p className="muted small">
        {r.files.length === 0 ? t("agentSettings.noFiles") : r.files.map((f) => t("agentSettings.file", { path: f.path, hash: short(f.sha256) })).join(" · ")}{" "}
        {t("agentSettings.seen", { at: formatDateTime(r.seenAt, i18n.language) })}
      </p>
      <h4>{t("agentSettings.narrows")}</h4>
      {narrows ? (
        <>
          <Lines label={t("agentSettings.deny")} lines={r.repo.deny} />
          <Lines label={t("agentSettings.ask")} lines={r.repo.ask} />
          {r.repo.codexSandbox === "read-only" && <p>{t("agentSettings.codexReadOnly")}</p>}
          {r.repo.codexNetwork === false && <p>{t("agentSettings.codexNetworkOff")}</p>}
        </>
      ) : (
        <p className="muted">{t("agentSettings.narrowsNothing")}</p>
      )}
      <h4>{t("agentSettings.dropped")}</h4>
      {r.dropped.length === 0 && codexDropped.length === 0 ? (
        <p className="muted">{t("agentSettings.droppedNone")}</p>
      ) : (
        <>
          {r.dropped.length > 0 && claude && <Dropped projectId={projectId} r={r} hash={claude.sha256} canApprove={canApprove} />}
          {codexDropped.length > 0 && (
            <ul className="agent-settings-codex">
              {codexDropped.map((c) => (
                <li key={c}>{t("agentSettings.codexDropped", { what: c })}</li>
              ))}
            </ul>
          )}
        </>
      )}
      {r.mode && r.mode !== "safe" && (
        <p className="muted small">
          {t("agentSettings.modeNote", { mode: t(r.mode === "bypass" ? "agentSettings.mode_bypass" : "agentSettings.mode_read-only") })}
        </p>
      )}
      {a && (
        <p className={a.stale ? "agent-settings-stale" : "muted small"}>
          {a.stale && <Badge tone="warning">{t("agentSettings.staleBadge")}</Badge>}{" "}
          {t(a.stale ? "agentSettings.approvalStale" : "agentSettings.approvalActive", {
            by: a.by,
            at: formatDateTime(a.at, i18n.language),
            hash: short(a.sha256),
            count: a.allow.length,
          })}
        </p>
      )}
      {a && canApprove && <Revoke projectId={projectId} repository={r.repository} path={a.path} />}
      {r.more > 0 && <p className="muted small">{t("agentSettings.more", { count: r.more })}</p>}
    </Card>
  );
}

/** The dropped allow lines; the Owner chooses those to approve for this content of the file. */
function Dropped({ projectId, r, hash, canApprove }: { projectId: string; r: Repo; hash: string; canApprove: boolean }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const approved = r.dropped.filter((d) => d.approved).map((d) => d.line);
  const [chosen, setChosen] = useState<string[]>(approved);
  const [asking, setAsking] = useState(false);
  const [error, setError] = useState<string>();
  const save = useApproveWidening(projectId);
  const same = chosen.length === approved.length && chosen.every((l) => approved.includes(l));
  const where = (d: Repo["dropped"][number]) => t("agentSettings.droppedOn", { runners: d.runners.map((x) => x.name).join(", ") });

  async function approve() {
    setError(undefined);
    try {
      await save.mutateAsync({ repository: r.repository, path: ".claude/settings.json", sha256: hash, allow: chosen });
      notify(t("agentSettings.approvedNotice", { count: chosen.length }));
      setAsking(false);
    } catch (err) {
      setError(approveError(t, err));
    }
  }

  const open = r.dropped.filter((d) => !d.secret);
  const secrets = r.dropped.filter((d) => d.secret);
  const secretList = secrets.length > 0 && (
    <ul className="agent-settings-dropped">
      {secrets.map((d) => (
        <li key={d.line}>
          <code>{d.line}</code> <Badge tone="warning">{t("agentSettings.lineSecret")}</Badge> <span className="muted small">{where(d)}</span>
        </li>
      ))}
    </ul>
  );
  if (!canApprove || open.length === 0) {
    return (
      <>
        <ul className="agent-settings-dropped">
          {open.map((d) => (
            <li key={d.line}>
              <code>{d.line}</code>{" "}
              <Badge tone={d.approved ? "success" : "neutral"}>{t(d.approved ? "agentSettings.lineApproved" : "agentSettings.lineDropped")}</Badge>{" "}
              <span className="muted small">{where(d)}</span>
            </li>
          ))}
        </ul>
        {secretList}
      </>
    );
  }
  return (
    <div className="agent-settings-dropped">
      <FieldGroup legend={t("agentSettings.chooseLegend", { repository: r.repository })} hideLegend layout="spaced" error={asking ? undefined : error}>
        {open.map((d) => (
          <Checkbox
            key={d.line}
            checked={chosen.includes(d.line)}
            onCheckedChange={(c) => setChosen((xs) => (c ? [...xs, d.line] : xs.filter((x) => x !== d.line)))}
            hint={where(d)}
          >
            <code>{d.line}</code>
          </Checkbox>
        ))}
      </FieldGroup>
      {secretList}
      <div className="form-actions">
        <Button
          onClick={() => {
            setError(chosen.length === 0 ? t("agentSettings.chooseOne") : same ? t("agentSettings.nothingChanged") : undefined);
            setAsking(chosen.length > 0 && !same);
          }}
        >
          {t("agentSettings.approve")}
        </Button>
      </div>
      {asking && (
        <ConfirmDialog
          title={t("agentSettings.confirmTitle", { repository: r.repository })}
          text={t("agentSettings.confirmText", { hash: short(hash) })}
          confirmLabel={t("agentSettings.approve")}
          cancelLabel={t("agentSettings.cancel")}
          busy={save.isPending}
          onConfirm={() => void approve()}
          onCancel={() => setAsking(false)}
        >
          <ul>
            {chosen.map((l) => (
              <li key={l}>
                <code>{l}</code>
              </li>
            ))}
          </ul>
          <FormAlert message={error} />
        </ConfirmDialog>
      )}
    </div>
  );
}

function Revoke({ projectId, repository, path }: { projectId: string; repository: string; path: string }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const revoke = useRevokeWidening(projectId);
  const [error, setError] = useState<string>();
  async function go() {
    setError(undefined);
    try {
      await revoke.mutateAsync({ repository, path });
      notify(t("agentSettings.revokedNotice"));
    } catch (err) {
      setError(errorMessage(t, err));
    }
  }
  return (
    <div className="form-actions">
      <Button variant="ghost" disabled={revoke.isPending} onClick={() => void go()}>
        {t("agentSettings.revoke")}
      </Button>
      <FormAlert message={error} />
    </div>
  );
}

const lineList = (l: string[]) => (l.length === 0 ? "—" : l.join(", "));

/** Each runner's own settings (the operator's, trusted): they bound what any repository can get. */
function Machines({ runners }: { runners: Runner[] }) {
  const { t } = useTranslation();
  const codex = (m: AgentSettingsLayer) =>
    [m.codexSandbox, m.codexNetwork === undefined ? "" : t(m.codexNetwork ? "agentSettings.networkOn" : "agentSettings.networkOff")]
      .filter(Boolean)
      .join(", ") || "—";
  const columns: Column<Runner>[] = [
    { key: "runner", inList: "title", header: t("agentSettings.runner"), render: (r) => r.name },
    { key: "allow", inList: "facts", header: t("agentSettings.allow"), render: (r) => <code>{lineList(r.machine.allow)}</code> },
    { key: "deny", inList: "facts", header: t("agentSettings.deny"), render: (r) => <code>{lineList(r.machine.deny)}</code> },
    { key: "ask", inList: "facts", header: t("agentSettings.ask"), render: (r) => <code>{lineList(r.machine.ask)}</code> },
    { key: "codex", inList: "facts", header: t("agentSettings.codex"), render: (r) => codex(r.machine) },
  ];
  return (
    <Card title={t("agentSettings.machines")} headingLevel={3}>
      <p>{t("agentSettings.machinesText")}</p>
      {runners.length > 0 ? (
        <DataTable caption={t("agentSettings.machines")} columns={columns} rows={runners} rowKey={(r) => r.id} />
      ) : (
        <p className="muted">{t("agentSettings.noRunners")}</p>
      )}
    </Card>
  );
}
