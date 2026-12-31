import type { TFunction } from "i18next";
import { useId } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Blocker, BlockerRoot } from "../../api/types";
import { buttonClass } from "../../ui/Button";
import { CliText } from "../../ui/CliText";
import { Command } from "../../ui/Command";
import { agentLabel } from "../../ui/labels";
import { RelativeTime } from "../../ui/RelativeTime";
import { TechnicalDetails } from "../../ui/TechnicalDetails";
import { Disclosure } from "../../ui/Disclosure";
import { PriorityBadge } from "../queues/PriorityBadge";
import { sdkFix, sdkLabel } from "../sdkInstall/sdk";
import { blockerDetail, destination, detailIsAnswer, detailLabel, detailLang, platformOf, RUNNER_RESTART, toolInstallCommand, type InstallPlatform } from "./model";
import { whoIs } from "./who";

function issueHref(key: string) {
  return `/issues/${encodeURIComponent(key)}`;
}

/** What the blocker's link does: "Review and decide", "Open CI status". */
export function blockerAction(t: TFunction, b: Blocker): string {
  const to = destination(b.where.href);
  if (to === "ci" && (b.kind === "merge_failed" || b.kind === "pr_failed")) return t("blockers.open_pr"); // the same place; CI is not what is wrong
  return to === "approval" && b.actionable
    ? t("blockers.decide")
    : t(`blockers.open_${to}`, { key: to === "issue" ? (b.blockedBy?.key ?? b.issue?.key ?? "") : "" });
}

/** What to do about a blocker; a tool no runner has is named (KIN-405), a failed SDK install says what failed and why. */
export function blockerTodo(t: TFunction, b: Pick<Blocker, "action" | "missingTools" | "sdk">): string {
  if (b.action === "fix_sdk_install" && b.sdk) return `${t("sdkInstall.failed", { sdk: sdkLabel(t, b.sdk.name, b.sdk.version) })} ${sdkFix(t, b.sdk.code)}`;
  return b.action === "install_tool" && b.missingTools?.length
    ? t("blockers.action_install_tools", { tools: b.missingTools.join(", ") })
    : t(`blockers.action_${b.action}`);
}

/** One blocker: the task it holds, one line of whom it waits for, what holds it and what to do, and the way there; the rest
 * folded (KIN-680). Task texts are untrusted: text only. */
export function BlockerItem({ b }: { b: Blocker }) {
  const { t, i18n } = useTranslation();
  const title = useId();
  const own = b.taskId ? `/tasks/${encodeURIComponent(b.taskId)}` : b.issue ? issueHref(b.issue.key) : undefined;
  const detail = blockerDetail(b);
  const install = b.action === "install_tool" && !!b.missingTools?.length;
  const step = b.stepTitle || b.agent;
  const more = b.impact > 1 || !!step || !!b.blockedBy || (!!detail && !detailIsAnswer(b));
  const root = b.blockedBy && (b.chainLength ?? b.chain?.length ?? 0) > 1 ? b.root : undefined;
  return (
    <li className="card blocker">
      <article className="item" aria-labelledby={title}>
        <div className="row blocker-head">
          <h3 id={title} className="blocker-title touch-links">{own ? <Link to={own}>{b.title}</Link> : b.title}</h3>
          {b.issue && <span className="mono muted small">{b.issue.key}</span>}
          <PriorityBadge priority={b.priority} />
        </div>
        <p className="meta-line blocker-meta muted">
          <span>{b.projectName}</span>
          <span>
            <span className="visually-hidden">{t("blockers.who")}: </span>
            {b.actionable ? t("blockers.whoIs_you") : whoIs(t, b.who)}
          </span>
          <span>
            <span className="visually-hidden">{t("blockers.since")}: </span>
            <RelativeTime iso={b.since} />
          </span>
        </p>
        <p className="blocker-todo">
          <span className="visually-hidden">{t("blockers.heldBy")}: </span>
          <strong>{t(`blockers.kind_${b.kind}`)}</strong>{" "}
          <span className="visually-hidden">{t("blockers.todo")}: </span>
          <span>{blockerTodo(t, b)}</span>
          {b.retryAt && (
            <>
              {" "}
              <span className="muted">{t("blockers.retryAt")}: <RelativeTime iso={b.retryAt} /></span>
            </>
          )}
        </p>
        {/* What unblocks the task stays in sight (KIN-680): the commands to run, and where a chain has to start. */}
        {install && <InstallTools b={b} />}
        {root && (
          <dl className="blocker-chain">
            <Root root={root} />
          </dl>
        )}
        {detail && detailIsAnswer(b) && (
          <p className="blocker-detail">
            <span className="muted">{t(detailLabel(b))}: </span>
            <span lang={detailLang(b, i18n.language)}><CliText>{detail}</CliText></span>
          </p>
        )}
        {more && (
          <Disclosure title={t("ui.details")}>
            {(b.impact > 1 || step) && (
              <dl className="blocker-facts">
                {b.impact > 1 && ( // 1 is the task itself
                  <div>
                    <dt>{t("blockers.holdsUp")}</dt>
                    <dd>{t("blockers.impact", { count: b.impact })}</dd>
                  </div>
                )}
                {step && (
                  <div>
                    <dt>{t("blockers.step")}</dt>
                    <dd>{[b.stepTitle, b.agent && agentLabel(t, b.agent)].filter(Boolean).join(" · ")}</dd>
                  </div>
                )}
              </dl>
            )}
            {b.blockedBy && <Chain b={b} />}
            {detail && !detailIsAnswer(b) && <TechnicalDetails>{detail}</TechnicalDetails>}
          </Disclosure>
        )}
        <p className="blocker-action">
          <Link to={b.where.href} className={buttonClass("secondary")}>
            {blockerAction(t, b)}{" "}
            <span className="visually-hidden">{t("blockers.openFor", { title: b.title })}</span>
          </Link>
        </p>
      </article>
    </li>
  );
}

