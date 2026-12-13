import { useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import type { EnrollmentToken, Runner } from "../../api/types";
import { Button } from "../../ui/Button";
import { Section } from "../../ui/Card";
import { DataTable, type Column, DENSE_LIST_BELOW } from "../../ui/DataTable";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { EmptyState, ErrorState, FormAlert } from "../../ui/feedback";
import { PageHeader } from "../../ui/PageHeader";
import { errorMessage } from "../../ui/errors";
import { formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { AddRunnerDialog } from "./AddRunner";
import { useEnrollmentTokens, useRevokeEnrollmentToken, useRunners } from "./api";
import { EgressCheckNotice } from "./EgressCheck";
import { UsageIndicator, usageSortValue } from "./UsageSummary";
import { StatusBadge } from "./StatusBadge";
import "./runners.css";
import { RelativeTime } from "../../ui/RelativeTime";
import { Intro } from "../../ui/Intro";
import { Name } from "../../ui/CliText";

/** Owner-only: enrolled machines and the "Add runner" dialog with the install command (KIN-266). */
export function RunnersPage() {
  const { t } = useTranslation();
  const [adding, setAdding] = useState(false);
  // KIN-162: with no runner the empty state carries the one primary action instead of the heading.
  const runners = useRunners();
  const empty = runners.data?.length === 0;
  const inHead = !runners.isPending && !empty; // never a button that moves away under the pointer
  const add = (
    <Button variant="primary" onClick={() => setAdding(true)}>
      {t("runners.add")}
    </Button>
  );
  return (
    <>
      <PageHeader title={t("runners.title")} action={inHead && add} />
      <Intro text={t("runners.intro")} more={t("runners.introMore")} />
      <EgressCheckNotice runners={runners.data ?? []} />
      <RunnerList enroll={add} />
      <PendingTokens />
      {adding && <AddRunnerDialog onClose={() => setAdding(false)} />}
    </>
  );
}

function RunnerList({ enroll }: { enroll: ReactNode }) {
  const { t } = useTranslation();
  const runners = useRunners();
  const columns: Column<Runner>[] = [
    { key: "hostname", header: t("runners.hostname"), render: (r) => <Name>{r.hostname}</Name>, sortValue: (r) => r.hostname },
    { key: "status", inList: "status", header: t("runners.status"), render: (r) => <StatusBadge status={r.status} />, sortValue: (r) => r.status },
    {
      key: "usage",
      inList: "facts",
      header: t("cliUsage.title"),
      render: (r) => <UsageIndicator snapshots={r.usage} />,
      sortValue: (r) => usageSortValue(r.usage),
    },
    // KIN-182: beside the context panel (1440 px) and on a tablet the fingerprint, platform and enrolled columns drop out
    // first (the runner's page shows them all).
    {
      key: "fingerprint",
      header: t("runners.fingerprint"),
      render: (r) => <code className="fingerprint">{r.fingerprint}</code>,
      hideBelow: 1200,
    },
    { key: "platform", header: t("runners.platform"), render: (r) => `${r.os}/${r.arch}`, hideBelow: 960, className: "cell-nowrap" },
    {
      key: "projects",
      header: t("runners.projects"),
      render: (r) => (r.projects.length ? r.projects.map((p) => p.name || p.id).join(", ") : t("runners.noProjects")),
    },
    {
      key: "enrolled",
      header: t("runners.enrolled"),
      render: (r) => <RelativeTime iso={r.enrolledAt} />,
      sortValue: (r) => r.enrolledAt,
      hideBelow: 880,
      className: "cell-nowrap",
    },
  ];
  return (
    <Section title={t("runners.listTitle")}>
      <DataTable
        caption={t("runners.listTitle")}
        columns={columns}
        rows={runners.data}
        rowKey={(r) => r.id}
        rowHref={(r) => `/runners/${encodeURIComponent(r.id)}`}
        listBelow={DENSE_LIST_BELOW}
        error={runners.isError && <ErrorState message={errorMessage(t, runners.error)} onRetry={() => void runners.refetch()} />}
        empty={
          <EmptyState title={t("runners.empty")} action={enroll}>
            <p className="muted">{t("runners.emptyHint")}</p>
          </EmptyState>
        }
      />
    </Section>
  );
}

/** Tokens that can still enroll a machine, so the Owner can withdraw one handed out by mistake. */
function PendingTokens() {
  const { t, i18n } = useTranslation();
  const notify = useNotify();
  const tokens = useEnrollmentTokens();
  const revoke = useRevokeEnrollmentToken();
  const [confirm, setConfirm] = useState<EnrollmentToken | null>(null);
  const [error, setError] = useState<string>();
  const pending = tokens.data?.filter((tok) => tok.state === "pending") ?? [];

  async function run(tok: EnrollmentToken) {
    setError(undefined);
    try {
      await revoke.mutateAsync(tok.id);
      notify(t("runners.tokenRevoked"));
    } catch (err) {
      setError(errorMessage(t, err));
    } finally {
      setConfirm(null);
    }
  }

  if (tokens.isError) return <ErrorState message={errorMessage(t, tokens.error)} onRetry={() => void tokens.refetch()} />;
  if (pending.length === 0) return <FormAlert message={error} />;
  const columns: Column<EnrollmentToken>[] = [
    { key: "state", header: t("runners.tokenState"), render: (tok) => t(`runners.tokenState_${tok.state}`) },
    { key: "expires", inList: "facts", header: t("runners.tokenExpires"), render: (tok) => formatDateTime(tok.expiresAt, i18n.language) },
    {
      key: "revoke",
      header: t("runners.revokeToken"),
      hideHeader: true,
      render: (tok) => (
        <Button variant="danger" size="sm" onClick={() => setConfirm(tok)}>
          {t("runners.revokeToken")}
        </Button>
      ),
    },
  ];
  return (
    <Section title={t("runners.tokensTitle")}>
      <FormAlert message={error} />
      <DataTable caption={t("runners.tokensTitle")} columns={columns} rows={pending} rowKey={(tok) => tok.id} />
      {confirm && (
        <ConfirmDialog
          title={t("runners.revokeTokenTitle")}
          text={t("runners.revokeTokenText")}
          confirmLabel={t("runners.revokeToken")}
          cancelLabel={t("users.cancel")}
          busy={revoke.isPending}
          onConfirm={() => void run(confirm)}
          onCancel={() => setConfirm(null)}
        />
      )}
    </Section>
  );
}
