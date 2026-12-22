import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { GitHubApp } from "../../api/types";
import { Button } from "../../ui/Button";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { Dialog } from "../../ui/Dialog";
import { errorMessage } from "../../ui/errors";
import { FormAlert } from "../../ui/feedback";
import { Menu, type MenuItem } from "../../ui/Menu";
import { useNotify } from "../../ui/notify";
import { useKeepFocus } from "../machines/show";
import { useCheckGitHub, useDisconnectGitHub, useGitHubManifest, useGitHubTakeover } from "./api";
import { CreateApp, FlowNotice } from "./GitHubConnect";
import { GitHubCandidateNotice } from "./GitHubCandidateNotice";
import { GitHubAppStatus, ManualForm } from "./GitHubSettings";
import { githubStatus } from "./status";
import { SystemCard } from "./SystemCard";

/**
 * The GitHub App (KIN-279): its state and what is left to do on the page; connecting in one click, by hand (always
 * possible) and replacing open from buttons.
 */
export function GitHubCard({ app }: { app: GitHubApp | null }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const manifest = useGitHubManifest();
  const check = useCheckGitHub();
  const disconnect = useDisconnectGitHub();
  const [open, setOpen] = useState<"connect" | "manual" | "disconnect">();
  useKeepFocus(app ? "connected" : "none"); // "Connect" and "…" leave with the old state
  useGitHubTakeover(app, () => notify(t("githubCandidate.inUse")));
  const close = () => setOpen(undefined);
  // The App the one-click form was opened for: one that is connected meanwhile (another tab) closes the form, which must
  // never turn from "connect" into "replace" under the pointer.
  const [openedFor, setOpenedFor] = useState<string>();
  const connect = () => {
    setOpenedFor(app?.updatedAt);
    setOpen("connect");
  };
  const m = manifest.data;
  const oneClick = !!m?.available && m.flow?.status !== "exchanging";
  const failed = check.error ?? disconnect.error;

  const more: MenuItem[] = [
    ...(oneClick ? [{ id: "replace", label: t("githubConnect.replaceSummary"), onSelect: connect }] : []),
    { id: "disconnect", label: t("integrations.disconnect"), danger: true, onSelect: () => setOpen("disconnect") },
  ];
  return (
    <SystemCard
      id="github-title"
      title={t("github.title")}
      about={t("github.about")}
      status={githubStatus(app)}
      actions={
        app && (
          <>
            <Button size="sm" onClick={() => check.mutate()} disabled={check.isPending || app.check.status === "pending"}>
              {t("github.check")}
            </Button>
            <Button size="sm" aria-label={t("integrations.setUpNamed", { name: "GitHub" })} onClick={() => setOpen("manual")}>
              {t("integrations.setUp")}
            </Button>
            <Menu label={t("integrations.moreFor", { name: "GitHub" })} items={more} />
          </>
        )
      }
    >
      <FormAlert message={failed ? errorMessage(t, failed) : undefined} />
      {app && <GitHubAppStatus app={app} fold />}
      {app && <GitHubCandidateNotice app={app} />}
      {m && <FlowNotice flow={m.flow} />}
      {m?.reason && !app && <p className="muted">{t(`githubConnect.unavailable_${m.reason}`)}</p>}
      {!app && (
        <div className="form-actions">
          {oneClick && (
            <Button variant="primary" onClick={connect}>
              {t("githubConnect.connect")}
            </Button>
          )}
          <Button variant={oneClick || m?.flow?.status === "exchanging" ? "secondary" : "primary"} onClick={() => setOpen("manual")}>
            {t("githubConnect.manualSummary")}
          </Button>
        </div>
      )}
      {open === "connect" && m && openedFor === app?.updatedAt && (
        <Dialog title={app ? t("githubConnect.replaceSummary") : t("githubConnect.connect")} onClose={close}>
          <CreateApp manifest={m} app={app} />
        </Dialog>
      )}
      {open === "manual" && <ManualForm app={app} onDone={close} />}
      {open === "disconnect" && (
        <ConfirmDialog
          title={t("github.disconnectTitle")}
          text={t("github.disconnectText")}
          confirmLabel={t("integrations.disconnect")}
          cancelLabel={t("users.cancel")}
          busy={disconnect.isPending}
          onConfirm={() => disconnect.mutate(undefined, { onSuccess: () => notify(t("github.disconnected")), onSettled: close })}
          onCancel={close}
        />
      )}
    </SystemCard>
  );
}
