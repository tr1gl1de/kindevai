import { useTranslation } from "react-i18next";
import { Badge } from "../../ui/Badge";
import { useDemo } from "./api";
import "./demo.css";

/** The header's "Demo data" badge: everything on screen is the fake dataset of `make demo` (KIN-154). */
export function DemoBadge() {
  const { t } = useTranslation();
  if (!useDemo()) return null;
  return (
    <Badge accent className="demo-badge" title={t("demo.hint")}>
      {t("demo.badge")}
      <span className="visually-hidden"> — {t("demo.hint")}</span>
    </Badge>
  );
}
