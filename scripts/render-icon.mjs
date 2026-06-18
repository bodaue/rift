// Рендер SVG-иконки в PNG нужных размеров через sharp (libvips/librsvg).
// Запуск: node scripts/render-icon.mjs  (или: task icon)
//   • cmd/gui/build/appicon.png      — 1024×1024, вшивается в трей/окно через go:embed
//   • cmd/gui/build/icons/<size>.png — набор для темы hicolor (ставит install-desktop.sh)
import { readFileSync, mkdirSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { createRequire } from "node:module";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
// sharp установлен в node_modules фронта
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

// Главная иконка (трей/окно через go:embed)
await render("cmd/gui/build/appicon.png", 1024);

// Набор размеров для hicolor (имя файла = размер)
const iconsDir = resolve(root, "cmd/gui/build/icons");
mkdirSync(iconsDir, { recursive: true });
for (const size of [16, 24, 32, 48, 64, 128, 256, 512]) {
  await render(`cmd/gui/build/icons/${size}.png`, size);
}
