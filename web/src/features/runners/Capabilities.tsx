import { useTranslation } from "react-i18next";
import type { Runner } from "../../api/types";
import { Card } from "../../ui/Card";
import { CliText } from "../../ui/CliText";
import { DescriptionList } from "../../ui/DescriptionList";
import { formatDateTime } from "../../ui/format";
import "./runners.css";

const KNOWN_TOOLS = ["claude", "codex", "git", "docker"];

/** What the runner reported about itself (KIN-20): self-reported and for information only: it grants no permissions. */
export function CapabilitiesSection({ runner }: { runner: Runner }) {
  const { t, i18n } = useTranslation();
  const c = runner.capabilities;
  return (
    <Card title={t("runners.capabilities")} className="page-section">
      {!c ? (
        <p className="muted">{t("runners.capabilitiesNone")}</p>
      ) : (
        <>
          <p className="muted">{t("runners.capabilitiesHint", { date: formatDateTime(c.reportedAt, i18n.language) })}</p>
          <DescriptionList
            items={[
              { label: t("runners.platform"), value: `${c.os}/${c.arch}` },
              { label: t("runners.wsl"), value: t(c.wsl ? "runners.yes" : "runners.no") },
              { label: t("runners.strictEgress"), value: t(c.strictEgress ? "runners.supported" : "runners.notSupported") },
              {
                label: t("runners.terminal"),
                value: (
                  <>
                    {t(c.terminal ? "runners.terminalEnabled" : "runners.terminalDisabled")}
                    <span className="muted">
                      {" — "}
                      <CliText>{t("runners.terminalHint")}</CliText>
                    </span>
                  </>
                ),
              },
              ...KNOWN_TOOLS.map((name) => {
                const tool = c.tools.find((x) => x.name === name);
                return {
                  key: name,
                  label: <code>{name}</code>,
                  value: tool ? tool.version || t("runners.versionUnknown") : <span className="muted">{t("runners.toolMissing")}</span>,
                };
              }),
              {
                key: "seededRepos",
                label: t("runners.seededRepos"),
                value: c.seededRepos?.length ? (
                  <ul aria-label={t("runners.seededRepos")} className="plain-list seed-list">
                    {c.seededRepos.map((r) => (
                      <li key={r}>
                        <code>{r}</code>
                      </li>
                    ))}
                  </ul>
                ) : (
                  <span className="muted">
                    <CliText>{t("runners.seededReposNone")}</CliText>
                  </span>
                ),
              },
            ]}
          />
        </>
      )}
    </Card>
  );
}
