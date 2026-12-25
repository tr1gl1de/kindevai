import type { TFunction } from "i18next";

/** A wait reason in words; a reason from a newer server than this page reads as a plain "Waiting", never as a key. */
export const waitLabel = (t: TFunction, reason: string) => t(`queues.wait_${reason}`, { defaultValue: t("queues.wait_other") });
