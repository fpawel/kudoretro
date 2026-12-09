import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { mkdtemp, rm } from "node:fs/promises";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { performance } from "node:perf_hooks";
import { fileURLToPath } from "node:url";
import { chromium, expect } from "@playwright/test";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const artifacts = path.join(root, "e2e", "artifacts");
const startedAt = performance.now();
const temporaryDirectory = await mkdtemp(path.join(os.tmpdir(), "kudoretro-auth-e2e-"));
const teamName = "Password Auth E2E";
const adminEmail = "admin@kudoretro.test";
const firstEmail = "participant1@kudoretro.test";
const secondEmail = "participant2@kudoretro.test";
const adminPassword = "admin-password-123";
const participantPassword = "participant-password-123";
let mailpitID = "";
let mailpitSMTPPort = 0;
let mailpitHTTPPort = 0;
let application;
let browser;
let applicationOutput = "";
let baseURL = "";
const contexts = [];

const availablePort = () => new Promise((resolve, reject) => {
  const server = net.createServer();
  server.once("error", reject);
  server.listen(0, "127.0.0.1", () => {
    const address = server.address();
    server.close(error => error ? reject(error) : resolve(address.port));
  });
});

const run = (command, args, options = {}) => execFileSync(command, args, { cwd: root, encoding: "utf8", ...options });
const runDocker = args => run("docker", args, { timeout: 20000 }).trim();
const dockerPort = port => Number(runDocker(["port", mailpitID, `${port}/tcp`]).split(":").at(-1));
const mailpitURL = () => `http://127.0.0.1:${mailpitHTTPPort}`;

