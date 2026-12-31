// Shared API request/response shapes — the single source for the web UI. They mirror the Go JSON types in
// internal/server, internal/platform/httpx, internal/identity/adapters/httpapi and internal/projects/adapters/httpapi.

export interface Health {
  status: "ok";
  version: string;
  /** KIN-154: the Control Plane serves the fake demo dataset (`make demo`); absent otherwise. */
  demo?: boolean;
}

/** Every API error. `field` is set for validation errors. */
export interface ApiErrorBody {
  error: string;
  message: string;
  field?: string;
}

export interface SetupStatus {
  setupRequired: boolean;
}

/** GET /api/setup/guide (Owner only, KIN-146): the "Finish setup" guide was dismissed for the installation. */
export interface SetupGuide {
  dismissed: boolean;
  dismissedAt: string | null;
  /** Some project, however many there are, has a registered repository (KIN-162). */
  hasRepository: boolean;
  /** The repository the guide works with, the first one registered; ready: GitHub confirmed it and its branch (KIN-282). */
  repository: { projectId: string; fullName: string; integrationBranch: string; ready: boolean } | null;
  /** Some task got as far as a pull request: setup is finished (KIN-282). */
  hasPullRequest: boolean;
  /** The guide's latest sample task, "" when none was started (KIN-282). */
  sampleTaskId: string;
  /** Some project takes its tasks from YouTrack (KIN-268). */
  usesYouTrack: boolean;
  /** The first --public-url origin, "" when none: the Telegram Mini App address (KIN-162). */
  publicUrl: string;
}

export interface SetupRequest {
  token: string;
  login: string;
  password: string;
  platformName: string;
}

export type PlatformRole = "owner" | "user";

export interface Me {
  id: string;
  login: string;
  role: PlatformRole;
  /** Signed in with a temporary password: only the password change is allowed. */
  mustChangePassword: boolean;
  /** False for a passwordless account (KIN-170): its first password needs a step-up, not a current password. */
  hasPassword?: boolean;
}

/** GET /api/auth/session (KIN-203): the session probe; signed out is a 200 answer, not a 401. */
export interface SessionStatus {
  authenticated: boolean;
  user?: Me;
}

/** An account as listed for the Owner. */
export interface Account extends Me {
  disabled: boolean;
  createdAt: string;
}

export interface CreateUserRequest {
  login: string;
}

/** A server-generated password, shown to the Owner once. */
export interface TemporaryPasswordResult {
  user?: Account;
  temporaryPassword: string;
}

export interface ChangePasswordRequest {
  currentPassword: string;
  newPassword: string;
}

export interface LoginRequest {
  login: string;
  password: string;
}

export interface LoginResult {
  user: Me;
}

export type ProjectRole = "project_admin" | "member";

export interface Project {
  id: string;
  slug: string;
  name: string;
  /** "owner" for the platform Owner, otherwise the caller's project role. */
  myRole: "owner" | ProjectRole;
  /** The caller may start agents in the project (KIN-384). */
  canStartAgent?: boolean;
  createdAt: string;
}

export interface CreateProjectRequest {
  name: string;
  slug: string;
}

export interface Member {
  userId: string;
  login: string;
  role: ProjectRole;
}

export interface SetMemberRequest {
  role: ProjectRole;
}

export type InvitationState = "pending" | "used" | "revoked" | "expired";

export interface Invitation {
  id: string;
  projectId: string;
  /** Empty when the project was deleted. */
  projectName: string;
  role: ProjectRole;
  state: InvitationState;
  createdAt: string;
  expiresAt: string;
}

export interface CreateInvitationRequest {
  projectId: string;
  role: ProjectRole;
  /** 1–168; omitted = 72. */
  ttlHours?: number;
}

/** The token is shown to the Owner once; the invite link carries it in the URL fragment. */
export interface CreateInvitationResult {
  invitation: Invitation;
  token: string;
}

export interface InvitationPreview {
  projectName: string;
  role: ProjectRole;
  expiresAt: string;
}

/** Owner recovery link check (KIN-149): the Owner's login and the passkeys that will be kept unless revoked. */
export interface RecoveryPreview {
  login: string;
  expiresAt: string;
  passkeys: { id: string; name: string; createdAt: string }[];
  /** KIN-196: the linked Telegram account, unlinked on recovery unless kept. */
  telegram?: { id: number; username?: string; linkedAt: string } | null;
  /** KIN-443: the Owner has a password (recovery sets a new one); a passwordless Owner may enrol a passkey instead. */
  hasPassword?: boolean;
  passkeyEnrolment?: boolean;
}

export interface RecoverRequest {
  token: string;
  password: string;
  keepPasskeys: boolean;
  keepTelegram: boolean;
}

export interface AcceptInvitationRequest {
  token: string;
  login: string;
  password: string;
  /** Raw Telegram initData when accepted inside the Mini App: links that Telegram account to the new one. */
  initData?: string;
}

export interface AuditActor {
  type: "user" | "system" | "runner";
  id: string;
  /** Login (or name) at the time of the event. */
  label: string;
}

/** One append-only audit record; values that look like secrets arrive as "[redacted]". */
export interface AuditEvent {
  id: number;
  at: string;
  actor: AuditActor;
  /** "<namespace>.<action>", e.g. "invitation.accepted". */
  kind: string;
  projectId?: string;
  /** "<type>:<id>" of what was acted on. */
  subject?: string;
  details?: Record<string, string>;
}

/** GET /api/audit: newest first; next is the `before` cursor of the following page, null on the last one. */
export interface AuditPage {
  events: AuditEvent[];
  next: string | null;
  /** KIN-204: "<type>:<id>" of the runners, tasks and approvals the events refer to → current name or title. */
  names?: Record<string, string>;
}

/** Query of GET /api/audit; empty fields do not filter. kind is a full kind or a namespace ("invitation"). */
export interface AuditFilter {
  actor?: string;
  project?: string;
  kind?: string;
  /** RFC 3339, inclusive. */
  from?: string;
  /** RFC 3339, exclusive. */
  to?: string;
}

/** KIN-199: a kind of object the post-recovery security review lists and can revoke. */
export type ReviewType = "account" | "invitation" | "enrollment_token" | "runner" | "share_link";

/** One object created in the review window, with its creator from the audit log and its state now. */
export interface ReviewItem {
  type: ReviewType;
  id: string;
  /** Login, role, hostname or file name captured when it was created ("" for a token). */
  label: string;
  createdAt: string;
  creator: AuditActor;
  projectId?: string;
  details?: Record<string, string>;
  /** active: still grants access; inactive: revoked, used, expired or gone; protected: an Owner account. */
  state: "active" | "inactive" | "protected";
}

/** GET /api/audit/review: objects created since `since` and other security changes, oldest first. */
export interface SecurityReview {
  since: string;
  items: ReviewItem[];
  changes: AuditEvent[];
  truncated: boolean;
}

export interface ReviewRef {
  type: ReviewType;
  id: string;
}

/** POST /api/audit/review/revoke answer, per item. */
export interface ReviewRevokeResult extends ReviewRef {
  status: "revoked" | "inactive" | "protected" | "failed";
}

export type RunnerStatus = "pending" | "approved" | "disabled" | "revoked";
export type EnrollmentTokenState = "pending" | "used" | "revoked" | "expired";

/** A one-time enrollment token as listed for the Owner (never the token itself). */
export interface EnrollmentToken {
  id: string;
  state: EnrollmentTokenState;
  createdAt: string;
  expiresAt: string;
  runnerId?: string;
}

/** POST /api/runners/enrollment-tokens: the token is shown to the Owner once. */
export interface CreateEnrollmentTokenResult {
  enrollmentToken: EnrollmentToken;
  token: string;
  install: RunnerInstall;
}

/** KIN-266: what the install command of "Add runner" needs. */
export interface RunnerInstall {
  /** The configured public URL's origin; "" when not set (the browser's address is used). */
  server: string;
  /** The Control Plane's release to pin ("v1.4.0"); "" for a development build (the latest release is installed). */
  version: string;
  /** That release's installer knows --ci-workloads. */
  ciWorkloads: boolean;
}

/** An enrolled runner machine. The fingerprint is OpenSSH-style ("SHA256:…") of its Ed25519 public key. */
export interface Runner {
  id: string;
  status: RunnerStatus;
  fingerprint: string;
  publicKey: string;
  /** Reported by the machine; informational, not proof of identity. */
  hostname: string;
  os: string;
  arch: string;
  version: string;
  enrolledAt: string;
  approvedAt: string | null;
  disabledAt: string | null;
  revokedAt: string | null;
  lastSeenAt: string | null;
  projects: { id: string; name: string }[];
  /** KIN-20: liveness from heartbeats (unreachable after 3 missed) and the runner's last capability report. */
  availability: RunnerAvailability;
  lastHeartbeatAt: string | null;
  capabilities: RunnerCapabilities | null;
  /** KIN-116: the Owner's parallel-step limit (null: the runner's --max-parallel-steps applies). */
  maxParallelSteps?: number | null;
  /** The limit the scheduler applies: the lower of the Owner's and the runner's flag; 0 = no limit. */
  effectiveMaxParallelSteps?: number;
  /** The highest limit the Owner can set (KIN-537). */
  parallelStepsCeiling?: number;
  /** KIN-142: the latest CLI usage-limit snapshot per CLI (empty when none was reported). */
  usage?: CLIUsageSnapshot[];
  /** KIN-231: the agent release reported on the last connect (else the enrollment one), compared with the Control Plane's. */
  agentVersion?: string;
  agentStatus?: AgentStatus;
  controlPlaneVersion?: string;
  /** KIN-257: the agent update requested and not reported yet (null: none); a second one is refused meanwhile. */
  agentUpdatePending?: AgentUpdatePending | null;
  /** KIN-281: each AI CLI on the machine and how to sign it in. */
  clis?: CLIStatus[];
  /** KIN-290: the latest CLI install asked for from the panel in the last day (null: none). */
  cliInstall?: CLIInstall | null;
}

/** KIN-290: an AI CLI install on a runner. percent: of the download; code: why it failed. */
export interface CLIInstall {
  requestId: string;
  cli: string;
  phase: "queued" | "preparing" | "downloading" | "unpacking" | "checking" | "installed" | "failed";
  percent: number;
  version: string;
  code: string;
  requestedAt: string;
  finishedAt: string | null;
}

/** KIN-281: unknown also covers a runner that predates the report or has been silent for 15 minutes. */
export type CLILogin = "signed_in" | "signed_out" | "unknown";

/** KIN-281: self-reported and informational; refreshed within about 15 s of a sign-in (macOS keychain: 5 min), without a runner restart. */
export interface CLIStatus {
  /** claude, codex (a newer runner may report others). */
  name: string;
  /** null: the runner never said. */
  installed: boolean | null;
  version: string;
  login: CLILogin;
  reportedAt: string | null;
  /** Set unless the CLI is signed in or not installed. */
  signIn: CLISignIn | null;
  /** KIN-285: on the machine, but outside the PATH of the runner's service, so tasks cannot use it. */
  outsidePath?: boolean;
  /** KIN-290: the runner installed it itself, so the panel may update it. */
  managed?: boolean;
  /** KIN-290: installing (or updating a managed one) from the panel works on this runner. */
  installable?: boolean;
  /** KIN-290: the command to install it by hand while it is missing; exact as in signIn. */
  install?: { exact: boolean; command: string } | null;
}

/** KIN-281: how to sign in, the recommended option first. */
export interface CLISignIn {
  /** false: run the commands as the runner's user, with its own --cli-home if it was started with one. */
  exact: boolean;
  options: CLISignInOption[];
}

export interface CLISignInOption {
  /**
   * setup_token: the first command prints a token (any machine with a browser), the second asks for it on the
   * runner's machine; api_key: reads the key from the shell's OPENAI_API_KEY; device_code: shows a code to enter in
   * any browser.
   */
  method: "setup_token" | "api_key" | "device_code";
  /** Shell commands, in order. */
  commands: string[];
}

export interface AgentUpdatePending {
  requestId: string;
  to: string;
  requestedAt: string;
}

/** KIN-231: outdated = older than the Control Plane (or from before version reporting); unknown = dev build or never connected. */
export type AgentStatus = "current" | "outdated" | "newer" | "unknown";

/** KIN-142 window state: high ≥ 90% (routing prefers other runners), full = used up until resetsAt (held), reset =
 * the reset time passed (usage unknown until the next snapshot; usedPercent is null). */
export type CLIUsageWindowState = "ok" | "high" | "full" | "reset";

export interface CLIUsageWindow {
  kind: string;
  usedPercent: number | null;
  resetsAt: string | null;
  windowMinutes: number;
  state: CLIUsageWindowState;
}

/** KIN-142: one CLI's limit windows on a runner as last observed (numbers and times only). */
export interface CLIUsageSnapshot {
  cli: string;
  account: string;
  status: "allowed" | "allowed_warning" | "rejected";
  source: "stream" | "rollout" | "probe";
  observedAt: string;
  receivedAt: string;
  ageSeconds: number;
  /** Older than staleAfterSeconds: shown with a marker, never used to hold or alert. */
  stale: boolean;
  nearLimit: boolean;
  heldUntil: string | null;
  windows: CLIUsageWindow[];
}

/** GET /api/runners/{id}/usage (Owner). */
export interface RunnerUsage {
  generatedAt: string;
  staleAfterSeconds: number;
  highPercent: number;
  refreshMinSeconds: number;
  snapshots: CLIUsageSnapshot[];
}

/** POST /api/runners/{id}/usage/refresh → 202 (429 refresh_too_soon with Retry-After). */
export interface RefreshUsageResult {
  clis: string[];
}

export type RunnerAvailability = "never_connected" | "online" | "unreachable";

/** Where a runner got a tool: on the service's PATH (or among its own AI CLIs), in a standard install location or a
 * version manager beside PATH, or installed by the runner itself into its data directory. */
export type ToolOrigin = "path" | "found" | "installed";

/** Self-reported by the runner; informational. */
export interface RunnerCapabilities {
  os: string;
  arch: string;
  wsl: boolean;
  strictEgress: boolean;
  /** origin: where the runner got the tool; absent or "" for a runner that does not say. */
  tools: { name: string; version: string; origin?: ToolOrigin | "" }[];
  /** Tools the runner does not have and installs by itself when a step needs them (go, node, npm); absent for a
   * Control Plane from before the field. */
  installable?: string[];
  reportedAt: string;
  /** The runner's --max-parallel-steps (KIN-76); 0 = no limit. */
  maxParallelSteps?: number;
  /** Repositories whose first mirror the runner fills from a local checkout (--repo-seed, KIN-167); names only. */
  seededRepos?: string[];
  /** KIN-231: the command kinds the agent implements; null for an agent from before advertising them. */
  commands?: string[] | null;
  /** The runner's --allow-terminal (KIN-138): set only on the runner host, shown read-only. */
  terminal?: boolean;
  /** KIN-232: the last self-update the agent reported (null: none). */
  update?: AgentUpdateResult | null;
}

/** KIN-232: the outcome of a self-update as the runner reported it. */
export interface AgentUpdateResult {
  requestId: string;
  version: string;
  from: string;
  status: "updated" | "rolled_back" | "failed";
  error: string;
  at: string;
}

/** POST /api/runners/{id}/agent-update → 202. */
export interface AgentUpdateRequested {
  runnerId: string;
  requestId: string;
  from: string;
  to: string;
}

/** POST /api/runners/agent-update {runnerIds} → 202: each runner requested, or refused with an error code. */
export interface AgentUpdateBulkResult {
  results: { runnerId: string; status: "requested" | "refused"; requestId?: string; from?: string; to?: string; error?: string }[];
}

// Storage Overview (GET /api/storage/overview, KIN-20; metrics per KB KIN-A-26).

