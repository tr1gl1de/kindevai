import { useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { ApiError } from "../../api/client";
import type { AgentCli, AgentSettings } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Section } from "../../ui/Card";
import { Name } from "../../ui/CliText";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { DataTable, type Column } from "../../ui/DataTable";
import { ErrorState, FormAlert, Loading, PageHeading } from "../../ui/feedback";
import { errorMessage, useLoadFailed } from "../../ui/errors";
import { formatDateTime, formatDuration } from "../../ui/format";
import { Intro } from "../../ui/Intro";
import { successIcon } from "../../ui/icons";
import { useNotify } from "../../ui/notify";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { Meter } from "../../ui/Meter";
import { useDiscussionLimits } from "../planDiscussion/api";
import { LimitsSection } from "../planDiscussion/LimitsSection";
import { useRunners } from "../runners/api";
import { useAgentSettings, useEmergencyStop, useMarkCLIReady, useSetAgentSwitch } from "./api";
import { BindingsEditor } from "./BindingsEditor";
import "./agents.css";

/**
 * Agents (Owner): who does each part of a task, which programs may run and, apart from the everyday switches, the
 * emergency stop (KIN-279). What waits for the Owner stands first.
 */
export function AgentsPage() {
  const { t } = useTranslation();
  const settings = useAgentSettings();
  const failed = useLoadFailed(settings);
  const loading = useFirstLoad(settings, useRunners(), useDiscussionLimits());
  return (
    <>
      <PageHeading>{t("agents.title")}</PageHeading>
      <p className="muted">{t("agents.intro")}</p>
      {failed ? (
        <ErrorState message={errorMessage(t, settings.error)} onRetry={() => void settings.refetch()} />
      ) : !settings.data || loading ? (
        <Loading />
      ) : (
        <>
          {settings.data.cooldowns.length > 0 && <Cooldowns settings={settings.data} />}
          <Section title={t("agents.bindingsTitle")} description={t("agents.bindingsIntro")}>
            <BindingsEditor scope={{}} bindings={settings.data.bindings} />
          </Section>
          <Switches settings={settings.data} />
          <LimitsSection />
          <EmergencyStop settings={settings.data} />
        </>
      )}
    </>
  );
}

type Switch = AgentSettings["switches"][number];

function Switches({ settings }: { settings: AgentSettings }) {
  const { t, i18n } = useTranslation();
  const notify = useNotify();
  const toggle = useSetAgentSwitch({});
  const [error, setError] = useState<string>();

  async function flip(agent: AgentCli, enabled: boolean) {
    setError(undefined);
    try {
      await toggle.mutateAsync({ agent, enabled });
      notify(t(enabled ? "agents.enabledNotice" : "agents.disabledNotice", { cli: t(`agents.cli_${agent}`) }));
    } catch (err) {
      setError(errorMessage(t, err));
    }
  }

  const changed: Column<Switch> = {
    key: "changed",
    inList: "below",
    header: t("agents.changedColumn"),
    render: (s) => s.set && s.updatedAt && <span className="muted small">{t("agents.changedBy", { by: s.updatedBy, at: formatDateTime(s.updatedAt, i18n.language) })}</span>,
  };
  const columns: Column<Switch>[] = [
    { key: "cli", header: t("agents.cliColumn"), render: (s) => <strong>{t(`agents.cli_${s.agent}`)}</strong> },
    {
      key: "status",
      inList: "status",
      header: t("agents.statusColumn"),
      render: (s) => <Badge icon={s.enabled ? successIcon : undefined}>{t(s.enabled ? "agents.enabled" : "agents.disabled")}</Badge>,
    },
    ...(settings.switches.some((s) => s.set) ? [changed] : []),
    {
      key: "actions",
      inList: "actions",
      hideHeader: true,
      className: "cell-actions",
      header: t("agents.actionsColumn"),
      render: (s) => (
        <Button size="sm" disabled={toggle.isPending} onClick={() => void flip(s.agent, !s.enabled)}>
          {t(s.enabled ? "agents.disable" : "agents.enable", { cli: t(`agents.cli_${s.agent}`) })}
        </Button>
      ),
    },
  ];

  return (
    <Section title={t("agents.clisTitle")} description={t("agents.clisIntro")}>
      <FormAlert message={error} />
      <DataTable caption={t("agents.clisTitle")} columns={columns} rows={settings.switches} rowKey={(s) => s.agent} listBelow={520} />
      {settings.cooldowns.length === 0 && <p className="muted small">{t("agents.noCooldowns")}</p>}
    </Section>
  );
}

