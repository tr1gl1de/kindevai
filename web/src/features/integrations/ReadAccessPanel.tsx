import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { ReadAccess } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Card, Section } from "../../ui/Card";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { DataTable, type Column } from "../../ui/DataTable";
import { ExternalLink } from "../../ui/ExternalLink";
import { Intro } from "../../ui/Intro";
import { ErrorState, FormAlert } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { StepUpDialog } from "../identity/StepUpDialog";
import { stepUpRequired, type StepUpMethod } from "../identity/stepUp";
import { docsUrl } from "../runners/install";
import { useReadAccess, useSetReadAccess } from "./readAccessApi";
import "./integrations.css";

type Runner = ReadAccess["runners"][number];

/**
 * May the agents read the project's other repositories (KIN-329)? Owner only; a project with one repository has nothing to
 * decide. Turning it on asks for a confirmation and a step-up; turning it off works at once.
 */
export function ReadAccessPanel({ projectId }: { projectId: string }) {
  const { t, i18n } = useTranslation();
  const q = useReadAccess(projectId);
  const [asking, setAsking] = useState(false);
  const a = q.data;
  if (q.isError) return <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />;
  if (!a || (a.repositories < 2 && !a.enabled)) return null;
  return (
    <Section
      title={t("readAccess.title")}
      actions={
        <Button onClick={() => setAsking(true)}>
          {t(a.enabled ? "readAccess.turnOff" : "readAccess.turnOn")}
        </Button>
      }
    >
      <Intro text={t("readAccess.intro")} more={t("readAccess.introMore")} />
      <div className="read-access">
        <Card title={t(a.enabled ? "readAccess.isOn" : "readAccess.isOff")} headingLevel={3}>
          <p>{t(a.enabled ? "readAccess.onText" : "readAccess.offText")}</p>
          {a.enabled && a.public.length > 0 && <p>{t("readAccess.public", { repositories: a.public.join(", ") })}</p>}
          {a.setAt && <p className="muted small">{t("readAccess.setBy", { by: a.setBy, at: formatDateTime(a.setAt, i18n.language) })}</p>}
        </Card>
        <Enforced runners={a.runners} />
      </div>
      {asking && <Ask projectId={projectId} a={a} onDone={() => setAsking(false)} />}
    </Section>
  );
}

/** What holds on every runner, and what each of this project's runners adds or lacks. */
function Enforced({ runners }: { runners: Runner[] }) {
  const { t, i18n } = useTranslation();
  const state = (r: Runner) => (!r.supported ? "old" : r.strict ? "strict" : "open");
  const tone = { old: "neutral", strict: "success", open: "warning" } as const;
  const columns: Column<Runner>[] = [
    { key: "runner", header: t("readAccess.runner"), render: (r) => r.name },
    { key: "state", inList: "status", header: t("readAccess.protection"), render: (r) => <Badge tone={tone[state(r)]}>{t(`readAccess.state_${state(r)}`)}</Badge> },
    { key: "means", inList: "below", header: t("readAccess.means"), render: (r) => t(`readAccess.means_${state(r)}`) },
  ];
  return (
    <Card title={t("readAccess.enforced")} headingLevel={3}>
      <p>{t("readAccess.everywhere")}</p>
      {runners.length > 0 ? (
        <DataTable caption={t("readAccess.enforced")} columns={columns} rows={runners} rowKey={(r) => r.id} />
      ) : (
        <p className="muted">{t("readAccess.noRunners")}</p>
      )}
      <ExternalLink className="tap-link" href={docsUrl(i18n.language, "security/#read-access")}>
        {t("readAccess.docs")}
      </ExternalLink>
    </Card>
  );
}

function Ask({ projectId, a, onDone }: { projectId: string; a: ReadAccess; onDone: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const save = useSetReadAccess(projectId);
  const [stepUp, setStepUp] = useState<{ scope: string; methods: StepUpMethod[] }>();
  const [error, setError] = useState<string>();
  const to = a.enabled ? "off" : "on";
  async function put() {
    setError(undefined);
    try {
      await save.mutateAsync(!a.enabled);
      notify(t(`readAccess.saved_${to}`));
      onDone();
    } catch (err) {
      const su = stepUpRequired(err);
      if (su) setStepUp(su);
      else setError(errorMessage(t, err));
    }
  }
  if (stepUp)
    return (
      <StepUpDialog
        scope={stepUp.scope}
        action={t("readAccess.stepUp")}
        methods={stepUp.methods}
        onCancel={onDone}
        onGranted={() => {
          setStepUp(undefined);
          void put();
        }}
      />
    );
  return (
    <ConfirmDialog
      title={t(`readAccess.confirm_${to}`)}
      text={t(`readAccess.confirmText_${to}`)}
      confirmLabel={t(`readAccess.confirmYes_${to}`)}
      cancelLabel={t("readAccess.cancel")}
      tone="primary"
      busy={save.isPending}
      onConfirm={() => void put()}
      onCancel={onDone}
    >
      {!a.enabled && a.public.length > 0 && <p>{t("readAccess.public", { repositories: a.public.join(", ") })}</p>}
      <FormAlert message={error} />
    </ConfirmDialog>
  );
}
