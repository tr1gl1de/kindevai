import { useIsMutating, useMutation, useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { api, isApiError } from "../../api/client";
import type { GHDeployRequest, GHRunner, Schedule } from "../../api/types";
import { useDeploy } from "./api";
import { newRunnerIds } from "./deploy";
import type { Deployed } from "./DeployProgress";
import { opErrorMessage } from "./parts";
import { ghRunnersKey } from "./queries";

const START_KEY = ["ghrunners", "start"] as const;

/** A request whose answer was lost, and what was there before it: enough to see later what it created. */
export interface Unsure {
  nodeId: string;
  repositoryId: number;
  before: string[];
  labels: string[];
  schedule: Schedule | null;
}

export type Confirm = { oversubscription: boolean; criticalApps: boolean };

const list = async (nodeId: string) => (await api<{ runners: GHRunner[] }>("GET", `/api/ghrunners?node=${encodeURIComponent(nodeId)}`)).runners;

/** No answer, or one that says nothing about the request: the server may have done it. */
const answerLost = (e: unknown) => !isApiError(e) || e.status === 0 || e.status >= 500;

/**
 * Starts the runners at most once (KIN-588): one start at a time, and after a lost answer the runners are read again
 * before another try is offered, so what was created is shown, not created twice.
 */
export function useDeployStart({ unsure, setUnsure, onDeployed }: {
  unsure?: Unsure;
  setUnsure: (u: Unsure | undefined) => void;
  onDeployed: (d: Deployed) => void;
}) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const deploy = useDeploy();
  const [ask, setAsk] = useState<"oversubscribed" | "critical_apps" | null>(null);
  const [error, setError] = useState<string>();
  const running = useRef(false);
  // Also the start made by an earlier visit of this page that is still on its way.
  const elsewhere = useIsMutating({ mutationKey: START_KEY }) > 0;

  async function done(u: Unsure, ids: string[], lostAnswer: boolean) {
    let scheduleFailed = 0;
    if (u.schedule) {
      const out = await Promise.allSettled(ids.map((id) => api<GHRunner>("PUT", `/api/ghrunners/${encodeURIComponent(id)}/schedule`, { schedule: u.schedule })));
      scheduleFailed = out.filter((x) => x.status === "rejected").length;
    }
    setUnsure(undefined);
    onDeployed({ ids, at: Date.now(), labels: u.labels, scheduleFailed, lostAnswer });
  }

  /** Reads what is there now and says what the lost request did. */
  async function check(u: Unsure) {
    let ids: string[];
    try {
      ids = newRunnerIds(u.before, await list(u.nodeId), u.nodeId, u.repositoryId);
    } catch {
      setUnsure(u);
      return;
    }
    void qc.invalidateQueries({ queryKey: ghRunnersKey });
    if (ids.length > 0) return done(u, ids, true);
    setUnsure(undefined);
    setError(t("ghDeploy.lostNothing"));
  }

  function message(e: unknown): string {
    if (isApiError(e, "public_repository")) return t("ghDeploy.err_public_repository");
    if (isApiError(e, "node_full")) return t("ghDeploy.err_node_full");
    if (isApiError(e, "validation")) return t("ghDeploy.err_validation", { field: String(e.body?.field ?? "") });
    return opErrorMessage(t, e);
  }

  async function post(req: GHDeployRequest, schedule: Schedule | null) {
    const nodeId = req.nodeIds[0]!;
    let before: string[];
    try {
      before = (await list(nodeId)).map((r) => r.id);
    } catch (e) {
      setError(isApiError(e) && e.status > 0 && e.status < 500 ? message(e) : t("ghDeploy.notStarted"));
      return;
    }
    const u: Unsure = { nodeId, repositoryId: req.repositoryId, before, labels: req.labels, schedule };
    let ids: string[];
    try {
      ids = (await deploy.mutateAsync(req)).runners.map((r) => r.id);
    } catch (e) {
      if (isApiError(e, "oversubscribed")) setAsk("oversubscribed");
      else if (isApiError(e, "critical_apps")) setAsk("critical_apps");
      else if (answerLost(e)) await check(u);
      else setError(message(e));
      return;
    }
    await done(u, ids, false);
  }

  const start = useMutation({
    mutationKey: START_KEY,
    mutationFn: (v: { req?: GHDeployRequest; schedule: Schedule | null }) => (v.req ? post(v.req, v.schedule) : check(unsure!)),
  });

  function once(v: { req?: GHDeployRequest; schedule: Schedule | null }) {
    if (running.current || elsewhere) return;
    running.current = true;
    setError(undefined);
    start.mutate(v, { onSettled: () => (running.current = false) });
  }

  return {
    ask,
    closeAsk: () => setAsk(null),
    askFirst: setAsk,
    error,
    busy: start.isPending || elsewhere,
    run: (req: GHDeployRequest, schedule: Schedule | null) => once({ req, schedule }),
    check: () => once({ schedule: null }),
  };
}
