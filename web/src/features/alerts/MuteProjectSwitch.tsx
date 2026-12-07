import { useState } from "react";
import { useTranslation } from "react-i18next";
import { ErrorState, FormAlert } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { useNotify } from "../../ui/notify";
import { useMuteProject, useNotificationPreferences } from "./api";
import "./alerts.css";

/**
 * "Mute notifications for this project" on the project page (KIN-145): saved at once, like any switch. Muting stops
 * the project's task events and non-critical alerts; approvals and critical alerts always arrive (KIN-144).
 */
export function MuteProjectSwitch({ projectId, projectName }: { projectId: string; projectName: string }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const prefs = useNotificationPreferences();
  const mute = useMuteProject(projectId);
  const [error, setError] = useState<string>();
  const muted = prefs.data?.mutedProjects?.includes(projectId) ?? false;

  const busy = prefs.isPending || mute.isPending;

  async function onChange(on: boolean) {
    if (busy) return;
    setError(undefined);
    try {
      await mute.mutateAsync(on);
      notify(t(on ? "notifications.projectMuted" : "notifications.projectUnmuted", { project: projectName }));
    } catch (err) {
      setError(errorMessage(t, err));
    }
  }

  // Without the stored settings the switch would show "off" for a muted project: offer a retry instead.
  if (prefs.isError) {
    return (
      <div className="mute-project">
        <ErrorState message={errorMessage(t, prefs.error)} onRetry={() => void prefs.refetch()} />
      </div>
    );
  }

  return (
    <div className="mute-project">
      <FormAlert message={error} />
      <label className="switch">
        <input
          type="checkbox"
          role="switch"
          checked={muted}
          aria-checked={muted}
          // aria-disabled, not disabled: a disabled control drops keyboard focus while saving.
          aria-disabled={busy}
          aria-describedby="mute-project-hint"
          onChange={(e) => void onChange(e.target.checked)}
        />
        {t("notifications.muteProject")}
      </label>
      <p id="mute-project-hint" className="field-hint">
        {t("notifications.muteProjectHint")}
      </p>
    </div>
  );
}
