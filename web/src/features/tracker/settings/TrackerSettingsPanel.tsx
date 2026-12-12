import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { Project, TrackerSettings } from "../../../api/types";
import { Section } from "../../../ui/Card";
import { errorMessage } from "../../../ui/errors";
import { ErrorState } from "../../../ui/feedback";
import { useFirstLoad } from "../../../ui/useFirstLoad";
import { Skeleton } from "../../../ui/Skeleton";
import { useTrackerSettings } from "./api";
import { BoardSettingsForm } from "./BoardSettingsForm";
import { useTrackerImport } from "./importApi";
import { ImportSection } from "./ImportSection";
import { ProviderSection } from "./ProviderSection";
import { ReadOnlySettings } from "./ReadOnlySettings";
import "../settingsStyles";

/** KIN-248: the project's Tracker tab. The Owner and the project admin change it, members read it. */
export function TrackerSettingsPanel({ project, canManage }: { project: Project; canManage: boolean }) {
  const { t } = useTranslation();
  const settings = useTrackerSettings(project.id);
  // The import stands over the board's form.
  const loading = useFirstLoad(settings, useTrackerImport(project.id, canManage && settings.data?.provider === "local"));
  return (
    <Section title={t("trackerSettings.title")} description={t("trackerSettings.intro")}>
      {settings.data && !loading ? (
        <Loaded project={project} settings={settings.data} canManage={canManage} />
      ) : settings.isError ? (
        <ErrorState message={errorMessage(t, settings.error)} onRetry={() => void settings.refetch()} />
      ) : (
        <Skeleton variant="card" lines={4} />
      )}
    </Section>
  );
}

function Loaded({ project, settings, canManage }: { project: Project; settings: TrackerSettings; canManage: boolean }) {
  const { t } = useTranslation();
  // The switch sends the saved settings, so it waits for unsaved ones.
  const [dirty, setDirty] = useState(false);
  return (
    <>
      <ProviderSection project={project} settings={settings} canManage={canManage} unsaved={dirty} />
      {settings.provider === "youtrack" && <p className="muted">{t("trackerSettings.boardYoutrackNote")}</p>}
      {canManage && settings.provider === "local" && <ImportSection projectId={project.id} settings={settings} />}
      {canManage && settings.provider === "local" ? (
        <BoardSettingsForm projectId={project.id} settings={settings} onDirty={setDirty} />
      ) : (
        <ReadOnlySettings settings={settings} note={!canManage} />
      )}
    </>
  );
}