export type StorageLevel = "ok" | "warning" | "high" | "critical";
export type VolumeRole = "workspaces" | "windows_host" | "data";

/** Fill-up forecast from the median daily growth; days are null unless state is "ok" (0 = already reached). */
export interface StorageForecast {
  state: "insufficient_data" | "not_needed" | "ok";
  windowDays: number;
  growthBytesPerDay: number;
  daysTo85: number | null;
  daysTo90: number | null;
}

export interface StorageVolume {
  role: VolumeRole;
  mountOrVolumeId: string;
  path: string;
  totalBytes: number;
  availableBytes: number;
  freeBytes: number;
  usedPercent: number;
  level: StorageLevel;
  diskHeavyAllowed: boolean;
  /** The machine is offline or the report is older than 15 minutes. */
  stale: boolean;
  lastReportedAt: string;
  forecast7d: StorageForecast;
  forecast30d: StorageForecast;
}

export interface StorageMachine {
  id: string;
  kind: "control_plane" | "runner";
  /** The runner's hostname; empty for the Control Plane. */
  name: string;
  status?: RunnerStatus;
  availability: RunnerAvailability;
  lastHeartbeatAt: string | null;
  diskHeavyAllowed: boolean;
  volumes: StorageVolume[];
}

export interface StorageOverview {
  generatedAt: string;
  thresholds: { warningPercent: number; highPercent: number; criticalPercent: number; minHeadroomBytes: number };
  machines: StorageMachine[];
  /** Runner output stored in the Control Plane's database (KIN-52 limit, KIN-59); absent on older servers. */
  runnerOutput?: RunnerOutputStorage;
  /** Agent artifacts stored on the Control Plane (KIN-131); quotaBytes 0 = no quota; absent on older servers. */
  agentArtifacts?: AgentArtifactsStorage;
}

export interface AgentArtifactsStorage {
  usedBytes: number;
  files: number;
  quotaBytes: number;
}

/** ok; high: ≥ 90% of the limit (the oldest finished output is evicted); full: new output is being dropped. */
export type RunnerOutputState = "ok" | "high" | "full";

export interface RunnerOutputStorage {
  usedBytes: number;
  limitBytes: number;
  usedPercent: number;
  state: RunnerOutputState;
  outputRetentionDays: number;
  eventRetentionDays: number;
  /** The window of droppedEvents and drops. */
  dropsWindowHours: number;
  droppedEvents: number;
  lastDroppedAt: string | null;
  /** Attempts whose output was dropped for the limit, newest first (at most 10). */
  drops: { runnerId: string; stepId: string; fence: number; events: number; lastAt: string }[];
}

// Infrastructure → Storage (GET /api/storage/machines/{id}?days=7|30, KIN-55).

/** One hourly point of the storage history (the last report of the hour). */
export interface StorageSample {
  at: string;
  totalBytes: number;
  usedBytes: number;
}

export type SpaceConsumerCategory = "repos" | "workspaces" | "sessions" | "spool" | "container_cache";

/** Size of one category; partial: the I/O-limited walk stopped early, so bytes is a lower bound. */
export interface SpaceConsumer {
  category: SpaceConsumerCategory;
  bytes: number;
  entries: number;
  partial: boolean;
}

export interface StorageMachineDetail extends StorageMachine {
  days: 7 | 30;
  /** Volume role → hourly samples, oldest first. */
  history: Partial<Record<VolumeRole, StorageSample[]>>;
  /** The runner's last measurement; null when it never measured (it needs ai-runner run --measure-space). */
  consumers: { measuredAt: string; items: SpaceConsumer[]; mirrors?: MirrorUsage[] } | null;
}

/** One repository mirror on a runner (KIN-168): names only, largest first; partial: bytes is a lower bound. */
export interface MirrorUsage {
  repository: string;
  bytes: number;
  partial: boolean;
}

export type MirrorPruneStatus = "pending" | "done" | "failed" | "timed_out";

/** The Owner's "prune unused mirrors" request and the runner's result (KIN-168). */
export interface MirrorPrune {
  id: string;
  status: MirrorPruneStatus;
  /** Set when failed: busy (another prune runs) or failed. */
  code?: string;
  requestedAt: string;
  completedAt: string | null;
  removed: MirrorUsage[];
  skipped: number;
  freedBytes: number;
}

/** GET /api/runners/{id}/mirrors; measuredAt null when the runner never measured (ai-runner run --measure-space). */
export interface RunnerMirrors {
  measuredAt: string | null;
  mirrors: MirrorUsage[];
  prune: MirrorPrune | null;
}

/** Body of approve and PUT projects: an explicit, non-empty list. */
export interface RunnerProjectsRequest {
  projectIds: string[];
}

// Telegram Mini App sign-in and account linking (internal/identity/adapters/httpapi/telegram.go).

export interface TelegramInitDataRequest {
  initData: string;
}

export interface TelegramSettings {
  configured: boolean;
  botUsername: string;
  appShortName: string;
  /** The bot token is write-only: only whether it is stored. */
  tokenSet: boolean;
  updatedAt: string | null;
}

export interface TelegramSettingsRequest {
  botUsername: string;
  appShortName: string;
  /** Empty keeps the stored token. */
  botToken: string;
}

export interface TelegramIdentity {
  telegramId: string;
  username: string;
  linkedAt: string;
}

export type TelegramLinkState = "awaiting_telegram" | "awaiting_code" | "linked" | "cancelled" | "expired";

export interface TelegramLinkRequest {
  state: TelegramLinkState;
  expiresAt: string;
  telegramName?: string;
  /** Only in the response that created the request. */
  url?: string;
}

export interface TelegramLinkStatus {
  configured: boolean;
  identity: TelegramIdentity | null;
  request: TelegramLinkRequest | null;
}

export interface TelegramLinkPreview {
  login: string;
  expiresAt: string;
  /** Only from confirm: the code to enter on the website. */
  code?: string;
}

/** A stored credential as the API shows it: never the value, only whether it is set and when it changed. */
export interface SecretMeta {
  set: boolean;
  updatedAt: string | null;
}

export type CheckStatus = "none" | "pending" | "ok" | "failed";

/** The last "Test connection" run; it runs asynchronously, poll while pending. */
export interface ConnectionCheck {
  status: CheckStatus;
  /** Failure code: unauthorized | not_found | unreachable | redirected | unexpected_status | bad_response | bad_url. */
  code?: string;
  /** On success the account login; on failure a short detail such as "HTTP 502". */
  detail?: string;
  requestedAt: string | null;
  checkedAt: string | null;
}

export interface YouTrackConnection {
  baseUrl: string;
  token: SecretMeta;
  updatedAt: string;
  check: ConnectionCheck;
  /** New settings that YouTrack has not accepted (yet): "pending" or "failed". The ones above stay in use until then (KIN-589). */
  candidate?: { baseUrl: string; check: ConnectionCheck } | null;
  /** The projects linked to a YouTrack project: a change of the connection touches them. */
  projects?: YouTrackLinkedProject[];
}

export interface YouTrackLinkedProject {
  id: string;
  name: string;
  shortName: string;
}

/** The installation's GitHub App (KIN-28); key and webhook secret are write-only. */
export interface GitHubApp {
  appId: number;
  privateKey: SecretMeta;
  webhookSecret: SecretMeta;
  updatedAt: string;
  /** "Test" authenticates as the App; on success detail is the App's slug. */
  check: ConnectionCheck;
  lastDeliveryAt: string | null;
  lastEvent?: string;
  /** github.com/apps/<slug>, known once the App was created in one click or tested. */
  slug?: string;
  /** Where the App is installed, as of the last successful test; null or absent: not read yet (KIN-280). */
  installations?: GitHubInstallation[] | null;
  /** A new App or key that is not in use (yet); the one above works on (KIN-613). */
  candidate?: GitHubCandidate | null;
}

/** A new App or key: under test, waiting for the Owner because repositories would lose access, or refused (check.code). */
export interface GitHubCandidate {
  appId: number;
  slug?: string;
  state: "testing" | "waiting" | "refused";
  check: ConnectionCheck;
  webhookSecret: boolean;
  /** GitHub accepted it before; it waits until then, also while it is tested again. */
  waitsUntil?: string;
  losing: LosingRepository[];
  /** The Owner agreed to the losses; it is tested once more and then takes over. */
  switching: boolean;
  /** That test found more than the Owner agreed to (see LosingRepository.new). */
  changed: boolean;
}

/** A repository that loses access with the new App. */
export interface LosingRepository {
  fullName: string;
  project?: string;
  reason: "not_installed" | "suspended" | "permission_missing" | "runners" | "unchecked";
  missing?: (GitHubInstallation["missing"][number] | "administration")[];
  new?: boolean;
}

/** An account the GitHub App is installed on. */
export interface GitHubInstallation {
  account: string;
  url?: string;
  suspended: boolean;
  /** Permissions the account has not granted (a new one waits for approval). */
  missing: ("contents" | "pull_requests" | "checks" | "metadata")[];
  /** Administration granted: GitHub Actions runners work. */
  runners: boolean;
}

/** GET /api/integrations/github/manifest: creating the App in one click (KIN-280). */
export interface GitHubManifest {
  available: boolean;
  /** Why only the manual way is left. */
  reason?: "enterprise" | "demo";
  /** The panel has a public address, so GitHub can send webhooks. */
  webhook: boolean;
  flow: {
    id: string;
    status: "open" | "exchanging" | "done" | "failed";
    code?: string;
    organization?: string;
    administration: boolean;
    webhook: boolean;
    replacesAppId?: number;
    expiresAt: string;
  } | null;
}

/** POST /api/integrations/github/manifest; replaceAppId names the connected App the Owner agreed to replace. */
export interface GitHubManifestRequest {
  organization: string;
  administration: boolean;
  webhook: boolean;
  replaceAppId: number;
}

/** PUT /api/integrations/github: empty privateKey / webhookSecret keep the stored ones. */
export interface GitHubRequest {
  appId: string;
  privateKey: string;
  webhookSecret: string;
}

/** GET /api/integrations (Owner only). */
export interface Integrations {
  youtrack: YouTrackConnection | null;
  github: GitHubApp | null;
}

/** PUT /api/integrations/youtrack: an empty token keeps the stored one (write-only). */
export interface YouTrackRequest {
  baseUrl: string;
  token: string;
}

export interface ProjectRepository {
  id: string;
  owner: string;
  name: string;
  fullName: string;
  integrationBranch: string;
  /** Run by the runner after an implementer's CLI (KIN-35); "" when none is configured. */
  testCommand?: string;
  /** What it is in the project (KIN-323); "" or absent: nobody said. */
  role?: RepositoryRole | "";
  /** The Owner's text or, with descriptionFromGithub, GitHub's. */
  description?: string;
  descriptionFromGithub?: boolean;
  /** Planning starts here when a task names no repository; at most one per project. */
  main?: boolean;
  /** Never written by automation (main, master). */
  protectedBranches: string[];
  createdAt: string;
  updatedAt: string;
  /** What the GitHub App last read about the repository. */
  github: RepositoryGitHub;
}

export type RepositoryRole = "backend" | "frontend" | "mobile" | "service" | "library" | "infrastructure" | "docs" | "other";

/** PUT /api/projects/{id}/repositories/{repo}; what is left out stays. */
export interface RepositoryChange {
  integrationBranch: string;
  testCommand?: string;
  role?: RepositoryRole | "";
  description?: string;
  main?: boolean;
}

export interface RepositoryGitHub {
  installed: boolean;
  defaultBranch: string;
  protection: "unknown" | "protected" | "unprotected";
  /** Existing main/master without a ruleset or branch protection. */
  unprotected: string[];
  /** Unprotected because GitHub offers no branch rules here: a private repository on a Free plan (KIN-319). */
  noBranchRules?: boolean;
  /** The integration branch is not on GitHub, so no work can start from it (KIN-282). */
  branchMissing?: boolean;
  /** Why the platform could not create it when the Owner asked (KIN-308): a code as in `sync`, or empty_repository. */
  branchError?: string;
  /** The last read from GitHub; failure codes as in ConnectionCheck plus not_installed. */
  sync: ConnectionCheck;
}

/** GET /api/projects/{id}/integrations (Owner only); youtrackProject is "" when unbound. */
export interface ProjectIntegrations {
  projectId: string;
  youtrackProject: string;
  /** Whether YouTrack has that project (KIN-321); "" when unbound. */
  youtrackLink: "" | "found" | "missing" | "pending" | "unverified";
  /** Who sees the YouTrack issues in the panel; "" when not linked (KIN-377). */
  boardAccess?: "" | "owner" | "members";
  repositories: ProjectRepository[];
}

/** GET /api/integrations/youtrack/projects: what the token can see as of the last reading (KIN-321). */
export interface YouTrackProjects {
  /** The first matches; `total` counts all of them. */
  projects: YouTrackProject[];
  total: number;
  /** YouTrack has more projects than the platform reads. */
  truncated: boolean;
  /** The last successful reading; null: never. */
  readAt: string | null;
  check: ConnectionCheck;
}

export interface YouTrackProject {
  shortName: string;
  name: string;
  archived: boolean;
  /** The project of this installation that already uses it. */
  linkedTo: { id: string; name: string } | null;
}

export interface RepositoryRequest {
  owner: string;
  name: string;
  integrationBranch: string;
}

// Approval Center (KIN-24)
export type RiskLevel = "L0" | "L1" | "L2" | "L3";
export type ApprovalScope = "execute" | "integrate_dev";
export type ApprovalReason = "plan" | "scope_exceeded" | "conflict_resolved";

/** A merge conflict the agent resolved (KIN-389), in plain words: never code. `summary` is the agent's own account. */
export interface ApprovalResolution {
  repository: string;
  round: number;
  summary: string;
  /** passed | failed | missing | not_configured */
  tests: string;
  reviewed: boolean;
  /** A person let the agent resolve it beyond its limits. */
  beyond: boolean;
}
export type ApprovalState = "pending" | "approved" | "rejected" | "superseded";
export type RiskCategory = "paths" | "migrations" | "security" | "db_schema";

/** A policy rule that matched a path of the plan (or a changed file). */
export interface RiskFinding {
  category: RiskCategory;
  risk: RiskLevel;
  pattern: string;
  repository: string;
  path: string;
}

export interface Approval {
  id: string;
  projectId: string;
  projectName?: string;
  taskId: string;
  taskTitle: string;
  /** The login of the member who started the task: the Owner is asked whatever its risk (KIN-384). */
  startedByMember?: string;
  planRevision: number;
  planHash: string;
  scope: ApprovalScope;
  reason: ApprovalReason;
  stepKey?: string;
  /** Files beyond the approved scope (reason scope_exceeded), or the conflicted files (conflict_resolved). */
  paths: string[];
  /** reason conflict_resolved (KIN-389). */
  resolution?: ApprovalResolution;
  risk: RiskLevel;
  proposedRisk?: RiskLevel;
  findings: RiskFinding[];
  state: ApprovalState;
  /** Login of the Owner, or "policy" for an automatic L0/L1 integrate_dev grant. */
  approver?: string;
  comment?: string;
  requestedAt: string;
  decidedAt: string | null;
}

export interface PlanStep {
  key: string;
  title: string;
  repository: string;
  /** "reviewer" for a review step; absent for an implementer. */
  role?: string;
  scope: string[];
  dependsOn: string[];
  capabilities: string[];
  /** Other repositories of the project the step looks at but does not change (KIN-329). */
  reads?: string[];
}

export interface PlanRevision {
  number: number;
  hash: string;
  /** Effective risk after the policy. */
  risk: RiskLevel;
  createdBy: string;
  createdAt: string;
  plan: {
    summary: string;
    risk: RiskLevel;
    maxParallel: number;
    steps: PlanStep[];
    tests: string[];
    contracts: string[];
    migrations: string[];
    docs: string[];
    /** The repositories the steps change (KIN-325). */
    repositories?: PlanRepository[];
  };
}

