import { execFileSync } from "node:child_process";
import { existsSync } from "node:fs";
import { fileURLToPath } from "node:url";

const web = fileURLToPath(new URL("../../", import.meta.url));

/** KIN-631: the specs of the components open the gallery, which `make build` does not make: without it 85 cases failed. */
export default function buildGallery() {
  if (existsSync(`${web}build/gallery/gallery.html`)) return;
  execFileSync(process.execPath, ["node_modules/vite/bin/vite.js", "build", "--config", "vite.gallery.config.ts"], { cwd: web, stdio: "inherit" });
}
