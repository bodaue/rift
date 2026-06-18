import { readFileSync, mkdirSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { createRequire } from "node:module";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const require = createRequire(resolve(root, "cmd/gui/frontend/package.json"));
const sharp = require("sharp");

const src = resolve(root, "cmd/gui/build/appicon.svg");
const svg = readFileSync(src);

async function render(out, size) {
  await sharp(svg, { density: Math.max(96, Math.ceil(size * 0.4)) })
    .resize(size, size, { fit: "contain", background: { r: 0, g: 0, b: 0, alpha: 0 } })
    .png()
    .toFile(resolve(root, out));
  console.log(`✓ ${out} (${size}×${size})`);
}

await render("cmd/gui/build/appicon.png", 1024);

const iconsDir = resolve(root, "cmd/gui/build/icons");
mkdirSync(iconsDir, { recursive: true });
for (const size of [16, 24, 32, 48, 64, 128, 256, 512]) {
  await render(`cmd/gui/build/icons/${size}.png`, size);
}
