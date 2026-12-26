import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Badge } from "../../ui/Badge";
import { Card } from "../../ui/Card";
import { successIcon } from "../../ui/icons";
import { useDemo } from "../demo/api";
import { INTEGRATION_TONE, type IntegrationStatus } from "./status";
import "./integrations.css";

/**
 * One connected system (KIN-279), a section of the page: what it is for, whether it works and what can be done; only what
 * needs a person or has failed is tinted (KIN-683). Its form opens from a button. In
 * demo mode the demo answers for every system (KIN-183), so none claims a connection.
 */
export function SystemCard({ id, title, about, status, actions, children }: {
  id?: string;
  title: string;
  about: string;
  status: IntegrationStatus;
  actions?: ReactNode;
  children?: ReactNode;
}) {
  const { t } = useTranslation();
  const demo = useDemo();
  const tone = INTEGRATION_TONE[status];
  const quiet = tone !== "warning" && tone !== "danger";
  return (
    <Card flat id={id} title={title} actions={actions} className="system-card">
      <p className="row system-state">
        {demo ? <Badge>{t("demo.integration")}</Badge> : <Badge tone={quiet ? "neutral" : tone} icon={status === "connected" || status === "configured" ? successIcon : undefined}>{t(`overview.integration_${status}`)}</Badge>}
        <span className="muted">{about}</span>
      </p>
      {children}
    </Card>
  );
}
