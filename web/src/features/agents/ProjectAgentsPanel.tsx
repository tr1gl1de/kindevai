import { useState } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { AgentCli } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { DataTable, type Column } from "../../ui/DataTable";
import { ErrorState, FormAlert, Loading } from "../../ui/feedback";
import { errorMessage, useLoadFailed } from "../../ui/errors";
import { useNotify } from "../../ui/notify";
import { useProjectAgents, useSetAgentSwitch } from "./api";
import { BindingsEditor } from "./BindingsEditor";
import "./agents.css";

/** A project's AI CLI allowlist and role binding overrides (Owner or the project's admin). */
export function ProjectAgentsPanel({ projectId }: { projectId: string }) {
  const { t } = useTranslation();
  const settings = useProjectAgents(projectId);
  const failed = useLoadFailed(settings);
  const toggle = useSetAgentSwitch({ projectId });
  const notify = useNotify();
  const [error, setError] = useState<string>();

  async function flip(agent: AgentCli, enabled: boolean) {
    setError(undefined);
    try {
      await toggle.mutateAsync({ agent, enabled });
      notify(
        t(enabled ? "agents.enabledNotice" : "agents.disabledNotice", {
          cli: t(`agents.cli_${agent}`),
        }),
      );
    } catch (err) {
      setError(
        isApiError(err, "disabled_globally")
          ? t("agents.err_disabled_globally")
          : errorMessage(t, err),
      );
    }
  }

  type Row = NonNullable<typeof settings.data>["agents"][number];
  const columns: Column<Row>[] = [
    { key: "cli", header: t("agents.cliColumn"), render: (a) => <strong>{t(`agents.cli_${a.agent}`)}</strong> },
    { key: "global", inList: "facts", header: t("agents.globalColumn"), render: (a) => t(a.global ? "agents.enabled" : "agents.disabledGlobally") },
    {
      key: "project",
      inList: "status",
      header: t("agents.projectColumn"),
      render: (a) => <Badge>{t(a.effective ? "agents.inUse" : "agents.notInUse")}</Badge>,
    },
    {
      key: "actions",
      inList: "actions",
      header: t("agents.actionsColumn"),
      render: (a) => {
        const cli = t(`agents.cli_${a.agent}`);
        if (!a.global && !a.project.enabled) return <span className="muted">{t("agents.ownerOnly")}</span>;
        return (
          <Button variant="ghost" size="sm" disabled={toggle.isPending} onClick={() => void flip(a.agent, !a.project.enabled)}>
            {t(a.project.enabled ? "agents.disableInProject" : "agents.enableInProject", { cli })}
          </Button>
        );
      },
    },
  ];

  return (
    <section aria-labelledby="project-agents-title" className="page-section">
      <h2 id="project-agents-title">{t("agents.projectTitle")}</h2>
      <p className="muted">{t("agents.projectIntro")}</p>
      {settings.isPending ? (
        <Loading />
      ) : failed || !settings.data ? (
        <ErrorState
          message={errorMessage(t, settings.error)}
          onRetry={() => void settings.refetch()}
        />
      ) : (
        <>
          <FormAlert message={error} />
          <DataTable
            caption={t("agents.projectTitle")}
            columns={columns}
            rows={settings.data.agents}
            rowKey={(a) => a.agent}
          />
          <h3>{t("agents.bindingsTitle")}</h3>
          <p className="muted">{t("agents.projectBindingsIntro")}</p>
          <BindingsEditor
            scope={{ projectId }}
            bindings={settings.data.bindings}
          />
        </>
      )}
    </section>
  );
}
