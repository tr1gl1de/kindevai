import { useEffect, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import type { EnrollmentToken, Runner } from "../../api/types";
import { Button } from "../../ui/Button";
import { Section } from "../../ui/Card";
import { DataTable, type Column, LIST_CARDS_BELOW } from "../../ui/DataTable";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { CopyButton } from "../../ui/CopyButton";
import { EmptyState, ErrorState, FormAlert, PageHeading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { enrollCommand, needsHttpsForRemote, useCreateEnrollmentToken, useEnrollmentTokens, useRevokeEnrollmentToken, useRunners } from "./api";
import { UsageIndicator, usageSortValue } from "./CliUsage";
import { StatusBadge } from "./StatusBadge";
import "./runners.css";
import { RelativeTime } from "../../ui/RelativeTime";
import { Intro } from "../../ui/Intro";
import { Name } from "../../ui/CliText";

/** Owner-only: enrolled machines and the "Add runner" flow with a one-time enrollment token. */
export function RunnersPage() {
  const { t } = useTranslation();
  const create = useCreateEnrollmentToken();
  const [shown, setShown] = useState<{ token: string; expiresAt: string } | null>(null);
  const [error, setError] = useState<string>();
  // KIN-162: with no runner the empty state carries the one primary action instead of the heading.
  const empty = useRunners().data?.length === 0;

  async function add() {
    setError(undefined);
    try {
      const r = await create.mutateAsync();
      create.reset(); // drop the response (with the token) from the mutation cache
      setShown({ token: r.token, expiresAt: r.enrollmentToken.expiresAt });
    } catch (err) {
      setError(errorMessage(t, err));
    }
  }

  return (
    <>
      <div className="page-head">
        <PageHeading>{t("runners.title")}</PageHeading>
        {!empty && (
          <Button
            variant="primary"
            onClick={() => void add()}
            disabled={shown !== null}
            loading={create.isPending}
            loadingText={t("form.submitting")}
          >
            {t("runners.add")}
          </Button>
        )}
      </div>
      <Intro text={t("runners.intro")} more={t("runners.introMore")} />
      <FormAlert message={error} />
      {shown && <TokenCard key={shown.token} {...shown} onDone={() => setShown(null)} />}
      <RunnerList
        enroll={
          <Button
            variant="primary"
            onClick={() => void add()}
            disabled={shown !== null}
            loading={create.isPending}
            loadingText={t("form.submitting")}
          >
            {t("runners.emptyAction")}
          </Button>
        }
      />
      <PendingTokens />
    </>
  );
}

/** One-time display of the token with install steps; the command never contains the token. */
function TokenCard({ token, expiresAt, onDone }: { token: string; expiresAt: string; onDone: () => void }) {
  const { t, i18n } = useTranslation();
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => heading.current?.focus(), []);
  const command = enrollCommand();
  return (
    <section className="card secret" aria-label={t("runners.tokenTitle")}>
      <h2 ref={heading} tabIndex={-1}>
        {t("runners.tokenTitle")}
      </h2>
      <p>{t("runners.tokenText", { date: formatDateTime(expiresAt, i18n.language) })}</p>
      <p>
        <code className="secret-value link">{token}</code>
      </p>
      <div className="form-actions">
        <CopyButton text={token} label={t("runners.copyToken")} failedHint={t("runners.copyFailed")} />
      </div>
      <ol className="steps">
        <li>{t("runners.step1")}</li>
        <li>
          {t("runners.step2")}
          <pre className="command">
            <code>{command}</code>
          </pre>
          <CopyButton text={command} label={t("runners.copyCommand")} failedHint={t("runners.copyFailed")} />
        </li>
        <li>{t("runners.step3")}</li>
      </ol>
      {needsHttpsForRemote() && <p className="warning">{t("runners.httpsWarning")}</p>}
      <div className="form-actions">
        <Button variant="primary" onClick={onDone}>
          {t("users.done")}
        </Button>
      </div>
    </section>
  );
}

function RunnerList({ enroll }: { enroll: ReactNode }) {
  const { t } = useTranslation();
  const runners = useRunners();
  const columns: Column<Runner>[] = [
    { key: "hostname", header: t("runners.hostname"), render: (r) => <Name>{r.hostname}</Name>, sortValue: (r) => r.hostname },
    { key: "status", header: t("runners.status"), render: (r) => <StatusBadge status={r.status} />, sortValue: (r) => r.status },
    {
      key: "usage",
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
        cardsBelow={LIST_CARDS_BELOW}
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
    { key: "expires", header: t("runners.tokenExpires"), render: (tok) => formatDateTime(tok.expiresAt, i18n.language) },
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
