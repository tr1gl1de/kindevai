import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { Project } from "../../../api/types";
import { Section } from "../../../ui/Card";
import { errorMessage } from "../../../ui/errors";
import { ErrorState } from "../../../ui/feedback";
import { useFirstLoad } from "../../../ui/useFirstLoad";
import { Skeleton } from "../../../ui/Skeleton";
import { useProjectIntegrations } from "../../integrations/api";
import { useProjectYouTrack } from "../../integrations/intakeApi";
import { YouTrackIntakePart, YouTrackProjectPart, YouTrackRecentPart, YouTrackStatesPart } from "../../integrations/ProjectYouTrackPanel";
import { useTrackerSettings } from "./api";
import { BoardSettingsForm } from "./BoardSettingsForm";
import { useTrackerImport } from "./importApi";
import { ImportSection } from "./ImportSection";
import { ProviderSection } from "./ProviderSection";
import { ReadOnlySettings } from "./ReadOnlySettings";
import "../settingsStyles";

/**
 * The project's Tracker tab (KIN-248): everything about where its tasks come from. KIN-589: the YouTrack project, the source,
 * the states and the import stand in the order they are set up. The Owner and the project admin change it, members read it.
 */
export function TrackerSettingsPanel({ project, isOwner, canManage }: { project: Project; isOwner: boolean; canManage: boolean }) {
  const { t } = useTranslation();
  const settings = useTrackerSettings(project.id);
  const s = settings.data;
  const local = s?.provider === "local";
  // The switch and a new link act on the saved settings, so they wait for unsaved ones.
  const [dirty, setDirty] = useState(false);
  // Everything stands over something else: it shows together.
  const loading = useFirstLoad(settings, useTrackerImport(project.id, canManage && local), useProjectYouTrack(project.id), useProjectIntegrations(project.id, isOwner));
  if (loading) {
    return (
      <Section title={t("trackerSettings.title")} description={t("trackerSettings.intro")}>
        <Skeleton variant="card" lines={4} />
      </Section>
    );
  }
  return (
    <Section title={t("trackerSettings.title")} description={t("trackerSettings.intro")}>
      <YouTrackProjectPart project={project} isOwner={isOwner} unsaved={dirty} />
      {s ? (
        <ProviderSection project={project} settings={s} canManage={canManage} unsaved={dirty} />
      ) : settings.isError ? (
        <ErrorState message={errorMessage(t, settings.error)} onRetry={() => void settings.refetch()} />
      ) : (
        <Skeleton variant="card" lines={4} />
      )}
      <YouTrackIntakePart project={project} isOwner={isOwner} />
      <YouTrackStatesPart project={project} isOwner={isOwner} />
      {s && canManage && local && <ImportSection projectId={project.id} settings={s} />}
      <YouTrackRecentPart project={project} />
      {s?.provider === "youtrack" && <p className="muted">{t("trackerSettings.boardYoutrackNote")}</p>}
      {s && (canManage && local ? <BoardSettingsForm projectId={project.id} settings={s} onDirty={setDirty} /> : <ReadOnlySettings settings={s} note={!canManage} />)}
    </Section>
  );
}
