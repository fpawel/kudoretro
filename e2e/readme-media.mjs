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
    viewport: { width: 1200, height: 900 },
    deviceScaleFactor: 1,
    recordVideo: { dir: videoDir, size: { width: 1200, height: 900 } },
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
  await page.getByRole("link", { name: "Sprint 1", exact: true }).click();
  await expect(page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "results");
  const resultVotes = await page.locator("#panel-results .retro-results-votes").allTextContents();
  for (const votes of ["5", "4", "3", "2", "1"]) assert.ok(resultVotes.includes(votes), `seed results should show ${votes} votes`);
  assert.ok(await page.locator("#panel-results .retro-results-theme-content").count() >= 2, "seed results should show several voted themes");
  await expect(page.locator("#panel-results .retro-action-item-status--completed")).toHaveCount(1);
  assert.ok(await page.locator("#panel-results .retro-action-item-status:not(.retro-action-item-status--completed)").count() >= 1, "seed results should include an open action item");
  assert.ok(await page.locator("#panel-results .retro-action-item-responsible").count() >= 1, "seed results should show action item owners");
  await page.screenshot({ path: path.join(screenshotDir, "results.png"), fullPage: true, animations: "disabled" });

  await page.goto(`${baseURL}/retrospectives`);
  await page.locator(".current-retro-title-link").click();
  await expect(page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "collect");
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

  const videoPage = page;
  await videoPage.mouse.move(1190, 710);
  await pause(1100);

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
  await pause(900);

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
  const kudosVoteButton = videoPage.locator("#panel-kudos .kudos-vote-control button:not(:disabled)").first();
  await expect(kudosVoteButton).toBeVisible();
  await kudosVoteButton.click();
  await videoPage.mouse.move(1190, 710);
  await pause(1200);

  await videoPage.getByRole("button", { name: "Finish voting" }).click();
  await expect(videoPage.locator("#retro-phase-live")).toHaveAttribute("data-phase", "discussion");
  await videoPage.mouse.move(1190, 710);
  const firstKudosMessage = videoPage.locator("#panel-kudos .kudos-messages li").first();
  await firstKudosMessage.locator(".kudos-reaction-picker > summary").click();
  await firstKudosMessage.locator(".kudos-reaction-picker-options button").first().click();
  await expect(firstKudosMessage.locator(".kudos-reaction-pill")).toBeVisible();
  await videoPage.getByRole("tab", { name: /Kudos/ }).click();
  await page.screenshot({ path: path.join(screenshotDir, "kudos.png"), fullPage: true, animations: "disabled" });
  await videoPage.locator("#tab-action-items").click();
  const actionItemBody = videoPage.locator("#action-item-new-body");
  await actionItemBody.fill("Share release notes before launch");
  await videoPage.locator("#action-item-new-responsible").selectOption({ index: 1 });
  await pause(700);
  await actionItemBody.press("Control+Enter");
  await videoPage.getByRole("tab", { name: /Action items/ }).click();
  const addedActionItem = videoPage.locator(".retro-action-item-body").filter({ hasText: "Share release notes before launch" });
  await expect(addedActionItem).toBeVisible();
  await expect(addedActionItem.locator("xpath=..")).toContainText("Owner:");
  await addedActionItem.scrollIntoViewIfNeeded();
  await pause(1300);

  await videoPage.getByRole("button", { name: "Finish discussion" }).click();
  await expect(videoPage.locator("#retro-phase-live")).toHaveAttribute("data-phase", "results");
  await videoPage.evaluate(() => window.scrollTo(0, 0));
  await videoPage.mouse.move(1190, 710);
  await videoPage.getByRole("tab", { name: /Results/ }).click();
  await expect(videoPage.locator("#panel-results .retro-results-highlights li").first()).toBeVisible();
  await expect(videoPage.locator("#panel-results")).toContainText("Sprint kudos");
  await expect(videoPage.locator("#panel-results")).toContainText("Share release notes before launch");
  await pause(2000);
  const video = videoPage.video();
  await videoPage.close();
  await context.close();
  const videoPath = await video.path();
  const gifPath = path.join(screenshotDir, "retrospective-walkthrough.gif");
  await mkdir(screenshotDir, { recursive: true });

  const convert = (fps, paletteSize) => execFileSync(ffmpeg, [
    "-y", "-i", videoPath,
    "-vf", `fps=${fps},mpdecimate,scale=1200:-1:flags=lanczos,split[s0][s1];[s0]palettegen=max_colors=${paletteSize}:stats_mode=diff[p];[s1][p]paletteuse=dither=bayer`,
    "-fps_mode", "vfr",
    "-loop", "0", gifPath,
  ], { stdio: "ignore" });
  convert(7, 128);
  if ((await stat(gifPath)).size > 3_000_000) convert(4, 64);
  if ((await stat(gifPath)).size > 3_000_000) convert(3, 48);
  const gifSize = (await stat(gifPath)).size;
  assert.ok(gifSize <= 3_000_000, `walkthrough GIF must be under 3 MB, got ${gifSize}`);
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
