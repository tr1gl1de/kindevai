import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import { errorMessage, validationMessage } from "../../ui/errors";
import { useFieldErrors } from "../../ui/form";
import { useNotify } from "../../ui/notify";
import { useMe } from "../identity/api";
import { isBusy, useCreateRequest, useRequestLimits, type Created, type Target, type Values } from "./api";
import { holdClosing } from "../telegram/webapp";
import { dropDraft, loadDraft, saveFiles, saveNow, saveText, watchDraft } from "./drafts";
import { session } from "./forget";
import { newRequestKey } from "./requestKey";
import { looksSecret } from "./secret";
import { admit, canRetry, newItem, type FileItem } from "./files";

const FIELDS = ["title", "text"] as const;
const SAVE_AFTER_MS = 300;
/** The server takes two uploads of a person at once. */
const AT_ONCE = 2;
const BUSY_TRIES = 8;
const BUSY_WAIT_MS = 400;

const bytes = (s: string) => new TextEncoder().encode(s).length;

/**
 * A new task or card (KIN-369), without any of its looks: the values, the files, the draft on this device, creating and
 * uploading. The files wait here until the thing exists, so a refused request leaves nothing half made; if a file then fails,
 * what was created stays and only the file is sent again.
 */
export function useRequestForm(target: Target, onDone: (created: Created) => void) {
  const { t } = useTranslation();
  const notify = useNotify();
  const me = useMe(false).data?.id ?? "";
  const limits = useRequestLimits();
  const create = useCreateRequest(target);
  // "" while it is not known who writes: then nothing is kept.
  const key = me && `${me}/${target.kind === "card" ? `card/${target.projectId}` : "task"}`;
  const start = (): Values => ({
    projectId: target.kind === "card" ? target.projectId : target.projects.some((p) => p.id === target.projectId) ? target.projectId! : (target.projects[0]?.id ?? ""),
    title: "", text: "", repository: "", requestKey: newRequestKey(),
  });
  const [values, setValues] = useState<Values>(start);
  const [items, setItems] = useState<FileItem[]>([]);
  const [ready, setReady] = useState(false);
  const [restored, setRestored] = useState(false);
  const [phase, setPhase] = useState<"write" | "create" | "upload" | "left">("write");
  const [error, setError] = useState<string>();
  const { errors, show, clear, register } = useFieldErrors(FIELDS);

  // KIN-580: another tab writing the same form is followed until something is typed here; then it is the person's choice.
  const [elsewhere, setElsewhere] = useState<Partial<Values>>();
  const touched = useRef(false);
  const self = useRef<object>({});
  const heard = useRef<string>(undefined); // the words the other tab last had
  const unconfirmed = useRef(false); // typed, and the database has not said it has it

  const [since] = useState(session);
  const created = useRef<Created>(undefined);
  const now = useRef({ values, items }); // as of now: two drops before a render must see each other
  // Leaving the page does not stop what was begun: the task would be there without its files, and nobody would know.
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);
  const busy = phase === "create" || phase === "upload";
  useEffect(() => {
    if (!busy) return;
    const ask = (e: BeforeUnloadEvent) => e.preventDefault(); // closing the tab would stop it
    window.addEventListener("beforeunload", ask);
    return () => window.removeEventListener("beforeunload", ask);
  }, [busy]);

  // ---- the draft
  const timer = useRef<number>(undefined);
  const flush = useCallback(() => {
    if (timer.current === undefined) return;
    if (created.current) { // it exists: its key must not come back with a draft (KIN-397)
      window.clearTimeout(timer.current);
      timer.current = undefined;
      return;
    }
    window.clearTimeout(timer.current);
    timer.current = undefined;
    const { title, text, projectId, repository, requestKey } = now.current.values;
    if (!key) return;
    if (!title.trim() && !text.trim() && now.current.items.length === 0) return void dropDraft(key, self.current);
    void saveText(key, { title, text, projectId, repository, requestKey }, since, self.current).then((written) => {
      if (written && now.current.values.requestKey === requestKey) unconfirmed.current = false;
    });
  }, [key, since]);
  useEffect(() => {
    let current = true;
    void (key ? loadDraft(key) : Promise.resolve(undefined)).then((d) => {
      if (!current) return;
      if (d) {
        const projects = target.kind === "task" ? target.projects : [];
        // Opened from a project's list, the form is for that project, whatever the draft was for.
        const project = target.kind === "task" && !target.projectId && projects.some((p) => p.id === d.projectId) ? d.projectId! : now.current.values.projectId;
        // The draft's key: a try sent before the reload may have created the thing already (KIN-397).
        const next = { projectId: project, title: d.title, text: d.text, repository: project === d.projectId ? (d.repository ?? "") : "",
          requestKey: d.requestKey ?? now.current.values.requestKey };
        now.current = { values: next, items: d.files.map(newItem) };
        setValues(next);
        setItems(now.current.items);
        setRestored(true);
      }
      setReady(true);
    });
    return () => {
      current = false;
    };
    // oxlint-disable-next-line react-hooks/exhaustive-deps -- read once, when the form opens
  }, [key]);
  useEffect(() => {
    // A reload, a closed tab, a phone that switches apps: the words are written at once (KIN-580), the rest as usual.
    // What the database has not confirmed is written at once, and saved again: the plain copy goes once it is there.
    const leave = () => {
      const { title, text, projectId, repository, requestKey } = now.current.values;
      if (key && unconfirmed.current && !created.current && (title.trim() || text.trim())) {
        saveNow(key, { title, text, projectId, repository, requestKey }, since);
        timer.current ??= 0; // flush saves it
      }
      flush();
    };
    const onHide = () => document.visibilityState === "hidden" && leave();
    document.addEventListener("visibilitychange", onHide);
    window.addEventListener("pagehide", leave);
    return () => {
      document.removeEventListener("visibilitychange", onHide);
      window.removeEventListener("pagehide", leave);
      flush();
    };
  }, [flush, key, since]);

  const take = (from: Partial<Values> | undefined) => {
    const { projectId } = now.current.values;
    // The project chosen here stays; another one has other repositories.
    now.current.values = { ...now.current.values, title: from?.title ?? "", text: from?.text ?? "",
      repository: from?.projectId === projectId ? (from?.repository ?? "") : "", requestKey: from?.requestKey ?? newRequestKey() };
    setValues(now.current.values);
    setElsewhere(undefined);
  };
  useEffect(() => {
    if (!key) return;
    const words = (v: { title?: string; text?: string }) => JSON.stringify([v.title, v.text]);
    return watchDraft(key, self.current, (v) => {
      if (created.current) return;
      const mine = words(now.current.values);
      const theirs = heard.current;
      heard.current = v && words(v);
      if (!touched.current) {
        if (!v) commit([], false); // made or discarded there: its files too
        return take(v);
      }
      setElsewhere(v && words(v) !== mine ? v : undefined);
      // Sent or discarded there: other words typed here keep their copy on the device.
      const { title, text, projectId, repository, requestKey } = now.current.values;
      const files = now.current.items.filter((i) => i.state !== "refused").map((i) => i.file);
      if (v || mine === theirs || !(title.trim() || text.trim() || files.length > 0)) return;
      void saveText(key, { title, text, projectId, repository, requestKey }, since, self.current);
      if (files.length > 0) void saveFiles(key, files, since);
    });
    // oxlint-disable-next-line react-hooks/exhaustive-deps -- `take` reads refs only
  }, [key]);

  const commit = (next: FileItem[], save = true) => {
    const before = now.current.items;
    now.current.items = next;
    setItems(next);
    const files = (list: FileItem[]) => list.filter((i) => i.state !== "refused").map((i) => i.file);
    const [a, b] = [files(before), files(next)];
    if (key && save && !created.current && (a.length !== b.length || a.some((f, i) => f !== b[i]))) void saveFiles(key, b, since);
  };
  const update = (k: string, f: (i: FileItem) => FileItem) => commit(now.current.items.map((i) => (i.key === k ? f(i) : i)));

  const set = (patch: Partial<Values>) => {
    touched.current = true;
    unconfirmed.current = true;
    // Something else is asked for now: a new submission, which a try sent before cannot stand for (KIN-397).
    const changed = (["projectId", "title", "text", "repository"] as const).some((f) => patch[f] !== undefined && patch[f] !== now.current.values[f]);
    now.current.values = { ...now.current.values, ...patch, ...(changed && { requestKey: newRequestKey() }) };
    setValues(now.current.values);
    for (const f of FIELDS) if (patch[f] !== undefined) clear(f);
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(flush, SAVE_AFTER_MS);
  };
  const reset = () => {
    window.clearTimeout(timer.current);
    timer.current = undefined;
    if (key) void dropDraft(key, self.current);
    touched.current = false;
    unconfirmed.current = false;
    setElsewhere(undefined);
    now.current = { values: { ...start(), projectId: now.current.values.projectId }, items: [] };
    setValues(now.current.values);
    setItems([]);
    setRestored(false);
    setError(undefined);
  };

  const add = (files: File[]) => {
    if (limits.data?.files && files.length > 0) touched.current = true;
    if (limits.data?.files && files.length > 0 && !created.current) commit([...now.current.items, ...admit(files, now.current.items, limits.data)]);
  };
  const remove = (k: string) => commit(now.current.items.filter((i) => i.key !== k));

  // ---- sending
  const send = async (to: Created, item: FileItem): Promise<void> => {
    for (let n = 1; ; n++) {
      try {
        await to.attach(item.file, (progress) => update(item.key, (i) => ({ ...i, progress }))).done;
        return update(item.key, (i) => ({ ...i, state: "done", progress: 1 }));
      } catch (cause) {
        if (!isBusy(cause) || n >= BUSY_TRIES) return update(item.key, (i) => ({ ...i, state: "refused", error: { cause } }));
        await new Promise((r) => setTimeout(r, BUSY_WAIT_MS));
      }
    }
  };
  const uploadAll = async (to: Created) => {
    setPhase("upload");
    const queue = now.current.items.filter((i) => i.state === "waiting");
    queue.forEach((q) => update(q.key, (i) => ({ ...i, state: "uploading" })));
    await Promise.all(Array.from({ length: AT_ONCE }, async () => {
      for (let item = queue.shift(); item; item = queue.shift()) await send(to, item);
    }));
    if (now.current.items.length > 0) void to.refresh();
    const missing = now.current.items.some((i) => i.state === "refused");
    if (!alive.current) {
      if (missing) notify(t(target.kind === "card" ? "request.leftCard" : "request.leftTask"));
      return;
    }
    if (missing) return setPhase("left");
    onDone(to);
  };

  const sending = useRef(false);
  const submit = async () => {
    if (sending.current) return;
    setError(undefined);
    if (created.current) {
      commit(now.current.items.map((i) => (canRetry(i) ? { ...i, state: "waiting", error: undefined, progress: 0 } : i)));
      sending.current = true;
      await uploadAll(created.current);
      sending.current = false;
      return;
    }
    const v = { ...now.current.values, title: now.current.values.title.trim(), text: now.current.values.text.trim() };
    const max = limits.data?.maxDescription ?? Infinity;
    const wrong = {
      title: v.title ? undefined : t("request.titleRequired"),
      text: bytes(v.text) > max ? t("request.textTooLong", { limit: Math.floor(max / 1024) }) : undefined,
    };
    if (wrong.title || wrong.text) {
      show(wrong);
      setError(t("form.summary", { count: [wrong.title, wrong.text].filter(Boolean).length }));
      return;
    }
    // A file that was refused before anything was sent is named in its row: leaving it out is for the person to say.
    if (now.current.items.some((i) => i.state === "refused")) {
      setError(t("request.removeRefused"));
      return;
    }
    sending.current = true;
    setPhase("create");
    // The key goes into the draft before the first try: a reload while the answer is out sends the same one.
    window.clearTimeout(timer.current);
    timer.current = undefined;
    if (key) void saveText(key, { title: now.current.values.title, text: now.current.values.text, projectId: v.projectId, repository: v.repository, requestKey: v.requestKey }, since, self.current);
    try {
      created.current = await create(v);
    } catch (err) {
      setPhase("write");
      const field = isApiError(err) && (err.field === "title" ? "title" : err.field === "description" ? "text" : undefined);
      const message = field && isApiError(err) ? validationMessage(t, err.detail) : undefined;
      if (field && message) show({ [field]: message });
      else setError(isApiError(err, "rate_limited") ? t("board.rateLimited") : errorMessage(t, err));
      return;
    } finally {
      sending.current = false;
    }
    window.clearTimeout(timer.current);
    timer.current = undefined;
    if (key) void dropDraft(key, self.current);
    sending.current = true;
    await uploadAll(created.current);
    sending.current = false;
  };

  const dirty = !!values.title.trim() || !!values.text.trim() || items.length > 0;
  useEffect(() => (dirty ? holdClosing() : undefined), [dirty]); // KIN-580

  return {
    secret: looksSecret(`${values.title}\n${values.text}`),
    /** Another tab has other words for this form; `takeOther` puts them here. */
    other: elsewhere !== undefined,
    takeOther: () => take(elsewhere),
    target, values, set, items, add, remove, reset, limits, errors, error, register, ready, restored, phase, submit,
    /** There is something a closed form keeps. */
    dirty,
    created: created.current,
    retryable: items.some(canRetry),
  };
}

export type RequestForm = ReturnType<typeof useRequestForm>;