/** A repository a plan changes, with the planner's reason (absent when it gave none). */
export interface PlanRepository {
  repository: string;
  why?: string;
}

/** GET /api/projects/{id}/repositories: what a member may choose for a task. */
export interface RepositoryChoice {
  name: string;
  role?: RepositoryRole;
  description?: string;
  main?: boolean;
}

export interface PlanChange {
  kind: "added" | "removed" | "modified";
  stepKey?: string;
  field: string;
  before: string;
  after: string;
  /** For a list field (scope, tests, …): the items the newer revision gained and lost. */
  added: string[];
  removed: string[];
}

/** GET /api/tasks/{id}/revisions/{n}[?base=m] (KIN-97): a revision, the one it is compared with and what changed. */
export interface RevisionDiff {
  task: { id: string; title: string; state: TaskState; planRevision: number };
  revision: PlanRevision;
  /** null for revision 1 (nothing to compare with). */
  previous: PlanRevision | null;
  changes: PlanChange[];
}

/** GET /api/approvals/{id} */
export interface ApprovalDetail {
  approval: Approval;
  task: { id: string; title: string; state: TaskState; planRevision: number };
  revision: PlanRevision;
  previous: PlanRevision | null;
  changes: PlanChange[];
  related: Approval[];
  canDecide: boolean;
  /** KIN-516: fingerprint of a pending merge request's changes; sent as `reviewed` with the approve. */
  fingerprint?: string;
}

/** POST /api/approvals/{id}/approve|reject: the revision and hash the Owner reviewed. */
export interface DecisionRequest {
  planRevision: number;
  planHash: string;
  comment: string;
  /** KIN-516: the changes fingerprint the Owner reviewed; the merge is refused as stale when the changes moved. */
  reviewed?: string;
}

export interface RiskRule {
  category: RiskCategory;
  risk: RiskLevel;
  patterns: string[];
  /** Stored paths that do not work as written, each with the validation code a changed list is refused with (KIN-593). */
  suspect?: { pattern: string; code: string }[];
}

/** GET/PUT /api/projects/{id}/risk-policy; custom is false while the default policy applies. A PUT sends version and rules. */
export interface RiskPolicy {
  custom: boolean;
  rules: RiskRule[];
  /** The recommended rules, whatever the project has of its own (KIN-593). */
  defaults: RiskRule[];
  /** Names these rules: a PUT sends it back, and is refused with 409 policy_changed once others are in force. */
  version: string;
  /** How many paths a category may have. */
  maxPatterns: number;
  /** Names `defaults`; a reset sends it back. */
  defaultsVersion: string;
}

// Agent autonomy (KIN-291).
export interface AutonomySwitches {
  start: boolean;
  merge: boolean;
  /** KIN-436: never merge a repository without CI checks; off, one without any is merged like after green CI. */
  requireCi: boolean;
  /** KIN-292: after a merge, keep a pull request into main/master open. */
  releasePr: boolean;
  /**
   * KIN-479: full autonomy, the implementer's AI CLI runs without its permission prompts, with or without a sandbox (the sandbox and
   * the proxy are optional extras that still apply where enabled). Absent (an older server): off.
   */
  bypassPermissions?: boolean;
  /**
   * KIN-482: when the agent asks for a decision, take the option it recommends instead of waiting (L0/L1 choices only;
   * a confirmation, an L2/L3 plan or a question without a recommendation still waits). Absent (an older server): off.
   */
  autoDecide?: boolean;
}
export type AutonomyPreset = "ask" | "dev" | "main" | "custom";
export type AutonomyLevel = "review" | "full" | "custom";
export interface AutonomySetting extends AutonomySwitches {
  preset: AutonomyPreset;
  /** KIN-511: "With review" or "Full"; custom is a stored legacy combination (the old "dev"). */
  level: AutonomyLevel;
  setBy: string;
  /** null: never set, the default applies */
  setAt: string | null;
}
export interface AutonomyHold {
  by: string;
  at: string;
}
/** cli_permission_bypass (KIN-479) is never listed by the server: the page adds it when the bypass is switched on. */
export type AutonomyExposure = "public_repository" | "unknown_visibility" | "external_tracker" | "cli_permission_bypass";
/** GET/PUT /api/projects/{id}/autonomy; a repository's own is null while it follows the project. */
export interface ProjectAutonomy {
  project: AutonomySetting;
  repositories: { repository: string; own: AutonomySetting | null; inForce: AutonomySetting }[];
  pause: AutonomyHold | null;
  exposures: { code: AutonomyExposure; repositories: string[] }[];
  /** Who let members' tasks follow this setting; null: the Owner decides the start and the merge of each (KIN-384). */
  memberTasks?: AutonomyHold | null;
  canEdit: boolean;
}
export interface AutonomyRequest {
  project: AutonomySwitches;
  repositories: Record<string, AutonomySwitches>;
  acknowledged: AutonomyExposure[];
  /** Left out: unchanged. */
  memberTasks?: boolean;
}
/** GET/PUT /api/projects/{id}/member-starts (KIN-384); decided is false in a project from before the setting. */
export interface MemberStarts {
  enabled: boolean;
  decided: boolean;
  setBy: string;
  setAt: string | null;
  canEdit: boolean;
}
/** GET/PUT /api/projects/{id}/sdk-install (PUT body: { enabled }): the project's runners install a missing SDK by
 * themselves. Owner only (403 for anybody else). decided is false, and setAt null, while the default (on) is in force. */
export interface ProjectSdkInstall {
  enabled: boolean;
  decided: boolean;
  setBy: string;
  setAt: string | null;
}
/** GET/POST /api/member-starts/notice: the projects whose members cannot start agents and the Owner has not decided. */
export interface MemberStartsNotice {
  projects: { id: string; name: string }[];
}
export type AutoAction = "start" | "merge" | "merge_without_ci" | "release_pr" | "decision";
/** GET/PUT /api/tasks/{id}/autonomy. */
export interface TaskAutonomy {
  inForce: AutonomySetting;
  askMe: AutonomyHold | null;
  pause: AutonomyHold | null;
  /** The member who started the task; memberHeld: the Owner therefore decides its start and its merge (KIN-384). */
  member?: AutonomyHold | null;
  memberHeld?: boolean;
  actions: { action: AutoAction; planRevision: number; repository?: string; url?: string; at: string; enabledBy: string; enabledAt: string }[];
  canEdit: boolean;
}

// Network profiles (KIN-30). Proxy passwords are write-only: requests may carry one, responses only passwordSet.
export type Enforcement = "off" | "monitor" | "strict";
export type DnsPolicy = "system" | "proxy";
export type NetworkLevel = "system" | "runner" | "project" | "role";

export interface NetworkRule {
  host?: string;
  cidr?: string;
  ports: number[];
}

export interface NetworkProxy {
  scheme: "http" | "https" | "socks5";
  host: string;
  port: number;
  username: string;
  url?: string;
}

/** KIN-289: what a runner's AI CLIs leave from; verdict "" passed, else the code. */
export interface EgressRoute {
  clis: string[];
  ipv4: string;
  ipv6: string;
  ipv6Open: boolean;
  /** The IPv6 range to confirm (its /64), "" without IPv6. */
  confirmIpv6: string;
  code: string;
  verdict: string;
}

/** KIN-289: GET /api/network/runner-checks. legacy: a runner from before the check, works as if skipped. */
export interface RunnerCheck {
  runnerId: string;
  mode: "undecided" | "check" | "skip" | "legacy";
  decidedAt: string | null;
  supported: boolean;
  strict: boolean;
  expectedIpv4: string;
  expectedIpv6: string;
  state: "passed" | "failed" | "unknown";
  code: string;
  routes: EgressRoute[];
  checkedAt: string | null;
}

/** PUT /api/network/runner-checks/{id}; without ipv4 the current addresses stay. */
export interface RunnerCheckRequest {
  mode: "undecided" | "check" | "skip";
  ipv4?: string;
  ipv6?: string;
}

export interface NetworkProfile {
  id: string;
  name: string;
  proxy: NetworkProxy | null;
  passwordSet: boolean;
  enforcement: Enforcement;
  dns: DnsPolicy;
  failClosed: boolean;
  expectedIpv4: string;
  expectedIpv6: string;
  allow: NetworkRule[];
  diagnosticUrl: string;
  assigned: { level: NetworkLevel; target: string }[];
  createdAt: string;
  updatedAt: string;
}

/** POST/PUT /api/network/profiles: password omitted keeps the stored one. */
export interface NetworkProfileRequest {
  name: string;
  proxyUrl: string;
  password?: string;
  clearPassword?: boolean;
  enforcement: Enforcement;
  dns: DnsPolicy;
  failClosed: boolean;
  expectedIpv4: string;
  expectedIpv6: string;
  allow: NetworkRule[];
  diagnosticUrl: string;
}

export interface NetworkAssignment {
  level: NetworkLevel;
  target: string;
  profileId: string;
}

export interface NetworkCheck {
  name: string;
  host: string;
  ok: boolean;
  code: string;
  latencyMs: number;
}

export interface NetworkTest {
  id: string;
  runnerId: string;
  profileId: string;
  status: "pending" | "ok" | "failed" | "timed_out";
  code: string;
  detail: string;
  expectedIpv4: string;
  expectedIpv6: string;
  observedIpv4: string;
  observedIpv6: string;
  checks: NetworkCheck[];
  durationMs: number;
  requestedAt: string;
  completedAt: string | null;
}

// Alert Center (KIN-40).
export type AlertSeverity = "info" | "warning" | "critical";
export type AlertState = "OPEN" | "ACKNOWLEDGED" | "DISMISSED" | "RESOLVED";
export type AlertAction = "acknowledge" | "dismiss" | "resolve";

export interface Alert {
  id: string;
  projectId?: string;
  projectName?: string;
  kind: string;
  severity: AlertSeverity;
  subject: string;
  details: Record<string, string>;
  state: AlertState;
  occurrences: number;
  firstSeenAt: string;
  lastSeenAt: string;
  ackedAt: string | null;
  closedAt: string | null;
  canManage: boolean;
  // KIN-61: analysis task in YouTrack.
  canSuggestAnalysis?: boolean;
  analysisTask?: AlertAnalysisTask | null;
  /** KIN-179: names of the runners (hostname) and tasks (title) the alert refers to, by id. */
  names?: Record<string, string> | null;
}

export interface AlertAnalysisTask {
  projectId: string;
  youtrackProject: string;
  requestedAt: string;
  issueId?: string;
  issueUrl?: string;
  createdAt: string | null;
  attempt?: number;
  /** Code of a permanent failure; confirming again retries. */
  failure?: string;
  failedAt?: string | null;
}

export interface AlertAnalysisPreview {
  summary: string;
  description: string;
  configured: boolean;
  targets: {
    projectId: string;
    projectName: string;
    youtrackProject: string;
  }[];
  task: AlertAnalysisTask | null;
}

export type NotificationType =
  | "approval_requested"
  | "alert_raised"
  | "task_finished"
  // Task lifecycle events (KIN-144).
  | "task_pr_opened"
  | "task_merged"
  | "task_needs_input"
  | "task_blocked"
  | "artifact_returned";

export interface NotificationPreferences {
  language: "en" | "ru";
  disabled: NotificationType[];
  types?: NotificationType[];
  telegramLinked?: boolean;
  /** Projects whose task events (and non-critical alerts) are muted (KIN-144); omitted in a PUT keeps the stored list. */
  mutedProjects?: string[];
}

// Tasks & Executions (KIN-23 API, KIN-25 UI with agent time accounting)
export type TaskState =
  | "CREATED"
  | "ANALYZING"
  | "READY"
  | "AWAITING_APPROVAL"
  | "RUNNING"
  | "VERIFYING"
  | "COMPLETED"
  | "BLOCKED"
  | "FAILED"
  | "CANCELLED";
export type WaitReason = "runner" | "network" | "approval" | "cli_limit" | "agent" | "ci" | "decision";
export type StepState = "PENDING" | "READY" | "CLAIMED" | "RUNNING" | "SUCCEEDED" | "WAITING" | "FAILED" | "CANCELLED";
export type AttemptState = "RUNNING" | "SUCCEEDED" | "FAILED" | "CANCELLED" | "UNKNOWN";
/** How far agent time is known: no CLI ran, still running, recorded, or a period lacks an end or a usable time. */
export type WorkStatus = "none" | "running" | "complete" | "incomplete";

export interface Task {
  id: string;
  projectId: string;
  title: string;
  /** Deprecated (KIN-240): read `issue`; kept for one release. */
  youtrackIssue?: string;
  /** The tracker issue the task came from (KIN-240); absent for a manual task without a card. */
  issue?: IssueRef;
  state: TaskState;
  blockReason?: WaitReason;
  /** A person paused the task (KIN-533): it keeps its state, the scheduler hands it nothing. Only the detail read sets it. */
  paused?: boolean;
  /** A person pinned the task to the head of the start order (KIN-538). Only the detail read sets it. */
  pinned?: boolean;
  reason?: string;
  planRevision: number;
  /** The repository chosen for the task: planning starts there (KIN-325). */
  repository?: string;
  createdAt: string;
  updatedAt: string;
}

/** Agent time (sum of CLI work periods) and, separately, the calendar duration of the task's executions. */
export interface TaskTime {
  agentMs: number;
  agentStatus: WorkStatus;
  calendarMs: number;
  running: boolean;
  started: boolean;
}

export interface AgentTime {
  ms: number;
  status: WorkStatus;
}

export interface TaskListItem extends Task {
  time: TaskTime;
  /** What the task's tracker card is linked with; absent when there is nothing to count (KIN-688). */
  relations?: RelationSummary;
  /** The task's group as the server's filter and figures have it (KIN-627). */
  group?: "preparing" | "waiting" | "working" | "done" | "failed" | "closed";
}

/** GET /api/tasks?projectId=&state=A,B — at most 200 tasks; total covers every task the filter selects. */
export interface TaskList {
  tasks: TaskListItem[];
  total: AgentTime;
  /** More tasks follow this page of at most 200, from `next`. The total is of the whole filter. */
  truncated?: boolean;
  next?: string;
  /** The sizes of the owner's groups over every task of the scope, when asked for (KIN-627). */
  counts?: Record<string, number>;
}

export interface Attempt {
  number: number;
  runnerId: string;
  fence: number;
  state: AttemptState;
  error?: string;
  /** KIN-532: the Owner interrupted the attempt and its runner has not stopped it yet (`error` is empty then). */
  interruptPending?: boolean;
  /** KIN-532: the attempt ended at the Owner's interrupt (cancelled, not failed; `error` is empty). */
  interrupted?: boolean;
  startedAt: string;
  finishedAt: string | null;
  /** CLI adapter that ran the attempt, e.g. "mock". */
  agent?: string;
  /** Work period on the runner's clock. */
  workStartedAt: string | null;
  workEndedAt: string | null;
  workStatus: WorkStatus;
  workMs: number;
  /** What the AI CLI reported (KIN-79); absent for the mock agent. */
  session?: string;
  model?: string;
  cliVersion?: string;
  usage?: AgentUsage;
  /** The review loop (KIN-35): implementer or reviewer, the fix round and an implementer's test evidence. */
  role?: "implementer" | "reviewer" | "publisher";
  round?: number;
  testStatus?: TestStatus;
  /** The files the CLI loaded as rules (KIN-437): paths and hashes, never their content; rulesMore counts the rest. */
  rules?: RuleFile[];
  rulesMore?: number;
  /** The runner machine's rule files, left out for a viewer who does not manage the project. */
  machineRulesHidden?: number;
}

