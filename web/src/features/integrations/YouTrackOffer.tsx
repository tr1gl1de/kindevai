import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Project } from "../../api/types";
import { Button, buttonClass } from "../../ui/Button";
import { useKeepFocus } from "../machines/show";
import { useIntegrations, useProjectIntegrations } from "./api";
import { youtrackPlace } from "./youtrackPlace";

/**
 * After a project was created (KIN-322): the way to its YouTrack settings, if the installation has YouTrack. Nothing has to
 * be answered; the link can be made later in the same place, the project's Tracker tab (KIN-589).
 */
export function YouTrackOffer({ project }: { project: Project }) {
  const { t } = useTranslation();
  const connected = !!useIntegrations().data?.youtrack;
  const link = useProjectIntegrations(project.id, connected);
  const [later, setLater] = useState(false);
  useKeepFocus(later ? "later" : "offered"); // "Not now" leaves with the offer
  if (!connected || later || !link.data || link.data.youtrackProject) return null;
  return (
    <section className="card youtrack-offer" aria-labelledby="youtrack-offer">
      <h2 id="youtrack-offer">{t("integrations.youtrackOfferTitle", { project: project.name })}</h2>
      <p className="muted">{t("integrations.youtrackOffer")}</p>
      <div className="form-actions">
        <Link className={buttonClass("primary")} to={youtrackPlace(project.id)}>
          {t("integrations.youtrackOfferChoose")}
        </Link>
        <Button variant="ghost" onClick={() => setLater(true)}>
          {t("integrations.youtrackOfferLater")}
        </Button>
      </div>
    </section>
  );
}
