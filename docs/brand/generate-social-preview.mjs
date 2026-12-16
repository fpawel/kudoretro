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
const go = process.env.GO_BINARY || "go";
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
  const [teamID, retroID, responsibleMemberID] = execFileSync("sqlite3", ["-separator", "|", databasePath, `
    SELECT team.id, retro.id, responsible.id
    FROM teams team
    JOIN retrospectives retro ON retro.team_id = team.id AND retro.title = 'Sprint 5'
    JOIN accounts account ON account.email = 'member02@kudoretro.test'
    JOIN team_members responsible ON responsible.account_id = account.id AND responsible.team_id = team.id AND responsible.archived_at IS NULL
    WHERE team.name = 'Orbit';
  `], { cwd: root, encoding: "utf8" }).trim().split("|");
  assert.ok(teamID && retroID && responsibleMemberID, "English demo seed must include a short team, Sprint 5, and an active owner");
  const actionItemID = "b1d795f3-ffcf-4f12-8741-8ae9ef73b19f";
  execFileSync("sqlite3", [databasePath, `
    INSERT INTO action_items (id, team_id, retro_id, body, responsible_member_id, completed, created_at)
    VALUES ('${actionItemID}', '${teamID}', '${retroID}', 'Share release notes before launch', '${responsibleMemberID}', 0, '2026-01-01T00:00:00Z');
  `], { cwd: root, stdio: "ignore" });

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
    viewport: { width: 1400, height: 1100 },
  });
  await context.addInitScript(() => localStorage.setItem("kudoretro-theme", "light"));
  const page = await context.newPage();
  page.on("dialog", dialog => dialog.accept());
  await page.goto(`${baseURL}/login`);
  await page.locator("#email").fill(email);
  await page.locator("#password").fill(password);
  await page.locator('form[action="/login"] button[type="submit"]').click();
  await expect(page).toHaveURL(/\/team(?:\?|$)/);
  await page.goto(`${baseURL}/retrospectives/${retroID}`);
  await expect(page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "discussion");
  await page.getByRole("button", { name: "Finish discussion" }).click();
  await expect(page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "results");
  await page.goto(`${baseURL}/retrospectives/${retroID}`);
  await page.getByRole("tab", { name: /Results/ }).click();
  const results = page.locator("#panel-results");
  await expect(results.getByRole("heading", { name: "Highlights" })).toBeVisible();
  await expect(results.getByText("There are no cards or themes with votes.")).toHaveCount(0);
  await expect(results.getByText("Sprint kudos")).toBeVisible();
  await expect(results.getByText("Share release notes before launch")).toBeVisible();
  await page.addStyleTag({ content: `
    .site-header, .retro-phase-steps, #retro-board-action, .board-tabs { display: none !important; }
    main.container { width: 900px; max-width: 900px; margin: 0 auto; padding: 12px; }
    #panel-results.retro-results { display: grid !important; grid-template-columns: 1.4fr 1fr 1fr; align-items: start; gap: 14px; }
    #panel-results .retro-results-section h2 { font-size: 22px; }
    #panel-results .retro-results-highlights > li { grid-template-columns: auto auto minmax(0, 1fr); gap: 6px; padding: 7px; }
    #panel-results .retro-results-highlights > li:nth-child(n + 2), #panel-results .retro-results-kudos > li:nth-child(n + 2), #panel-results .retro-action-item-list > li:nth-child(n + 2) { display: none; }
    #panel-results .retro-results-highlights small { grid-column: 3; }
    #panel-results .retro-results-kudos > li, #panel-results .retro-action-item-list > li { padding: 8px; }
  ` });
  await page.locator("#panel-results").screenshot({ path: boardImagePath, animations: "disabled" });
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