/** A file an attempt's AI CLI loaded as rules (KIN-437). */
export interface RuleFile {
  source: "repository" | "machine";
  kind: "memory" | "rule" | "skill" | "agent" | "settings" | "mcp";
  /** Repository-relative, or under "~/" on the runner. */
  path: string;
  sha256?: string;
  /** Why the file did not apply: a symlink or other non-regular file (never read), too large, past the bounds. */
  status?: "not_regular" | "too_large" | "over_limit" | "truncated";
}

/** Test evidence of an implementation, measured by the runner (KIN-35). */
export type TestStatus = "passed" | "failed" | "missing" | "not_configured";

export interface TestRun {
  command: string;
  exitCode: number;
  timedOut: boolean;
  durationMs: number;
  /** The output's tail. */
  output: string;
}

/** An implementation's handoff artifact (KIN-35). */
export interface Handoff {
  attempt: number;
  agent?: string;
  summary: string;
  docs: string[];
  openQuestions: string[];
  baseSha?: string;
  headSha?: string;
  files: string[];
  filesTotal: number;
  testStatus: TestStatus;
  tests: TestRun | null;
}

export interface Finding {
  severity: "blocker" | "major" | "minor";
  file?: string;
  line?: number;
  message: string;
}

/** A reviewer's structured verdict (KIN-35). */
export interface Verdict {
  attempt: number;
  agent?: string;
  round: number;
  verdict: "approve" | "changes_requested";
  summary: string;
  findings: Finding[];
}

/** A step's implementation and review loop (KIN-35). */
export interface ReviewLoop {
  phase: "implement" | "review" | "publish";
  round: number;
  maxRounds: number;
  pinnedRunner?: string;
  handoff: Handoff | null;
  verdict: Verdict | null;
}

/** AI CLI usage: tokens, cost in USD (0 when the CLI reports none) and turns (KIN-79). */
export interface AgentUsage {
  inputTokens: number;
  outputTokens: number;
  cacheReadTokens: number;
  cacheWriteTokens: number;
  costUsd: number;
  turns: number;
}

export interface Step {
  id: string;
  key: string;
  title: string;
  repository: string;
  dependsOn: string[];
  state: StepState;
  waitReason?: WaitReason;
  reason?: string;
  runnerId?: string;
  fence: number;
  attempts: Attempt[];
  agentTime: AgentTime;
  /** The implementation and review loop (KIN-35); null outside it. */
  review?: ReviewLoop | null;
  /** The agent's account of the step for the person (KIN-390): untrusted text, "" before one. Render as text only. */
  report?: string;
}

export interface Execution {
  id: string;
  planRevision: number;
  planHash: string;
  state: "RUNNING" | "SUCCEEDED" | "FAILED" | "CANCELLED";
  reason?: string;
  createdAt: string;
  finishedAt: string | null;
  steps: Step[];
  agentTime: AgentTime;
  /** The AI CLI usage of all attempts (KIN-79). */
  usage?: AgentUsage;
  /** The task's summary for the person: the steps' reports (KIN-390); untrusted text, "" before one. */
  summary?: string;
}

/** One step of a plan revision (KIN-34): its role, the scope it may change and the steps it waits for. */
export interface TaskPlanStep extends PlanStep {
  role: "implementer" | "reviewer";
}

export interface TaskRevision {
  number: number;
  hash: string;
  risk: RiskLevel;
  summary: string;
  maxParallel: number;
  steps: TaskPlanStep[];
  /** The plan's declared impact (KIN-34): contract changes, migrations, tests, documentation. */
  contracts: string[];
  migrations: string[];
  tests: string[];
  docs: string[];
  repositories?: PlanRepository[];
  /** Capabilities the platform removed from the planner's steps: no runner reports them (KIN-405). */
  droppedCapabilities?: DroppedCapability[];
  createdBy: string;
  createdAt: string;
}

/** A capability the platform dropped from a step (KIN-405). */
export interface DroppedCapability {
  step: string;
  capability: string;
}

export type PlanningState = "PREPARING" | "QUEUED" | "RUNNING" | "SUCCEEDED" | "FAILED" | "CANCELLED";

/** The task's latest AI planner run (KIN-34). Its attempts' logs and workspace use stepId and attempt (the fence). */
export interface PlanningRun {
  id: string;
  state: PlanningState;
  stepId: string;
  attempt: number;
  used: number;
  maxAttempts: number;
  agent?: string;
  model?: string;
  runnerId?: string;
  /** The plan chat (KIN-43) can continue the planner's CLI session. */
  hasSession: boolean;
  waitReason?: WaitReason;
  waitDetail?: string;
  notBefore: string | null;
  /** Why the last answer was refused (the repeat is told so). */
  feedback?: string;
  reason?: string;
  revision: number;
  issueText: boolean;
  articles: string[];
  contextNote?: string;
  truncated?: boolean;
  createdAt: string;
  updatedAt: string;
}

/**
 * GET …/attempts/{fence}/thinking (KIN-371): the last part of what a running attempt's agent thinks; live only, plain
 * untrusted text. `from` is later than `after=` when the older part is gone; ask on with `after=next`.
 */
export interface AttemptThinking {
  state: "text" | "waiting" | "hidden" | "none" | "ended" | "off";
  text?: string;
  from: number;
  next: number;
  active: boolean;
}

export interface TaskDetail {
  task: Task;
  revision: TaskRevision | null;
  planning: PlanningRun | null;
  execution: Execution | null;
  canManage: boolean;
  /** The caller may start the agent on the task, answer the planner, cancel, retry and resume it (KIN-384). */
  canWork?: boolean;
  /** KIN-551: the viewer may pause and resume the task (managers and its creator, even when members' starts are off). */
  canStop?: boolean;
  /** Why a member may not. */
  whyNot?: "member_starts_off" | "not_your_task";
  /** The login of whoever started the agent last, or created the task before any start. */
  startedBy?: string;
  /** The caller may merge pull requests without CI checks (KIN-113: the Owner only). */
  canMergeWithoutCI?: boolean;
  time: TaskTime;
  /** The task's change set (KIN-36): published branches and their pull requests. */
  pullRequests?: PullRequest[];
  /** The YouTrack write-back (KIN-38); null for a task without an issue. */
  publication?: Publication | null;
  /** The documentation decision of the latest completed run (KIN-38). */
  docs?: DocsDecision | null;
  /** What the person asked for (KIN-368, Markdown). For a task with a card: the text its plan was made from. */
  description?: string;
  /** The files given with the task; a task with a card has them on the card. */
  files?: DiscussionAttachment[];
  /** The reader manages the task and it was not planned yet: files can still be added. */
  canAddFiles?: boolean;
}

/** A task's YouTrack write-back: pending writes await publication (retried), failed ones were given up. */
export interface Publication {
  pending: number;
  failed: number;
  published: number;
  /** State/article writes skipped because a newer write of the same target came after them (KIN-117). */
  superseded?: number;
  lastError?: string;
}

/** The documentation step's decision: updated sections, DOCS_NOT_APPLICABLE with its reason, or unstated. */
export interface DocsDecision {
  status: "updated" | "not_applicable" | "unstated";
  reason?: string;
  articles: { article: string; section: string }[];
  rejected: string[];
}

/** A published branch and its pull request into the integration branch (KIN-36); url is https only. */
export interface PullRequest {
  repository: string;
  branch: string;
  headSha: string;
  state: "opening" | "open" | "failed";
  number?: number;
  url?: string;
  base?: string;
  error?: string;
  /** KIN-37: CI on the head, the step's CI fix rounds, and the merge into the base. */
  ci?: "pending" | "passed" | "failed";
  ciDetail?: string;
  ciRound?: number;
  ciMaxRounds?: number;
  /** It belongs to the task's current run (KIN-327). */
  current?: boolean;
  /** The first merge waits until every pull request of the task is ready; mergeError says for which. */
  mergeWaitsForOthers?: boolean;
  /** The head has had no check run at all since then (a repository without CI, KIN-105). */
  ciNoChecksSince?: string;
  /** Minutes without any check run after which the task is blocked rather than merged. */
  ciNoChecksBlockMinutes?: number;
  /** Without any check, the head is merged like after green CI after this long unless CI is required (KIN-436). */
  ciNoChecksMergeMinutes?: number;
  /** This head is merged without CI (the Owner's, KIN-113, or the setting's); it holds while the head has no check run. */
  ciWaived?: boolean;
  /** "no_ci_checks": merged without CI by the project's setting, as no CI checks are configured (KIN-436). */
  ciWaivedReason?: "no_ci_checks";
  merge?: "waiting" | "merged" | "failed";
  mergeSha?: string;
  /** The commit somebody merged on GitHub when it is not headSha, the one Kindevai checked (KIN-611). */
  mergedHead?: string;
  mergeError?: string;
  /** Why a refused merge was refused (KIN-528); absent for one stored before causes were. */
  mergeCause?: MergeCause;
  /** For a conflict the agent stopped on: the first of the conflicting files (untrusted paths) and how many there are. */
  /** Retrying this refused conflict hands it to the agent at once. */
  agentOnRetry?: boolean;
  mergeConflicts?: string[];
  mergeConflictsTotal?: number;
  /** The kept list was full: the total is a lower bound. */
  mergeConflictsAtLeast?: boolean;
  updatedAt: string;
}

export type MergeCause =
  | "conflict" | "head_moved" | "base_changed" | "base_modified" | "behind" | "check_required" | "review_required"
  | "changes_requested"
  | "blocked" | "protected_branch" | "not_green" | "draft" | "closed" | "merge_commits_disabled" | "merge_queue"
  | "merged_elsewhere" | "permission" | "unknown";

/** One recorded runner event of an attempt; data is process output (plain text, never markup). */
export interface AttemptEvent {
  seq: number;
  kind: string;
  at: string;
  stream?: string;
  offset?: number;
  data?: string;
  bytes?: number;
  reason?: string;
  omitted?: boolean;
}

/** An instruction file of an attempt's worktree (KIN-29/70): path is the repository's untrusted text. */
export interface InstructionFile {
  path: string;
  sha256: string;
  size: number;
  symlink?: boolean;
}

/** A changed path: A added, M modified, D deleted, T type changed (renames show as D + A). */
export interface ChangedFile {
  path: string;
  status: string;
}

/** An instruction file whose hash changed during the attempt (no before: added, no after: removed). */
export interface InstructionChange {
  path: string;
  before?: string;
  after?: string;
}

export interface WorkspacePrepared {
  at: string;
  repository: string;
  branch: string;
  base: string;
  baseSha: string;
  instructions: InstructionFile[];
  instructionsTruncated?: boolean;
  /** Other repositories the agent could read (KIN-329): the commit of its copy, or why there is none. */
  reads?: RepositoryRead[];
}

export interface RepositoryRead {
  repository: string;
  branch?: string;
  sha?: string;
  /** Files, links and submodules the copy does not hold. */
  leftOut?: number;
  /** not_in_project | off | no_access | fetch_failed | too_large | no_space | timeout | failed */
  missing?: string;
}

/** GET/PUT /api/projects/{id}/read-access (Owner): may agents read the project's other repositories? */
export interface ReadAccess {
  enabled: boolean;
  setBy: string;
  setAt: string | null;
  repositories: number;
  /** Public repositories next to ones that are not. */
  public: string[];
  runners: { id: string; name: string; supported: boolean; strict: boolean }[];
}

export interface WorkspaceChanges {
  at: string;
  branch: string;
  baseSha: string;
  headSha: string;
  files: ChangedFile[];
  filesTotal: number;
  truncated?: boolean;
  instructionsChanged: InstructionChange[];
}

/** GET /api/tasks/{id}/steps/{step}/attempts/{fence}/workspace: the latest reports, null where none. */
export interface AttemptWorkspace {
  prepared: WorkspacePrepared | null;
  changes: WorkspaceChanges | null;
}

export interface AttemptEventPage {
  events: AttemptEvent[];
  next: number;
  more: boolean;
}

export type MockScenario = "success" | "fail" | "flaky" | "crash" | "hang" | "gate" | "scope";
// Maintenance mode (KIN-41).
export interface MaintenanceStatus {
  enabled: boolean;
  reason: string;
  since: string | null;
  by: string;
  /** Claimed or running steps still draining. */
  activeAttempts: number;
}

/** Agent router (KIN-33): AI CLIs, platform roles and their bindings. */
export type AgentCli = "claude" | "codex";
export type AgentRole = "planner" | "implementer" | "reviewer";
export type BindingStrategy = "ordered" | "different-from-author";
export type BindingSource = "default" | "global" | "project";

export interface AgentChoice {
  agent: AgentCli;
  /** "" = the CLI's default model. */
  model: string;
}

export interface AgentBinding {
  role: AgentRole;
  primary: AgentChoice;
  fallback: AgentChoice[];
  strategy: BindingStrategy;
  source: BindingSource;
  updatedBy: string;
  updatedAt: string | null;
}

export interface AgentBindingRequest {
  primary: AgentChoice;
  fallback: AgentChoice[];
  strategy: BindingStrategy;
}

export interface AgentSwitch {
  agent: AgentCli;
  enabled: boolean;
  /** False while the switch has its default (enabled). */
  set: boolean;
  updatedBy: string;
  updatedAt: string | null;
}

/** Why a runner's CLI is held (KIN-79, KIN-83). */
export type AgentHoldCause = "rate_limit" | "auth" | "billing";

export interface AgentCooldown {
  runnerId: string;
  agent: AgentCli;
  /** KIN-408: when the hold began (null: stored before the start was kept). */
  startedAt: string | null;
  /** End of the hold; for a parked hold only an upper bound. */
  until: string;
  reason: string;
  cause: AgentHoldCause;
  /** Holds of this cause in a row. */
  strikes: number;
  /** Waits for the Owner's "ready again" (no automatic retry). */
  parked: boolean;
}

export interface AgentSettings {
  switches: AgentSwitch[];
  bindings: AgentBinding[];
  cooldowns: AgentCooldown[];
}

export interface ProjectAgentState {
  agent: AgentCli;
  global: boolean;
  project: AgentSwitch;
  effective: boolean;
}

export interface ProjectAgentSettings {
  projectId: string;
  agents: ProjectAgentState[];
  bindings: AgentBinding[];
}

/* Plan discussion with the AI (KIN-43 API, KIN-44 UI). Message texts are untrusted: render them as text. */
export type DiscussionRole = "user" | "assistant" | "system";
export type DiscussionStatus = "PENDING" | "DELIVERED" | "ANSWERED" | "FAILED" | "CANCELLED";
export type DiscussionNotice =
  | "revision_created"
  | "plan_rejected"
  | "plan_outdated"
  | "plan_not_applied"
  | "tracker_tools_off"
  | "options_rejected"
  | "conflict_resolved"
  | "conflict_stopped"
  | "merged_on_github"
  | "merged_unchecked"
  | "merged_elsewhere"
  /** A runner installed an SDK the step needs (details: sdk, version, source, sha256, runner, step) or could not
   * (details: sdk, version, code, runner, step); every value is of the platform's closed lists. */
  | "sdk_installed"
  | "sdk_install_failed";
export type DiscussionLimitCode = "message_too_long" | "answer_in_flight" | "plan_message_limit" | "hourly_message_limit";

export interface DiscussionMessage {
  id: string;
  role: DiscussionRole;
  /** A user id, planner/<cli> for an answer, or system. */
  author: string;
  /** The plan revision the message was written about. */
  planRevision: number;
  text: string;
  status: DiscussionStatus;
  reason?: string;
  notice?: DiscussionNotice;
  /** revision_created: the revision the answer created. */
  revision?: number;
  /** One's own messages only: the draft's key (KIN-620). */
  requestKey?: string;
  /** conflict_resolved / conflict_stopped (KIN-389), merged_* (KIN-611), sdk_*: what the UI words in the reader's language. */
  details?: Record<string, string>;
  replyTo?: string;
  agent?: string;
  model?: string;
  usage?: AgentUsage;
  workMs?: number;
  deliveredAt?: string;
  createdAt: string;
  updatedAt: string;
  /** Files a user message carries (KIN-123). */
  attachments?: DiscussionAttachment[];
  /** Files the AI returned with an answer (KIN-131). */
  artifacts?: Artifact[];
  /** KIN-497: the tool calls of the turn that wrote an answer (the newest answers only). */
  tools?: ToolCalls;
}

