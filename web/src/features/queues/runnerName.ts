import type { TFunction } from "i18next";

/** A runner by its host name; a member is not told host names (the API sends ""), so they see a short id. */
export const runnerName = (t: TFunction, id: string, name: string | undefined) => name || t("queues.runner", { id: id.slice(0, 6) });
