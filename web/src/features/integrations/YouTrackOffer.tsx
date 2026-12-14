import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { Project } from "../../api/types";
import { Button } from "../../ui/Button";
import { useIntegrations, useProjectIntegrations } from "./api";
import { YouTrackBinding } from "./YouTrackBinding";

/**
 * After a project was created (KIN-322): its YouTrack project, if the installation has YouTrack. Nothing has to be
 * answered; the link can be made later on the project's page.
 */
export function YouTrackOffer({ project }: { project: Project }) {
  const { t } = useTranslation();
  const connected = !!useIntegrations().data?.youtrack;
  const link = useProjectIntegrations(project.id, connected);
  const [open, setOpen] = useState(false);
  const [later, setLater] = useState(false);
  if (!connected || later || !link.data || link.data.youtrackProject) return null;
  return (
    <section className="card youtrack-offer" aria-labelledby="youtrack-offer">
      <h2 id="youtrack-offer">{t("integrations.youtrackOfferTitle", { project: project.name })}</h2>
      <p className="muted">{t("integrations.youtrackOffer")}</p>
      <div className="form-actions">
        <Button variant="primary" onClick={() => setOpen(true)}>
          {t("integrations.youtrackOfferChoose")}
        </Button>
        <Button variant="ghost" onClick={() => setLater(true)}>
          {t("integrations.youtrackOfferLater")}
        </Button>
      </div>
      {open && <YouTrackBinding project={project} current="" onDone={() => setOpen(false)} />}
    </section>
  );
}
