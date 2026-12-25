import { useTranslation } from "react-i18next";
import { CodeBlock } from "../../ui/CodeBlock";
import { Tabs } from "../../ui/Tabs";
import { authorizationHeader, claudeCommand, codexCommands, codexToml, genericJson } from "./commands";

/** One tab per client, each with the text to paste, with the address of this installation and the given token. */
export function ConnectTabs({ url, token }: { url: string; token: string }) {
  const { t } = useTranslation();
  return (
    <Tabs
      label={t("mcp.clients")}
      tabs={[
        {
          id: "claude",
          label: "Claude Code",
          content: (
            <div className="mcp-connect-text">
              <p>{t("mcp.claude.run")}</p>
              <CodeBlock language="bash" code={claudeCommand(url, token)} />
              <p className="muted">{t("mcp.claude.note")}</p>
            </div>
          ),
        },
        {
          id: "codex",
          label: "Codex",
          content: (
            <div className="mcp-connect-text">
              <p>{t("mcp.codex.run")}</p>
              <CodeBlock language="bash" code={codexCommands(url, token)} />
              <p className="muted">{t("mcp.codex.note")}</p>
              <p>{t("mcp.codex.config")}</p>
              <CodeBlock language="toml" code={codexToml(url)} />
            </div>
          ),
        },
        {
          id: "other",
          label: t("mcp.other.tab"),
          content: (
            <div className="mcp-connect-text">
              <p>{t("mcp.other.run")}</p>
              <CodeBlock language={t("mcp.other.address")} code={url} />
              <CodeBlock language={t("mcp.other.header")} code={authorizationHeader(token)} />
              <p>{t("mcp.other.json")}</p>
              <CodeBlock language="json" code={genericJson(url, token)} />
            </div>
          ),
        },
      ]}
    />
  );
}
