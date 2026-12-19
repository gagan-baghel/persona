import { copyFile, mkdir, rename, cp, readFile, access } from "node:fs/promises";
import { join } from "node:path";

// The setup page comes from its own scheme (src/setup-page.ts), which serves only these files from here.
const setup = join("dist", "setup");
await mkdir(setup, { recursive: true });
await copyFile(join("src", "setup.html"), join(setup, "setup.html"));
await copyFile(join("src", "setup.css"), join(setup, "setup.css"));
await copyFile(join("src", "setup.js"), join(setup, "setup.cjs"));
await copyFile(join("src", "assets", "app-icon.png"), join(setup, "app-icon.png"));
await copyFile(join("src", "assets", "app-icon-dark.png"), join(setup, "app-icon-dark.png"));
// The island's page comes from its own scheme (src/island-page.ts), which serves only these three files from here.
const island = join("dist", "island");
await mkdir(island, { recursive: true });
await copyFile(join("src", "island.html"), join(island, "island.html"));
await copyFile(join("src", "island.css"), join(island, "island.css"));
await copyFile(join("src", "island.js"), join(island, "island.cjs"));
await cp(join("src", "locales"), join("dist", "locales"), { recursive: true });
await cp(join("src", "assets"), join("dist", "assets"), { recursive: true });
for (const name of ["preload", "setup-preload", "island-preload", "html-sandbox-preload", "contract", "link-contract", "notification-permission"]) {
  await rename(join("dist-preload", "desktop", "src", `${name}.cjs`), join("dist", `${name}.cjs`));
}

// The native helpers are optional on build hosts without Apple's toolchain.
if (process.platform === "darwin") {
  const { spawnSync } = await import("node:child_process");
  if (spawnSync("xcrun", ["--find", "swiftc"], { stdio: "ignore" }).status === 0) {
    await mkdir(join("dist", "native"), { recursive: true });
    // Universal desktop packages need helpers that run on both Intel and Apple silicon Macs.
    const { createHash } = await import("node:crypto");
    const { unlink } = await import("node:fs/promises");
    const compiler = spawnSync("xcrun", ["swiftc", "--version"], { encoding: "utf8" }).stdout;
    const sdk = spawnSync("xcrun", ["--show-sdk-version"], { encoding: "utf8" }).stdout;
    const helpers = [
      {
        name: "macos-dictation",
        source: "native/macos-dictation.swift",
        plist: "native/macos-dictation-info.plist",
        cacheDir: "persona-dictation",
        frameworks: ["Foundation", "AVFoundation", "Speech"],
      },
      {
        name: "macos-meeting-transcribe",
        source: "native/macos-meeting-transcribe.swift",
        plist: "native/macos-meeting-transcribe-info.plist",
        cacheDir: "persona-meeting-transcribe",
        frameworks: ["Foundation", "AVFoundation", "CoreMedia", "Speech"],
      },
    ];
    for (const helper of helpers) {
      const source = await readFile(helper.source);
      const plist = await readFile(helper.plist);
      const key = createHash("sha256").update(source).update(plist).update(compiler).update(sdk).digest("hex");
      const cache = join("node_modules", ".cache", helper.cacheDir, key);
      let cached = true;
      try { await access(cache); } catch { cached = false; }
      const output = join("dist", "native", helper.name);
      if (!cached) {
        const slices = ["arm64", "x86_64"];
        const frameworkArgs = helper.frameworks.flatMap(fw => ["-framework", fw]);
        for (const arch of slices) {
          const result = spawnSync(
            "xcrun",
            [
              "swiftc", "-O", "-target", `${arch}-apple-macos15.0`,
              helper.source, "-o", `${output}-${arch}`,
              ...frameworkArgs,
              "-Xlinker", "-sectcreate", "-Xlinker", "__TEXT", "-Xlinker", "__info_plist", "-Xlinker", helper.plist,
            ],
            { stdio: "inherit" },
          );
          if (result.status !== 0) throw new Error(`Could not compile the ${arch} ${helper.name} helper`);
        }
        const combined = spawnSync("xcrun", ["lipo", "-create", ...slices.map(arch => `${output}-${arch}`), "-output", output], { stdio: "inherit" });
        if (combined.status !== 0) throw new Error(`Could not combine the ${helper.name} helper architectures`);
        await Promise.all(slices.map(arch => unlink(`${output}-${arch}`)));
        await mkdir(join("node_modules", ".cache", helper.cacheDir), { recursive: true });
        await copyFile(output, cache);
      } else {
        await copyFile(cache, output);
      }
    }
  }
}
