import { useTranslation } from "react-i18next";
import type { PlanRepository } from "../../api/types";

/**
 * Which repositories a plan changes and why (KIN-325), read before it is approved. Nothing for a plan in one repository:
 * its summary says it all.
 */
export function PlanRepositories({ repositories = [], steps }: { repositories?: PlanRepository[]; steps: { title: string; repository: string }[] }) {
  const { t } = useTranslation();
  if (repositories.length < 2) return null;
  return (
    <>
      <dt>{t("tasks.planRepositories", { count: repositories.length })}</dt>
      <dd>
        <ul className="plain-list plan-repositories">
          {repositories.map((r) => (
            <li key={r.repository}>
              <strong>{r.repository}</strong>
              {/* Without a reason its steps tell what happens there. */}
              <p>{r.why || steps.filter((s) => s.repository === r.repository).map((s) => s.title).join("; ")}</p>
            </li>
          ))}
        </ul>
        <p className="muted small">{t("tasks.planRepositoriesHint")}</p>
      </dd>
    </>
  );
}