/**
 * One tool call of the agent (KIN-497): the tool, a one-line summary of its input (a command, a path), the input and
 * output (bounded, masked). `status` is absent when the turn ended without a result; `durationMs` once it ended. Every
 * string is the runner's untrusted text: render it as text only.
 */
export interface ToolCall {
  id?: string;
  tool: string;
  summary?: string;
  input?: string;
  output?: string;
  status?: "running" | "done" | "failed";
  at: string;
  durationMs?: number;
}

/** A turn's or an attempt's newest tool calls, oldest first; `earlier`: older ones were left out. */
export interface ToolCalls {
  calls: ToolCall[];
  earlier?: boolean;
}

/** What an attachment is to the planner's CLI (sniffed from its bytes on the server). */
export type AttachmentKind = "image" | "video" | "text" | "document" | "archive";

/** A plan chat attachment (KIN-123): a draft of its uploader until sent with a message. */
export interface DiscussionAttachment {
  id: string;
  name: string;
  size: number;
  contentType: string;
  kind: AttachmentKind;
  createdAt: string;
  /** Set once the file was removed (KIN-229): only its name and size are left; the download answers 410. */
  purgedAt?: string;
  purgeReason?: AttachmentPurgeReason;
  /** A file from before the retention rules: an upgrade keeps it until then (KIN-297). */
  keepUntil?: string;
}

/**
 * A file of a message of the orchestrator's chat, or its uploader's draft until it is sent (POST
 * .../orchestrator/attachments, one multipart part "file"). `name` is text a person or a program wrote: text only.
 */
export interface ChatAttachment {
  id: string;
  name: string;
  size: number;
  contentType: string;
  kind: AttachmentKind;
  createdAt: string;
}

/** GET /api/attachments/kept (KIN-297): files from before the retention rules in the projects the user manages. */
export interface KeptAttachments {
  files: number;
  bytes: number;
  /** When the rules start to apply to them; null without files. */
  until: string | null;
  /** At most 20 of their tasks, the latest first. */
  tasks: { id: string; title: string; files: number }[];
}

/** Why an attachment's file was removed (KIN-229). */
export type AttachmentPurgeReason = "task_finished" | "expired" | "deleted";

/** The limits a message's attachments must keep. */
export interface AttachmentLimits {
  maxFileBytes: number;
  maxMessageBytes: number;
  maxFiles: number;
}

/** GET /api/attachments/limits (KIN-368): what a new task or card may carry and how long its files are kept. */
export interface RequestLimits {
  /** false: uploads are off. */
  files: boolean;
  maxFileBytes: number;
  maxTotalBytes: number;
  maxFiles: number;
  /** Bytes of the description. */
  maxDescription: number;
  finishedGraceSec: number;
  failedGraceSec: number;
  /** 0: no such limit. */
  maxAgeDays: number;
}

/** Codes of a refused attachment (the error field of the response). */
export type AttachmentErrorCode =
  | "file_too_large"
  | "message_too_large"
  | "too_many_files"
  | "unsupported_type"
  | "empty_file"
  | "quota_exceeded"
  | "upload_busy"
  | "drafts_too_large";

export interface DiscussionLimits {
  maxMessageChars: number;
  maxMessagesPerPlan: number;
  maxMessagesPerHour: number;
  answerTimeoutSec: number;
  /** The task chat's per-answer cap (KIN-417) and queue timeout (KIN-419); 0 or absent in a PUT keeps the stored value. */
  chatAnswerTimeoutSec?: number;
  chatAnswerTokens?: number;
  chatQueueTimeoutSec?: number;
  /** The cap of a project report's run (KIN-701); 0 or absent in a PUT keeps the stored value. */
  reportTimeoutSec?: number;
  reportTokens?: number;
}

export interface DiscussionThread {
  /** Older messages exist: `?before=<id of the first>` gives the page before these (KIN-435). */
  earlier?: boolean;
  /** The attempt working on the answer (or the plan) now (KIN-371). */
  running?: { stepId: string; fence: number; agent?: string };
  messages: DiscussionMessage[];
  limits: DiscussionLimits;
  canWrite: boolean;
  inFlight: boolean;
  used: number;
  hasSession: boolean;
  /** The reader's uploaded attachments not sent yet (KIN-123). */
  drafts?: DiscussionAttachment[];
  /** Absent when attachments are off. */
  attachmentLimits?: AttachmentLimits;
  /** The reader manages the project and may delete sent files (KIN-229). */
  canDeleteAttachments?: boolean;
}

/** A 429 from the discussion: which limit refused the message and when the next one is allowed. */
export interface DiscussionLimitError extends ApiErrorBody {
  code: DiscussionLimitCode;
  limit?: number;
  retryAfterSec?: number;
}

// Sign-in methods and Telegram Login on the website (KIN-148: internal/identity/adapters/httpapi/methods.go,
// telegram_web.go).

/** GET /api/auth/methods: what the login page offers; a disabled method is false or null. */
export interface AuthMethods {
  password: boolean;
  /** Telegram Login: the oauth.telegram.org address the button opens. */
  telegram: { authUrl: string } | null;
  /** KIN-150: passkey sign-in works on this page (its address allows WebAuthn). */
  passkey: boolean;
}

/** POST /api/auth/passkeys/login/begin: the opaque challenge id and {"publicKey": request options} (base64url). */
export interface PasskeyLoginBegin {
  challengeId: string;
  options: {
    publicKey: {
      challenge: string;
      timeout?: number;
      rpId?: string;
      allowCredentials?: { type: "public-key"; id: string; transports?: AuthenticatorTransport[] }[];
      userVerification?: UserVerificationRequirement;
    };
  };
}

/** POST /api/auth/telegram-web/login: the #tgAuthResult value, unchanged. */
export interface TelegramWebLoginRequest {
  tgAuthResult: string;
}

/** POST /api/telegram/link/web: link Telegram from the website, confirmed with the account password. */
export interface TelegramWebLinkRequest {
  tgAuthResult: string;
  password: string;
}

/** How the user proves presence for a dangerous action (KIN-137). Open set: a passkey method may follow. */
export type StepUpMethod = "passkey" | "password" | "telegram" | (string & {});

export type StepUpStatus = "pending" | "granted" | "denied" | "expired";

/** POST /api/auth/step-up and GET /api/auth/step-up/{id}. */
export interface StepUpView {
  status: StepUpStatus;
  id?: string;
  scope: string;
  method: StepUpMethod;
  expiresAt: string;
  /** WebAuthn request options of a pending passkey step-up (KIN-152), for navigator.credentials.get(). */
  options?: unknown;
}

/** An open runner terminal session (KIN-139), on the runner page. */
export interface TerminalSession {
  id: string;
  userId: string;
  login: string;
  ip: string;
  openedAt: string;
  lastInputAt: string;
  bytesIn: number;
  bytesOut: number;
}

/** GET /api/runners/{id}/terminal/status (KIN-139): asked before the step-up, so a refusal does not burn a grant. */
export interface TerminalStatus {
  available: boolean;
  error?: "runner_offline" | "terminal_disabled" | "terminal_busy" | "terminal_user_limit";
  recording: boolean;
}

/** Stored terminal recordings of a runner (--terminal-recording, KIN-139). */
export interface TerminalRecordings {
  enabled: boolean;
  recordings: { session: string; size: number; modifiedAt: string }[];
}

/** GET /api/overview?period=7d|30d (KIN-158): the dashboard of the projects the caller may see. */
export type OverviewPeriod = "7d" | "30d";

/** A value in the current period and the period of the same length before it. */
export interface OverviewTrend {
  current: number;
  previous: number;
}

export type OverviewActivityKind = "pr_merged" | "approval_requested" | "approval_decided" | "task_failed";

export interface OverviewActivity {
  kind: OverviewActivityKind;
  at: string;
  projectId: string;
  taskId: string;
  taskTitle: string;
  /** The merged pull request. */
  url?: string;
  number?: number;
  repository?: string;
  approvalId?: string;
  /** KIN-179: the approval's scope; one plan may ask for both at once. */
  scope?: ApprovalScope;
  decision?: "approved" | "rejected";
}

/** GET /api/overview/news?since= (KIN-584): what ended since a visit; without since only the server's time. */
export interface OverviewNews {
  /** The server's clock: the next visit reads from here. */
  now: string;
  since: string | null;
  /** since was older than the server reads back (30 days). */
  clamped: boolean;
  finished: OverviewNewsList;
  failed: OverviewNewsList;
}

export interface OverviewNewsList {
  tasks: { taskId: string; projectId: string; taskTitle: string; at: string }[];
  /** There are more than those listed. */
  more: boolean;
}

export interface Overview {
  period: OverviewPeriod;
  /** Start of the current period (whole UTC days ending today) and now. */
  from: string;
  to: string;
  projects: number;
  tasksCompleted: OverviewTrend;
  prsMerged: OverviewTrend;
  agentSeconds: OverviewTrend;
  /** Median time from task creation to its pull request's merge; null when nothing merged. */
  leadTimeSeconds: { current: number | null; previous: number | null };
  approvalsWaiting: number;
  openAlerts: number;
  /** Approved runners and those online; null for users other than the Owner. */
  runners: { online: number; total: number } | null;
  tasksByState: { state: TaskState; count: number }[];
  /** One entry per UTC day of the current period, oldest first. */
  agentSecondsByDay: { day: string; seconds: number }[];
  activity: OverviewActivity[];
}

/** What an agent artifact is (KIN-131, sniffed from its bytes on the server). */
export type ArtifactKind = "text" | "markdown" | "csv" | "json" | "image" | "pdf" | "office" | "archive" | "binary";

/** One file an agent attempt returned (KIN-131). */
export interface Artifact {
  id: string;
  name: string;
  size: number;
  kind: ArtifactKind;
  contentType: string;
  sha256: string;
  stepId: string;
  fence: number;
  /** A plan chat turn: the user message it answers. */
  messageId?: string;
  /** ?inline=1 is allowed. */
  inline: boolean;
  createdAt: string;
}

/** GET /api/projects/{id}/files: the files of the project's chat (KIN-699), newest first. */
export interface ProjectFileList {
  files: Artifact[];
}

/** The artifacts of one attempt (a plan chat turn or a task step), oldest first. */
export interface ArtifactGroup {
  stepId: string;
  fence: number;
  messageId?: string;
  artifacts: Artifact[];
}

/** GET /api/tasks/{id}/artifacts: groups newest first. */
export interface ArtifactList {
  groups: ArtifactGroup[];
  canDelete: boolean;
}

/** An external link of an artifact (KIN-133); its token is shown only once, when it is created. */
export interface ArtifactShare {
  id: string;
  artifactId: string;
  oneTime: boolean;
  /** The creator's login. */
  createdBy: string;
  createdAt: string;
  expiresAt: string;
  uses: number;
  usedAt?: string;
  canRevoke: boolean;
}

/** GET …/artifacts/{art}/shares: live links newest first; canShare: the caller may create one (else why not). */
export interface ArtifactShareList {
  shares: ArtifactShare[];
  canShare: boolean;
  unavailable?: "shares_disabled" | "public_url_required" | "forbidden";
}

/** POST …/artifacts/{art}/shares: the link (shown once) and its share. */
export interface CreatedArtifactShare {
  url: string;
  share: ArtifactShare;
}

/** KIN-147: one of the signed-in user's passkeys (no key material). */
export interface OwnPasskey {
  id: string;
  name: string;
  aaguid?: string;
  transports: string[];
  /** Synced by a passkey provider (backup state); false: bound to one device. */
  backedUp: boolean;
  createdAt: string;
  lastUsedAt: string | null;
  /** Sign-in saw a signature counter that did not advance; this passkey no longer signs in (KIN-150). */
  suspectedClone: boolean;
}

/** GET /api/auth/passkeys: the list, the per-user limit and whether this address may register passkeys. */
export interface PasskeyList {
  passkeys: OwnPasskey[];
  max: number;
  available: boolean;
  unavailableReason?: "no_public_url" | "ip_host" | "insecure_origin";
}

/** POST /api/auth/passkeys/register/begin: options for navigator.credentials.create() as {publicKey: …} JSON. */
export interface PasskeyRegisterBegin {
  challengeId: string;
  options: unknown;
}

/** KIN-176: one live session of the signed-in user (no token or hash; `id` is a random public name). */
export interface AccountSession {
  id: string;
  via: "password" | "passkey" | "telegram" | "telegram_web";
  /** Guessed from the User-Agent; "" when unknown. */
  browser: string;
  os: string;
  /** The client's network (IPv4 /24, IPv6 /48), never the full address; "" when unknown. */
  network: string;
  createdAt: string;
  lastSeenAt: string;
  current: boolean;
}

/** GET /api/auth/sessions, most recently active first. */
export interface AccountSessionList {
  sessions: AccountSession[];
}

/** KIN-151: DELETE /api/auth/password — makes the account passwordless (another sign-in method must remain). */
export interface RemovePasswordRequest {
  currentPassword: string;
}

// Servers (KIN-218): node metrics (GET /api/runners/{id}/metrics, KIN-209), the CI budget, resource policy and
// governor decisions of a node (KIN-214), its managed GitHub runners, and SSH provisioning (/api/provisioning/*, KIN-210).
// A field left out of the metrics is a source the node lacks: unknown, never 0.

export interface NodeHardware {
  cpuModel?: string;
  cores: number;
  threads: number;
  memoryBytes: number;
  kernel?: string;
  cgroupV2: boolean;
}

export interface NodePSI {
  someAvg10: number;
  someAvg60: number;
  fullAvg10: number;
  fullAvg60: number;
}

/** The runner.metrics wire shape (internal/protocol/metrics.go). */
export interface NodeMetricsSample {
  intervalSec: number;
  ageSeconds: number;
  cpu?: { usagePercent: number; cores: number };
  memory?: { totalBytes: number; availableBytes: number; swapTotalBytes: number; swapUsedBytes: number };
  pressure?: { cpu?: NodePSI; memory?: NodePSI; io?: NodePSI };
  filesystems?: { mount: string; totalBytes: number; availableBytes: number }[];
  disks?: { device: string; readBytesPerSec: number; writeBytesPerSec: number }[];
  network?: { interface: string; rxBytesPerSec: number; txBytesPerSec: number }[];
  /** Managed CI workloads (kindevai-ghr.slice) and the runner's AI sessions: CPU percent of the node, memory in use. */
  workloads?: { cpuPercent: number; memoryBytes: number };
  ai?: { cpuPercent: number; memoryBytes: number };
}

/** GET /api/runners/{id}/metrics: stale when no sample arrived within two send intervals. */
export interface NodeMetrics {
  sampledAt: string | null;
  receivedAt: string | null;
  stale: boolean;
  metrics: NodeMetricsSample | null;
  hardware: NodeHardware | null;
  history: { sampledAt: string; receivedAt: string; metrics: NodeMetricsSample }[];
}

/** A node's CI capacity (0: no limit) — GET /api/runners/{id}/budget. */
export interface NodeBudget {
  source: "budget" | "hardware" | "unknown";
  capacity: { cpuMillis: number; memoryBytes: number };
  allocated: { cpuMillis: number; memoryBytes: number };
  available: { cpuMillis: number; memoryBytes: number };
  runners: number;
}

