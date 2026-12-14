import { useTranslation } from "react-i18next";
import type { Project } from "../../api/types";
import { Badge } from "../../ui/Badge";

export function RoleLabel({ role }: { role: Project["myRole"] }) {
  const { t } = useTranslation();
  return <Badge>{t(`projects.role_${role}`)}</Badge>;
}
