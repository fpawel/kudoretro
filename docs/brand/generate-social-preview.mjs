import { createRequire } from "node:module";
import { readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const directory = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(directory, "../..");
const require = createRequire(path.join(root, "e2e", "package.json"));
const { chromium } = require("@playwright/test");

const logo = await readFile(path.join(directory, "A.svg"), "utf8");
const browser = await chromium.launch({ headless: true });
try {
  const page = await browser.newPage({ viewport: { width: 1280, height: 640 }, deviceScaleFactor: 1 });
  await page.goto(pathToFileURL(path.join(directory, "social-preview.html")).href);
  await page.locator("#brand-mark").evaluate((element, svg) => {
    element.innerHTML = svg.replaceAll("currentColor", "#0172ad");
  }, logo);
  await page.screenshot({ path: path.join(directory, "social-preview.png") });
} finally {
  await browser.close();
}