/** A Resource Governor policy (protocol.ResourcePolicy); a threshold of 0 is off. */
export interface ResourcePolicy {
  enabled: boolean;
  checkIntervalSec: number;
  suspend: {
    cpuAbovePercent: number;
    memoryAvailableBelowPercent: number;
    minAvailableMemoryBytes: number;
    psiMemorySomeAvg60: number;
    psiIoFullAvg60: number;
    sustainedSec: number;
  };
  critical: { memoryAvailableBelowPercent: number; minAvailableMemoryBytes: number; forceStop: boolean };
  recovery: { cpuBelowPercent: number; memoryAvailableAbovePercent: number; sustainedSec: number; startupIntervalSec: number };
  disk: { minFreeBytes: number };
  cooldownSec: number;
  autoSuspend: boolean;
  autoResume: boolean;
}

/** GET /api/runners/{id}/resource-policy. */
export interface NodePolicy {
  policy: ResourcePolicy;
  default: boolean;
  budget: { cpuMillis: number; memoryBytes: number };
  updatedAt: string | null;
}

/** One Resource Governor decision — GET /api/runners/{id}/governor-decisions → {decisions}. */
export interface GovernorDecision {
  id: string;
  runnerId?: string;
  at: string;
  action: string;
  reason: string;
  detail?: string;
  receivedAt: string;
}

/** A managed GitHub Actions runner on a node (GET /api/ghrunners?node=…), the fields the Servers pages show. */
export interface ManagedRunner {
  id: string;
  nodeId: string;
  name: string;
  repository: string;
  resources: { cpuMillis: number; memoryBytes: number; swapBytes: number; cpuWeight: number };
  desired: string;
  actual: GHRunnerActual;
  reason?: string;
  reasonDetail?: string;
  reportedAt: string | null;
}

export type HostKeyMatch = "new" | "match" | "mismatch";

/** POST /api/provisioning/hostkey: the server's key as read now, against the confirmed one. */
export interface ScannedHostKey {
  host: string;
  port: number;
  keyType: string;
  fingerprint: string;
  match: HostKeyMatch;
  confirmed?: { host: string; port: number; keyType: string; fingerprint: string; confirmedAt: string };
}

export type ProvisioningStatus = "checking" | "awaiting_confirmation" | "installing" | "succeeded" | "failed" | "cancelled";

/** The read-only check of the server before anything is installed (KIN-210). */
export interface Preflight {
  hostname: string;
  osId: string;
  osVersion: string;
  osName: string;
  kernel: string;
  arch: string;
  cpuModel: string;
  cpuCores: number;
  cpuThreads: number;
  memTotalKiB: number;
  memAvailableKiB: number;
  swapTotalKiB: number;
  swapFreeKiB: number;
  diskTotalKiB: number;
  diskFreeKiB: number;
  cpuBusyPercent: number;
  diskBusyPercent: number;
  load1: string;
  load5: string;
  load15: string;
  networks: { name: string; rxBytesPerSecond: number; txBytesPerSecond: number }[] | null;
  systemd: boolean;
  apt: boolean;
  dockerVersion: string;
  composeVersion: string;
  cgroupV2: boolean;
  containersRunning: number;
  managedWorkloads: number;
  agentInstalled: boolean;
  agentCiWorkloads: boolean;
  /** The runner's service can already use Docker (KIN-317). */
  agentDockerAccess?: boolean;
  agentEnrolled: boolean;
  agentState: string;
  github: "yes" | "no" | "unknown";
  registry: "yes" | "no" | "unknown";
  missingTools: string[] | null;
}

export type ProvisioningStepId = "packages" | "docker" | "runner" | "enroll";

export interface ProvisioningPlan {
  /** `dockerAccess`: the step gives a new or an existing runner access to Docker, or lets CI workloads use what it has. */
  steps: { id: ProvisioningStepId; run: boolean; reason?: string; dangerous: boolean; packages?: string[]; dockerAccess?: "new" | "added" | "ci" }[];
  blockers: string[];
}

/** A provisioning job; credentials are never part of it. */
export interface ProvisioningJob {
  id: string;
  host: string;
  port: number;
  user: string;
  auth: "password" | "key";
  privilege?: "root" | "sudo" | "sudo_password";
  status: ProvisioningStatus;
  preflight?: Preflight;
  plan?: ProvisioningPlan;
  errorCode?: string;
  error?: string;
  enrollmentTokenId?: string;
  log: string[];
  createdAt: string;
  updatedAt: string;
  finishedAt?: string;
}

/** POST /api/provisioning/jobs: the secrets are used for this job only and never stored. */
export interface StartProvisioningRequest {
  host: string;
  port: number;
  user: string;
  auth: "password" | "key";
  password?: string;
  privateKey?: string;
  passphrase?: string;
  sudoPassword?: string;
}

/** KIN-219: a GitHub Actions runner's actual state (KIN-214, KIN-A-31 §3.8); "pending" = nothing reported yet. */
export type GHRunnerActual =
  | "pending" | "provisioning" | "starting" | "idle" | "busy" | "draining" | "stopping"
  | "suspended" | "disabled" | "updating" | "offline" | "failed";

/** The operation names of the API (POST /api/ghrunners/{id}/{op}, bulk `op`). */
export type GHRunnerOp = "start" | "stop" | "drain" | "force-stop" | "restart" | "update" | "reregister" | "remove";

/** GET /api/ghrunners: one runner as the Owner sees it (KIN-214 RunnerView). */
export interface GHRunner {
  id: string;
  /** The server (ai-runner node) the runner's container runs on. */
  nodeId: string;
  name: string;
  repositoryId: number;
  repository: string;
  repositoryGone: boolean;
  /** KIN-619: the repository's account has suspended the GitHub App; the runner cannot be managed on GitHub. */
  installationSuspended?: boolean;
  /** KIN-621: why GitHub refuses the App the repository's account for another reason; same effect. */
  installationRefusal?: "ip_allow_list" | "permission_missing" | "forbidden";
  labels: string[];
  image: string;
  dockerMode: string;
  /** KIN-217: the Owner's trusted host-socket opt-in; resourceGuarantee is false then (job containers escape limits). */
  trustedHostSocket: boolean;
  resourceGuarantee: boolean;
  resources: { cpuMillis: number; memoryBytes: number; swapBytes: number; cpuWeight: number };
  priority: number;
  drainTimeoutSec: number;
  /** KIN-216: the runner's own schedule; null = the server's. */
  schedule: Schedule | null;
  desired: "enabled" | "disabled" | "removed";
  /** Stopped by the Owner: never started automatically. */
  manualOff: boolean;
  registration: "pending" | "registered" | "lost";
  githubRunnerId?: number;
  actual: GHRunnerActual;
  reason?: string;
  /** The agent's free-text detail (≤128 characters); shown as text only. */
  reasonDetail?: string;
  reportedAt: string | null;
  /** The container's use: CPU percent of the whole server and memory.current; absent when unknown. */
  usage?: { cpuPercent: number; memoryBytes: number };
  /** The operation in flight (domain op name, e.g. force_stop); null when none. */
  operation: { id: string; op: string; since: string } | null;
  createdAt: string;
  updatedAt: string;
}

/** POST /api/ghrunners/bulk: one outcome per runner; error "" or absent = queued. */
export interface GHBulkResults {
  results: { id: string; error?: string }[];
}

/** GET/POST /api/ghrunners/{id}/logs: the latest container log tail (masked by the agent). */
export interface GHRunnerLogs {
  actionId?: string;
  pending: boolean;
  data: string;
  truncated: boolean;
  at: string | null;
}

/** KIN-216: a weekly window, days mon..sun, "HH:MM"; a stop before the start crosses midnight (belongs to its start day). */
export interface ScheduleWindow {
  days: Weekday[];
  start: string;
  stop: string;
}

export type Weekday = "mon" | "tue" | "wed" | "thu" | "fri" | "sat" | "sun";

/** When runners may run (IANA timezone); no windows = never. */
export interface Schedule {
  timezone: string;
  windows: ScheduleWindow[];
}

/** What a server's runners do after the host boots (KIN-216). */
export type OnBoot = "respect_policy" | "resume" | "stay_off";

/** GET|PUT /api/runners/{id}/schedule: the server's schedule (null: always on) and its boot policy. */
export interface NodeSchedule {
  schedule: Schedule | null;
  onBoot: OnBoot;
}

/** GET /api/github/repositories → {repositories}: a repository the GitHub App can reach (last sync). */
export interface GHRepository {
  id: number;
  fullName: string;
  private: boolean;
  archived: boolean;
  syncedAt: string;
  /** KIN-621: its installation is suspended or refused, so it takes no runner. */
  blocked?: GHBlockReason;
}

export type GHBlockReason = "suspended" | NonNullable<GHRunner["installationRefusal"]>;

/** GET /api/github/repositories also names the accounts that give the App nothing (KIN-621). */
export interface GHBlockedAccount {
  account: string;
  reason: GHBlockReason;
}

export type DockerMode = "dind" | "isolated" | "host-socket";

/** POST /api/ghrunners: Count runners of one repository on each server; 409 oversubscribed / critical_apps ask to confirm. */
export interface GHDeployRequest {
  nodeIds: string[];
  count: number;
  repositoryId: number;
  labels: string[];
  dockerMode: DockerMode;
  trustedHostSocket: boolean;
  cpuMillis: number;
  memoryBytes: number;
  swapBytes: number;
  priority: number;
  drainTimeoutSec: number;
  confirmOversubscription: boolean;
  confirmCriticalApps: boolean;
}

/** PATCH /api/ghrunners/{id}: absent fields keep their value. */
export interface GHRunnerUpdate {
  cpuMillis?: number;
  memoryBytes?: number;
  swapBytes?: number;
  priority?: number;
  drainTimeoutSec?: number;
  confirmOversubscription?: boolean;
}

/** KIN-217: one Docker mode's risk profile on a server. */
export interface DockerModeProfile {
  mode: DockerMode;
  available: boolean;
  recommended: boolean;
  resourceGuarantee: boolean;
  securityBoundary: boolean;
  trusted: boolean;
  needsConfirmation: boolean;
  risk: "dind_privileged" | "isolated_no_docker" | "host_socket_root" | string;
}

/** GET /api/runners/{id}/docker-modes; foreignContainers null = unknown (counts as protected). */
export interface DockerModes {
  nodeId: string;
  criticalApps: boolean;
  criticalAppsBy?: string;
  criticalAppsAt?: string;
  foreignContainers: number | null;
  foreignAt?: string;
  protected: boolean;
  modes: DockerModeProfile[];
}

/* ---- Local tracker (epic KIN-237, RFC KB KIN-A-34 §7). Mirrors internal/tracker/adapters/httpapi/models.go;
   tracker.contract.test.ts checks these against the Go golden files. ---- */

export type TrackerProvider = "local" | "youtrack";
export type ColumnCategory = "backlog" | "todo" | "in_progress" | "review" | "blocked" | "done";
export type IssuePriority = "critical" | "high" | "normal" | "low";
/** "agent" (the platform's agent under the current routing) or "user:<id>". */
export type IssueAssignee = "agent" | `user:${string}`;
export type CommentAuthorKind = "user" | "agent" | "system";
/**
 * A link as seen from the issue that lists it (KIN-687): the issue "blocks" the other one, is "blocked_by" it, is its
 * "parent" (the other one is a subtask), is its "subtask" (the other one is the parent), or "relates" to it.
 */
export type IssueLinkKind = "blocks" | "blocked_by" | "parent" | "subtask" | "relates";

/**
 * A card's links in numbers (KIN-688), for list rows and cards; each part is absent when there is nothing to count. Links
 * that only relate are not counted, nor is what the reader may not see or what belongs to another project.
 */
export interface RelationSummary {
  /** Open issues blocking this one. */
  blockedBy?: number;
  /** Open issues this one blocks while it is open itself. */
  blocks?: number;
  subtasks?: { done: number; total: number };
  /** It is a subtask. */
  parent?: boolean;
}

/** A workflow task's tracker issue; href links to YouTrack or /issues/<key> when known. */
export interface IssueRef {
  provider: TrackerProvider;
  key: string;
  href?: string;
}

/** A board column; count = its cards before filters; no wipLimit = no limit. */
export interface BoardColumn {
  id: string;
  name: string;
  position: number;
  category: ColumnCategory;
  wipLimit?: number;
  count: number;
  /** A YouTrack project's column: its name is never translated; `shown` of its cards are in the answer (KIN-380). */
  foreign?: true;
  shown?: number;
}

export interface IssueLabel {
  id: string;
  name: string;
  color: string;
}

export interface IssueTask {
  id: string;
  state: TaskState;
  blockReason?: WaitReason;
}

/** A card on the board (no description). blockedBy = keys of open cards blocking it; blocks (board only) = of those it blocks. */
export interface IssueCard {
  id: string;
  key: string;
  number: number;
  columnId: string;
  rank: string;
  title: string;
  priority: IssuePriority;
  /** YouTrack's own word for the priority, shown instead of ours (KIN-380). */
  priorityName?: string;
  /** Its move is on its way to YouTrack, or why YouTrack refused it (KIN-381). */
  moving?: string;
  moveRefused?: string;
  /** YouTrack's own words about a refused move (untrusted, KIN-641). */
  moveDetail?: string;
  assignee?: IssueAssignee;
  assigneeName?: string;
  labelIds: string[];
  estimateMinutes?: number;
  blockedNote?: string;
  /** Where the agent starts; absent: the project's main repository (KIN-325). */
  repository?: string;
  blockedBy?: string[];
  blocks?: string[];
  /** The links in numbers; on the board only. */
  relations?: RelationSummary;
  task?: IssueTask;
  /** What holds the card now; on the board only (KIN-244), GET /api/blockers?issue=<key> has the details. */
  blockers?: CardBlocker[];
  updatedAt: string;
  version: number;
}

/** GET /api/projects/{id}/board — version is the ETag; done columns show their newest cards only. */
export interface Board {
  projectId: string;
  provider: TrackerProvider;
  version: number;
  columns: BoardColumn[];
  issues: IssueCard[];
  labels: IssueLabel[];
  doneTruncated: boolean;
  youtrackProject?: LinkedYouTrackProject;
}

// ---- the issues of a project's YouTrack (KIN-376)

export type BoardAccess = "owner" | "members";
export type YouTrackProblem = "project_missing" | "unauthorized" | "rate_limited" | "unreachable" | "bad_response" | "issue_missing";

/** Where the issues come from and how old they are. */
export interface YouTrackBoardStatus {
  shortName: string;
  href: string;
  access: BoardAccess;
  /** The first reading is not over; `read` issues are here so far. */
  reading: boolean;
  read: number;
  syncedAt: string | null;
  problem?: Exclude<YouTrackProblem, "issue_missing">;
  retryAt?: string;
  /** Only the most recently changed issues are here. */
  truncated: boolean;
  /** What the columns are: the agile board's, the state field's values, or (neither may be read) the issues' own states. */
  columns: "" | "agile" | "field" | "issues";
  agile?: string;
}

export interface YouTrackColumn {
  /** "other": the states no column has. */
  id: string;
  name: string;
  states: string[];
  resolved: boolean;
  wipLimit?: number;
  /** Issues under the filter, and how many of them are in the answer. */
  count: number;
  shown: number;
}

export interface YouTrackIssue {
  id: string;
  columnId?: string;
  summary: string;
  state: string;
  priority: string;
  assigneeLogin?: string;
  assigneeName?: string;
  tags: string[];
  updatedAt: string;
  resolved: boolean;
  /** Only some people see it in YouTrack; the Owner alone gets it. */
  restricted?: boolean;
  /** Its links in numbers; on the board and the list. */
  relations?: RelationSummary;
  task?: IssueTask;
  blockers?: CardBlocker[];
  /** A card somebody moved: on its way to YouTrack, or refused, with YouTrack's own sentence if it gave one (untrusted). */
  move?: { to: string; refused?: string; detail?: string };
}

