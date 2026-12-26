import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { isApiError } from "../../api/client";
import type { NetworkProfile, NetworkTest } from "../../api/types";
import { Badge, type Tone } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Section } from "../../ui/Card";
import { Name } from "../../ui/CliText";
import { DataTable, type Column } from "../../ui/DataTable";
import { DescriptionList } from "../../ui/DescriptionList";
import { SelectField } from "../../ui/Field";
import { EmptyState, ErrorState, FormAlert, Loading } from "../../ui/feedback";
import { errorMessage, useShownData } from "../../ui/errors";
import { RelativeTime } from "../../ui/RelativeTime";
import { infoIcon, successIcon } from "../../ui/icons";
import { useRunners } from "../runners/api";
import { useNetworkTests, useRequestNetworkTest } from "./api";
import { codeMessage, reason } from "./codes";

const TONE: Record<NetworkTest["status"], Tone> = { pending: "neutral", ok: "neutral", failed: "danger", timed_out: "warning" };
const SHOWN = 5;

/** The network test: from which machine, through which profile, and what the last ones found (checks under the row). */
export function NetworkTests({ profiles }: { profiles: NetworkProfile[] }) {
  const { t } = useTranslation();
  const runners = useRunners();
  const tests = useNetworkTests();
  const request = useRequestNetworkTest();
  const found = useShownData(tests);
  const machines = useShownData(runners);
  const active = (machines ?? []).filter((r) => r.status === "approved");
  const [runnerId, setRunnerId] = useState("");
  const [profileId, setProfileId] = useState("");
  const [all, setAll] = useState(false);
  const [error, setError] = useState<string>();
  const runnerName = (id: string) => machines?.find((r) => r.id === id)?.hostname || id;
  const profileName = (id: string) => (id ? (profiles.find((p) => p.id === id)?.name ?? id) : t("network.effective"));
  const ips = (...list: string[]) => list.filter(Boolean).join(", ") || "—";

  async function onSubmit(ev: FormEvent) {
    ev.preventDefault();
    setError(undefined);
    const rid = runnerId || active[0]?.id;
    if (!rid) return;
    try {
      await request.mutateAsync({ runnerId: rid, profileId });
    } catch (err) {
      setError(isApiError(err, "validation") ? codeMessage(t, err.detail) : errorMessage(t, err));
    }
  }

  const columns: Column<NetworkTest>[] = [
    { key: "runner", header: t("network.testRunner"), render: (x) => <strong><Name>{runnerName(x.runnerId)}</Name></strong> },
    { key: "status", inList: "status", header: t("network.result"), render: (x) => <Badge tone={TONE[x.status]} icon={x.status === "ok" ? successIcon : x.status === "pending" ? infoIcon : undefined}>{t(`network.status_${x.status}`)}</Badge> },
    { key: "observed", inList: "facts", header: t("network.observedIp"), render: (x) => ips(x.observedIpv4, x.observedIpv6) },
    { key: "reason", inList: "below", header: t("network.reason"), render: (x) => x.code && `${reason(t, x.code)}${x.detail ? ` (${x.detail})` : ""}` },
    { key: "profile", hideBelow: 800, header: t("network.testProfile"), render: (x) => profileName(x.profileId) },
    { key: "when", hideBelow: 700, header: t("network.checkedAt"), render: (x) => <RelativeTime iso={x.completedAt ?? x.requestedAt} /> },
  ];
  const latest = found?.[0];

  return (
    <Section title={t("network.test")} description={t("network.testIntro")}>
      {machines && active.length === 0 ? (
        <EmptyState title={t("network.noRunners")} mood="none">
          <Link to="/machines">{t("network.openMachines")}</Link>
        </EmptyState>
      ) : (
        active.length > 0 && (
          <form noValidate onSubmit={(e) => void onSubmit(e)} aria-label={t("network.test")} className="network-test">
            <FormAlert message={error} />
            <SelectField label={t("network.testRunner")} value={runnerId || active[0]!.id} onChange={(e) => setRunnerId(e.target.value)}>
              {active.map((r) => (
                <option key={r.id} value={r.id}>
                  {r.hostname || r.id}
                </option>
              ))}
            </SelectField>
            <SelectField label={t("network.testProfile")} value={profileId} onChange={(e) => setProfileId(e.target.value)}>
              <option value="">{t("network.effective")}</option>
              {profiles.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </SelectField>
            <Button type="submit" loading={request.isPending} loadingText={t("form.submitting")}>
              {t("network.runTest")}
            </Button>
          </form>
        )
      )}
      <p className="visually-hidden" aria-live="polite">
        {latest && `${runnerName(latest.runnerId)}: ${t(`network.status_${latest.status}`)}`}
      </p>
      {tests.isPending ? (
        <Loading />
      ) : !found ? (
        <ErrorState message={errorMessage(t, tests.error)} onRetry={() => void tests.refetch()} />
      ) : found.length === 0 ? (
        active.length > 0 && <p className="muted">{t("network.noTests")}</p>
      ) : (
        <>
          <DataTable
            caption={t("network.recentTests")}
            showCaption
            columns={columns}
            rows={all ? found : found.slice(0, SHOWN)}
            rowKey={(x) => x.id}
            listBelow={620}
            details={{
              label: t("network.testDetails"),
              name: (x) => runnerName(x.runnerId),
              render: (x) => (
                <>
                  <DescriptionList
                    items={[
                      { label: t("network.testProfile"), value: profileName(x.profileId) },
                      { label: t("network.expectedIp"), value: ips(x.expectedIpv4, x.expectedIpv6) },
                      { label: t("network.checkedAt"), value: <RelativeTime iso={x.completedAt ?? x.requestedAt} /> },
                    ]}
                  />
                  {x.checks.length > 0 && (
                    <ul className="checks">
                      {x.checks.map((c) => (
                        <li key={c.name}>
                          {c.ok ? t("network.checkOk") : t("network.checkFailed")} — {c.name} ({c.host})
                          {c.ok ? `, ${c.latencyMs} ms` : `: ${reason(t, c.code)}`}
                        </li>
                      ))}
                    </ul>
                  )}
                </>
              ),
            }}
          />
          {found.length > SHOWN && !all && (
            <Button variant="ghost" onClick={() => setAll(true)}>
              {t("network.allTests", { count: found.length })}
            </Button>
          )}
        </>
      )}
    </Section>
  );
}
