#!/usr/bin/env node
import { execFileSync } from "node:child_process";
import { copyFileSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const squircle1024 = resolve(root, "assets/icon/dropdrop-icon-1024.png");
const fullBleed1024 = resolve(root, "assets/icon/dropdrop-icon-ios-1024.png");

function resizePng(src, dst, size) {
  mkdirSync(dirname(dst), { recursive: true });
  execFileSync("sips", ["-z", String(size), String(size), src, "--out", dst], {
    stdio: "ignore",
  });
}

// Build a standard multi-size PNG-compressed Windows .ico file (supported Vista..Win11).
function buildIco(pngEntries, outPath) {
  const count = pngEntries.length;
  const header = Buffer.alloc(6 + count * 16);
  header.writeUInt16LE(0, 0); // reserved
  header.writeUInt16LE(1, 2); // type: ICO
  header.writeUInt16LE(count, 4);

  let offset = header.length;
  const chunks = [header];
  for (let i = 0; i < count; i++) {
    const { size, data } = pngEntries[i];
    const base = 6 + i * 16;
    header[base] = size >= 256 ? 0 : size;
    header[base + 1] = size >= 256 ? 0 : size;
    header[base + 2] = 0;
    header[base + 3] = 0;
    header.writeUInt16LE(1, base + 4); // planes
    header.writeUInt16LE(32, base + 6); // bpp
    header.writeUInt32LE(data.length, base + 8);
    header.writeUInt32LE(offset, base + 12);
    offset += data.length;
    chunks.push(data);
  }
  mkdirSync(dirname(outPath), { recursive: true });
  writeFileSync(outPath, Buffer.concat(chunks));
}

// 1. Linux 512px PNG & Windows multi-size .ico
resizePng(squircle1024, resolve(root, "assets/icon/dropdrop-icon-512.png"), 512);
const icoSizes = [16, 32, 48, 64, 128, 256];
const icoEntries = icoSizes.map((size) => {
  const tmp = `/tmp/dropdrop-ico-${size}.png`;
  resizePng(squircle1024, tmp, size);
  return { size, data: readFileSync(tmp) };
});
buildIco(icoEntries, resolve(root, "assets/icon/dropdrop-icon.ico"));

// 2. Android mipmap launcher icons
const androidDensities = [
  ["mipmap-mdpi", 48],
  ["mipmap-hdpi", 72],
  ["mipmap-xhdpi", 96],
  ["mipmap-xxhdpi", 144],
  ["mipmap-xxxhdpi", 192],
];
for (const [folder, size] of androidDensities) {
  const dir = resolve(root, "apps/android/app/src/main/res", folder);
  resizePng(squircle1024, resolve(dir, "ic_launcher.png"), size);
  copyFileSync(resolve(dir, "ic_launcher.png"), resolve(dir, "ic_launcher_round.png"));
}

// 3. Apple Assets.xcassets (iOS full-bleed 1024 + macOS squircle sizes)
const xcassetsDir = resolve(root, "apps/apple/App/Assets.xcassets");
const appIconSet = resolve(xcassetsDir, "AppIcon.appiconset");
mkdirSync(appIconSet, { recursive: true });

writeFileSync(
  resolve(xcassetsDir, "Contents.json"),
  JSON.stringify({ info: { author: "xcode", version: 1 } }, null, 2) + "\n",
);

copyFileSync(fullBleed1024, resolve(appIconSet, "icon-ios-1024.png"));

const macSpecs = [
  [16, "1x", 16],
  [16, "2x", 32],
  [32, "1x", 32],
  [32, "2x", 64],
  [128, "1x", 128],
  [128, "2x", 256],
  [256, "1x", 256],
  [256, "2x", 512],
  [512, "1x", 512],
  [512, "2x", 1024],
];

const images = [
  {
    filename: "icon-ios-1024.png",
    idiom: "universal",
    platform: "ios",
    size: "1024x1024",
  },
];

for (const [pt, scale, px] of macSpecs) {
  const filename = `icon-mac-${pt}x${pt}@${scale}.png`;
  resizePng(squircle1024, resolve(appIconSet, filename), px);
  images.push({
    filename,
    idiom: "mac",
    scale,
    size: `${pt}x${pt}`,
  });
}

writeFileSync(
  resolve(appIconSet, "Contents.json"),
  JSON.stringify(
    {
      images,
      info: { author: "xcode", version: 1 },
    },
    null,
    2,
  ) + "\n",
);

console.log("Generated all Dropdrop platform icons cleanly.");
