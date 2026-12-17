/** KIN-516: the review card of the task chat (GET /api/tasks/{id}/chat → `review`); null when no merge waits for the Owner. */
export interface ReviewPull {
  repository: string;
  branch: string;
  base?: string;
  number: number;
  /** http(s) only; opened with rel="noopener". */
  url?: string;
  files: string[];
  filesTotal: number;
  /** Lines added and removed, when the server knows them (it never asks GitHub for them). */
  additions?: number;
  deletions?: number;
  ci: "passed" | "failed" | "pending";
  ciDetail?: string;
  merged: boolean;
}

export interface ReviewCardData {
  approvalId: string;
  planRevision: number;
  planHash: string;
  risk: string;
  /** Only the Owner merges or sends back. */
  canDecide: boolean;
  ci: "passed" | "failed" | "pending";
  pulls: ReviewPull[];
  reviewer: { verdict: "approve" | "changes_requested"; summary: string; findings: number } | null;
  reworkRound: number;
  reworkLimit: number;
  /** Present when the merge risk gate reports them (KIN-514). */
  sensitivePaths?: string[];
  outsidePlan?: string[];
}
