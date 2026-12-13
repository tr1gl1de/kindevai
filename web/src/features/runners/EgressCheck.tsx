import { useId, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { isApiError } from "../../api/client";
import type { Runner, RunnerCheck, RunnerCheckRequest } from "../../api/types";
import { Badge, type Tone } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { Name } from "../../ui/CliText";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { DescriptionList } from "../../ui/DescriptionList";
import { ErrorState, FormAlert, Loading } from "../../ui/feedback";
import { TextField } from "../../ui/Field";
import { errorMessage } from "../../ui/errors";
import { useNotify } from "../../ui/notify";
import { RelativeTime } from "../../ui/RelativeTime";
import { StepUpDialog } from "../identity/StepUpDialog";
import { stepUpRequired, type StepUpMethod } from "../identity/stepUp";
import { useRecheckRunner, useRunnerChecks, useSetRunnerCheck } from "../network/runnerChecks";

type State = "undecided" | "legacy" | "skip" | "passed" | "failed" | "unknown";
const stateOf = (c: RunnerCheck): State => (c.mode === "check" ? c.state : c.mode);
const tones: Record<State, Tone> = {
  undecided: "warning", legacy: "warning", skip: "neutral", passed: "success", failed: "danger", unknown: "neutral",
};

const codes = new Set(["egress_ip_mismatch", "egress_ip_unverified", "egress_ipv6_open", "egress_ip_not_set"]);
const inputCodes = new Set(["ip_format", "ip_family", "ip_not_public", "ip_range_too_wide", "ip_too_many", "required"]);

const join = (values: string[]) => [...new Set(values.filter(Boolean))].join(", ");
const spaced = (list: string) => list.split(",").join(", ");

/**
 * The public IPv4 a runner's AI CLIs may leave from (KIN-289, Owner): what the machine has now, the address to confirm,
 * or the explicit "skip the check". Until one of the two is chosen a new runner gets no AI work.
 */
export function EgressCheckSection({ runner, headingLevel }: { runner: Runner; headingLevel?: 2 | 3 }) {
  const { t } = useTranslation();
  const checks = useRunnerChecks(5_000);
  const check = checks.data?.find((c) => c.runnerId === runner.id);
  return (
    <Card title={t("egressCheck.title")} headingLevel={headingLevel} id="machine-ipv4" className="page-section">
      <p className="muted">{t("egressCheck.hint")}</p>
      {checks.isPending ? (
        <Loading />
      ) : check ? (
        <Check runner={runner} check={check} />
      ) : (
        checks.isError && <ErrorState message={errorMessage(t, checks.error)} onRetry={() => void checks.refetch()} />
      )}
    </Card>
  );
}

function Check({ runner, check: c }: { runner: Runner; check: RunnerCheck }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const set = useSetRunnerCheck(runner.id);
  const recheck = useRecheckRunner(runner.id);
  const skipHint = useId();
  const [confirmSkip, setConfirmSkip] = useState(false);
  const [stepUp, setStepUp] = useState<{ scope: string; methods: StepUpMethod[]; body: RunnerCheckRequest }>();
  const [error, setError] = useState<string>();
  const state = stateOf(c);
  const name = runner.hostname;
  const ipv4 = join(c.routes.map((r) => r.ipv4));
  const ipv6 = join(c.routes.map((r) => r.confirmIpv6));
  const complete = c.routes.length > 0 && c.routes.every((r) => r.ipv4 !== "" && !r.ipv6Open);
  const confirmable = c.supported && complete && !(c.mode === "check" && c.state === "passed");

  async function save(body: RunnerCheckRequest) {
    setError(undefined);
    try {
      await set.mutateAsync(body);
      notify(t(`egressCheck.saved_${body.mode}`, { name }));
    } catch (err) {
      const su = stepUpRequired(err);
      if (su) setStepUp({ ...su, body });
      else setError(saveError(err));
    } finally {
      setConfirmSkip(false);
    }
  }
  const saveError = (err: unknown) => {
    if (isApiError(err, "profile_shared")) return t("egressCheck.profileShared");
    if (isApiError(err, "address_locked")) return t("egressCheck.addressLocked");
    if (isApiError(err, "validation") && inputCodes.has(err.detail ?? "")) {
      return t(`egressCheck.v_${err.detail}` as "egressCheck.v_required");
    }
    return errorMessage(t, err);
  };

  async function again() {
    setError(undefined);
    try {
      await recheck.mutateAsync();
      notify(t("egressCheck.recheckSent"));
    } catch (err) {
      setError(errorMessage(t, err));
    }
  }

  return (
    <>
      <p className="egress-state">
        <Badge tone={tones[state]}>{t(`egressCheck.state_${state}`)}</Badge>{" "}
        <span>{state === "failed" && codes.has(c.code) ? t(`egressCheck.code_${c.code}` as "egressCheck.code_egress_ip_mismatch") : t(`egressCheck.text_${state}`)}</span>
      </p>
      {!c.supported && c.mode !== "skip" && <p className="warning">{t("egressCheck.outdated")}</p>}
      <DescriptionList
        items={[
          { label: t("egressCheck.allowed"), value: c.expectedIpv4 ? <code>{join([spaced(c.expectedIpv4), spaced(c.expectedIpv6)])}</code> : "—" },
          ...(c.routes.length === 0
            ? [{ label: t("egressCheck.current"), value: t("egressCheck.notMeasured") }]
            : c.routes.map((r) => ({
                key: r.clis.join(),
                label: c.routes.length > 1 ? t("egressCheck.currentOf", { clis: r.clis.join(", ") }) : t("egressCheck.current"),
                value: (
                  <>
                    {r.ipv4 ? <code>{r.ipv4}</code> : t("egressCheck.noAddress")}
                    {r.ipv6 && (
                      <>
                        , <code>{r.ipv6}</code>
                      </>
                    )}
                    {r.ipv6Open && `, ${t("egressCheck.ipv6Open")}`}
                  </>
                ),
              }))),
          ...(c.checkedAt ? [{ label: t("egressCheck.measured"), value: <RelativeTime iso={c.checkedAt} /> }] : []),
        ]}
      />
      <FormAlert message={error} />
      <div className="form-actions">
        {confirmable && (
          <Button
            variant="primary"
            loading={set.isPending}
            loadingText={t("form.submitting")}
            onClick={() => void save({ mode: "check", ipv4, ipv6 })}
          >
            {t("egressCheck.confirm", { ip: ipv4 })}
          </Button>
        )}
        {c.supported && (
          <Button loading={recheck.isPending} loadingText={t("form.submitting")} onClick={() => void again()}>
            {t("egressCheck.recheck")}
          </Button>
        )}
      </div>
      {confirmable && ipv6 && <p className="field-hint">{t("egressCheck.confirmIpv6", { ip: ipv6 })}</p>}
      {c.supported && (
        <Addresses key={`${c.expectedIpv4}|${c.expectedIpv6}`} check={c} busy={set.isPending} onSave={save} />
      )}
      <label className="check">
        <input
          type="checkbox"
          checked={c.mode === "skip"}
          disabled={set.isPending}
          aria-describedby={skipHint}
          onChange={(e) => (e.target.checked ? setConfirmSkip(true) : void save({ mode: c.supported && c.expectedIpv4 ? "check" : "undecided" }))}
        />
        <span>{t("egressCheck.skip")}</span>
      </label>
      <p id={skipHint} className="field-hint">
        {t("egressCheck.skipHint")}
      </p>
      <details className="learn-more egress-more">
        <summary>{t("egressCheck.moreTitle")}</summary>
        <p>{t("egressCheck.more")}</p>
        <p>{t("egressCheck.moreLimits")}</p>
        <p>{t("egressCheck.moreGitHub")}</p>
      </details>
      {confirmSkip && (
        <ConfirmDialog
          title={t("egressCheck.skipTitle", { name })}
          text={t("egressCheck.skipText")}
          confirmLabel={t("egressCheck.skipConfirm")}
          cancelLabel={t("users.cancel")}
          busy={set.isPending}
          onConfirm={() => void save({ mode: "skip" })}
          onCancel={() => setConfirmSkip(false)}
        />
      )}
      {stepUp && (
        <StepUpDialog
          scope={stepUp.scope}
          action={t(stepUp.body.mode === "skip" ? "egressCheck.stepUpSkip" : "egressCheck.stepUpUnskip", { name })}
          methods={stepUp.methods}
          onCancel={() => setStepUp(undefined)}
          onGranted={() => {
            setStepUp(undefined);
            void save(stepUp.body);
          }}
        />
      )}
    </>
  );
}

/** Addresses typed by hand: a dynamic address takes a short list or a range. */
function Addresses({ check, busy, onSave }: { check: RunnerCheck; busy: boolean; onSave: (b: RunnerCheckRequest) => Promise<void> }) {
  const { t } = useTranslation();
  const [ipv4, setIpv4] = useState(spaced(check.expectedIpv4));
  const [ipv6, setIpv6] = useState(spaced(check.expectedIpv6));
  const [empty, setEmpty] = useState(false);
  const submit = (ev: FormEvent) => {
    ev.preventDefault();
    if (ipv4.trim() === "") setEmpty(true);
    else void onSave({ mode: "check", ipv4: ipv4.trim(), ipv6: ipv6.trim() });
  };
  return (
    <details className="learn-more egress-more">
      <summary>{t("egressCheck.manual")}</summary>
      <form noValidate onSubmit={submit}>
        <TextField
          label={t("network.expectedIpv4")}
          hint={t("egressCheck.manualHint")}
          error={empty ? t("egressCheck.v_required") : undefined}
          value={ipv4}
          autoComplete="off"
          spellCheck={false}
          onChange={(e) => {
            setIpv4(e.target.value);
            setEmpty(false);
          }}
        />
        <TextField label={t("network.expectedIpv6")} value={ipv6} autoComplete="off" spellCheck={false} onChange={(e) => setIpv6(e.target.value)} />
        <div className="form-actions">
          <Button type="submit" loading={busy} loadingText={t("form.submitting")}>
            {t("egressCheck.manualSave")}
          </Button>
        </div>
      </form>
    </details>
  );
}

/** Runners that wait for the Owner's choice or fail the check, with a link to each; nothing when all is well. */
export function EgressCheckNotice({ runners }: { runners: Runner[] }) {
  const { t } = useTranslation();
  const checks = useRunnerChecks(30_000);
  const groups = (["failed", "undecided", "legacy"] as const).flatMap((state) => {
    const list = runners.filter((r) => r.status === "approved" && checks.data?.some((c) => c.runnerId === r.id && stateOf(c) === state));
    return list.length > 0 ? [{ state, list }] : [];
  });
  if (groups.length === 0) return null;
  return (
    <Card tone="warn" title={t("egressCheck.noticeTitle")} className="page-section">
      {groups.map(({ state, list }) => (
        <p key={state}>
          {t(`egressCheck.notice_${state}`)}{" "}
          {list.map((r, i) => (
            <span key={r.id}>
              {i > 0 && ", "}
              <Link to={`/machines/${encodeURIComponent(r.id)}${state === "legacy" ? "?tab=access" : ""}`}>
                <Name>{r.hostname}</Name>
              </Link>
            </span>
          ))}
        </p>
      ))}
    </Card>
  );
}
