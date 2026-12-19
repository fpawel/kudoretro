import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { execFileSync, spawn } from "node:child_process";
import { mkdir, mkdtemp, rm, stat } from "node:fs/promises";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const require = createRequire(path.join(root, "e2e", "package.json"));
const { chromium, expect } = require("@playwright/test");
const screenshotDir = path.join(root, "docs", "screenshots");
const tempDir = await mkdtemp(path.join(os.tmpdir(), "kudoretro-readme-media-"));
const videoDir = path.join(tempDir, "video");
const go = process.env.GO_BINARY || "/usr/local/go/bin/go";
const ffmpeg = process.env.FFMPEG || "ffmpeg";
const ffprobe = process.env.FFPROBE || "ffprobe";
let server;
let browser;
let serverOutput = "";

const availablePort = () => new Promise((resolve, reject) => {
  const listener = net.createServer();
  listener.once("error", reject);
  listener.listen(0, "127.0.0.1", () => {
    const port = listener.address().port;
    listener.close(error => error ? reject(error) : resolve(port));
  });
});

const pause = milliseconds => new Promise(resolve => setTimeout(resolve, milliseconds));

try {
  await mkdir(screenshotDir, { recursive: true });
  await rm(path.join(screenshotDir, "discussion.png"), { force: true });
  const port = await availablePort();
  const baseURL = `http://127.0.0.1:${port}`;
  const databasePath = path.join(tempDir, "kudoretro.db");
  const binaryPath = path.join(tempDir, "kudoretro");
  const env = {
    ...process.env,
    BASE_URL: baseURL,
    BACKUP_DIR: path.join(tempDir, "backups"),
    COOKIE_SECRET: "readme-screenshots-local-secret-with-more-than-32-bytes",
    DATABASE_PATH: databasePath,
    HTTP_ADDR: `127.0.0.1:${port}`,
    SMTP_HOST: "",
    SMTP_PORT: "",
    SMTP_USER: "",
    SMTP_PASSWORD: "",
    SMTP_FROM: "",
  };

  execFileSync(go, ["build", "-o", binaryPath, "./cmd/kudoretro"], { cwd: root, env, stdio: "inherit" });
  const demoOutput = execFileSync(binaryPath, ["team", "seed-demo", "--name", "KudoRetro Demo", "--members", "10", "--language", "en"], {
    cwd: root,
    env,
    encoding: "utf8",
  });
  const [adminName, email, password] = demoOutput.trim().split("\n")[0].split("\t");
  assert.ok(adminName && email && password, "English demo seed should return an account for browser setup");

  server = spawn(binaryPath, [], { cwd: root, env, stdio: ["ignore", "pipe", "pipe"] });
  server.stdout.setEncoding("utf8").on("data", chunk => { serverOutput += chunk; });
  server.stderr.setEncoding("utf8").on("data", chunk => { serverOutput += chunk; });
  await expect.poll(async () => fetch(`${baseURL}/login`).then(response => response.status).catch(() => 0), {
    timeout: 20000,
    intervals: [50, 100, 250],
  }).toBe(200);

  browser = await chromium.launch({ headless: true });
  const context = await browser.newContext({
    locale: "en-US",
    colorScheme: "light",
    viewport: { width: 1200, height: 780 },
    deviceScaleFactor: 1,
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
  await page.getByRole("link", { name: "Sprint 3", exact: true }).click();
  await expect(page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "collect");
  const collectionURL = page.url();
  const collectionColumnID = await page.locator('#board-tab-list [role="tab"][data-column-id]').first().getAttribute("data-column-id");
  assert.ok(collectionColumnID, "demo board should have a regular collection column");
  await page.locator(`#tab-${collectionColumnID}`).click();
  const collectionExamples = [
    "Release checklist was easy to follow",
    "The rollback steps were clear",
    "Support found the right runbook quickly",
  ];
  for (const [index, body] of collectionExamples.entries()) {
    const form = page.locator(`#board-column-inputs-${collectionColumnID} form.column-entry`);
    await form.locator('textarea[name="body"]').fill(body);
    await form.locator('button[type="submit"]').click();
    await expect(page.locator(`#panel-${collectionColumnID} .owned-item`).filter({ hasText: body })).toBeVisible();
    await expect(page.locator(`#panel-${collectionColumnID} .owned-item`)).toHaveCount(index + 1);
    if (index < collectionExamples.length - 1) await pause(2200);
  }
  await page.screenshot({ path: path.join(screenshotDir, "collection.png"), fullPage: true, animations: "disabled" });

  await page.goto(`${baseURL}/retrospectives`);
  await page.getByRole("link", { name: "Sprint 5", exact: true }).click();
  await expect(page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "discussion");
  await page.getByRole("tab", { name: /Kudos/ }).click();
  await expect(page.locator("#panel-kudos .kudos-recipient")).toHaveCount(4);
  await expect(page.locator("#panel-kudos .kudos-reaction-pill").first()).toBeVisible();
  await page.screenshot({ path: path.join(screenshotDir, "kudos.png"), fullPage: true, animations: "disabled" });
  await page.getByRole("button", { name: "Finish discussion" }).click();
  await expect(page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "results");
  await page.getByRole("tab", { name: /Results/ }).click();
  await expect(page.locator("#panel-results .retro-results-highlights li").first()).toBeVisible();
  await expect(page.locator("#panel-results")).toContainText("Sprint kudos");
  await page.screenshot({ path: path.join(screenshotDir, "results.png"), fullPage: true, animations: "disabled" });

  const storageState = path.join(tempDir, "storage-state.json");
  await context.storageState({ path: storageState });
  await context.close();

  const videoContext = await browser.newContext({
    locale: "en-US",
    colorScheme: "light",
    viewport: { width: 1200, height: 900 },
    recordVideo: { dir: videoDir, size: { width: 1200, height: 900 } },
    storageState,
  });
  await videoContext.addInitScript(() => localStorage.setItem("kudoretro-theme", "light"));
  const videoPage = await videoContext.newPage();
  videoPage.on("dialog", dialog => dialog.accept());
  await videoPage.goto(collectionURL);
  await expect(videoPage.locator("#retro-phase-live")).toHaveAttribute("data-phase", "collect");
  await videoPage.mouse.move(1190, 710);
  await pause(1900);

  await videoPage.getByRole("button", { name: "Reveal cards" }).click();
  await expect(videoPage.locator("#retro-phase-live")).toHaveAttribute("data-phase", "grouping");
  await videoPage.mouse.move(1190, 710);
  await pause(800);
  const firstColumnID = await videoPage.locator('#board-tab-list [role="tab"][data-column-id]').first().getAttribute("data-column-id");
  assert.ok(firstColumnID, "demo board should have a regular card column");
  await videoPage.locator(`#tab-${firstColumnID}`).click();
  const freeCards = videoPage.locator(`#panel-${firstColumnID} .board-card[data-group-drop="card"]:not(.board-card--grouped)`);
  await expect.poll(() => freeCards.count()).toBeGreaterThan(1);
  await freeCards.nth(0).dragTo(freeCards.nth(1));
  const groupedTheme = videoPage.locator(`#panel-${firstColumnID} .board-theme`).first();
  await expect(groupedTheme).toBeVisible();
  const groupTitle = groupedTheme.locator("[data-group-title]");
  await groupTitle.fill("Release reliability");
  await groupTitle.press("Enter");
  await expect(groupTitle).toHaveAttribute("data-saved-title", "Release reliability");
  await pause(1800);

  await videoPage.locator("#voting-budget").selectOption("3");
  await videoPage.getByRole("button", { name: "Start voting" }).click();
  await expect(videoPage.locator("#retro-phase-live")).toHaveAttribute("data-phase", "voting");
  const regularColumns = await videoPage.locator('#board-tab-list [role="tab"][data-column-id]').evaluateAll(tabs => tabs.map(tab => tab.getAttribute("data-column-id")).filter(Boolean).slice(0, 2));
  for (const columnID of regularColumns) {
    await videoPage.locator(`#tab-${columnID}`).click();
    const voteButton = videoPage.locator(`#panel-${columnID} .board-vote-controls button:not(:disabled)`).first();
    await expect(voteButton).toBeVisible();
    await voteButton.click();
    await videoPage.mouse.move(1190, 710);
  }
  await videoPage.locator("#tab-kudos").click();
  await videoPage.locator("#panel-kudos .kudos-vote-control button:not(:disabled)").first().click();
  await videoPage.mouse.move(1190, 710);
  await pause(1900);

  await videoPage.getByRole("button", { name: "Finish voting" }).click();
  await expect(videoPage.locator("#retro-phase-live")).toHaveAttribute("data-phase", "discussion");
  await videoPage.mouse.move(1190, 710);
  await videoPage.locator("[data-action-item-quick-toggle]").click();
  await videoPage.locator("#action-item-quick-body").fill("Share release notes before launch");
  await videoPage.locator("#action-item-quick-responsible").selectOption({ index: 1 });
  await videoPage.locator(".action-item-quick-form button[type=submit]").click();
  await expect(videoPage.locator("#action-item-quick-popover")).toBeHidden();
  await videoPage.getByRole("tab", { name: /Action items/ }).click();
  await expect(videoPage.locator(".retro-action-item-body").filter({ hasText: "Share release notes before launch" })).toBeVisible();
  await expect(videoPage.locator(".retro-action-item-body").filter({ hasText: "Share release notes before launch" }).locator("xpath=..")).toContainText("Owner:");
  await pause(1900);

  await videoPage.getByRole("button", { name: "Finish discussion" }).click();
  await expect(videoPage.locator("#retro-phase-live")).toHaveAttribute("data-phase", "results");
  await videoPage.mouse.move(1190, 710);
  await videoPage.getByRole("tab", { name: /Results/ }).click();
  await pause(2000);
  const video = videoPage.video();
  await videoPage.close();
  await videoContext.close();
  const videoPath = await video.path();
  const gifPath = path.join(screenshotDir, "retrospective-walkthrough.gif");
  await mkdir(screenshotDir, { recursive: true });

  const convert = paletteSize => execFileSync(ffmpeg, [
    "-y", "-i", videoPath,
    "-vf", `fps=10,mpdecimate,scale=1200:-1:flags=lanczos,split[s0][s1];[s0]palettegen=max_colors=${paletteSize}:stats_mode=diff[p];[s1][p]paletteuse=dither=bayer`,
    "-fps_mode", "vfr",
    "-loop", "0", gifPath,
  ], { stdio: "ignore" });
  convert(192);
  if ((await stat(gifPath)).size > 5 * 1024 * 1024) convert(128);
  const gifSize = (await stat(gifPath)).size;
  assert.ok(gifSize <= 5 * 1024 * 1024, `walkthrough GIF must be under 5 MB, got ${gifSize}`);
  const duration = Number(execFileSync(ffprobe, [
    "-v", "error", "-show_entries", "format=duration", "-of", "default=nw=1:nk=1", gifPath,
  ], { encoding: "utf8" }).trim());
  assert.ok(duration >= 10 && duration <= 15, `walkthrough GIF should last 10 to 15 seconds, got ${duration.toFixed(1)}s`);
  console.log(`Generated collection.png, kudos.png, results.png, and ${path.relative(root, gifPath)} (${(gifSize / 1024 / 1024).toFixed(2)} MB, ${duration.toFixed(1)}s).`);
} catch (error) {
  console.error(error);
  if (serverOutput) console.error(serverOutput);
  process.exitCode = 1;
} finally {
  await browser?.close();
  if (server && server.exitCode === null) {
    server.kill("SIGTERM");
    await new Promise(resolve => server.once("exit", resolve));
  }
  await rm(tempDir, { recursive: true, force: true });
}
