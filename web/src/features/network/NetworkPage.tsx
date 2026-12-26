import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { isApiError } from "../../api/client";
import type { NetworkProfile } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { DataTable, type Column } from "../../ui/DataTable";
import { Disclosure } from "../../ui/Disclosure";
import { EmptyState, ErrorState, FormAlert, Loading } from "../../ui/feedback";
import { errorMessage, useShownData } from "../../ui/errors";
import { useListMotion } from "../../ui/motion/useListMotion";
import { useNotify } from "../../ui/notify";
import { PageHeader } from "../../ui/PageHeader";
import { closeWhenRefused } from "../../ui/refusal";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { useProjects } from "../projects/api";
import { useRunners } from "../runners/api";
import { EgressCheckNotice } from "../runners/EgressCheck";
import { useDeleteNetworkProfile, useNetworkAssignments, useNetworkProfiles, useNetworkTests } from "./api";
import "./network.css";
import { NetworkTests } from "./NetworkTests";
import { ProfileForm } from "./ProfileForm";
import { Rules } from "./Rules";

/** Owner-only: network profiles, where they apply, and the network test. */
export function NetworkPage() {
  const { t } = useTranslation();
  const profiles = useNetworkProfiles();
  const list = useShownData(profiles);
  const failed = profiles.isError && !list;
  const runners = useRunners();
  const loading = useFirstLoad(profiles, runners, useProjects(), useNetworkAssignments(), useNetworkTests());
  const [editing, setEditing] = useState<NetworkProfile | "new" | null>(null);
  closeWhenRefused(profiles, editing !== null, () => setEditing(null));
  const create = (
    <Button variant="primary" onClick={() => setEditing("new")}>
      {t("network.newProfile")}
    </Button>
  );
  const none = list?.length === 0;
  return (
    <>
      <PageHeader title={t("network.title")} action={list && !loading && !none && create} />
      <p className="muted">{t("network.intro")}</p>
      <Disclosure className="learn-more" title={t("ui.learnMore")}>
        <p className="muted">
          {t("network.introMore")} <Link to="/machines">{t("network.introMachines")}</Link>
        </p>
      </Disclosure>
      {!loading && <EgressCheckNotice runners={runners.data ?? []} />}
      {failed ? (
        <ErrorState message={errorMessage(t, profiles.error)} onRetry={() => void profiles.refetch()} />
      ) : !list || loading ? (
        <Loading />
      ) : (
        <>
          <section aria-labelledby="profiles-title" className="page-section">
            <h2 id="profiles-title">{t("network.profiles")}</h2>
            {none ? (
              <EmptyState title={t("network.noProfiles")} action={create}>
                <p>{t("network.noProfilesHint")}</p>
              </EmptyState>
            ) : (
              <ProfileList profiles={list} onEdit={setEditing} />
            )}
          </section>
          {!none && <Rules profiles={list} />}
          <NetworkTests profiles={list} />
        </>
      )}
      {editing && <ProfileForm key={editing === "new" ? "new" : editing.id} profile={editing === "new" ? null : editing} onDone={() => setEditing(null)} />}
    </>
  );
}

function ProfileList({ profiles, onEdit }: { profiles: NetworkProfile[]; onEdit: (p: NetworkProfile) => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const del = useDeleteNetworkProfile();
  const motion = useListMotion();
  const [confirm, setConfirm] = useState<NetworkProfile | null>(null);
  const [error, setError] = useState<string>();

  async function doDelete(p: NetworkProfile) {
    setError(undefined);
    const request = del.mutateAsync(p.id);
    motion.expectChange(request);
    try {
      await request;
      notify(t("network.deleted", { name: p.name }));
    } catch (err) {
      setError(isApiError(err, "in_use") ? t("network.inUse") : errorMessage(t, err));
    } finally {
      setConfirm(null);
    }
  }

  const columns: Column<NetworkProfile>[] = [
    { key: "name", header: t("network.name"), render: (p) => <strong>{p.name}</strong> },
    {
      key: "enforcement",
      inList: "status",
      header: t("network.enforcement"),
      render: (p) => <Badge>{t(`network.enforcement_${p.enforcement}`)}</Badge>,
    },
    {
      key: "proxy",
      inList: "below",
      header: t("network.proxy"),
      render: (p) => (
        <>
          <span className="proxy-url">{p.proxy?.url ?? t("network.direct")}</span>
          {p.passwordSet && <span className="muted small"> {t("network.passwordSet")}</span>}
        </>
      ),
    },
    { key: "ip", hideBelow: 700, header: t("network.expectedIp"), render: (p) => [p.expectedIpv4, p.expectedIpv6].filter(Boolean).join(", ") || "—" },
    { key: "used", hideBelow: 960, header: t("network.assignedTo"), render: (p) => (p.assigned.length ? t("network.places", { count: p.assigned.length }) : t("network.unassigned")) },
    {
      key: "actions",
      inList: "actions",
      hideHeader: true,
      className: "cell-actions",
      header: t("network.actions"),
      render: (p) => (
        <div className="row-actions">
          <Button size="sm" onClick={() => onEdit(p)} aria-label={t("network.editNamed", { name: p.name })}>
            {t("network.edit")}
          </Button>
          <Button size="sm" variant="ghost" onClick={() => setConfirm(p)} aria-label={t("network.deleteNamed", { name: p.name })}>
            {t("network.delete")}
          </Button>
        </div>
      ),
    },
  ];

  return (
    <>
      <FormAlert message={error} />
      <DataTable caption={t("network.profiles")} columns={columns} rows={profiles} rowKey={(p) => p.id} listBelow={560} motion={motion} />
      {confirm && (
        <ConfirmDialog
          title={t("network.deleteTitle", { name: confirm.name })}
          text={t("network.deleteText")}
          confirmLabel={t("network.delete")}
          cancelLabel={t("users.cancel")}
          busy={del.isPending}
          onConfirm={() => void doDelete(confirm)}
          onCancel={() => setConfirm(null)}
        />
      )}
    </>
  );
}