const waitForMail = async (recipient, subject, after = 0) => {
  const deadline = Date.now() + 20000;
  let lastError;
  while (Date.now() < deadline) {
    try {
      const response = await fetch(`${mailpitURL()}/api/v1/messages`);
      assert.equal(response.status, 200, "Mailpit API should be available");
      const page = await response.json();
      const message = (page.messages ?? []).find(item =>
        item.Created && Date.parse(item.Created) >= after &&
        item.Subject?.includes(subject) &&
        item.To?.some(address => address.Address?.toLowerCase() === recipient.toLowerCase()),
      );
      if (message) {
        const detailResponse = await fetch(`${mailpitURL()}/api/v1/message/${message.ID}`);
        assert.equal(detailResponse.status, 200, "Mailpit should return full message");
        const detail = await detailResponse.json();
        const body = `${detail.Text ?? ""}\n${detail.HTML ?? ""}`;
        const code = body.match(/\b[A-Z2-7]{13}\b/)?.[0];
        const link = body.match(/https?:\/\/[^\s<>"']+\/(?:activate|recover|transfer)\/[a-f0-9-]+/i)?.[0];
        assert.ok(code, `email to ${recipient} should contain a one-time code`);
        assert.ok(link, `email to ${recipient} should contain an account link`);
        return { code, link, createdAt: Date.parse(message.Created), body };
      }
    } catch (error) {
      lastError = error;
    }
    await new Promise(resolve => setTimeout(resolve, 100));
  }
  throw new Error(`Mail to ${recipient} with subject ${subject} did not arrive${lastError ? `: ${lastError}` : ""}`);
};

const newContext = async () => {
  const context = await browser.newContext({ locale: "ru-RU", viewport: { width: 1440, height: 1100 } });
  context.setDefaultTimeout(10000);
  context.setDefaultNavigationTimeout(15000);
  await context.tracing.start({ screenshots: true, snapshots: true, sources: true });
  contexts.push(context);
  return context;
};

const fillLogin = async (page, email, password) => {
  await page.goto(`${baseURL}/login`);
  await page.locator('form[action="/login"] #team').fill(teamName);
  await page.locator('form[action="/login"] #email').fill(email);
  await page.locator('form[action="/login"] #password').fill(password);
  await page.locator('form[action="/login"]').getByRole("button", { name: "Войти" }).click();
};

const login = async (email, password) => {
  const context = await newContext();
  const page = await context.newPage();
  await fillLogin(page, email, password);
  await page.waitForURL(/\/team(?:\?|$)/);
  return { context, page };
};

const activate = async (mail, password) => {
  const context = await newContext();
  const page = await context.newPage();
  await page.goto(mail.link);
  await page.getByLabel("Код из письма").fill(mail.code);
  await page.getByLabel("Новый пароль (не менее 12 символов)").fill(password);
  await page.getByRole("button", { name: "Продолжить" }).click();
  await page.waitForURL(/\/team(?:\?|$)/);
  return { context, page };
};

const requestRecovery = async (page, email) => {
  await page.goto(`${baseURL}/login`);
  const form = page.locator('form[action="/login/recovery"]');
  await form.locator("#recovery-team").fill(teamName);
  await form.locator("#recovery-email").fill(email);
  const requestedAt = Date.now();
  await form.getByRole("button", { name: "Восстановить пароль" }).click();
  await expect(page.getByRole("status")).toContainText("Если аккаунт активирован, письмо с кодом отправлено.");
  return requestedAt;
};

const logout = async page => {
  await page.getByRole("button", { name: "Выйти" }).click();
  await page.waitForURL(/\/$/);
};

const addMembersAndRetro = async adminPage => {
  await adminPage.goto(`${baseURL}/admin/members/new`);
  await adminPage.locator("#members").fill(`Ирина Тестова <${firstEmail}>\nПавел Тестов <${secondEmail}>`);
  await adminPage.getByRole("button", { name: "Добавить", exact: true }).click();
  await expect(adminPage.locator("#active-roster-title")).toContainText("Активные участники (3)");
  const firstActivation = await waitForMail(firstEmail, "Активируйте аккаунт");
  const secondActivation = await waitForMail(secondEmail, "Активируйте аккаунт");

  await adminPage.goto(`${baseURL}/retrospectives/new`);
  await adminPage.getByLabel("Название").fill("Password flow board");
  await adminPage.getByLabel("Ведущий").selectOption({ label: "Ирина Тестова" });
  await adminPage.getByRole("button", { name: "Создать" }).click();
  await expect(adminPage.locator("#retro-phase-live")).toHaveAttribute("data-phase", "collect");
  return { firstActivation, secondActivation };
};

const addCardAsParticipant = async page => {
  await page.goto(`${baseURL}/retrospectives`);
  await page.getByRole("link", { name: "Password flow board", exact: true }).click();
  await expect(page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "collect");
  const form = page.locator(".column-entry").first();
  await form.locator("textarea[name=body]").fill("Password-auth admin voting fixture card");
  await form.getByRole("button", { name: "Добавить" }).click();
  await expect(page.getByText("Password-auth admin voting fixture card")).toBeVisible();
};

const adminVotingAndTransfer = async (userEmail, currentPassword) => {
  const admin = await login(adminEmail, adminPassword);
  await admin.page.goto(`${baseURL}/admin/members`);
  await expect(admin.page.locator("#active-roster-title")).toContainText("Активные участники (3)");
  await admin.page.goto(`${baseURL}/retrospectives`);
  await admin.page.getByRole("link", { name: "Password flow board", exact: true }).click();
  await expect(admin.page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "collect");
  admin.page.once("dialog", dialog => dialog.accept());
  await admin.page.getByRole("button", { name: "Раскрыть карточки" }).click();
  await expect(admin.page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "grouping");
  await admin.page.locator("#voting-budget").selectOption("1");
  admin.page.once("dialog", dialog => dialog.accept());
  await admin.page.getByRole("button", { name: "Начать голосование" }).click();
  await expect(admin.page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "voting");
  await admin.page.locator('#board-tab-list [role="tab"][data-column-id]').first().click();
  const ownVote = admin.page.locator(".board-vote-controls button[aria-label='Нравится']").first();
  await expect(ownVote).toBeVisible();
  await ownVote.click();
  await expect(admin.page.locator(".board-vote-controls button[aria-label='Убрать голос']").first()).toBeVisible();

  const participant = await login(userEmail, currentPassword);
  await participant.page.goto(`${baseURL}/profile`);
  await expect(participant.page.locator("#profile-name")).toHaveAttribute("readonly", "");
  await expect(participant.page.locator("#profile-email")).toHaveAttribute("readonly", "");
  await expect(participant.page.getByRole("button", { name: "Сохранить" })).toHaveCount(0);
  await participant.page.goto(`${baseURL}/admin/members`);
  await expect(participant.page).toHaveURL(/\/admin\/login/);

  await admin.page.goto(`${baseURL}/admin/members`);
  const memberRow = admin.page.getByRole("row").filter({ hasText: userEmail });
  await memberRow.getByRole("link", { name: "Изменить" }).click();
  await admin.page.locator("#member-email").fill("transferred@kudoretro.test");
  const transferRequestedAt = Date.now();
  await admin.page.getByRole("button", { name: "Сохранить" }).click();
  await expect(admin.page.getByText(/До подтверждения вход и восстановление работают по прежнему адресу/)).toBeVisible();

  const recoveryRequestedAt = await requestRecovery(participant.page, userEmail);
  const oldRecovery = await waitForMail(userEmail, "Восстановление пароля", recoveryRequestedAt);
  assert.match(oldRecovery.body, /recover\//, "pending transfer should leave recovery on the old address");
  const transferMail = await waitForMail("transferred@kudoretro.test", "Подтверждение нового email", transferRequestedAt);
  await participant.page.goto(transferMail.link);
  await participant.page.getByLabel("Код из письма").fill(transferMail.code);
  await participant.page.getByLabel("Текущий пароль").fill(currentPassword);
  await participant.page.getByRole("button", { name: "Продолжить" }).click();
  await participant.page.waitForURL(/\/login\?message=email-changed/);

  const afterTransferRequest = await requestRecovery(participant.page, "transferred@kudoretro.test");
  const newRecovery = await waitForMail("transferred@kudoretro.test", "Восстановление пароля", afterTransferRequest);
  await participant.page.goto(newRecovery.link);
  await participant.page.getByLabel("Код из письма").fill(newRecovery.code);
  await participant.page.getByLabel("Новый пароль (не менее 12 символов)").fill("transferred-password-789");
  await participant.page.getByRole("button", { name: "Продолжить" }).click();
  await participant.page.waitForURL(/\/team(?:\?|$)/);
  await logout(participant.page);
  await fillLogin(participant.page, "transferred@kudoretro.test", "transferred-password-789");
  await participant.page.waitForURL(/\/team(?:\?|$)/);
  await participant.page.goto(`${baseURL}/retrospectives`);
  await expect(participant.page.getByRole("link", { name: "Password flow board", exact: true })).toBeVisible();
  return [admin.context, participant.context];
};

try {
  mailpitID = runDocker(["run", "-d", "--name", `kudoretro-auth-mailpit-${process.pid}`, "-p", "127.0.0.1::1025", "-p", "127.0.0.1::8025", "axllent/mailpit"]);
  mailpitSMTPPort = dockerPort(1025);
  mailpitHTTPPort = dockerPort(8025);
  await expect.poll(async () => fetch(`${mailpitURL()}/api/v1/messages`).then(response => response.status).catch(() => 0), { timeout: 20000, intervals: [20, 50, 100, 250] }).toBe(200);
  const port = await availablePort();
  baseURL = `http://127.0.0.1:${port}`;
  const env = {
    ...process.env,
    BASE_URL: baseURL,
    BACKUP_DIR: path.join(temporaryDirectory, "backups"),
    COOKIE_SECRET: "password-auth-e2e-cookie-secret-32-bytes",
    DATABASE_PATH: path.join(temporaryDirectory, "kudoretro.db"),
    HTTP_ADDR: `127.0.0.1:${port}`,
    SMTP_HOST: "127.0.0.1",
    SMTP_PORT: String(mailpitSMTPPort),
    SMTP_FROM: "no-reply@kudoretro.test",
    SMTP_USER: "",
    SMTP_PASSWORD: "",
  };
  const binary = path.join(temporaryDirectory, "kudoretro");
  execFileSync("/usr/local/go/bin/go", ["build", "-o", binary, "./cmd/kudoretro"], { cwd: root, env, stdio: "inherit" });
  run(binary, ["team", "create", "--name", teamName, "--email", adminEmail], { env });
  application = spawn(binary, [], { cwd: root, env, stdio: ["ignore", "pipe", "pipe"] });
  application.stdout.setEncoding("utf8").on("data", chunk => { applicationOutput += chunk; });
  application.stderr.setEncoding("utf8").on("data", chunk => { applicationOutput += chunk; });
  browser = await chromium.launch({ headless: true });
  await expect.poll(async () => fetch(baseURL).then(response => response.status).catch(() => 0), { timeout: 20000, intervals: [20, 50, 100, 250] }).toBe(200);
  const adminActivation = await waitForMail(adminEmail, "Активируйте аккаунт");
  const admin = await activate(adminActivation, adminPassword);
  const { firstActivation, secondActivation } = await addMembersAndRetro(admin.page);
  const first = await activate(firstActivation, participantPassword);
  const second = await activate(secondActivation, participantPassword);
  await addCardAsParticipant(first.page);

  await logout(first.page);
  runDocker(["stop", "--time", "1", mailpitID]);
  const offlineLoginContext = await newContext();
  const offlineLogin = await offlineLoginContext.newPage();
  await fillLogin(offlineLogin, firstEmail, "wrong-password");
  await expect(offlineLogin.locator(".field-error")).toContainText("Неверная команда, email или пароль");
  await fillLogin(offlineLogin, firstEmail, participantPassword);
  await offlineLogin.waitForURL(/\/team(?:\?|$)/);
  await offlineLogin.goto(`${baseURL}/retrospectives`);
  await offlineLogin.getByRole("link", { name: "Password flow board", exact: true }).click();
  await expect(offlineLogin.locator("#retro-phase-live")).toHaveAttribute("data-phase", "collect");
  await logout(offlineLogin);
  runDocker(["start", mailpitID]);

  const sessionA = await login(secondEmail, participantPassword);
  const sessionB = await login(secondEmail, participantPassword);
  const recoveryContext = await newContext();
  const recoveryPage = await recoveryContext.newPage();
  const recoveryRequestAt = await requestRecovery(recoveryPage, secondEmail);
  const recoveryMail = await waitForMail(secondEmail, "Восстановление пароля", recoveryRequestAt);
  const recoveryURL = recoveryMail.link;
  await recoveryPage.goto(recoveryURL);
  await recoveryPage.getByLabel("Код из письма").fill(recoveryMail.code);
  await recoveryPage.getByLabel("Новый пароль (не менее 12 символов)").fill("recovered-password-456");
  await recoveryPage.getByRole("button", { name: "Продолжить" }).click();
  await recoveryPage.waitForURL(/\/team(?:\?|$)/);
  await sessionA.page.goto(`${baseURL}/retrospectives`);
  await expect(sessionA.page).toHaveURL(/\/login/);
  await sessionB.page.goto(`${baseURL}/retrospectives`);
  await expect(sessionB.page).toHaveURL(/\/login/);
  await sessionB.page.goto(recoveryURL);
  await sessionB.page.getByLabel("Код из письма").fill(recoveryMail.code);
  await sessionB.page.getByLabel("Новый пароль (не менее 12 символов)").fill("reused-password-789");
  await sessionB.page.getByRole("button", { name: "Продолжить" }).click();
  await expect(sessionB.page.locator(".field-error")).toContainText("Код недействителен");
  await fillLogin(sessionB.page, secondEmail, participantPassword);
  await expect(sessionB.page.locator(".field-error")).toContainText("Неверная команда, email или пароль");
  await fillLogin(sessionB.page, secondEmail, "recovered-password-456");
  await sessionB.page.waitForURL(/\/team(?:\?|$)/);
  const transferContexts = await adminVotingAndTransfer(secondEmail, "recovered-password-456");

  runDocker(["stop", "--time", "1", mailpitID]);
  for (const context of new Set([...contexts, ...transferContexts])) await context.tracing.stop();
  console.log(`Auth E2E passed in ${((performance.now() - startedAt) / 1000).toFixed(1)}s`);
} catch (error) {
  await import("node:fs/promises").then(({ mkdir }) => mkdir(artifacts, { recursive: true }));
  for (const [index, context] of contexts.entries()) {
    await context.tracing.stop({ path: path.join(artifacts, `auth-failure-${index + 1}.zip`) }).catch(() => {});
  }
  console.error(error);
  if (applicationOutput) console.error(applicationOutput);
  process.exitCode = 1;
} finally {
  await browser?.close();
  if (application && application.exitCode === null) {
    application.kill("SIGTERM");
    await new Promise(resolve => application.once("exit", resolve));
  }
  if (mailpitID) {
    try { run("docker", ["rm", "-f", mailpitID], { stdio: "ignore", timeout: 3000 }); } catch { /* Mailpit may be unavailable when Docker stops. */ }
  }
  await rm(temporaryDirectory, { recursive: true, force: true });
}
