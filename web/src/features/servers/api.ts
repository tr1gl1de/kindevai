import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { api } from "../../api/client";
import type {
  EnrollmentToken,
  GovernorDecision,
  ManagedRunner,
  NodeBudget,
  NodeMetrics,
  NodePolicy,
  ProvisioningJob,
  ScannedHostKey,
  StartProvisioningRequest,
} from "../../api/types";

// Servers (KIN-218): a server is an enrolled runner (GET /api/runners); its live picture comes from the node metrics
// (KIN-209), its CI limits and policy from the GitHub-runners context (KIN-214), adding one over SSH from KIN-210.

const node = (id: string) => `/api/runners/${encodeURIComponent(id)}`;

/** The node's latest metrics sample and hardware, refreshed about as often as the runner sends them. */
export function useNodeMetrics(id: string) {
  return useQuery({
    queryKey: ["runners", id, "metrics"],
    enabled: !!id,
    refetchInterval: 30_000,
    queryFn: ({ signal }) => api<NodeMetrics>("GET", `${node(id)}/metrics`, undefined, signal),
  });
}

/** What the node's managed CI runners are given against its CI capacity. */
export function useNodeBudget(id: string) {
  return useQuery({
    queryKey: ["runners", id, "budget"],
    enabled: !!id,
    refetchInterval: 60_000,
    queryFn: ({ signal }) => api<NodeBudget>("GET", `${node(id)}/budget`, undefined, signal),
  });
}

/** The node's resource policy (read-only here; the editor is KIN-220). */
export function useNodePolicy(id: string) {
  return useQuery({
    queryKey: ["runners", id, "resource-policy"],
    enabled: !!id,
    queryFn: ({ signal }) => api<NodePolicy>("GET", `${node(id)}/resource-policy`, undefined, signal),
  });
}

/** The Resource Governor's latest decisions on the node: why its workloads were limited. */
export function useGovernorDecisions(id: string) {
  return useQuery({
    queryKey: ["runners", id, "governor-decisions"],
    refetchInterval: 60_000,
    queryFn: ({ signal }) =>
      api<{ decisions: GovernorDecision[] }>("GET", `${node(id)}/governor-decisions?limit=20`, undefined, signal).then((r) => r.decisions),
  });
}

/** The managed GitHub Actions runners on the node. */
export function useManagedRunners(id: string) {
  return useQuery({
    queryKey: ["ghrunners", { node: id }],
    refetchInterval: 30_000,
    queryFn: ({ signal }) =>
      api<{ runners: ManagedRunner[] }>("GET", `/api/ghrunners?node=${encodeURIComponent(id)}`, undefined, signal).then((r) => r.runners),
  });
}

// Provisioning over SSH (KIN-210). Credentials pass through startProvisioning only: never cached, logged or kept.

const prov = "/api/provisioning";

export const scanHostKey = (host: string, port: number) => api<ScannedHostKey>("POST", `${prov}/hostkey`, { host, port });

export const trustHostKey = (k: { host: string; port: number; keyType: string; fingerprint: string }) =>
  api<unknown>("POST", `${prov}/known-hosts`, k);

export const forgetHostKey = (host: string, port: number) => api<void>("POST", `${prov}/known-hosts/forget`, { host, port });

/** Starts a job; the request carries the credentials once, the job never does. */
export const startProvisioning = (req: StartProvisioningRequest) => api<ProvisioningJob>("POST", `${prov}/jobs`, req);

/** Starts the install; each kind of risk in the plan needs the Owner's own consent. */
export const confirmProvisioning = (id: string, consent: { confirmDangerous: boolean; confirmDockerAccess: boolean }) =>
  api<ProvisioningJob>("POST", `${prov}/jobs/${encodeURIComponent(id)}/confirm`, consent);

export const cancelProvisioning = (id: string) => api<ProvisioningJob>("POST", `${prov}/jobs/${encodeURIComponent(id)}/cancel`);

/** The latest provisioning jobs (newest first). */
export function useProvisioningJobs() {
  return useQuery<ProvisioningJob[]>({
    queryKey: ["provisioning-jobs"],
    refetchInterval: (q) => (q.state.data?.some((j) => !finalStatus(j.status)) ? 5_000 : false),
    queryFn: ({ signal }) => api<{ jobs: ProvisioningJob[] }>("GET", `${prov}/jobs`, undefined, signal).then((r) => r.jobs),
  });
}

export const finalStatus = (s: ProvisioningJob["status"]) => s === "succeeded" || s === "failed" || s === "cancelled";

const jobKey = (id: string) => ["provisioning-jobs", id] as const;

/**
 * One job, live: the events stream (event "job", the job after every change) feeds the cache; where the browser has
 * no EventSource or the stream drops, the job is polled until it ends.
 */
export function useProvisioningJob(id: string | null, pollMs = 1_500) {
  const qc = useQueryClient();
  const [refused, setRefused] = useState<string>(); // the job whose stream the browser has given up on
  const q = useQuery<ProvisioningJob>({
    queryKey: jobKey(id ?? ""),
    enabled: id !== null,
    refetchInterval: (query) => {
      const j = query.state.data;
      if (j && finalStatus(j.status)) return false;
      return typeof EventSource === "undefined" || refused === id ? pollMs : 10_000;
    },
    queryFn: ({ signal }) => api<ProvisioningJob>("GET", `${prov}/jobs/${encodeURIComponent(id ?? "")}`, undefined, signal),
  });
  const done = q.data !== undefined && finalStatus(q.data.status);
  useEffect(() => {
    if (id === null || done || typeof EventSource === "undefined") return;
    const es = new EventSource(`${prov}/jobs/${encodeURIComponent(id)}/events`);
    es.addEventListener("job", (e) => {
      try {
        qc.setQueryData(jobKey(id), JSON.parse((e as MessageEvent<string>).data) as ProvisioningJob);
      } catch {
        // a malformed event: the poll catches up
      }
    });
    // A broken connection is reopened by the browser; an answer that is not a stream (a proxy, 5xx) closes it for good.
    es.onerror = () => {
      if (es.readyState === EventSource.CLOSED) setRefused(id);
    };
    return () => es.close();
  }, [id, done, qc]);
  return q;
}

/** Whether to keep asking for the runner of an enrollment token. */
export function enrolledWaiting(tok: EnrollmentToken | null | undefined, polls: number): boolean {
  if (polls >= ENROLL_POLLS) return false;
  if (tok === undefined) return true;
  return tok !== null && !tok.runnerId && (tok.state === "pending" || tok.state === "used");
}

const ENROLL_POLLS = 40;

/** The enrollment token a succeeded job used, polled until the new runner shows up on it; waiting says whether it still is. */
export function useEnrolledRunner(tokenId: string | undefined) {
  const qc = useQueryClient();
  const key = ["runner-enrollment-tokens", "for", tokenId] as const;
  // Until the runner shows up on the token, for about two minutes; a token that is gone, revoked or expired, or a
  // runner that never connects, ends the wait (the page offers to check again).
  const q = useQuery<EnrollmentToken | null>({
    queryKey: key,
    enabled: tokenId !== undefined,
    refetchInterval: (query) => (enrolledWaiting(query.state.data, query.state.dataUpdateCount) ? 3_000 : false),
    queryFn: ({ signal }) =>
      api<EnrollmentToken[]>("GET", "/api/runners/enrollment-tokens", undefined, signal).then(
        (ts) => ts.find((t) => t.id === tokenId) ?? null,
      ),
  });
  const waiting = q.isFetching || enrolledWaiting(q.data, qc.getQueryState(key)?.dataUpdateCount ?? 0);
  return { ...q, waiting };
}
