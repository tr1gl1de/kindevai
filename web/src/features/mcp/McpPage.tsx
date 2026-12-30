import { Fragment, useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import { Badge, ToneIcon } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { Disclosure } from "../../ui/Disclosure";
import { errorMessage, useShownData } from "../../ui/errors";
import { ExternalLink } from "../../ui/ExternalLink";
import { FieldGroup } from "../../ui/FieldGroup";
import { EmptyState, ErrorState, FormAlert, Loading, PageHeading } from "../../ui/feedback";
import { formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { closeWhenRefused } from "../../ui/refusal";
import { RelativeTime } from "../../ui/RelativeTime";
import { docsUrl } from "../runners/install";
import { useMcpTokens, useRevokeMcpToken, type CreatedMcpToken, type McpToken } from "./api";
import { TOKEN_PLACEHOLDER } from "./commands";
import { ConnectTabs } from "./ConnectTabs";
import { CreateTokenForm } from "./CreateTokenForm";
import "./mcp.css";

// What the operation catalogue (internal/operations) offers a token; docs/site/content/mcp.md says the same.
const LIMITS = [
  ["mcp.limits.can", ["mcp.limits.read.tasks", "mcp.limits.read.running", "mcp.limits.read.tracker", "mcp.limits.read.chat", "mcp.limits.read.files"]],
  ["mcp.limits.canAct", ["mcp.limits.act.tasks", "mcp.limits.act.run", "mcp.limits.act.queue", "mcp.limits.act.tracker", "mcp.limits.act.chat"]],
  ["mcp.limits.cannot", ["mcp.limits.no.merge", "mcp.limits.no.plans", "mcp.limits.no.settings", "mcp.limits.no.tokens"]],
] as const;

/**
 * Account → MCP access (KIN-645): the user's own tokens for coding agents. A new token's value is held by this page's
 * state alone and is gone when its block is closed or the page is left.
 */
export function McpPage() {
  const { t, i18n } = useTranslation();
  const list = useMcpTokens();
  const data = useShownData(list);
  const [created, setCreated] = useState<CreatedMcpToken>();
  const heading = useRef<HTMLHeadingElement>(null);
  const nameInput = useRef<HTMLInputElement | null>(null);
  const backToForm = useRef(false);

  const madeId = created?.token.id;
  useEffect(() => {
    if (madeId) heading.current?.focus();
  }, [madeId]);

  const nameRef = useCallback((el: HTMLInputElement | null) => {
    nameInput.current = el;
    if (el && backToForm.current) {
      backToForm.current = false;
      el.focus();
    }
  }, []);

  const done = () => {
    backToForm.current = true;
    setCreated(undefined);
  };

  return (
    <div className="narrow mcp-page">
      <PageHeading>{t("mcp.title")}</PageHeading>
      <p className="muted">{t("mcp.intro")}</p>
      {list.isPending ? (
        <Loading />
      ) : !data ? (
        <ErrorState message={errorMessage(t, list.error)} onRetry={() => void list.refetch()} />
      ) : (
        <>
          {created ? (
            <section className="card mcp-connect" aria-labelledby="mcp-connect-title">
              <div className="card-header">
                <h2 id="mcp-connect-title" ref={heading} tabIndex={-1}>
                  {t("mcp.connect.title")}
                </h2>
              </div>
              <div className="card-body">
                <p className="mcp-once">
                  <ToneIcon tone="warning" className="mcp-once-icon" />
                  <span>{t("mcp.connect.once", { name: created.token.name })}</span>
                </p>
                <ConnectTabs url={created.serverUrl} token={created.value} />
                <div className="form-actions">
                  <Button onClick={done}>{t("mcp.connect.done")}</Button>
                </div>
              </div>
            </section>
          ) : (
            <Card title={t("mcp.create.title")}>
              <CreateTokenForm onCreated={setCreated} nameRef={nameRef} />
            </Card>
          )}
          <TokenList
            list={list}
            tokens={data.tokens}
            language={i18n.language}
            onRevoked={(id) => {
              if (id === created?.token.id) setCreated(undefined);
            }}
          />
          {!created && data.tokens.length > 0 && (
            <Disclosure title={t("mcp.connect.existing")} variant="section">
              <p className="muted">{t("mcp.connect.placeholder", { placeholder: TOKEN_PLACEHOLDER })}</p>
              <ConnectTabs url={data.serverUrl} token={TOKEN_PLACEHOLDER} />
            </Disclosure>
          )}
          <section className="mcp-limits-part" aria-labelledby="mcp-limits-title">
          <Disclosure title={t("mcp.limits.title")} titleId="mcp-limits-title" variant="section" headingLevel={2}>
            <dl className="mcp-limits">
              {LIMITS.map(([title, items]) => (
                <Fragment key={title}>
                  <dt>{t(title)}</dt>
                  <dd>
                    <ul>
                      {items.map((item) => (
                        <li key={item}>{t(item)}</li>
                      ))}
                    </ul>
                  </dd>
                </Fragment>
              ))}
            </dl>
            <p>
              <ExternalLink className="tap-link" href={docsUrl(i18n.language, "mcp/")}>{t("mcp.limits.docs")}</ExternalLink>
            </p>
          </Disclosure>
          </section>
        </>
      )}
    </div>
  );
}

function TokenList({ list, tokens, language, onRevoked }: {
  list: ReturnType<typeof useMcpTokens>;
  tokens: McpToken[];
  language: string;
  onRevoked: (id: string) => void;
}) {
  const { t } = useTranslation();
  const notify = useNotify();
  const revoke = useRevokeMcpToken();
  const [target, setTarget] = useState<McpToken>();
  const [error, setError] = useState<string>();
  const area = useRef<HTMLFieldSetElement>(null);
  const close = useCallback(() => setTarget(undefined), []);
  closeWhenRefused(list, target !== undefined, close);

  async function run(token: McpToken) {
    setError(undefined);
    try {
      await revoke.mutateAsync(token.id);
      notify(t("mcp.list.revoked", { name: token.name }));
      onRevoked(token.id);
    } catch (err) {
      if (isApiError(err, "not_found")) {
        notify(t("mcp.list.alreadyGone"));
        onRevoked(token.id);
      } else setError(errorMessage(t, err));
    }
    // The row, and with it the button that opened the dialog, may be gone: continue from the list.
    area.current?.focus();
  }

  return (
    <Card flat title={t("mcp.list.title")}>
      <FormAlert message={error} />
      <FieldGroup ref={area} legend={t("mcp.list.title")} hideLegend className="mcp-list-area">
        {tokens.length === 0 ? (
          <EmptyState title={t("mcp.list.emptyTitle")} mood="none" level={3}>
            <p>{t("mcp.list.emptyText")}</p>
          </EmptyState>
        ) : (
          <ul className="plain-list mcp-list" aria-label={t("mcp.list.title")}>
            {tokens.map((x) => (
              <li key={x.id} className="mcp-item">
                <div className="mcp-item-main">
                  <div className="row">
                    <span className="mcp-name">{x.name}</span>
                    <code className="mcp-hint">…{x.hint}</code>
                    <Badge>{t(`mcp.list.mode_${x.mode}`)}</Badge>
                    {x.status === "expired" && <Badge tone="warning">{t("mcp.list.expired")}</Badge>}
                  </div>
                  <p className="field-hint mcp-meta">
                    {x.allProjects
                      ? t("mcp.list.allProjects")
                      : x.projects.length > 0
                        ? t("mcp.list.projects", { names: x.projects.map((p) => p.name).join(", ") })
                        : t("mcp.list.noProjects")}
                  </p>
                  <p className="field-hint mcp-meta">
                    {t("mcp.list.created", { date: formatDateTime(x.createdAt, language) })}
                    {". "}
                    {x.lastUsedAt ? (
                      <>
                        {t("mcp.list.lastUsed")} <RelativeTime iso={x.lastUsedAt} />
                      </>
                    ) : (
                      t("mcp.list.neverUsed")
                    )}
                    {". "}
                    {x.expiresAt ? t("mcp.list.expiresAt", { date: formatDateTime(x.expiresAt, language) }) : t("mcp.list.neverExpires")}
                    {"."}
                  </p>
                </div>
                <Button size="sm" variant="danger" aria-label={t("mcp.list.revokeNamed", { name: x.name })} onClick={() => setTarget(x)}>
                  {t("mcp.list.revoke")}
                </Button>
              </li>
            ))}
          </ul>
        )}
      </FieldGroup>
      {tokens.length > 0 && <p className="field-hint">{t("mcp.list.sessionsNote")}</p>}
      {target && (
        <ConfirmDialog
          title={t("mcp.list.revokeTitle", { name: target.name })}
          text={t("mcp.list.revokeText")}
          confirmLabel={t("mcp.list.revoke")}
          cancelLabel={t("mcp.list.keep")}
          busy={revoke.isPending}
          onConfirm={() => {
            if (revoke.isPending) return; // a double Enter sends once
            setTarget(undefined);
            void run(target);
          }}
          onCancel={close}
        />
      )}
    </Card>
  );
}
