import { useEffect, useId, useRef, useState, type FormEvent, type ReactNode, type Ref } from "react";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import { Link, useSearchParams } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { isApiError } from "../../api/client";
import type { ProvisioningJob, ScannedHostKey, StartProvisioningRequest } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Button, buttonClass } from "../../ui/Button";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { DescriptionList } from "../../ui/DescriptionList";
import { ErrorState, FormAlert, Loading } from "../../ui/feedback";
import { PageHeader } from "../../ui/PageHeader";
import { TextAreaField, TextField } from "../../ui/Field";
import { errorMessage } from "../../ui/errors";
import { formatBytes, formatDateTime } from "../../ui/format";
import { useFieldErrors } from "../../ui/form";
import { Intro } from "../../ui/Intro";
import { StepUpDialog } from "../identity/StepUpDialog";
import { stepUpRequired, type StepUpMethod } from "../identity/stepUp";
import {
  cancelProvisioning,
  confirmProvisioning,
  finalStatus,
  forgetHostKey,
  scanHostKey,
  startProvisioning,
  trustHostKey,
  useEnrolledRunner,
  useProvisioningJob,
} from "./api";
import { JobStatusBadge } from "./JobStatusBadge";
import { keyFile } from "./model";
import "./servers.css";

/*
 * "Add server via SSH" (KIN-218 on the KIN-210 API): target → host key → sign-in → checks and plan → install.
 * The credentials live in this page's state only, go out once in the job request and are dropped right after it;
 * from then on the job (?job=<id>, resumable after a reload) is all the page knows.
 */

const STEPS = ["target", "hostkey", "auth", "review", "install"] as const;
type Step = (typeof STEPS)[number];
interface Target {
  host: string;
  port: number;
  user: string;
}

export function AddServerPage() {
  const { t } = useTranslation();
  const [params] = useSearchParams();
  const job = params.get("job");
  return (
    <>
      <PageHeader back={{ to: "/machines", label: t("machines.back") }} title={t("provision.title")} />
      <Intro text={t("provision.intro")} more={t("provision.introMore")} />
      {job ? <JobWizard key={job} id={job} /> : <NewWizard />}
    </>
  );
}

function StepList({ current }: { current: Step }) {
  const { t } = useTranslation();
  const at = STEPS.indexOf(current);
  return (
    <ol className="server-steps" aria-label={t("provision.stepsLabel")}>
      {STEPS.map((s, i) => (
        <li key={s} aria-current={s === current ? "step" : undefined} data-done={i < at || undefined}>
          <span className="server-step-number" aria-hidden="true">
            {i + 1}
          </span>
          <span>{t(`provision.step_${s}`)}</span>
          {i < at && <span className="visually-hidden">{t("provision.stepDone")}</span>}
        </li>
      ))}
    </ol>
  );
}

/** A step's panel: a region named by its heading, which takes focus when the step opens (except on page load). */
function StepPanel({ title, focus = true, busy, children }: { title: string; focus?: boolean; busy?: boolean; children: ReactNode }) {
  const id = useId();
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    if (focus) heading.current?.focus();
  }, [focus]);
  return (
    <section className="card server-step" aria-labelledby={id} aria-busy={busy || undefined}>
      <h2 id={id} ref={heading} tabIndex={-1}>
        {title}
      </h2>
      {children}
    </section>
  );
}

/** Steps 1–3: nothing exists on the Control Plane yet but a confirmed host key. */
function NewWizard() {
  const [, setParams] = useSearchParams();
  const [step, setStep] = useState<Step>("target");
  const [target, setTarget] = useState<Target>({ host: "", port: 22, user: "" });
  const [key, setKey] = useState<ScannedHostKey | null>(null);
  return (
    <>
      <StepList current={step} />
      {step === "target" && (
        <TargetStep
          value={target}
          onChange={setTarget}
          onScanned={(k) => {
            setKey(k);
            setStep("hostkey");
          }}
        />
      )}
      {step === "hostkey" && key && (
        <HostKeyStep scanned={key} onRescanned={setKey} onBack={() => setStep("target")} onTrusted={() => setStep("auth")} />
      )}
      {step === "auth" && (
        <AuthStep target={target} onBack={() => setStep("hostkey")} onStarted={(j) => setParams({ job: j.id }, { replace: true })} />
      )}
    </>
  );
}

