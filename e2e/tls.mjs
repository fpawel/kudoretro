import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdtemp, rm } from "node:fs/promises";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { spawn } from "node:child_process";
import { fileURLToPath } from "node:url";
import { chromium, expect } from "@playwright/test";

if (process.env.E2E_TLS_INSECURE !== "1") throw new Error("Set E2E_TLS_INSECURE=1 to allow the test's self-signed certificate");

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const temp = await mkdtemp(path.join(os.tmpdir(), "kudoretro-tls-e2e-"));
const port = async () => new Promise((resolve, reject) => {
  const server = net.createServer();
  server.once("error", reject);
  server.listen(0, "127.0.0.1", () => {
    const value = server.address().port;
    server.close(error => error ? reject(error) : resolve(value));
  });
});

let application;
let browser;
let output = "";
try {
  const httpPort = await port();
  const httpsPort = await port();
  const certPath = path.join(temp, "cert.pem");
  const keyPath = path.join(temp, "key.pem");
  execFileSync("openssl", ["req", "-x509", "-nodes", "-newkey", "rsa:2048", "-keyout", keyPath,
    "-out", certPath, "-days", "1", "-subj", "/CN=localhost",
    "-addext", "subjectAltName=DNS:localhost,IP:127.0.0.1"], { stdio: "ignore" });
  const baseURL = `https://127.0.0.1:${httpsPort}`;
  const env = {
    ...process.env,
    BASE_URL: baseURL,
    BACKUP_DIR: path.join(temp, "backups"),
    COOKIE_SECRET: "tls-e2e-secret-with-at-least-32-bytes",
    DATABASE_PATH: path.join(temp, "kudoretro.db"),
    HTTP_ADDR: `127.0.0.1:${httpPort}`,
    HTTPS_ADDR: `127.0.0.1:${httpsPort}`,
    TLS_CERT_FILE: certPath,
    TLS_KEY_FILE: keyPath,
    TLS_DOMAIN: "",
    SMTP_HOST: "", SMTP_PORT: "", SMTP_USER: "", SMTP_PASSWORD: "", SMTP_FROM: "",
  };
  const binary = path.join(temp, "kudoretro");
  execFileSync("/usr/local/go/bin/go", ["build", "-o", binary, "./cmd/kudoretro"], { cwd: root, env, stdio: "inherit" });
  const accounts = execFileSync(binary, ["team", "seed-demo", "--name", "TLS E2E", "--members", "2"], { cwd: root, env, encoding: "utf8" });
  const [, email, password] = accounts.trim().split("\n")[0].split("\t");
  application = spawn(binary, [], { cwd: root, env, stdio: ["ignore", "pipe", "pipe"] });
  application.stdout.setEncoding("utf8").on("data", chunk => { output += chunk; });
  application.stderr.setEncoding("utf8").on("data", chunk => { output += chunk; });

  const httpURL = `http://127.0.0.1:${httpPort}/login`;
  await expect.poll(async () => {
    const response = await fetch(httpURL, { redirect: "manual" }).catch(() => null);
    return response?.status ?? 0;
  }, { timeout: 20000, intervals: [50, 100, 250] }).toBe(308);
  const redirect = await fetch(httpURL, { redirect: "manual" });
  assert.equal(redirect.headers.get("location"), `${baseURL}/login`);

  browser = await chromium.launch({ headless: true });
  const context = await browser.newContext({ ignoreHTTPSErrors: true });
  const page = await context.newPage();
  const response = await page.goto(`${baseURL}/login`);
  assert.equal(response.status(), 200);
  await page.locator("#email").fill(email);
  await page.locator("#password").fill(password);
  await page.locator('form[action="/login"] button[type="submit"]').click();
  await expect(page).toHaveURL(/\/team(?:\?|$)/);
  const sessionCookie = (await context.cookies()).find(cookie => cookie.name === "kudoretro_session");
  assert.ok(sessionCookie, "successful sign-in should create a session cookie");
  assert.equal(sessionCookie.secure, true, "TLS mode must set the Secure cookie attribute");
  console.log("TLS E2E passed: self-signed HTTPS sign-in, secure session cookie, HTTP redirect");
  await context.close();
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