/** A blocked-by card: the blocking card and the way to the root when there is more than one. */
function Chain({ b }: { b: Blocker }) {
  const { t } = useTranslation();
  const chain = b.chain ?? [];
  const length = b.chainLength ?? chain.length;
  return (
    <dl className="blocker-chain">
      <div>
        <dt>{t("blockers.blockedBy")}</dt>
        <dd><Link to={b.blockedBy!.href}>{b.blockedBy!.key}</Link> {b.blockedBy!.title}</dd>
      </div>
      {length > 1 && (
        <div>
          <dt>{t("blockers.chain")}</dt>
          <dd>
            <ol className="plain-list blocker-path touch-links">
              {b.issue && <li>{b.issue.key}</li>}
              {chain.map((key, i) => (
                <li key={key}>
                  {/* The API leaves out the middle of a long chain; the root always comes last. */}
                  {length > chain.length && i === chain.length - 1 && <span aria-hidden="true">… </span>}
                  <Link to={issueHref(key)}>{key}</Link>
                </li>
              ))}
            </ol>
            {length > chain.length && <span className="muted small">{t("blockers.chainMore", { count: length })}</span>}
          </dd>
        </div>
      )}
    </dl>
  );
}

function Root({ root }: { root: BlockerRoot }) {
  const { t } = useTranslation();
  return (
    <div>
      <dt>{t("blockers.root")}</dt>
      <dd>
        <Link to={root.href}>{root.key}</Link> {root.title}
        <span className="muted"> · {whoIs(t, root.who)}</span>
        {root.kind && <span className="muted"> · {t("blockers.rootKind", { kind: t(`blockers.kind_${root.kind}`) })}</span>}
      </dd>
    </div>
  );
}

/** Where the missing tools go and how (KIN-405): the runners without them, then fixed commands for each runner's
 * system, built from the known tool names only. A runner's name is the Owner's to see; others get its id. */
export function InstallTools({ b }: { b: Blocker }) {
  const { t } = useTranslation();
  const runners = b.lackingRunners ?? [];
  // No runner reported its system: the Linux commands, said to be for Debian or Ubuntu.
  const platforms: InstallPlatform[] = runners.length ? [...new Set(runners.map(platformOf))].sort() : ["debian"];
  const toolsOn = (p: InstallPlatform) =>
    runners.length ? [...new Set(runners.filter((r) => platformOf(r) === p).flatMap((r) => r.missing))] : (b.missingTools ?? []);
  return (
    <div className="blocker-install">
      {runners.length > 0 && (
        <dl className="blocker-facts">
          <div>
            <dt>{t("blockers.lacking")}</dt>
            <dd>
              <ul className="plain-list touch-links">
                {runners.map((r) => (
                  <li key={r.id}>
                    {r.name ? <Link to={`/runners/${encodeURIComponent(r.id)}`}>{r.name}</Link> : <code>{r.id}</code>}
                    {": "}
                    {r.missing.join(", ")}
                  </li>
                ))}
              </ul>
            </dd>
          </div>
        </dl>
      )}
      {platforms.map((p) => (
        <InstallOn key={p} platform={p} tools={toolsOn(p)} />
      ))}
    </div>
  );
}

/** The install and restart commands of one system. */
function InstallOn({ platform, tools }: { platform: InstallPlatform; tools: string[] }) {
  const { t } = useTranslation();
  const install = toolInstallCommand(tools, platform);
  const shell = (command: string) => <Command command={command} copyLabel={t("runners.copyCommand")} failedHint={t("runners.copyFailed")} />;
  const desktop = platform === "macos" && tools.includes("docker");
  if (!install && !desktop) return null;
  return (
    <>
      <p className="small muted">{t(`blockers.installOn_${platform}`)}</p>
      {install && shell(install)}
      {desktop && <p className="small">{t("blockers.installDockerDesktop")}</p>}
      <p className="small muted">{t("blockers.restartHint")}</p>
      {platform === "macos" ? (
        <>
          <p className="small">{t("blockers.restartLaunchd")}</p>
          {shell(RUNNER_RESTART.launchd)}
        </>
      ) : (
        <>
          <p className="small">{t("blockers.restartUser")}</p>
          {shell(RUNNER_RESTART.user)}
          <p className="small">{t("blockers.restartSystem")}</p>
          {shell(RUNNER_RESTART.system)}
          <p className="small">{t("blockers.restartByHand")}</p>
        </>
      )}
    </>
  );
}
