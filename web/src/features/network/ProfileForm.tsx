import { useState } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { DnsPolicy, Enforcement, NetworkProfile } from "../../api/types";
import { SelectField, TextAreaField, TextField } from "../../ui/Field";
import { FormDialog } from "../../ui/FormDialog";
import { errorMessage } from "../../ui/errors";
import { useFieldErrors } from "../../ui/form";
import { useNotify } from "../../ui/notify";
import { formatAllow, parseAllow } from "./allow";
import { useSaveNetworkProfile } from "./api";
import { codeMessage } from "./codes";

const formFields = ["name", "proxy", "password", "expectedIpv4", "expectedIpv6", "diagnosticUrl", "allow"] as const;
type FormField = (typeof formFields)[number];
/** Fields under "More settings", in their own group on the server's errors too: it opens for them. */
const FOLDED: readonly FormField[] = ["expectedIpv6", "diagnosticUrl", "allow"];

/**
 * A network profile (KIN-30, KIN-279): what most need first, the rest folded. The form says what the runner really does
 * with each value: outside "strict" the agents use neither the profile's proxy nor its DNS, blocking and destinations.
 */
export function ProfileForm({ profile, onDone }: { profile: NetworkProfile | null; onDone: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const save = useSaveNetworkProfile();
  const { errors, show, clear, register, count } = useFieldErrors(formFields);
  const [initial] = useState(() => ({
    name: profile?.name ?? "",
    proxy: profile?.proxy?.url ?? "",
    password: "",
    clearPassword: false,
    enforcement: profile?.enforcement ?? ("off" as Enforcement),
    dns: profile?.dns ?? ("system" as DnsPolicy),
    failClosed: profile?.failClosed ?? false,
    expectedIpv4: profile?.expectedIpv4 ?? "",
    expectedIpv6: profile?.expectedIpv6 ?? "",
    diagnosticUrl: profile?.diagnosticUrl ?? "",
    allow: formatAllow(profile?.allow ?? []),
  }));
  const [v, setV] = useState(initial);
  const [more, setMore] = useState(() => FOLDED.some((k) => initial[k] !== ""));
  const [formError, setFormError] = useState<string>();
  const strict = v.enforcement === "strict";
  const set = (patch: Partial<typeof v>) => setV((old) => ({ ...old, ...patch }));

  const fail = (next: Partial<Record<FormField, string>>) => {
    if (FOLDED.some((k) => next[k])) setMore(true); // a closed group cannot take the focus
    show(next);
  };

  async function submit() {
    setFormError(undefined);
    const missing: Partial<Record<FormField, string>> = {};
    if (!v.name.trim()) missing.name = t("form.required");
    if (strict && !v.proxy.trim()) missing.proxy = codeMessage(t, "strict_requires_proxy");
    const rules = parseAllow(v.allow);
    if (!rules) missing.allow = t("network.allowSyntax");
    if (Object.keys(missing).length || !rules) {
      fail(missing);
      return;
    }
    try {
      await save.mutateAsync({
        id: profile?.id,
        body: {
          name: v.name.trim(),
          proxyUrl: v.proxy.trim(),
          ...(v.password ? { password: v.password } : {}),
          clearPassword: v.clearPassword,
          enforcement: v.enforcement,
          dns: v.dns,
          failClosed: v.failClosed,
          expectedIpv4: v.expectedIpv4.trim(),
          expectedIpv6: v.expectedIpv6.trim(),
          allow: rules,
          diagnosticUrl: v.diagnosticUrl.trim(),
        },
      });
      save.reset(); // drop the request (with the password) from the mutation cache
      notify(t("network.saved", { name: v.name.trim() }));
      onDone();
    } catch (err) {
      save.reset();
      const f = isApiError(err, "validation") ? formFields.find((k) => k === err.field) : undefined;
      if (f && isApiError(err)) fail({ [f]: codeMessage(t, err.detail) });
      else if (isApiError(err, "name_taken")) fail({ name: codeMessage(t, "name_taken") });
      else setFormError(errorMessage(t, err));
    }
  }

  const text = (k: FormField) => ({
    ref: register(k),
    error: errors[k],
    autoComplete: "off",
    autoCapitalize: "none",
    spellCheck: false,
    value: v[k],
    onChange: (e: { target: { value: string } }) => {
      set({ [k]: e.target.value });
      clear(k);
    },
  });

  return (
    <FormDialog
      title={profile ? t("network.editTitle", { name: profile.name }) : t("network.newProfile")}
      saveLabel={t("network.save")}
      dirty={JSON.stringify(v) !== JSON.stringify(initial)}
      saving={save.isPending}
      error={count ? t("form.summary", { count }) : formError}
      onSubmit={() => void submit()}
      onClose={onDone}
    >
      <TextField label={t("network.name")} hint={t("network.nameHint")} {...text("name")} autoCapitalize="sentences" />
      <SelectField
        label={t("network.enforcement")}
        hint={t(`network.enforcementHint_${v.enforcement}`)}
        value={v.enforcement}
        onChange={(e) => set({ enforcement: e.target.value as Enforcement })}
      >
        {(["off", "monitor", "strict"] as const).map((x) => (
          <option key={x} value={x}>
            {t(`network.enforcement_${x}`)}
          </option>
        ))}
      </SelectField>
      <TextField label={t("network.proxyUrl")} hint={t("network.proxyUrlHint")} measure="full" {...text("proxy")} type="url" inputMode="url" />
      <TextField
        label={t("network.password")}
        hint={profile?.passwordSet ? t("network.passwordKeepHint") : t("network.passwordHint")}
        keepHint
        {...text("password")}
        type="password"
        autoComplete="new-password"
      />
      {profile?.passwordSet && (
        <label className="check">
          <input type="checkbox" checked={v.clearPassword} onChange={(e) => set({ clearPassword: e.target.checked })} />
          <span>{t("network.clearPassword")}</span>
        </label>
      )}
      <TextField label={t("network.expectedIpv4")} hint={t("network.expectedIpHint")} keepHint {...text("expectedIpv4")} inputMode="decimal" />
      <details className="fold" open={more} onToggle={(e) => setMore(e.currentTarget.open)}>
        <summary>{t("network.more")}</summary>
        <div className="fold-fields">
          <TextField label={t("network.expectedIpv6")} hint={t("network.expectedIpv6Hint")} {...text("expectedIpv6")} />
          <TextField label={t("network.diagnosticUrl")} hint={t("network.diagnosticUrlHint")} measure="full" {...text("diagnosticUrl")} type="url" inputMode="url" />
          <fieldset className="fold-fields">
            <legend>{t("network.strictOnly")}</legend>
            <p className="field-hint">{t(strict ? "network.strictForces" : "network.strictOnlyHint")}</p>
            <TextAreaField label={t("network.allow")} hint={t("network.allowHint")} keepHint rows={4} {...text("allow")} />
            <SelectField label={t("network.dns")} value={strict ? "proxy" : v.dns} disabled={strict} onChange={(e) => set({ dns: e.target.value as DnsPolicy })}>
              <option value="system">{t("network.dns_system")}</option>
              <option value="proxy">{t("network.dns_proxy")}</option>
            </SelectField>
            <label className="check">
              <input type="checkbox" checked={strict || v.failClosed} disabled={strict} onChange={(e) => set({ failClosed: e.target.checked })} />
              <span>{t("network.failClosed")}</span>
            </label>
          </fieldset>
        </div>
      </details>
    </FormDialog>
  );
}
