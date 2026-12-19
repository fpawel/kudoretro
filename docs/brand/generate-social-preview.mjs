import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { execFileSync, spawn } from "node:child_process";
import { mkdtemp, mkdir, readFile, rm } from "node:fs/promises";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const directory = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(directory, "../..");
const require = createRequire(path.join(root, "e2e", "package.json"));
const { chromium, expect } = require("@playwright/test");
const outputPath = path.join(directory, "social-preview.png");
const boardImagePath = path.join(directory, "social-preview-board.png");
const smallPreviewPath = path.join(root, "e2e", "artifacts", "social-preview-600x300.png");
const temp = await mkdtemp(path.join(os.tmpdir(), "kudoretro-social-preview-"));
const go = process.env.GO_BINARY || "/usr/local/go/bin/go";
let application;
let browser;
let output = "";

const availablePort = () => new Promise((resolve, reject) => {
  const server = net.createServer();
  server.once("error", reject);
  server.listen(0, "127.0.0.1", () => {
    const port = server.address().port;
    server.close(error => error ? reject(error) : resolve(port));
  });
});

try {
  const port = await availablePort();
  const baseURL = `http://127.0.0.1:${port}`;
  const databasePath = path.join(temp, "kudoretro.db");
  const env = {
    ...process.env,
    BASE_URL: baseURL,
    BACKUP_DIR: path.join(temp, "backups"),
    COOKIE_SECRET: "social-preview-local-secret-with-more-than-32-bytes",
    DATABASE_PATH: databasePath,
    HTTP_ADDR: `127.0.0.1:${port}`,
    SMTP_HOST: "", SMTP_PORT: "", SMTP_USER: "", SMTP_PASSWORD: "", SMTP_FROM: "",
  };
  const binaryPath = path.join(temp, "kudoretro");
  execFileSync(go, ["build", "-o", binaryPath, "./cmd/kudoretro"], { cwd: root, env, stdio: "inherit" });
  const seed = execFileSync(binaryPath, ["team", "seed-demo", "--name", "Orbit", "--members", "10", "--language", "en"], { cwd: root, env, encoding: "utf8" });
  const [adminName, email, password] = seed.trim().split("\n")[0].split("\t");
  assert.ok(adminName && email && password, "English demo seed must return login credentials");

  application = spawn(binaryPath, [], { cwd: root, env, stdio: ["ignore", "pipe", "pipe"] });
  application.stdout.setEncoding("utf8").on("data", chunk => { output += chunk; });
  application.stderr.setEncoding("utf8").on("data", chunk => { output += chunk; });
  await expect.poll(async () => fetch(`${baseURL}/login`).then(response => response.status).catch(() => 0), {
    timeout: 20000,
    intervals: [50, 100, 250],
  }).toBe(200);

  browser = await chromium.launch({ headless: true });
  const context = await browser.newContext({
    locale: "en-US",
    viewport: { width: 1024, height: 640 },
    deviceScaleFactor: 2,
  });
  await context.addInitScript(() => localStorage.setItem("kudoretro-theme", "light"));
  const page = await context.newPage();
  page.on("dialog", dialog => dialog.accept());
  await page.goto(`${baseURL}/login`);
  await page.locator("#email").fill(email);
  await page.locator("#password").fill(password);
  await page.locator('form[action="/login"] button[type="submit"]').click();
  await expect(page).toHaveURL(/\/team(?:\?|$)/);
  await page.goto(`${baseURL}/retrospectives`);
  await page.getByRole("link", { name: "Sprint 5", exact: true }).click();
  await expect(page).toHaveURL(/\/retrospectives\/[0-9a-f-]+$/);
  await expect(page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "collect");
  await page.getByRole("button", { name: "Reveal cards" }).click();
  await expect(page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "grouping");
  const firstColumnID = await page.locator('#board-tab-list [role="tab"][data-column-id]').first().getAttribute("data-column-id");
  const ungroupedCards = page.locator(`#panel-${firstColumnID} .board-card[data-group-drop="card"]:not(.board-card--grouped)`);
  await expect.poll(() => ungroupedCards.count()).toBeGreaterThan(1);
  await ungroupedCards.nth(0).dragTo(ungroupedCards.nth(1));
  const groupTitle = page.locator(`#panel-${firstColumnID} .board-theme`).first().locator("[data-group-title]");
  await groupTitle.fill("Release reliability");
  await groupTitle.press("Enter");
  await page.locator("#voting-budget").selectOption("3");
  await page.getByRole("button", { name: "Start voting" }).click();
  await expect(page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "voting");
  const regularColumns = await page.locator('#board-tab-list [role="tab"][data-column-id]').evaluateAll(tabs => tabs.map(tab => tab.dataset.columnId).filter(Boolean).slice(0, 2));
  for (const columnID of regularColumns) {
    await page.locator(`#tab-${columnID}`).click();
    const vote = page.locator(`#panel-${columnID} .board-vote-controls button:not(:disabled)`).first();
    if (await vote.count()) await vote.click();
  }
  await page.getByRole("button", { name: "Finish voting" }).click();
  await expect(page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "discussion");
  await page.locator("#tab-action-items").click();
  await page.locator("#action-item-new-body").fill("Share release notes before launch");
  await page.locator("#action-item-new-responsible").selectOption({ index: 1 });
  await page.locator("#action-item-new-body").press("Control+Enter");
  await page.getByRole("button", { name: "Finish discussion" }).click();
  await expect(page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "results");
  await page.reload();
  await page.getByRole("tab", { name: /Results/ }).click();
  const results = page.locator("#panel-results");
  await expect(results.getByRole("heading", { name: "Highlights" })).toBeVisible();
  await expect(results.getByText("There are no cards or themes with votes.")).toHaveCount(0);
  await expect(results.getByText("Sprint kudos")).toBeVisible();
  await expect(results.getByText("Share release notes before launch")).toBeVisible();
  const breadcrumbGaps = await page.evaluate(() => {
    const textRect = selector => {
      const node = document.querySelector(selector)?.firstChild;
      if (!node) return null;
      const range = document.createRange();
      range.selectNodeContents(node);
      const rect = range.getBoundingClientRect();
      return { left: rect.left, right: rect.right };
    };
    const team = textRect(".site-team-name-item .team-name");
    const slash = document.querySelector(".site-retro-title-separator")?.getBoundingClientRect();
    const retro = textRect(".site-retro-title");
    return team && slash && retro ? {
      teamToSlash: Math.round((slash.left - team.right) * 10) / 10,
      slashToRetro: Math.round((retro.left - slash.right) * 10) / 10,
    } : null;
  });
  console.log(`Visible breadcrumb gaps on the app board: ${JSON.stringify(breadcrumbGaps)}`);
  await page.addStyleTag({ content: `
    .page-content { padding-block: 0.5rem 0; }
    .board-heading { margin-bottom: 0.35rem; }
    .phase-steps { gap: 0.2rem; font-size: 0.78rem; }
    .phase-steps li { padding: 0.08rem 0.3rem; }
    .board-tab { gap: 0.35rem; padding: 0.35rem 0.45rem; }
    #panel-results.retro-results { gap: 0.55rem; }
    #panel-results .retro-results-section h2 { margin-bottom: 0.3rem; font-size: 1rem; }
    #panel-results .retro-results-highlights > li { padding: 0.3rem 0.45rem; }
    #panel-results .retro-results-highlights > li:nth-child(n + 2), #panel-results .retro-results-kudos > li:nth-child(n + 2), #panel-results .retro-action-item-list > li:nth-child(n + 2) { display: none; }
    #panel-results .retro-results-theme-cards { display: none; }
    #panel-results .retro-results-kudos > li, #panel-results .retro-action-item-list > li { padding: 0.4rem 0.5rem; }
    #panel-results .retro-action-item-status { display: none; }
  ` });
  const boardClip = await page.evaluate(() => {
    const header = document.querySelector(".site-header .site-nav-bar.container").getBoundingClientRect();
    const resultsPanel = document.querySelector("#panel-results").getBoundingClientRect();
    return { x: 0, y: Math.floor(header.top), width: window.innerWidth, height: Math.ceil(resultsPanel.bottom - header.top) };
  });
  console.log(`Board container crop: ${JSON.stringify(boardClip)}`);
  await page.screenshot({ path: boardImagePath, clip: boardClip, animations: "disabled" });
  await context.close();

  const logo = await readFile(path.join(directory, "A.svg"), "utf8");
  const previewPage = await browser.newPage({ viewport: { width: 1280, height: 640 }, deviceScaleFactor: 1 });
  await previewPage.goto(pathToFileURL(path.join(directory, "social-preview.html")).href);
  await previewPage.locator("#brand-mark").evaluate((element, svg) => {
    element.innerHTML = svg.replaceAll("currentColor", "#0172ad");
  }, logo);
  await previewPage.screenshot({ path: outputPath });
  await previewPage.close();

  await mkdir(path.dirname(smallPreviewPath), { recursive: true });
  const png = (await readFile(outputPath)).toString("base64");
  const smallPage = await browser.newPage({ viewport: { width: 600, height: 300 }, deviceScaleFactor: 1 });
  await smallPage.setContent(`<html><head><style>html,body{width:600px;height:300px;margin:0;overflow:hidden}img{display:block;width:600px;height:300px}</style></head><body><img src="data:image/png;base64,${png}" alt="KudoRetro social preview"></body></html>`);
  await smallPage.screenshot({ path: smallPreviewPath });
  await smallPage.close();
  console.log(`Generated ${path.relative(root, outputPath)} and ${path.relative(root, smallPreviewPath)} using ${adminName}'s English demo board.`);
} catch (error) {
  console.error(error);
  if (output) console.error(output);
  process.exitCode = 1;
} finally {
  await browser?.close();
  if (application && application.exitCode === null) {
    application.kill("SIGTERM");
    await new Promise(resolve => application.once("exit", resolve));
  }
  await rm(temp, { recursive: true, force: true });
}
