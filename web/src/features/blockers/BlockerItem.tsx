import type { TFunction } from "i18next";
import { useId } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Blocker, BlockerRoot } from "../../api/types";
import { buttonClass } from "../../ui/Button";
import { CliText } from "../../ui/CliText";
import { Command } from "../../ui/Command";
import { agentLabel } from "../../ui/labels";
import { ItemAbout } from "../../ui/ItemAbout";
import { RelativeTime } from "../../ui/RelativeTime";
import { TechnicalDetails } from "../../ui/TechnicalDetails";
import { ToneIcon } from "../../ui/Badge";
import { TaskStateBadge } from "../tasks/badges";
import { PriorityBadge } from "../queues/PriorityBadge";
import { blockerDetail, destination, detailIsAnswer, platformOf, RUNNER_RESTART, toolInstallCommand, type InstallPlatform } from "./model";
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

/** What to do about a blocker; a tool no runner has is named (KIN-405). */
export function blockerTodo(t: TFunction, b: Pick<Blocker, "action" | "missingTools">): string {
  return b.action === "install_tool" && b.missingTools?.length
    ? t("blockers.action_install_tools", { tools: b.missingTools.join(", ") })
    : t(`blockers.action_${b.action}`);
}

/** One blocker: the task it holds, then what holds it, who acts, what to do and where. Task texts are untrusted: text only. */
export function BlockerItem({ b }: { b: Blocker }) {
  const { t, i18n } = useTranslation();
  const title = useId();
  const own = b.taskId ? `/tasks/${encodeURIComponent(b.taskId)}` : b.issue ? issueHref(b.issue.key) : undefined;
  const detail = blockerDetail(b);
  return (
    <li className="card blocker">
      <article className="item" aria-labelledby={title}>
        <ItemAbout itemKey={b.issue?.key}>
          <span>{b.projectName}</span>
          <PriorityBadge priority={b.priority} />
          {b.taskState && <TaskStateBadge state={b.taskState} />}
        </ItemAbout>
        <h3 id={title} className="blocker-title touch-links">{own ? <Link to={own}>{b.title}</Link> : b.title}</h3>
        <p className="line">
          <ToneIcon tone={b.who.kind === "system" ? "info" : "warning"} className="blocker-icon" />
          <span className="visually-hidden">{t("blockers.heldBy")}: </span>
          <strong>{t(`blockers.kind_${b.kind}`)}</strong>
        </p>
        <p className="blocker-todo">
          <span className="visually-hidden">{t("blockers.todo")}: </span>
          <span>{blockerTodo(t, b)}</span>
        </p>
        {b.action === "install_tool" && !!b.missingTools?.length && <InstallTools b={b} />}
        <dl className="blocker-facts">
          <div>
            <dt>{t("blockers.who")}</dt>
            <dd>{b.actionable ? t("blockers.whoIs_you") : whoIs(t, b.who)}</dd>
          </div>
          <div>
            <dt>{t("blockers.since")}</dt>
            <dd><RelativeTime iso={b.since} /></dd>
          </div>
          {b.impact > 1 && ( // 1 is the task itself
            <div>
              <dt>{t("blockers.holdsUp")}</dt>
              <dd>{t("blockers.impact", { count: b.impact })}</dd>
            </div>
          )}
          {b.retryAt && (
            <div>
              <dt>{t("blockers.retryAt")}</dt>
              <dd><RelativeTime iso={b.retryAt} /></dd>
            </div>
          )}
          {(b.stepTitle || b.agent) && (
            <div>
              <dt>{t("blockers.step")}</dt>
              <dd>{[b.stepTitle, b.agent && agentLabel(t, b.agent)].filter(Boolean).join(" · ")}</dd>
            </div>
          )}
        </dl>
        {b.blockedBy && <Chain b={b} />}
        {detail && !detailIsAnswer(b) && <TechnicalDetails>{detail}</TechnicalDetails>}
        {detail && detailIsAnswer(b) && (
          <p className="blocker-detail small">
            <span className="muted">{t(b.kind === "manual" ? "blockers.note" : "blockers.detail")}: </span>
            {/* The platform and GitHub write it in English; a card's note is in whatever language its author used. */}
            <span lang={b.kind === "manual" || i18n.language === "en" ? undefined : "en"}><CliText>{detail}</CliText></span>
          </p>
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

/** A blocked-by card: the blocking card, the way to the root when there is more than one, and who starts there. */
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
      {length > 1 && b.root && <Root root={b.root} />}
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
