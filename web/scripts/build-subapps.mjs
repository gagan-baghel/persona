// The main build clears dist first. These viewers only clear their own subdirectories.
import { spawn } from "node:child_process";
import { fileURLToPath } from "node:url";

const cwd = fileURLToPath(new URL("..", import.meta.url));
for (const config of ["vite.public.config.ts", "vite.review.config.ts"]) {
  const child = spawn(process.execPath, ["scripts/heap.mjs", "vite", "build", "--config", config], { cwd, stdio: "inherit" });
  child.on("error", (error) => {
    console.error(`${config}: ${error.message}`);
    process.exitCode ||= 127;
  });
  child.on("exit", (code, signal) => {
    if (code === 0) return;
    console.error(`${config}: build failed (${signal ?? code})`);
    process.exitCode ||= code ?? 1;
  });
}
