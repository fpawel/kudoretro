import { readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const htmlPath = path.join(root, "e2e", "background-options.html");
const artifacts = path.join(root, "e2e", "artifacts");
const source = await readFile(htmlPath, "utf8");
const declarations = {
  "01-soft-low-poly": "--poly",
  "02-soft-gradient-wash": "--wash",
  "03-contour-lines": "--contours",
  "04-quiet-bands": "--bands",
};

for (const [label, key] of Object.entries(declarations)) {
  const expression = new RegExp(`${key}: ([^;]+);`);
  const value = source.match(expression)?.[1];
  if (!value) throw new Error(`Missing background option ${key}`);
  console.log(`${label}: ${Buffer.byteLength(value, "utf8")} bytes`);
}

const browser = await chromium.launch({ headless: true });
try {
  const page = await browser.newPage({ viewport: { width: 1440, height: 1000 }, deviceScaleFactor: 1 });
  for (const theme of ["light", "dark"]) {
    await page.goto(`${new URL(`file://${htmlPath}`).href}?theme=${theme}`);
    await page.screenshot({ path: path.join(artifacts, `background-options-${theme}-1440.png`), fullPage: true });
  }
} finally {
  await browser.close();
}