function EmergencyStop({ settings }: { settings: AgentSettings }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const stop = useEmergencyStop();
  const [confirm, setConfirm] = useState<AgentCli>();
  const [error, setError] = useState<string>();
  const name = (a: AgentCli) => t(`agents.cli_${a}`);

  async function emergency(agent: AgentCli) {
    setError(undefined);
    try {
      const r = await stop.mutateAsync(agent);
      notify(t("agents.stoppedNotice", { cli: name(agent), count: r.stopped }));
    } catch (err) {
      setError(errorMessage(t, err));
    } finally {
      setConfirm(undefined);
    }
  }

  return (
    <>
      <Section title={t("agents.emergencyTitle")} description={t("agents.emergencyText")}>
        <FormAlert message={error} />
        <div className="form-actions">
          {settings.switches.map((s) => (
            <Button key={s.agent} variant="danger" onClick={() => setConfirm(s.agent)}>
              {t("agents.emergencyStop", { cli: name(s.agent) })}
            </Button>
          ))}
        </div>
      </Section>
      {confirm && (
        <ConfirmDialog
          title={t("agents.stopTitle", { cli: name(confirm) })}
          text={t("agents.stopText", { cli: name(confirm) })}
          confirmLabel={t("agents.stopConfirm")}
          cancelLabel={t("agents.cancel")}
          busy={stop.isPending}
          onConfirm={() => void emergency(confirm)}
          onCancel={() => setConfirm(undefined)}
        />
      )}
    </>
  );
}

type Hold = AgentSettings["cooldowns"][number];

function Cooldowns({ settings }: { settings: AgentSettings }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const ready = useMarkCLIReady();
  const runners = useRunners();
  const qc = useQueryClient();
  const [error, setError] = useState<string>();
  const machine = (id: string) => runners.data?.find((r) => r.id === id)?.hostname || id;

  async function markReady({ runnerId, agent }: Hold) {
    setError(undefined);
    try {
      await ready.mutateAsync({ runnerId, agent });
      notify(t("agents.readyNotice", { cli: t(`agents.cli_${agent}`), runner: machine(runnerId) }));
    } catch (err) {
      // Already lifted (the CLI worked again or another click won): the list refreshes.
      if (err instanceof ApiError && err.status === 404) await qc.invalidateQueries({ queryKey: ["agents"] });
      else setError(errorMessage(t, err));
    }
  }

  const columns: Column<Hold>[] = [
    { key: "cli", header: t("agents.cliColumn"), render: (c) => <strong>{t(`agents.cli_${c.agent}`)}</strong> },
    {
      key: "runner",
      inList: "facts",
      header: t("agents.runnerColumn"),
      render: (c) => (
        <Link to={`/machines/${encodeURIComponent(c.runnerId)}`}>
          <Name>{machine(c.runnerId)}</Name>
        </Link>
      ),
    },
    { key: "cause", inList: "status", header: t("agents.causeColumn"), render: (c) => <Badge tone={c.parked ? "warning" : "neutral"}>{t(`agents.cause_${c.cause}`)}</Badge> },
    {
      key: "until",
      inList: "below",
      header: t("agents.timeLeft"),
      render: (c) => <HoldLeft hold={c} />,
    },
    { key: "reason", header: t("agents.reasonColumn"), render: (c) => c.reason },
    {
      key: "actions",
      inList: "below",
      hideHeader: true,
      header: t("agents.actionsColumn"),
      render: (c) => (
        <Button size="sm" disabled={ready.isPending} onClick={() => void markReady(c)}>
          {t("agents.markReady", { cli: t(`agents.cli_${c.agent}`), runner: machine(c.runnerId) })}
        </Button>
      ),
    },
  ];

  return (
    <section aria-labelledby="cooldowns-title" className="page-section">
      <h2 id="cooldowns-title">{t("agents.cooldownsTitle")}</h2>
      <Intro text={t("agents.cooldownsIntro")} more={t("agents.cooldownsIntroMore")} />
      <FormAlert message={error} />
      <DataTable caption={t("agents.cooldownsTitle")} columns={columns} rows={settings.cooldowns} rowKey={(c) => `${c.runnerId}/${c.agent}`} />
    </section>
  );
}

/**
 * KIN-408: the time a hold has left, as the shared gauge: the bar is the share of the whole hold (startedAt to until,
 * from the server) still to wait, the words say how long and until when. A hold without a known start shows the time
 * left with an empty, muted bar; a parked hold waits for the Owner: words only.
 */
function HoldLeft({ hold }: { hold: Hold }) {
  const { t, i18n } = useTranslation();
  const now = useNow(30_000);
  if (hold.parked) return <>{t("agents.waitingForYou", { count: hold.strikes })}</>;
  const lng = i18n.language;
  const left = Math.max(0, Date.parse(hold.until) - now);
  const window = hold.startedAt ? Date.parse(hold.until) - Date.parse(hold.startedAt) : null;
  const known = window !== null && Number.isFinite(window) && window > 0;
  const text =
    left <= 0
      ? t("agents.timeLeftEnded")
      : known
        ? t("agents.timeLeftValue", { left: formatDuration(left, lng), window: formatDuration(window, lng) })
        : t("agents.timeLeftOnly", { left: formatDuration(left, lng) });
  return (
    <Meter size="compact" label={t("agents.timeLeft")} value={known ? Math.min(100, (left / window) * 100) : null} valueText={text} tone={known ? "warning" : "muted"}>
      {t("agents.timeLeftUntil", { at: formatDateTime(hold.until, lng) })}
    </Meter>
  );
}

/** The time now, read again every `ms` (a countdown moves on while the page stays open). */
function useNow(ms: number): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const id = setInterval(() => setNow(Date.now()), ms);
    return () => clearInterval(id);
  }, [ms]);
  return now;
}
