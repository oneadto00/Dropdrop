#!/usr/bin/env node
import { cpSync, existsSync, mkdirSync, rmSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const distDir = resolve(repoRoot, "ui/dist");

if (!existsSync(distDir)) {
  console.error("ui/dist not found. Run `npm --prefix ui run build` first.");
  process.exit(1);
}

const targets = [
  resolve(repoRoot, "apps/desktop/assets/web"),
  resolve(repoRoot, "apps/android/app/src/main/assets/web"),
  resolve(repoRoot, "apps/apple/Sources/DropdropAppleShell/Resources/web"),
];

for (const target of targets) {
  rmSync(target, { recursive: true, force: true });
  mkdirSync(target, { recursive: true });
  cpSync(distDir, target, { recursive: true });
  console.log("Synced UI bundle ->", target.replace(repoRoot + "/", ""));
}