const fail = (t: TFunction, e: unknown) =>
  isApiError(e) && e.code !== "forbidden" && e.code !== "network" && e.code !== "internal"
    ? t(`provision.error_${e.code}`, { defaultValue: errorMessage(t, e) })
    : errorMessage(t, e);

function TargetStep({ value, onChange, onScanned }: { value: Target; onChange: (v: Target) => void; onScanned: (k: ScannedHostKey) => void }) {
  const { t } = useTranslation();
  const fields = useFieldErrors(["host", "port", "user"] as const);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const set = (patch: Partial<Target>) => onChange({ ...value, ...patch });

  async function submit(e: FormEvent) {
    e.preventDefault();
    const errs: Partial<Record<"host" | "port" | "user", string>> = {};
    if (!value.host.trim()) errs.host = t("provision.hostRequired");
    if (!Number.isInteger(value.port) || value.port < 1 || value.port > 65535) errs.port = t("provision.portInvalid");
    if (!value.user.trim()) errs.user = t("provision.userRequired");
    fields.show(errs);
    if (Object.keys(errs).length) return;
    setError(undefined);
    setBusy(true);
    try {
      onScanned(await scanHostKey(value.host.trim(), value.port));
    } catch (err) {
      setError(fail(t, err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <StepPanel title={t("provision.targetTitle")} focus={false}>
      <form noValidate onSubmit={(e) => void submit(e)} className="server-form">
        <FormAlert message={fields.count ? t("provision.fixFields", { count: fields.count }) : error} />
        <TextField
          ref={fields.register("host")}
          label={t("provision.host")}
          hint={t("provision.hostHint")}
          error={fields.errors.host}
          keepHint
          value={value.host}
          autoComplete="off"
          spellCheck={false}
          autoCapitalize="none"
          inputMode="url"
          onChange={(e) => {
            set({ host: e.target.value });
            fields.clear("host");
          }}
        />
        <TextField
          ref={fields.register("port")}
          label={t("provision.port")}
          error={fields.errors.port}
          measure="short"
          type="number"
          inputMode="numeric"
          min={1}
          max={65535}
          value={Number.isNaN(value.port) ? "" : value.port}
          onChange={(e) => {
            set({ port: e.target.valueAsNumber });
            fields.clear("port");
          }}
        />
        <TextField
          ref={fields.register("user")}
          label={t("provision.user")}
          hint={t("provision.userHint")}
          error={fields.errors.user}
          value={value.user}
          autoComplete="off"
          spellCheck={false}
          autoCapitalize="none"
          onChange={(e) => {
            set({ user: e.target.value });
            fields.clear("user");
          }}
        />
        <div className="form-actions">
          <Button type="submit" variant="primary" loading={busy} loadingText={t("provision.scanning")}>
            {t("provision.scan")}
          </Button>
        </div>
      </form>
    </StepPanel>
  );
}

function HostKeyStep({
  scanned: k,
  onRescanned,
  onBack,
  onTrusted,
}: {
  scanned: ScannedHostKey;
  onRescanned: (k: ScannedHostKey) => void;
  onBack: () => void;
  onTrusted: () => void;
}) {
  const { t, i18n } = useTranslation();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [forget, setForget] = useState(false);

  async function run(fn: () => Promise<void>) {
    setError(undefined);
    setBusy(true);
    try {
      await fn();
    } catch (err) {
      setError(fail(t, err));
    } finally {
      setBusy(false);
    }
  }

  const trust = () =>
    run(async () => {
      await trustHostKey({ host: k.host, port: k.port, keyType: k.keyType, fingerprint: k.fingerprint });
      onTrusted();
    });
  const forgetKey = () =>
    run(async () => {
      setForget(false);
      await forgetHostKey(k.host, k.port);
      onRescanned(await scanHostKey(k.host, k.port));
    });

  return (
    <StepPanel title={t("provision.hostKeyTitle")}>
      <FormAlert message={error} />
      {k.match === "mismatch" && (
        <div className="card warn server-mismatch" role="alert">
          <p>
            <strong>{t("provision.mismatch", { date: k.confirmed ? formatDateTime(k.confirmed.confirmedAt, i18n.language) : "—" })}</strong>
          </p>
          <p>{t("provision.mismatchHint")}</p>
        </div>
      )}
      <DescriptionList
        items={[
          { key: "host", label: t("provision.host"), value: `${k.host}:${k.port}`, mono: true },
          { key: "type", label: t("provision.keyType"), value: k.keyType, mono: true },
          { key: "fp", label: t("provision.fingerprint"), value: k.fingerprint, mono: true },
          ...(k.match === "mismatch" && k.confirmed
            ? [{ key: "old", label: t("provision.storedFingerprint"), value: k.confirmed.fingerprint, mono: true }]
            : []),
        ]}
      />
      {k.match === "new" && (
        <>
          <p>{t("provision.compareHint")}</p>
          <pre className="command">
            <code>{`ssh-keygen -lf /etc/ssh/ssh_host_${keyFile(k.keyType)}_key.pub`}</code>
          </pre>
        </>
      )}
      {k.match === "match" && (
        <p className="server-ok">{t("provision.matchKnown", { date: k.confirmed ? formatDateTime(k.confirmed.confirmedAt, i18n.language) : "—" })}</p>
      )}
      <div className="form-actions">
        {k.match === "new" && (
          <Button variant="primary" loading={busy} loadingText={t("form.submitting")} onClick={() => void trust()}>
            {t("provision.trust")}
          </Button>
        )}
        {k.match === "match" && (
          <Button variant="primary" onClick={onTrusted}>
            {t("provision.continue")}
          </Button>
        )}
        {k.match === "mismatch" && (
          <Button variant="danger" loading={busy} loadingText={t("form.submitting")} onClick={() => setForget(true)}>
            {t("provision.forget")}
          </Button>
        )}
        <Button variant="ghost" onClick={onBack}>
          {t("provision.back")}
        </Button>
      </div>
      {forget && (
        <ConfirmDialog
          title={t("provision.forgetTitle", { host: k.host })}
          text={t("provision.forgetText")}
          confirmLabel={t("provision.forgetConfirm")}
          cancelLabel={t("users.cancel")}
          busy={busy}
          onConfirm={() => void forgetKey()}
          onCancel={() => setForget(false)}
        />
      )}
    </StepPanel>
  );
}

type AuthField = "password" | "privateKey";

function AuthStep({ target, onBack, onStarted }: { target: Target; onBack: () => void; onStarted: (j: ProvisioningJob) => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const fields = useFieldErrors(["password", "privateKey"] as const);
  const [auth, setAuth] = useState<"password" | "key">("password");
  // Secrets: state only (never storage, never the query cache), emptied as soon as the request is out.
  const [password, setPassword] = useState("");
  const [privateKey, setPrivateKey] = useState("");
  const [passphrase, setPassphrase] = useState("");
  const [sudoPassword, setSudoPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const name = useId();

  async function submit(e: FormEvent) {
    e.preventDefault();
    const errs: Partial<Record<AuthField, string>> = {};
    if (auth === "password" && !password) errs.password = t("provision.passwordRequired");
    if (auth === "key" && !privateKey.trim()) errs.privateKey = t("provision.keyRequired");
    fields.show(errs);
    if (Object.keys(errs).length) return;
    const req: StartProvisioningRequest = { host: target.host.trim(), port: target.port, user: target.user.trim(), auth };
    if (auth === "password") req.password = password;
    else {
      req.privateKey = privateKey;
      if (passphrase) req.passphrase = passphrase;
    }
    if (sudoPassword) req.sudoPassword = sudoPassword;
    setError(undefined);
    setBusy(true);
    try {
      const j = await startProvisioning(req);
      setPassword("");
      setPrivateKey("");
      setPassphrase("");
      setSudoPassword("");
      qc.setQueryData(["provisioning-jobs", j.id], j);
      onStarted(j);
    } catch (err) {
      setError(fail(t, err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <StepPanel title={t("provision.authTitle")}>
      <p className="muted">{t("provision.authHint", { user: target.user, host: target.host })}</p>
      <form noValidate onSubmit={(e) => void submit(e)} className="server-form" autoComplete="off">
        <FormAlert message={fields.count ? t("provision.fixFields", { count: fields.count }) : error} />
        <fieldset className="server-choice">
          <legend>{t("provision.authMethod")}</legend>
          {(["password", "key"] as const).map((m) => (
            <label key={m} className="server-radio">
              <input type="radio" name={name} value={m} checked={auth === m} onChange={() => setAuth(m)} />
              {t(`provision.auth_${m}`)}
            </label>
          ))}
        </fieldset>
        {auth === "password" ? (
          <TextField
            ref={fields.register("password")}
            label={t("provision.password")}
            type="password"
            autoComplete="new-password"
            error={fields.errors.password}
            value={password}
            onChange={(e) => {
              setPassword(e.target.value);
              fields.clear("password");
            }}
          />
        ) : (
          <>
            <TextAreaField
              ref={fields.register("privateKey")}
              label={t("provision.privateKey")}
              hint={t("provision.privateKeyHint")}
              error={fields.errors.privateKey}
              measure="full"
              rows={6}
              spellCheck={false}
              autoComplete="off"
              className="server-key"
              value={privateKey}
              onChange={(e) => {
                setPrivateKey(e.target.value);
                fields.clear("privateKey");
              }}
            />
            <TextField
              label={t("provision.passphrase")}
              type="password"
              autoComplete="new-password"
              value={passphrase}
              onChange={(e) => setPassphrase(e.target.value)}
            />
          </>
        )}
        <TextField
          label={t("provision.sudoPassword")}
          hint={t("provision.sudoHint")}
          type="password"
          autoComplete="new-password"
          value={sudoPassword}
          onChange={(e) => setSudoPassword(e.target.value)}
        />
        <p className="muted small">{t("provision.notStored")}</p>
        <div className="form-actions">
          <Button type="submit" variant="primary" loading={busy} loadingText={t("provision.starting")}>
            {t("provision.start")}
          </Button>
          <Button variant="ghost" onClick={onBack}>
            {t("provision.back")}
          </Button>
        </div>
      </form>
    </StepPanel>
  );
}

/** Steps 4–5 of a started job, live from its events stream. */
function JobWizard({ id }: { id: string }) {
  const { t } = useTranslation();
  const q = useProvisioningJob(id);
  if (q.isPending) {
    return (
      <>
        <StepList current="review" />
        <Loading label={t("provision.loadingJob")} />
      </>
    );
  }
  if (q.isError) return <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />;
  const j = q.data;
  const review = j.status === "checking" || j.status === "awaiting_confirmation";
  return (
    <>
      <StepList current={review ? "review" : "install"} />
      {review ? <ReviewStep job={j} /> : <InstallStep job={j} />}
    </>
  );
}

/** One thing the Owner has to allow before the install. */
function Consent({ ref, label, checked, onChange, error }: { ref: Ref<HTMLInputElement>; label: string; checked: boolean; onChange: (v: boolean) => void; error?: string }) {
  const id = useId();
  return (
    <div className="field server-allow">
      <label className="server-radio">
        <input ref={ref} type="checkbox" checked={checked} aria-invalid={error ? true : undefined} aria-describedby={error ? `${id}-error` : undefined} onChange={(e) => onChange(e.target.checked)} />
        {label}
      </label>
      {error && (
        <p id={`${id}-error`} className="field-error">
          {error}
        </p>
      )}
    </div>
  );
}

function ReviewStep({ job: j }: { job: ProvisioningJob }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const qc = useQueryClient();
  const [allow, setAllow] = useState(false);
  const [allowDocker, setAllowDocker] = useState(false);
  const [asked, setAsked] = useState(false); // "Install" was pressed: a missing consent is an error now
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [stepUp, setStepUp] = useState<{ scope: string; methods: StepUpMethod[] }>();
  const allowRef = useRef<HTMLInputElement>(null);
  const dockerRef = useRef<HTMLInputElement>(null);
  const plan = j.plan;
  const dangerous = plan?.steps.some((s) => s.run && s.dangerous) ?? false;
  const dockerAccess = plan?.steps.find((s) => s.run && s.dockerAccess)?.dockerAccess;
  const blocked = (plan?.blockers.length ?? 0) > 0;
  const p = j.preflight;
  const kib = (v: number) => formatBytes(v * 1024, lng);

  const update = (next: ProvisioningJob) => qc.setQueryData(["provisioning-jobs", j.id], next);

  async function install() {
    setAsked(true);
    if (dangerous && !allow) return allowRef.current?.focus();
    if (dockerAccess && !allowDocker) return dockerRef.current?.focus();
    setError(undefined);
    setBusy(true);
    try {
      update(await confirmProvisioning(j.id, { confirmDangerous: dangerous && allow, confirmDockerAccess: !!dockerAccess && allowDocker }));
    } catch (err) {
      const su = stepUpRequired(err);
      if (su) setStepUp(su);
      else setError(fail(t, err));
    } finally {
      setBusy(false);
    }
  }

  async function cancel() {
    setError(undefined);
    setBusy(true);
    try {
      update(await cancelProvisioning(j.id));
    } catch (err) {
      setError(fail(t, err));
    } finally {
      setBusy(false);
    }
  }

  if (j.status === "checking" || !plan) {
    return (
      <StepPanel key="checking" title={t("provision.reviewTitle")} busy>
        <Loading label={t("provision.checking", { host: j.host })} />
        <JobLog job={j} />
      </StepPanel>
    );
  }
  return (
    <StepPanel key="plan" title={t("provision.reviewTitle")}>
      <FormAlert message={error} />
      {p && (
        <>
          <h3 className="server-subhead">{t("provision.preflightTitle")}</h3>
          <DescriptionList
            items={[
              { key: "host", label: t("provision.hostname"), value: p.hostname || "—" },
              { key: "os", label: t("provision.os"), value: p.osName || `${p.osId} ${p.osVersion}` },
              { key: "arch", label: t("provision.arch"), value: `${p.arch} · ${p.kernel}` },
              { key: "cpu", label: t("provision.cpu"), value: `${p.cpuModel || "—"} · ${t("servers.coresThreads", { cores: p.cpuCores, threads: p.cpuThreads })}` },
              { key: "mem", label: t("provision.memory"), value: t("servers.freeOf", { free: kib(p.memAvailableKiB), total: kib(p.memTotalKiB) }) },
              { key: "disk", label: t("provision.disk"), value: t("servers.freeOf", { free: kib(p.diskFreeKiB), total: kib(p.diskTotalKiB) }) },
              { key: "load", label: t("provision.load"), value: `${p.load1} · ${p.load5} · ${p.load15}` },
              { key: "docker", label: t("servers.docker"), value: p.dockerVersion || t("provision.notInstalled") },
              { key: "priv", label: t("provision.privilege"), value: j.privilege ? t(`provision.privilege_${j.privilege}`) : "—" },
              { key: "gh", label: t("provision.github"), value: t(`provision.reach_${p.github}`) },
            ]}
          />
        </>
      )}
      {blocked && (
        <div className="card warn" role="alert">
          <p>
            <strong>{t("provision.blockedTitle")}</strong>
          </p>
          <ul>
            {plan.blockers.map((b) => (
              <li key={b}>{t(`provision.blocker_${b}`, { defaultValue: b })}</li>
            ))}
          </ul>
        </div>
      )}
      <h3 className="server-subhead">{t("provision.planTitle")}</h3>
      <ol className="server-plan">
        {plan.steps.map((s) => (
          <li key={s.id} data-run={s.run || undefined}>
            <span className="server-plan-name">{t(`provision.plan_${s.id}`)}</span>{" "}
            {s.run ? (
              s.dangerous ? (
                <Badge tone="warning">{t("provision.dangerous")}</Badge>
              ) : (
                <Badge tone="info">{s.reason === "upgrade" ? t("provision.reason_upgrade") : s.reason === "upgrade_merge" ? t("provision.reason_upgrade_merge") : t("provision.willRun")}</Badge>
              )
            ) : (
              <Badge>{t(`provision.reason_${s.reason ?? "present"}`, { defaultValue: t("provision.reason_present") })}</Badge>
            )}
            {s.run && s.packages && s.packages.length > 0 && (
              <span className="server-packages">
                {" "}
                {s.packages.map((pkg) => (
                  <code key={pkg}>{pkg}</code>
                ))}
              </span>
            )}
          </li>
        ))}
      </ol>
      {dockerAccess && (
        <div className="card warn" role="note" aria-label={t("provision.dockerTitle")}>
          <p>
            <strong>{t("provision.dockerTitle")}</strong>
          </p>
          <p>{t(`provision.docker_${dockerAccess}`, { host: j.host })}</p>
          <p>{t("provision.dockerRoot", { host: j.host })}</p>
        </div>
      )}
      {dangerous && !blocked && (
        <Consent ref={allowRef} label={t("provision.allow")} checked={allow} onChange={setAllow} error={asked && !allow ? t("provision.allowRequired") : undefined} />
      )}
      {dockerAccess && !blocked && (
        <Consent ref={dockerRef} label={t("provision.allowDocker", { host: j.host })} checked={allowDocker} onChange={setAllowDocker}
          error={asked && !allowDocker ? t("provision.allowDockerRequired") : undefined} />
      )}
      <div className="form-actions">
        <Button variant="primary" disabled={blocked} loading={busy} loadingText={t("form.submitting")} onClick={() => void install()}>
          {t("provision.install")}
        </Button>
        <Button variant="ghost" disabled={busy} onClick={() => void cancel()}>
          {t("provision.cancel")}
        </Button>
      </div>
      {blocked && <p className="field-hint">{t("provision.blockedHint")}</p>}
      {stepUp && (
        <StepUpDialog
          scope={stepUp.scope}
          action={t("provision.stepUpAction", { host: j.host })}
          methods={stepUp.methods}
          onCancel={() => setStepUp(undefined)}
          onGranted={() => {
            setStepUp(undefined);
            void install();
          }}
        />
      )}
    </StepPanel>
  );
}

function JobLog({ job }: { job: ProvisioningJob }) {
  const { t } = useTranslation();
  if (job.log.length === 0) return null;
  return (
    <pre role="log" aria-label={t("provision.logLabel")} className="server-log">
      {job.log.join("\n")}
    </pre>
  );
}

function InstallStep({ job: j }: { job: ProvisioningJob }) {
  const { t } = useTranslation();
  const done = finalStatus(j.status);
  return (
    <StepPanel title={t("provision.installTitle")} busy={!done}>
      <p className="server-badges">
        <JobStatusBadge status={j.status} />
      </p>
      {!done && <Loading label={t("provision.installing", { host: j.host })} />}
      {j.status === "succeeded" && <Succeeded job={j} />}
      {j.status === "failed" && (
        <p role="alert" className="form-alert">
          {t(`provision.fail_${j.errorCode ?? "unknown"}`, { defaultValue: t("provision.fail_unknown") })}
        </p>
      )}
      {j.status === "cancelled" && <p>{t("provision.cancelled")}</p>}
      <JobLog job={j} />
      {(j.status === "failed" || j.status === "cancelled") && (
        <div className="form-actions">
          <Link to="/machines/add" className={buttonClass("primary")}>
            {t("provision.again")}
          </Link>
        </div>
      )}
    </StepPanel>
  );
}

function Succeeded({ job: j }: { job: ProvisioningJob }) {
  const { t } = useTranslation();
  const token = useEnrolledRunner(j.enrollmentTokenId);
  const runnerId = token.data?.runnerId;
  return (
    <>
      <p className="server-ok">
        <strong>{t("provision.succeeded")}</strong>
      </p>
      <p>{t("provision.succeededText", { host: j.host })}</p>
      {runnerId ? (
        <div className="form-actions">
          <Link to={`/machines/${encodeURIComponent(runnerId)}`} className={buttonClass("primary")}>
            {t("provision.approve")}
          </Link>
        </div>
      ) : !j.enrollmentTokenId ? null : token.waiting ? (
        <Loading label={t("provision.waitingRunner")} />
      ) : (
        <div className="form-actions">
          <p className="muted">{t("provision.notConnected")}</p>
          <Button onClick={() => void token.refetch()}>{t("provision.checkAgain")}</Button>
        </div>
      )}
    </>
  );
}
