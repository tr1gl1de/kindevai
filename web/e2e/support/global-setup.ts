import { request, type FullConfig } from "@playwright/test";
import { DEMO_LOGIN, DEMO_PASSWORD, findIds } from "./demo";

// Signs in once as the demo Owner and resolves the IDs of the screens' records by name (the seed is deterministic,
// but names survive a seed change that renumbers IDs). Both reach the workers through the environment.
export default async function globalSetup(config: FullConfig) {
  const baseURL = config.projects[0]?.use.baseURL;
  const api = await request.newContext({ baseURL });
  try {
    const login = await api.post("/api/auth/login", { data: { login: DEMO_LOGIN, password: DEMO_PASSWORD } });
    if (!login.ok()) throw new Error(`demo sign-in failed: ${login.status()} ${await login.text()}`);
    const get = async (p: string): Promise<unknown> => {
      const r = await api.get(p);
      if (!r.ok()) throw new Error(`GET ${p}: ${r.status()}`);
      return r.json();
    };
    process.env.VISUAL_SETUP = JSON.stringify(await get("/api/setup/status"));
    const ids = findIds({
      projects: await get("/api/projects"),
      tasks: await get("/api/tasks"),
      runners: await get("/api/runners"),
      approvals: await get("/api/approvals?state=pending"),
    });
    process.env.VISUAL_IDS = JSON.stringify(ids);
    process.env.VISUAL_STATE = JSON.stringify(await api.storageState());
  } finally {
    await api.dispose();
  }
}
