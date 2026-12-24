import { useQueryClient } from "@tanstack/react-query";
import type { TFunction } from "i18next";
import { api, isApiError } from "../../api/client";
import type { GHDeployRequest, GHRunner, Schedule } from "../../api/types";
import { useDeploy } from "./api";
import { newRunnerIds, type DeployField } from "./deploy";
import type { DeployStore, Outcome, Unsure } from "./deployStore";
import { opErrorMessage } from "./parts";
import { ghRunnersKey } from "./queries";

const list = async (nodeId: string) => (await api<{ runners: GHRunner[] }>("GET", `/api/ghrunners?node=${encodeURIComponent(nodeId)}`)).runners;

/** No answer, or one that says nothing about the request: the server may have done it. */
const answerLost = (e: unknown) => !isApiError(e) || e.status === 0 || e.status >= 500;

/** A refusal in the form's words, at the field where it is fixed. */
function refusal(e: unknown): NonNullable<Outcome["refused"]> {
  const at = (field: DeployField | undefined, key: `ghDeploy.err_${"count" | "server" | "trusted" | "now_public" | "public_repository" | "validation" | "node_full"}` | `ghRunners.err_${"repo_unavailable" | "installation_suspended" | "installation_ip_allow_list" | "installation_permission_missing" | "installation_forbidden" | "workloads_unsupported"}`) => ({ field, message: (t: TFunction) => t(key) });
  if (isApiError(e, "public_repository_dind")) return at("repository", "ghDeploy.err_now_public");
  if (isApiError(e, "repo_unavailable")) return at("repository", "ghRunners.err_repo_unavailable");
  for (const code of ["installation_suspended", "installation_ip_allow_list", "installation_permission_missing", "installation_forbidden"] as const)
    if (isApiError(e, code)) return at("repository", `ghRunners.err_${code}`);
  if (isApiError(e, "public_repository")) return at("mode", "ghDeploy.err_public_repository");
  if (isApiError(e, "workloads_unsupported")) return at("mode", "ghRunners.err_workloads_unsupported");
  if (isApiError(e, "node_full")) return at("count", "ghDeploy.err_node_full");
  if (isApiError(e, "validation")) {
    const field = String(e.body?.field ?? "");
    if (field === "count") return at("count", "ghDeploy.err_count");
    if (field === "nodeIds") return at("server", "ghDeploy.err_server");
    if (field === "trustedHostSocket") return at("trusted", "ghDeploy.err_trusted");
    return at(undefined, "ghDeploy.err_validation");
  }
  return { message: (t) => opErrorMessage(t, e) };
}

/**
 * Starts the runners at most once (KIN-588): one start at a time, and after a lost answer the runners are read again
 * before another try is offered, so what was created is shown, not created twice. Everything it learns goes to the
 * store, which outlives the page.
 */
export function useDeployStart(store: DeployStore) {
  const qc = useQueryClient();
  const deploy = useDeploy();

  async function done(u: Unsure, ids: string[], lostAnswer: boolean): Promise<Outcome> {
    let scheduleFailed = 0;
    if (u.schedule) {
      const out = await Promise.allSettled(ids.map((id) => api<GHRunner>("PUT", `/api/ghrunners/${encodeURIComponent(id)}/schedule`, { schedule: u.schedule })));
      scheduleFailed = out.filter((x) => x.status === "rejected").length;
    }
    store.keep(undefined);
    return { deployed: { ids, at: Date.now(), labels: u.labels, scheduleFailed, lostAnswer } };
  }

  /** Reads what is there now and says what the lost request did. */
  async function check(u: Unsure): Promise<Outcome> {
    let ids: string[];
    try {
      ids = newRunnerIds(u.before, await list(u.nodeId), u.nodeId, u.repositoryId);
    } catch {
      return { unsure: u };
    }
    void qc.invalidateQueries({ queryKey: ghRunnersKey });
    if (ids.length > 0) return done(u, ids, true);
    return { refused: { message: (t) => t("ghDeploy.lostNothing") } };
  }

  async function post(req: GHDeployRequest, schedule: Schedule | null): Promise<Outcome> {
    const nodeId = req.nodeIds[0]!;
    let before: string[];
    try {
      before = (await list(nodeId)).map((r) => r.id);
    } catch (e) {
      return { refused: isApiError(e) && e.status > 0 && e.status < 500 ? refusal(e) : { message: (t) => t("ghDeploy.notStarted") } };
    }
    const u: Unsure = { nodeId, repositoryId: req.repositoryId, before, labels: req.labels, schedule };
    let ids: string[];
    try {
      ids = (await deploy.mutateAsync(req)).runners.map((r) => r.id);
    } catch (e) {
      const confirmed = { oversubscription: req.confirmOversubscription, criticalApps: req.confirmCriticalApps };
      if (isApiError(e, "oversubscribed")) return { ask: { kind: "oversubscribed", confirmed } };
      if (isApiError(e, "critical_apps")) return { ask: { kind: "critical_apps", confirmed } };
      if (answerLost(e)) return check(u);
      // What the refusal is about has changed since the page read it.
      void qc.invalidateQueries({ queryKey: ["github", "repositories"] });
      return { refused: refusal(e) };
    }
    return done(u, ids, false);
  }

  async function once(work: () => Promise<Outcome>) {
    if (store.get().running) return;
    store.set({ running: true, unsure: store.get().unsure });
    try {
      store.set(await work());
    } catch (e) {
      store.set({ refused: refusal(e) });
    }
  }

  return {
    run: (req: GHDeployRequest, schedule: Schedule | null) => void once(() => post(req, schedule)),
    check: () => {
      const u = store.get().unsure;
      if (u) void once(() => check(u));
    },
  };
}