export interface YouTrackFacets {
  assignees: { login: string; name: string }[];
  priorities: string[];
  tags: string[];
  states: string[];
}

/** GET /api/projects/{id}/youtrack/board (ETag, 304). */
export interface YouTrackBoard {
  status: YouTrackBoardStatus;
  columns: YouTrackColumn[];
  issues: YouTrackIssue[];
  facets: YouTrackFacets;
}

/** GET /api/projects/{id}/youtrack/issues?offset=. */
export interface YouTrackIssueList {
  status: YouTrackBoardStatus;
  issues: YouTrackIssue[];
  total: number;
  pageSize: number;
  facets: YouTrackFacets;
}

/** GET /api/projects/{id}/youtrack/issues/{issue}: detail is null until YouTrack has answered. Every text is untrusted. */
export interface YouTrackIssuePage {
  status: YouTrackBoardStatus;
  issue: YouTrackIssue;
  href: string;
  detail: YouTrackIssueDetail | null;
  readAt: string | null;
  loading: boolean;
  problem?: YouTrackProblem;
}

export interface YouTrackIssueDetail {
  description: string;
  descriptionCut: boolean;
  reporter?: string;
  createdAt: string | null;
  comments: { author: string; at: string; text: string; cut: boolean; restricted?: boolean }[];
  olderComments: boolean;
  attachments: { name: string; mime?: string; size: number }[];
  /** kind: what the link means; relation: YouTrack's own wording, in the language of the instance. */
  links: { kind: IssueLinkKind; relation: string; issueId: string; summary?: string; resolved: boolean; href: string; here: boolean }[];
}

/** GET /api/projects/{id}/youtrack/run-choices. */
export interface YouTrackRunChoices {
  agents: { agent: string; available: boolean; reason?: "not_allowed" | "no_machine" | "not_installed" | "signed_out" | "limit" | "address_check" }[];
  /** A run starts planning; otherwise a project admin has to. */
  plans: boolean;
}

/** POST /api/projects/{id}/youtrack/issues/{issue}/run. */
export interface YouTrackRunResult {
  taskId: string;
  created: boolean;
  planned: boolean;
  active: boolean;
  waits: boolean;
}

/** KIN-261: the YouTrack project a read-only board (provider youtrack) points to; absent while none is linked. */
export interface LinkedYouTrackProject {
  key: string;
  href: string;
}

export interface LinkedIssue {
  id: string;
  key: string;
  title: string;
  done: boolean;
}

export interface IssueLink {
  kind: IssueLinkKind;
  issue: LinkedIssue;
}

/** GET /api/issues/{key}. */
export interface IssueDetail extends IssueCard {
  projectId: string;
  description: string;
  createdBy?: string;
  createdByName?: string;
  createdAt: string;
  links: IssueLink[];
  canRun: boolean;
  canManage: boolean;
  /** What the viewer sees of the card (fields, comments, files); "Run with agent" sends it back (KIN-385). */
  runVersion: string;
  /** "youtrack": the card is in a read-only archive (KIN-261). */
  provider: TrackerProvider;
  youtrackProject?: LinkedYouTrackProject;
  /** The YouTrack issue an imported card was made from (KIN-252). */
  source?: IssueRef;
}

export interface IssueComment {
  id: string;
  authorKind: CommentAuthorKind;
  authorId?: string;
  authorName?: string;
  taskId?: string;
  body: string;
  createdAt: string;
  editedAt?: string;
  deleted: boolean;
}

export interface IssueEvent {
  at: string;
  actor: string;
  field: string;
  old: string;
  new: string;
  /** The names behind the ids (KIN-246): the actor's login, and assignee, labels and column values as people know them. */
  actorName?: string;
  oldText?: string;
  newText?: string;
}

/** One entry of GET /api/issues/{key}/runs (KIN-246): a workflow task the agent ran for the card, newest first. */
export interface IssueRun {
  taskId: string;
  state: TaskState;
  blockReason?: WaitReason;
  /** The card's own task; a later run of a finished card leaves the others behind. */
  current: boolean;
  /** Absent: the start was not recorded. */
  startedAt?: string;
  startedBy?: string;
  startedByName?: string;
}

export type ImportState = "previewing" | "ready" | "importing" | "linking" | "completed" | "failed" | "cancelled";
export type ImportError =
  | "source_unavailable"
  | "source_refused"
  | "source_not_connected"
  | "source_changed"
  | "not_local_tracker"
  | "board_full"
  | "forbidden"
  | "internal";

/** GET /api/projects/{id}/tracker/import and the answer of its actions (Owner / project admin, KIN-252). */
export interface TrackerImportStatus {
  available: boolean;
  reason?: "not_local_tracker" | "not_linked" | "source_not_connected";
  /** The linked YouTrack project. */
  sourceProject?: string;
  /** The latest preview with the import it led to. */
  import: TrackerImport | null;
}

export interface TrackerImport {
  id: string;
  state: ImportState;
  sourceProject: string;
  /** Failed on the way: start continues it. */
  canContinue: boolean;
  error?: ImportError;
  /** More open issues than one import takes. */
  truncated: boolean;
  /** found = pending + imported + existing + deleted + skipped (issues); attachments = files that stay in YouTrack. */
  counts: {
    found: number;
    pending: number;
    imported: number;
    existing: number;
    deleted: number;
    skipped: number;
    attachments: number;
    comments: number;
    commentsSkipped: number;
    labelsSkipped: number;
    textsCut: number;
    links: number;
    linksSkipped: number;
  };
  /** The YouTrack states of the issues to import ("" = none) and the column they go to. */
  states: { name: string; count: number; columnId: string }[];
  /** The first issues left out. */
  skipped: { key: string; reason: "restricted" | "resolved" | "gone" | "invalid" }[];
  createdAt: string;
  finishedAt?: string;
}

/** POST /api/projects/{id}/tracker/import/start; stateColumns: state name -> column id, over the suggested ones. */
export interface StartImportRequest {
  importId: string;
  stateColumns?: Record<string, string>;
}

/** GET|PUT /api/projects/{id}/tracker. stateMap: workflow task state -> column category, the project's overrides. */
export interface TrackerSettings {
  projectId: string;
  provider: TrackerProvider;
  key: string;
  keyLocked: boolean;
  /** Settings token (changes with settings and columns only); PUT sends it back, 409 when stale. */
  version: number;
  autoRunColumnId?: string;
  stateMap: Partial<Record<TaskState, ColumnCategory>>;
  /** Applies to the states without an override; a state absent here leaves the card in place. */
  defaultStateMap: Partial<Record<TaskState, ColumnCategory>>;
  columns: BoardColumn[];
}

/** POST /api/projects/{id}/issues. */
export interface CreateIssueRequest {
  title: string;
  description?: string;
  columnId?: string;
  priority?: IssuePriority;
  assignee?: IssueAssignee;
  labelIds?: string[];
  estimateMinutes?: number;
  /** The repository planning starts in (KIN-325). */
  repository?: string;
  /** The submission's key (KIN-397): a retry with it gets the card the first try created. */
  requestKey?: string;
}

/** PATCH /api/issues/{key}; absent fields stay; estimateMinutes -1 clears it; 409 on a stale version. */
export interface PatchIssueRequest {
  version: number;
  title?: string;
  description?: string;
  priority?: IssuePriority;
  assignee?: IssueAssignee | "";
  labelIds?: string[];
  estimateMinutes?: number;
  blockedNote?: string;
  /** "" clears it. */
  repository?: string;
}

/** POST /api/issues/{key}/move; cancelTask confirms cancelling the agent's task (backlog/todo/done). */
export interface MoveIssueRequest {
  columnId: string;
  afterId?: string;
  beforeId?: string;
  version: number;
  cancelTask?: boolean;
}

/** POST /api/issues/{key}/run; force (Owner) starts despite open blocking cards. */
export interface RunIssueRequest {
  force?: boolean;
  /** The card's runVersion the person saw; a card changed since is 409 card_changed (KIN-385). */
  version?: string;
}

export interface RunIssueResponse {
  taskId: string;
}

/** One column of PUT /api/projects/{id}/tracker: an existing column keeps its id; position = order in the list. */
export interface ColumnRequest {
  id?: string;
  name: string;
  category: ColumnCategory;
  wipLimit?: number;
}

/** PUT /api/projects/{id}/tracker (Owner / project admin); left-out columns are deleted (only empty ones). */
export interface TrackerSettingsRequest {
  version: number;
  provider: TrackerProvider;
  key: string;
  autoRunColumnId?: string;
  stateMap?: Partial<Record<TaskState, ColumnCategory>>;
  columns: ColumnRequest[];
}

/** POST /api/projects/{id}/labels, PATCH …/labels/{labelId}. */
export interface LabelRequest {
  name: string;
  color: string;
}

/** POST|DELETE /api/issues/{key}/links. */
export interface AddLinkRequest {
  kind: IssueLinkKind;
  issueKey: string;
}

export interface CommentRequest {
  body: string;
}

// --- Blockers (KIN-244, GET /api/blockers; RFC KB KIN-A-34 §4) ---

export type BlockerKind =
  /** The step's agent asked a question (KIN-568); the detail is its text, untrusted. */
  | "decision"
  | "approval_plan"
  | "approval_scope"
  | "approval_merge"
  | "ci_failing"
  | "ci_no_checks"
  | "merge_failed"
  | "pr_failed"
  | "runner_offline"
  | "runner_disabled"
  | "pinned_runner_offline"
  | "pinned_runner_disabled"
  | "runner_lost"
  | "no_runner"
  /** A runner could not install an SDK the step needs; the Owner acts (Blocker.sdk). */
  | "sdk_install_failed"
  | "runners_at_limit"
  | "cli_limit"
  | "agent_unavailable"
  | "network"
  | "planning_queued"
  | "plan_needed"
  | "review_findings"
  | "failed"
  | "dependency"
  | "manual";

/** What to do about a blocker (translated by the UI); wait = nothing, it ends by itself. */
export type BlockerAction =
  | "wait"
  | "answer_decision"
  | "approve_plan"
  | "approve_scope"
  | "approve_merge"
  | "resume_ci"
  | "add_ci"
  | "retry_merge"
  | "fix_pull_request"
  | "start_runner"
  | "enable_runner"
  | "add_runner"
  | "install_tool"
  /** A runner could not install an SDK by itself; the blocker's sdk.code says what to fix on it. */
  | "fix_sdk_install"
  | "restore_cli"
  | "enable_agent"
  | "check_network"
  | "plan_task"
  | "review_findings"
  | "retry_task"
  | "finish_issue"
  | "unblock_issue";

/** owner = the platform Owner; role = id "project_admin" (or the Owner); user = id, label their login; agent = the AI
 * agent works on the blocking card; issue = id the key of an unassigned blocking card; system = nobody has to act. */
export type BlockerWhoKind = "owner" | "role" | "user" | "agent" | "issue" | "system" | "task_worker";

export interface BlockerWho {
  kind: BlockerWhoKind;
  id?: string;
  label?: string;
}

/** A board card's blocker; blockedBy = the blocking card's key (dependency). */
export interface CardBlocker {
  kind: BlockerKind;
  since: string;
  who: BlockerWho;
  action: BlockerAction;
  blockedBy?: string;
}

export interface BlockerIssue {
  key: string;
  title: string;
  href: string;
}

/** The card at the far end of a chain of dependencies; kind = its own blocker (absent: just unfinished). */
export interface BlockerRoot extends BlockerIssue {
  who: BlockerWho;
  kind?: BlockerKind;
}

/** One answer to "who and where blocks this task"; title, issue and task are the blocked one's. */
export interface Blocker {
  /** Stable while the same thing holds the task. */
  id: string;
  kind: BlockerKind;
  projectId: string;
  projectName: string;
  title: string;
  issue?: IssueRef;
  taskId?: string;
  taskState?: TaskState;
  stepKey?: string;
  stepTitle?: string;
  /** A local card's priority. */
  priority?: IssuePriority;
  since: string;
  who: BlockerWho;
  action: BlockerAction;
  where: { href: string };
  /** English text of the platform or GitHub, or the card's own note. */
  detail?: string;
  agent?: string;
  runnerId?: string;
  retryAt?: string;
  /** dependency: the blocking card, the keys from it up to the root (at most 20, the root last) and the root. */
  blockedBy?: BlockerIssue;
  chain?: string[];
  chainLength?: number;
  root?: BlockerRoot;
  /** Tasks it holds up: the blocked one and the open cards waiting behind it. */
  impact: number;
  /** It waits for the caller. */
  actionable: boolean;
  /** Actionable, or the blocked card is assigned to the caller. */
  mine: boolean;
  /** no_runner (KIN-405): the tools no runner of the project has, and its online runners without some of them. */
  missingTools?: string[];
  lackingRunners?: BlockerRunner[];
  /** sdk_install_failed: the SDK the runner runnerId could not install by itself, and why. */
  sdk?: BlockerSdk;
}

/** Why a runner's SDK install failed: fixed codes, never an error text. */
export type SdkInstallCode =
  | "disabled"
  | "platform"
  | "version"
  | "source"
  | "network_profile"
  | "proxy"
  | "download"
  | "verification"
  | "package"
  | "no_space"
  | "directory"
  | "does_not_run"
  | "interrupted"
  | "timeout"
  | "internal";

/** A failed SDK install. name: go | node, or "" when the runner named none the platform installs; version: strict
 * X.Y.Z, or "" when none was chosen yet. */
export interface BlockerSdk {
  name: string;
  version: string;
  code: SdkInstallCode;
}

/** An online runner of the project without some of the tools a step needs; its name only for the Owner. */
export interface BlockerRunner {
  id: string;
  name?: string;
  missing: string[];
  /** Its reported GOOS (linux, darwin) and WSL2: they choose the install commands. */
  os?: string;
  wsl?: boolean;
}

/** GET /api/blockers?projectId=&issue=&taskId=&mine=1&kind=a,b&who=&sort=age|impact — at most 500. The summary counts
 * the project / issue / task in scope, before the mine, kind and who filters. */
export interface BlockerList {
  generatedAt: string;
  blockers: Blocker[];
  summary: {
    total: number;
    mine: number;
    byKind: Partial<Record<BlockerKind, number>>;
    byWho: Partial<Record<BlockerWhoKind, number>>;
  };
  truncated: boolean;
}

// --- Agent queues (KIN-243, GET /api/agent-queues; RFC KB KIN-A-34 §5) ---

export type QueueItemKind = "planning" | "step" | "task" | "held";
export type QueueItemStatus = "running" | "next" | "waiting";
export type QueuePhase = "plan" | "implement" | "review" | "publish";
export type QueueWaitReason =
  | "no_compatible_runner"
  | "runners_busy"
  | "runner_offline"
  | "runner_disabled"
  | "pinned_runner_busy"
  | "pinned_runner_offline"
  | "pinned_runner_disabled"
  | "runner_lost"
  | "execution_limit"
  | "no_agent"
  | "cli_limit"
  | "network"
  | "approval"
  | "ci"
  | "decision"
  | "planning_context"
  | "paused"
  | "task_overlap"
  | "migration_lane"
  | "task_slots";
export type QueueRunnerAvailability = "online" | "offline" | "disabled" | "pending" | "revoked";

/** An ETA estimate from the median agent time of the phase and CLI (estimate is always true: never a promise). */
export interface QueueETA {
  estimate: true;
  startInMs: number;
  finishInMs: number;
  medianMs: number;
  samples: number;
}

