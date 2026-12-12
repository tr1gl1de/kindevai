import { useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link, useParams } from "react-router";
import { isApiError } from "../../api/client";
import type { Runner } from "../../api/types";
import { useProjects } from "../projects/api";
import { RunnerWork } from "../queues/RunnerWork";
import { Button, buttonClass } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { CliText } from "../../ui/CliText";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { DescriptionList } from "../../ui/DescriptionList";
import { EmptyState, ErrorState, FormAlert, Loading, PageError, PageHeading, PageSkeleton } from "../../ui/feedback";
import { PageHeader } from "../../ui/PageHeader";
import { TextField } from "../../ui/Field";
import { errorMessage, validationMessage } from "../../ui/errors";
import { formatBytes, formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import {
  terminalRecordingURL,
  useEndTerminalSession,
  useRunner,
  useRunnerAction,
  useTerminalRecordings,
  useTerminalSessions,
  type RunnerAction,
} from "./api";
import { AvailabilityBadge } from "./AvailabilityBadge";
import { CliSetupCard } from "./CliSetup";
import { CliUsageSection } from "./CliUsage";
import { EgressCheckSection } from "./EgressCheck";
import { MirrorsSection } from "./Mirrors";
import { StatusBadge } from "./StatusBadge";
import { TerminalSection } from "./terminal/TerminalSection";
import "./runners.css";

/** Owner-only runner card: identity to verify, project permissions and lifecycle actions. */
export function RunnerPage() {
  const { t } = useTranslation();
  const { id = "" } = useParams();
  const runner = useRunner(id);

  const back = { to: "/runners", label: t("runners.back") };
  if (runner.isPending) return <PageSkeleton back={back} title={t("runners.detailTitle")} />;
  if (isApiError(runner.error, "not_found")) {
    return (
      <>
        <PageHeading>{t("runners.notFound")}</PageHeading>
        <p>{t("runners.notFoundText")}</p>
        <Link to="/runners">{t("runners.back")}</Link>
      </>
    );
  }
  if (runner.isError) {
    return <PageError title={t("runners.detailTitle")} back={back} message={errorMessage(t, runner.error)} onRetry={() => void runner.refetch()} />;
  }
  return <RunnerCard runner={runner.data} />;
}

function RunnerCard({ runner: r }: { runner: Runner }) {
  const { t, i18n } = useTranslation();
  const notify = useNotify();
  const action = useRunnerAction(r.id);
  const [confirm, setConfirm] = useState<"disable" | "revoke" | null>(null);
  const [error, setError] = useState<string>();
  const date = (iso: string | null, empty: string) => (iso ? formatDateTime(iso, i18n.language) : empty);

  async function run(a: RunnerAction, done: string) {
    setError(undefined);
    try {
      await action.mutateAsync(a);
      notify(t(`runners.${done}` as "runners.approved", { name: r.hostname }));
    } catch (err) {
      setError(errorMessage(t, err));
    } finally {
      setConfirm(null);
    }
  }

  return (
    <>
      <PageHeader
        back={{ to: "/runners", label: t("runners.back") }}
        title={r.hostname}
        status={
          <>
            <StatusBadge status={r.status} />
            {r.status !== "pending" && r.status !== "revoked" && <AvailabilityBadge availability={r.availability} />}
          </>
        }
      />
      {r.status === "approved" && r.availability === "unreachable" && <p className="warning">{t("runners.unreachableNotice")}</p>}
      {r.status === "revoked" && <p className="warning">{t("runners.revokedNotice")}</p>}
      {r.status === "disabled" && <p className="warning">{t("runners.disabledNotice")}</p>}
      <FormAlert message={error} />

      {r.status === "pending" && (
        <section className="card secret" aria-labelledby="verify-title">
          <h2 id="verify-title">{t("runners.verifyTitle")}</h2>
          <p>{t("runners.verifyText")}</p>
          <pre className="command">
            <code>ai-runner fingerprint</code>
          </pre>
          <p>
            <code className="secret-value fingerprint">{r.fingerprint}</code>
          </p>
        </section>
      )}

      <Card title={t("runners.details")} className="page-section">
        <DescriptionList
          items={[
            { label: t("runners.fingerprint"), value: r.fingerprint, mono: true },
            { label: t("runners.publicKey"), value: r.publicKey, mono: true },
            { label: t("runners.platform"), value: `${r.os}/${r.arch}` },
            { label: t("runners.version"), value: r.version || t("runners.unknown") },
            { label: t("runners.enrolled"), value: date(r.enrolledAt, "") },
            { label: t("runners.approvedAt"), value: date(r.approvedAt, "—") },
            { label: t("runners.lastSeen"), value: date(r.lastSeenAt, t("runners.never")) },
            { label: t("runners.lastHeartbeat"), value: date(r.lastHeartbeatAt, t("runners.never")) },
          ]}
        />
      </Card>

      {(r.status === "approved" || r.status === "disabled") && <EgressCheckSection runner={r} />}
      {r.status === "approved" && <CliSetupCard runner={r} />}
      {(r.status === "approved" || r.status === "disabled") && <RunnerWork runnerId={r.id} />}
      {r.status !== "pending" && <CliUsageSection runner={r} />}
      {r.status !== "pending" && <CapabilitiesSection runner={r} />}
      {r.status === "approved" && <TerminalSection runner={r} />}
      {(r.status === "approved" || r.status === "disabled") && <MirrorsSection runner={r} />}
      {r.status !== "pending" && <TerminalSessionsSection runner={r} />}

      {r.status !== "revoked" && (
        <ParallelStepsForm
          runner={r}
          busy={action.isPending}
          onSubmit={(maxParallelSteps) => action.mutateAsync({ kind: "maxParallel", maxParallelSteps }).then(() => {
            notify(t("runners.parallelSaved"));
          })}
        />
      )}

      {r.status !== "revoked" && (
        <ProjectsForm
          key={`${r.status}:${r.projects.map((p) => p.id).join(",")}`}
          runner={r}
          busy={action.isPending}
          onSubmit={(projectIds) =>
            r.status === "pending" ? run({ kind: "approve", projectIds }, "approved") : run({ kind: "projects", projectIds }, "projectsSaved")
          }
        />
      )}

      {r.status !== "revoked" && (
        // KIN-186: the runner's own lifecycle actions in a card of their own, not loose at the page bottom.
        <Card title={t("runners.accessTitle")} className="page-section">
          <p className="muted">{t("runners.accessHint")}</p>
          <div className="form-actions">
            {r.status === "approved" && <Button onClick={() => setConfirm("disable")}>{t("runners.disable")}</Button>}
            {r.status === "disabled" && (
              <Button disabled={action.isPending} onClick={() => void run({ kind: "enable" }, "enabled")}>
                {t("runners.enable")}
              </Button>
            )}
            <Button variant="danger" onClick={() => setConfirm("revoke")}>
              {t("runners.revoke")}
            </Button>
          </div>
        </Card>
      )}

      {confirm && (
        <ConfirmDialog
          title={t(confirm === "revoke" ? "runners.revokeTitle" : "runners.disableTitle", { name: r.hostname })}
          text={t(confirm === "revoke" ? "runners.revokeText" : "runners.disableText")}
          confirmLabel={t(confirm === "revoke" ? "runners.revoke" : "runners.disable")}
          cancelLabel={t("users.cancel")}
          busy={action.isPending}
          onConfirm={() => void run({ kind: confirm }, confirm === "revoke" ? "revoked" : "disabled")}
          onCancel={() => setConfirm(null)}
        />
      )}
    </>
  );
}

/** Explicit project list: approval of a pending runner, or a change of an approved/disabled one. */
export function ProjectsForm({ runner, busy, onSubmit, headingLevel = 2 }: {
  runner: Runner;
  busy: boolean;
  onSubmit: (ids: string[]) => Promise<void>;
  /** KIN-186: the card heading's level (h2 on the runner page, h3 inside a setup step). */
  headingLevel?: 2 | 3;
}) {
  const Heading = headingLevel === 2 ? "h2" : "h3";
  const { t } = useTranslation();
  const projects = useProjects();
  const [chosen, setChosen] = useState<Set<string>>(() => new Set(runner.projects.map((p) => p.id)));
  const [error, setError] = useState<string>();
  const first = useRef<HTMLInputElement>(null);
  const pending = runner.status === "pending";

  if (projects.isPending) return <Loading />;
  if (projects.isError) return <ErrorState message={errorMessage(t, projects.error)} onRetry={() => void projects.refetch()} />;
  if (projects.data.length === 0) {
    return (
      <EmptyState title={t("runners.noProjectsYet")}>
        <Link className={buttonClass()} to="/projects">
          {t("runners.toProjects")}
        </Link>
      </EmptyState>
    );
  }

  async function submit(ev: FormEvent) {
    ev.preventDefault();
    if (chosen.size === 0) {
      setError(t("runners.chooseProject"));
      first.current?.focus();
      return;
    }
    setError(undefined);
    try {
      await onSubmit([...chosen]);
    } catch (err) {
      setError(isApiError(err, "validation") ? (validationMessage(t, err.detail) ?? t("errors.unknown")) : errorMessage(t, err));
    }
  }

  const toggle = (id: string) => {
    setChosen((s) => {
      const n = new Set(s);
      if (n.has(id)) n.delete(id);
      else n.add(id);
      return n;
    });
    setError(undefined);
  };

  return (
    <form noValidate onSubmit={(e) => void submit(e)} className="card form-card page-section" aria-labelledby="projects-legend">
      <Heading id="projects-legend">{t("runners.projectsLegend")}</Heading>
      <fieldset aria-labelledby="projects-legend" aria-invalid={error ? true : undefined} aria-describedby="projects-hint projects-error">
        <p id="projects-hint" className="field-hint">
          {t("runners.projectsHint")}
        </p>
        {projects.data.map((p, i) => (
          <label key={p.id} className="check">
            <input ref={i === 0 ? first : undefined} type="checkbox" checked={chosen.has(p.id)} onChange={() => toggle(p.id)} />
            <span>{p.name}</span>
          </label>
        ))}
        <p id="projects-error" className="field-error" role="alert" hidden={!error}>
          {error}
        </p>
      </fieldset>
      <div className="form-actions">
        <Button type="submit" variant="primary" loading={busy} loadingText={t("form.submitting")}>
          {pending ? t("runners.approve") : t("runners.saveProjects")}
        </Button>
      </div>
    </form>
  );
}

/**
 * The Owner's parallel-step limit of the runner (KIN-116). The scheduler applies the lower of it and the runner's own
 * --max-parallel-steps; empty uses the flag, so the Owner can only lower what the machine's operator allowed.
 */
function ParallelStepsForm({ runner, busy, onSubmit }: { runner: Runner; busy: boolean; onSubmit: (n: number | null) => Promise<void> }) {
  const { t } = useTranslation();
  const [value, setValue] = useState(runner.maxParallelSteps ? String(runner.maxParallelSteps) : "");
  const [error, setError] = useState<string>();
  const flag = runner.capabilities?.maxParallelSteps;
  const steps = (n: number) => (n > 0 ? t("runners.parallelSteps", { count: n }) : t("runners.parallelNoLimit"));

  async function submit(ev: FormEvent) {
    ev.preventDefault();
    const v = value.trim();
    const n = v === "" ? null : /^\d+$/.test(v) ? Number(v) : NaN;
    if (n !== null && !(n >= 1 && n <= 64)) {
      setError(t("runners.parallelInvalid"));
      return;
    }
    setError(undefined);
    try {
      await onSubmit(n);
    } catch (err) {
      setError(isApiError(err, "validation") ? t("runners.parallelInvalid") : errorMessage(t, err));
    }
  }

  return (
    <Card title={t("runners.parallelTitle")} className="page-section">
      <p className="muted">
        <CliText>{t("runners.parallelHint")}</CliText>
      </p>
      <DescriptionList
        items={[
          {
            label: t("runners.parallelFlag"),
            value:
              flag === undefined ? (
                t("runners.parallelFlagUnknown")
              ) : flag > 0 ? (
                <code className="cli-flag">{`--max-parallel-steps ${flag}`}</code>
              ) : (
                t("runners.parallelNoLimit")
              ),
          },
          { label: t("runners.parallelEffective"), value: steps(runner.effectiveMaxParallelSteps ?? 0) },
        ]}
      />
      <form noValidate onSubmit={(e) => void submit(e)} className="parallel-form">
        <TextField
          label={t("runners.parallelLabel")}
          hint={t("runners.parallelFieldHint")}
          error={error}
          measure="short"
          type="number"
          inputMode="numeric"
          min={1}
          max={64}
          value={value}
          onChange={(e) => {
            setValue(e.target.value);
            setError(undefined);
          }}
        />
        <div className="form-actions">
          <Button type="submit" variant="primary" loading={busy} loadingText={t("form.submitting")}>
            {t("runners.parallelSave")}
          </Button>
        </div>
      </form>
    </Card>
  );
}

/** What the runner reported about itself (KIN-20): self-reported and for information only: it grants no permissions. */
function CapabilitiesSection({ runner }: { runner: Runner }) {
  const { t, i18n } = useTranslation();
  const c = runner.capabilities;
  return (
    <Card title={t("runners.capabilities")} className="page-section">
      {!c ? (
        <p className="muted">{t("runners.capabilitiesNone")}</p>
      ) : (
        <>
          <p className="muted">{t("runners.capabilitiesHint", { date: formatDateTime(c.reportedAt, i18n.language) })}</p>
          <DescriptionList
            items={[
              { label: t("runners.platform"), value: `${c.os}/${c.arch}` },
              { label: t("runners.wsl"), value: t(c.wsl ? "runners.yes" : "runners.no") },
              { label: t("runners.strictEgress"), value: t(c.strictEgress ? "runners.supported" : "runners.notSupported") },
              {
                label: t("runners.terminal"),
                value: (
                  <>
                    {t(c.terminal ? "runners.terminalEnabled" : "runners.terminalDisabled")}
                    <span className="muted">
                      {" — "}
                      <CliText>{t("runners.terminalHint")}</CliText>
                    </span>
                  </>
                ),
              },
              ...KNOWN_TOOLS.map((name) => {
                const tool = c.tools.find((x) => x.name === name);
                return {
                  key: name,
                  label: <code>{name}</code>,
                  value: tool ? tool.version || t("runners.versionUnknown") : <span className="muted">{t("runners.toolMissing")}</span>,
                };
              }),
              {
                key: "seededRepos",
                label: t("runners.seededRepos"),
                value: c.seededRepos?.length ? (
                  <ul aria-label={t("runners.seededRepos")} className="seed-list">
                    {c.seededRepos.map((r) => (
                      <li key={r}>
                        <code>{r}</code>
                      </li>
                    ))}
                  </ul>
                ) : (
                  <span className="muted">
                    <CliText>{t("runners.seededReposNone")}</CliText>
                  </span>
                ),
              },
            ]}
          />
        </>
      )}
    </Card>
  );
}

const KNOWN_TOOLS = ["claude", "codex", "git", "docker"];

/** Open terminal sessions on this runner, which the Owner can end, and the stored recordings (KIN-139). */
function TerminalSessionsSection({ runner }: { runner: Runner }) {
  const { t, i18n } = useTranslation();
  const notify = useNotify();
  const sessions = useTerminalSessions(runner.id);
  const recordings = useTerminalRecordings(runner.id);
  const end = useEndTerminalSession(runner.id);
  const [confirm, setConfirm] = useState<string | null>(null);
  const [error, setError] = useState<string>();
  const list = sessions.data ?? [];
  const recs = recordings.data;

  async function endSession(id: string) {
    setError(undefined);
    try {
      await end.mutateAsync(id);
      notify(t("runners.terminalSessionEnded"));
    } catch (err) {
      setError(errorMessage(t, err));
    } finally {
      setConfirm(null);
    }
  }

  return (
    <Card title={t("runners.terminalSessions")} className="page-section">
      <FormAlert message={error} />
      {sessions.isError ? (
        <ErrorState message={errorMessage(t, sessions.error)} onRetry={() => void sessions.refetch()} />
      ) : list.length === 0 ? (
        <p className="muted">{t("runners.terminalNoSessions")}</p>
      ) : (
        <ul className="terminal-sessions">
          {list.map((s) => (
            <li key={s.id}>
              <span>
                {t("runners.terminalSessionLine", {
                  login: s.login,
                  ip: s.ip,
                  date: formatDateTime(s.openedAt, i18n.language),
                  out: formatBytes(s.bytesOut, i18n.language),
                })}
              </span>{" "}
              <Button variant="danger" onClick={() => setConfirm(s.id)}>
                {t("runners.terminalEnd")}
              </Button>
            </li>
          ))}
        </ul>
      )}
      {recs?.enabled && (
        <>
          <h3>{t("runners.terminalRecordings")}</h3>
          <p className="muted">{t("runners.terminalRecordingsHint")}</p>
          {recs.recordings.length === 0 ? (
            <p className="muted">{t("runners.terminalNoRecordings")}</p>
          ) : (
            <ul>
              {recs.recordings.map((rec) => (
                <li key={rec.session}>
                  <a href={terminalRecordingURL(runner.id, rec.session)} download>
                    {t("runners.terminalRecordingLink", {
                      date: formatDateTime(rec.modifiedAt, i18n.language),
                      size: formatBytes(rec.size, i18n.language),
                    })}
                  </a>
                </li>
              ))}
            </ul>
          )}
        </>
      )}
      {confirm && (
        <ConfirmDialog
          title={t("runners.terminalEndTitle")}
          text={t("runners.terminalEndText")}
          confirmLabel={t("runners.terminalEnd")}
          cancelLabel={t("users.cancel")}
          busy={end.isPending}
          onConfirm={() => void endSession(confirm)}
          onCancel={() => setConfirm(null)}
        />
      )}
    </Card>
  );
}