/** One piece of agent work: running, next to start, or waiting (waitReason). */
export interface QueueItem {
  id: string;
  kind: QueueItemKind;
  taskId: string;
  taskTitle: string;
  projectId: string;
  issue?: IssueRef;
  /** The card's priority, which the start order follows; absent without a card (queued as normal). */
  priority?: IssuePriority;
  /** Pinned to the head of the start order (KIN-538). */
  pinned?: boolean;
  /** A person paused the task (KIN-533, KIN-544): it keeps its place and gets nothing. */
  paused?: boolean;
  /** The caller may pause and resume the task: its managers and its creator (KIN-544; as the task's `canStop`). */
  canStop: boolean;
  /** The caller may work with the task, so interrupt it (as the task's `canWork`). */
  canWork: boolean;
  stepKey?: string;
  stepTitle?: string;
  phase?: QueuePhase;
  agent?: string;
  status: QueueItemStatus;
  /** 1-based start order; 0 for running and held items. */
  position: number;
  runnerId?: string;
  pinnedRunner?: string;
  eligibleRunners: string[];
  waitReason?: QueueWaitReason;
  waitDetail?: string;
  since: string;
  startedAt?: string;
  elapsedMs: number;
  /** null: no estimate (fewer than 5 samples, or the wait has no bound). */
  eta: QueueETA | null;
}

export interface RunnerQueue {
  id: string;
  /** Host name; "" for members (runner names are the Owner's). */
  name: string;
  availability: QueueRunnerAvailability;
  maxParallel: number;
  /** Running items on the runner: every project's for the Owner, the visible ones for a member. */
  busy: number;
  running: QueueItem[];
  queued: QueueItem[];
}

export interface AgentQueue {
  agent: string;
  running: QueueItem[];
  queued: QueueItem[];
}

/** GET /api/agent-queues: poll every 5 s while visible (no event stream). */
export interface AgentQueues {
  generatedAt: string;
  paused: boolean;
  runners: RunnerQueue[];
  agents: AgentQueue[];
  running: QueueItem[];
  /** Start order (position 1..n), then held items (position 0). */
  queue: QueueItem[];
  truncated: boolean;
}

/** A card's file (KIN-250): the plan chat attachment's shape plus its uploader. */
export interface CardAttachment {
  id: string;
  name: string;
  size: number;
  contentType: string;
  kind: AttachmentKind;
  createdAt: string;
  uploadedBy: string;
  uploaderName?: string;
  /** Set once the file was removed: only its name and size are left; the download answers 410. */
  purgedAt?: string;
  purgeReason?: CardAttachmentPurgeReason;
  /** The viewer may delete it (its uploader or a tracker manager). */
  canDelete: boolean;
}

/** Why a card's file was removed: its task finished, the card sat in a done column, it expired, or it was deleted. */
export type CardAttachmentPurgeReason = "task_finished" | "card_done" | "expired" | "deleted";

/** GET /api/issues/{key}/attachments. */
export interface CardAttachments {
  attachments: CardAttachment[];
  limits: { maxFileBytes: number; maxCardBytes: number; maxCardFiles: number };
  canUpload: boolean;
}

/** Codes of a refused card file (the error field of the response). */
export type CardAttachmentErrorCode =
  | "file_too_large"
  | "card_too_large"
  | "too_many_files"
  | "unsupported_type"
  | "empty_file"
  | "quota_exceeded"
  | "upload_busy";

/** KIN-417: a task chat question's current turn (one send of it). */
export type TaskChatTurnState = "QUEUED" | "RUNNING" | "ANSWERED" | "FAILED" | "CANCELLED";

export interface TaskChatTurn {
  id: string;
  state: TaskChatTurnState;
  /** Counts the question's sends: 2 after one retry. */
  number: number;
  /** FAILED: why, in the server's words. */
  reason?: string;
  agent?: string;
  createdAt: string;
  updatedAt: string;
  startedAt?: string;
  endedAt?: string;
}

/** A question (role user, with its turn) or an answer (role assistant). `text` is untrusted. */
export interface TaskChatMessage {
  id: string;
  role: "user" | "assistant";
  author: string;
  text: string;
  replyTo?: string;
  agent?: string;
  model?: string;
  usage?: AgentUsage;
  workMs?: number;
  createdAt: string;
  turn?: TaskChatTurn;
  /** KIN-421: the CLI could not resume its session and answered in a fresh one. */
  freshSession?: boolean;
  /** KIN-497: the tool calls of the turn that wrote an answer (the newest answers only). */
  tools?: ToolCalls;
}

/** Why the active turn is QUEUED; `detail` only for the Owner and the project's managers. */
export type TaskChatWaitCode = "no_runner" | "no_agent" | "cli_limit" | "busy";

export interface TaskChatWait {
  code: TaskChatWaitCode;
  detail?: string;
}

/** GET /api/tasks/{id}/chat. */
export interface TaskChat {
  /** Older messages exist: `?before=<id of the first>` gives the page before these (KIN-435). */
  earlier?: boolean;
  /** KIN-516: the review card while the merge into dev waits for the Owner. */
  review?: ReviewCardData | null;
  messages: TaskChatMessage[];
  /** The task's QUEUED or RUNNING turn (one at a time). */
  active: TaskChatTurn | null;
  wait: TaskChatWait | null;
  canAsk: boolean;
  maxMessageChars: number;
}

/** POST …/chat/messages and …/retry. */
export interface TaskChatPosted {
  message: TaskChatMessage;
  wait: TaskChatWait | null;
}

/**
 * GET /api/tasks/{id}/chat/turns/{turn}/live?after=&thinkingAfter=&toolsAfter= (KIN-420, KIN-540): the answer as it is written and the
 * thinking apart, live only. Both are "ended" once the turn is not RUNNING: the stored answer counts then.
 */
export interface TaskChatLive {
  turn: TaskChatTurn;
  answer: { state: "text" | "waiting" | "none" | "ended" | "off"; text?: string; from: number; next: number };
  thinking: AttemptThinking;
  /** KIN-497: the turn's tool calls; KIN-540: only those after the toolsAfter cursor (merge by id). */
  tools?: ToolCalls;
  /** KIN-540: send as toolsAfter on the next read; a log place, not a count or a time. */
  toolsNext?: number;
  /** KIN-540: more calls wait, cut by the size cap; the next read gets them (oldest first). */
  toolsCapped?: boolean;
}

/** An option the owner may pick in an agent's decision request (KIN-480). Label and detail are the agent's untrusted text. */
export interface AgentDecisionOption {
  id: string;
  label: string;
  detail?: string;
}

export type AgentDecisionKind = "choice" | "confirm";
export type AgentDecisionState = "open" | "answered" | "expired" | "cancelled";

/**
 * One decision request of an agent (KIN-480): `choice` offers 2–6 options, `confirm` the platform's confirm and deny.
 * The question, labels and details are the agent's untrusted text: render as plain text only.
 */
export interface AgentDecision {
  id: string;
  stepId: string;
  stepKey: string;
  fence: number;
  kind: AgentDecisionKind;
  question: string;
  options: AgentDecisionOption[];
  recommended?: string;
  state: AgentDecisionState;
  /** The option id answered. */
  answer?: string;
  /** KIN-515: the owner's answer in their own words instead of an option: plain text, render as text. */
  answerText?: string;
  /** The user id who answered. */
  answeredBy?: string;
  /** Why it expired or was cancelled: "runner_lost" or a server sentence. */
  reason?: string;
  createdAt: string;
  expiresAt: string;
  closedAt?: string;
}

/** GET /api/tasks/{id}/decisions: newest first; canAnswer when the caller may answer an open one. */
export interface AgentDecisions {
  decisions: AgentDecision[];
  canAnswer: boolean;
}

/**
 * KIN-487: one tracker action the agent asked for (KIN-477), as GET /api/tasks/{id}/tracker-actions lists them, oldest
 * first. kind, issue, stage, commit and text are the agent's untrusted words: render as plain text (text is cut at 200
 * characters, textCut says so). status: applied | rejected | pending; reason is a stable code the UI translates.
 */
export interface TrackerAction {
  stepId?: string;
  kind: string;
  issue?: string;
  stage?: string;
  commit?: string;
  /** A GitHub address, only for a well-formed commit of the step's repository. */
  commitUrl?: string;
  text?: string;
  textCut?: boolean;
  status: "applied" | "rejected" | "pending";
  reason?: string;
  createdAt: string;
  updatedAt: string;
}

export interface TrackerActions {
  actions: TrackerAction[];
}

// KIN-516: the review card of the task chat.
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
  ci: "passed" | "failed" | "pending" | "waived";
  ciDetail?: string;
  merged: boolean;
}

export interface ReviewCardData {
  approvalId: string;
  /** Fingerprint of the changes the card shows: Merge sends it as `reviewed`; a changed diff is refused as stale. */
  fingerprint: string;
  planRevision: number;
  planHash: string;
  risk: string;
  /** Only the Owner merges or sends back. */
  canDecide: boolean;
  ci: "passed" | "failed" | "pending" | "waived";
  pulls: ReviewPull[];
  reviewer: { verdict: "approve" | "changes_requested"; summary: string; findings: number } | null;
  reworkRound: number;
  reworkLimit: number;
  /** Sensitive paths of the changes and files outside the plan's scope; present when there are any (KIN-514). */
  sensitivePaths?: string[];
  outsidePlan?: string[];
}


/** KIN-542: one line of a project's orchestrator chat (shared by everybody who may manage the project). */
export interface ProjectChatMessage {
  id: string;
  /** Position in the project's chat; the page cursor. */
  cursor: number;
  role: "user" | "assistant" | "system";
  authorId?: string;
  text: string;
  createdAt: string;
  /** A platform message as data (KIN-572); without it `text` is shown. An unknown code is possible: a newer server. */
  code?: string;
  params?: OrchestratorNoticeParams;
  /** One's own messages only: the draft's key (KIN-620). */
  requestKey?: string;
  /** A person's message: the files it was sent with, downloaded at .../orchestrator/attachments/{id} of the same chat. */
  attachments?: ChatAttachment[];
  /** KIN-704: the report this message is about. */
  report?: OrchestratorReport;
  /** KIN-704: files that came with the message, downloaded from the project (KIN-699). */
  files?: OrchestratorFile[];
  /**
   * A person's message that is a command of the chat ("help"): the platform answered it itself with the line that
   * follows (codes `command_*` and `chat_cleared`), so no answer of the orchestrator is awaited. The name may be unknown.
   */
  command?: string;
}

/** A command of the orchestrator's chat: "/" and `name` at the start of a message. */
export interface ChatCommand {
  name: string;
  /** The platform's English wording, for a name this page has no words for. */
  description: string;
  /** The command needs a text after its name. */
  argument?: boolean;
}

/** GET .../orchestrator/commands: the commands the chat takes, in the order to offer them. */
export interface ChatCommands {
  commands: ChatCommand[];
}

/** A task that `/tasks` or `/waiting` lists. `title` is untrusted text; `group` is the owner's state of the task. */
export interface ChatCommandTask {
  id: string;
  key?: string;
  title: string;
  group?: string;
  /** The chat over all projects only: the task's project. */
  projectId?: string;
}

/** KIN-704: how a report stands (KIN-701). `error` is a code: why it failed, or why it still waits. */
export interface OrchestratorReport {
  id: string;
  state: "queued" | "running" | "done" | "failed" | "stopped";
  error?: string;
  /** The project the report and its files belong to: the chat over all projects needs it. */
  projectId?: string;
}

export interface OrchestratorFile {
  id: string;
  name: string;
  size: number;
  kind: ArtifactKind;
  contentType: string;
}

/** Parameters of a platform message. What is under `untrusted` is other people's or the agent's text: text only. */
export interface OrchestratorNoticeParams {
  taskId?: string;
  pullRequest?: number;
  reason?: "no_runner" | "timeout" | "changed_files" | "agent_failed";
  retrying?: boolean;
  untrusted?: { title?: string; summary?: string; detail?: string };
  /** A reply to a command (`command_*`, `chat_cleared`): the name as it was typed, without the slash. */
  command?: string;
  /** `command_tasks`, `command_waiting`: what the command lists; `more`: others were left out. */
  tasks?: ChatCommandTask[];
  more?: boolean;
}

/** KIN-539: GET .../orchestrator/live?toolsAfter= — the current (or latest) orchestrator run and its tool calls after the cursor. `state` is empty when there is no run. Calls are the CLI's untrusted text. */
export interface OrchestratorLive {
  runId?: string;
  state?: "waiting" | "running" | "answered" | "failed" | "stopped";
  running: boolean;
  /** Only while waiting: why, absent when not known (KIN-576). */
  wait?: "no_runner" | "runners_busy" | "no_agent";
  /** KIN-653, the main chat: projects the run was not told of; `name` is text people wrote. */
  uncovered?: UncoveredProject[];
  tools?: ToolCalls;
  /** What to send as `toolsAfter` next: a log place, not a count. */
  toolsNext: number;
  /** More calls wait (cut by the size cap): read again at once. */
  toolsCapped?: boolean;
  /**
   * KIN-700: the reply while it is written, after `replyAfter=`; absent when there is nothing to show. Send `next` as
   * `replyAfter` next. A `from` other than the `replyAfter` sent: `text` replaces what was read before. Untrusted text.
   */
  reply?: { text: string; from: number; next: number };
}

export interface UncoveredProject {
  projectId: string;
  name: string;
  /** no_runner | no_agent | other_machine */
  reason: string;
}

/** A page of the chat, newest first; `nextBefore` is the cursor of the following (older) page, 0 when there is none. */
export interface ProjectChatPage {
  messages: ProjectChatMessage[];
  nextBefore: number;
}

/** KIN-543: what became of one action the orchestrator asked for (GET .../orchestrator/actions). `payload` is the model's own text: show it as text only. */
export interface OrchestratorAction {
  id: string;
  cursor: number;
  type: string;
  /** `pending_confirmation`: waits for a tap (confirm runs it as the person who taps, dismiss drops it). */
  status: "accepted" | "rejected" | "applied" | "failed" | "pending_confirmation" | "dismissed";
  /** A code (`forbidden`, `malformed`, `task_not_in_project`, `execute_failed`, `not_interruptible`, `rate_limited`, `interrupted`), not words. */
  reason?: string;
  payloadHash: string;
  payload: string;
  /** What the executed action reported (the ids a reorder skipped): the platform's own text. */
  result?: string;
  /** The chat line the action came from. */
  messageId?: string;
  createdAt: string;
  /** The project's tasks the action is about, as the server found them (KIN-572). Only these may become links. */
  tasks: OrchestratorTaskRef[];
  /** KIN-582: what would be applied, decoded and cleaned by the server: the only words of the model a card shows. */
  proposal?: OrchestratorProposal;
  /** KIN-656: the tracker task a tracker action is about, as the server knows it (KIN-650). */
  issue?: OrchestratorIssueRef;
  /** KIN-656: the project the action acts in; the chat over all projects names it (KIN-652). */
  projectId?: string;
}

/** A tracker task: the title is untrusted text, the address is linked only when it is http(s). */
export interface OrchestratorIssueRef {
  key: string;
  title?: string;
  url?: string;
}

/** One step of a proposed plan; `change` compares it with the current plan (held actions only). Text only. */
export interface OrchestratorStep {
  key?: string;
  title?: string;
  repository?: string;
  role?: string;
  scope?: string[];
  dependsOn?: string[];
  reads?: string[];
  capabilities?: string[];
  change?: "added" | "changed";
  changed?: ("title" | "repository" | "role" | "scope" | "dependsOn" | "reads" | "capabilities")[];
}

export interface OrchestratorProposal {
  title?: string;
  text?: string;
  steps?: OrchestratorStep[];
  /** Steps of the current plan the new one drops. */
  removed?: OrchestratorStep[];
  /** KIN-656: the stage a tracker task is moved to. */
  stage?: string;
  /** The revision the steps were compared with; sent back with the confirmation. */
  planRevision?: number;
}

/** A task an action is about. The title is untrusted text. */
export interface OrchestratorTaskRef {
  id: string;
  title: string;
  state: TaskState;
}

export interface OrchestratorActionsPage {
  actions: OrchestratorAction[];
  nextBefore: number;
}
