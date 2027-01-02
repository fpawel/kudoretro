import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { execFileSync } from "node:child_process";
import { mkdtemp, mkdir, readFile, rm, writeFile } from "node:fs/promises";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { spawn } from "node:child_process";
import { performance } from "node:perf_hooks";
import { fileURLToPath } from "node:url";
import { chromium, expect } from "@playwright/test";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const artifacts = path.join(root, "e2e", "artifacts");
const startedAt = performance.now();
const temporaryDirectory = await mkdtemp(path.join(os.tmpdir(), "kudoretro-voting-e2e-"));
const databasePath = path.join(temporaryDirectory, "kudoretro.db");
const emptyDiscussionID = randomUUID();
const summaryEmptyTeamID = randomUUID();
const summaryEmptyAccountID = randomUUID();
const summaryEmptyMemberID = randomUUID();
const singleLineActionKudosID = randomUUID();
const teamActionItemsFixture = {
  previousRetroID: randomUUID(),
  currentRetroID: randomUUID(),
  columnIDs: [randomUUID(), randomUUID(), randomUUID()],
  itemIDs: [randomUUID(), randomUUID(), randomUUID(), randomUUID()],
};
const facilitatorTransferRetroID = randomUUID();
const facilitatorTransferColumnIDs = [randomUUID(), randomUUID(), randomUUID()];
const facilitatorTransferCardIDs = [randomUUID(), randomUUID()];
const retroListFixtures = { collect: randomUUID(), voting: randomUUID(), results: randomUUID() };
let application;
let languageApplication;
let browser;
let binaryPath;
let applicationEnv;
let mailpitID = "";
let mailpitHTTPPort = 0;
let mailpitSMTPPort = 0;
let applicationOutput = "";
let baseURL;
let e2eTeamID;
let summaryEmptyAccount;
const sessions = [];
const passwordResetAccountEmails = new Set();
const authenticatedAccountEmails = new Set();
let collectFieldColors = {};
const phasePanelHeights = new Map();

const availablePort = () => new Promise((resolve, reject) => {
  const server = net.createServer();
  server.once("error", reject);
  server.listen(0, "127.0.0.1", () => {
    const address = server.address();
    server.close(error => error ? reject(error) : resolve(address.port));
  });
});

const waitForAnimations = locator => locator.evaluateAll(async elements => {
  const animations = elements.flatMap(element => element.getAnimations()).filter(animation => {
    const iterations = animation.effect?.getTiming().iterations;
    return animation.playState === "running" && iterations !== Infinity;
  });
  await Promise.all(animations.map(animation => animation.finished.catch(() => {})));
});

const runDocker = args => execFileSync("docker", args, { encoding: "utf8", timeout: 20000 }).trim();
const dockerPort = port => Number(runDocker(["port", mailpitID, `${port}/tcp`]).split(":").at(-1));

const waitForRecoveryCode = async (recipient, after) => {
  let latest = "no matching recovery message";
	let code = "";
  await expect.poll(async () => {
    try {
      const response = await fetch(`http://127.0.0.1:${mailpitHTTPPort}/api/v1/messages`);
			if (response.status !== 200) return "";
      const page = await response.json();
      const message = (page.messages ?? []).find(item =>
        Date.parse(item.Created) >= after &&
        item.Subject?.includes("Восстановление пароля") &&
        item.To?.some(address => address.Address?.toLowerCase() === recipient.toLowerCase()),
      );
			if (!message) return "";
      const detailResponse = await fetch(`http://127.0.0.1:${mailpitHTTPPort}/api/v1/message/${message.ID}`);
      const detail = await detailResponse.json();
      const body = `${detail.Text ?? ""}\n${detail.HTML ?? ""}`;
			code = body.match(/\b[A-Z2-7]{13}\b/)?.[0] ?? "";
			latest = code ? "delivered" : "recovery message has no code";
			return code;
    } catch (error) {
      latest = String(error);
			return "";
    }
	}, { timeout: 20000, intervals: [20, 50, 100, 250], message: `recovery code for ${recipient}: ${latest}` }).toMatch(/^[A-Z2-7]{13}$/);
	return code;
};

const waitForEmailChangeLink = async (recipient, after) => {
  let link = "";
  await expect.poll(async () => {
    try {
      const response = await fetch(`http://127.0.0.1:${mailpitHTTPPort}/api/v1/messages`);
      if (response.status !== 200) return "";
      const page = await response.json();
      const message = (page.messages ?? []).find(item =>
        Date.parse(item.Created) >= after &&
        item.Subject?.includes("Подтвердите новый email") &&
        item.To?.some(address => address.Address?.toLowerCase() === recipient.toLowerCase()),
      );
      if (!message) return "";
      const detailResponse = await fetch(`http://127.0.0.1:${mailpitHTTPPort}/api/v1/message/${message.ID}`);
      const detail = await detailResponse.json();
      const body = `${detail.Text ?? ""}\n${detail.HTML ?? ""}`;
      link = body.match(/https?:\/\/[^\s<>"']+\/profile\/email\/confirm\?token=[A-Za-z0-9_-]+/)?.[0] ?? "";
      return link;
    } catch {
      return "";
    }
  }, { timeout: 20000, intervals: [20, 50, 100, 250], message: `email change confirmation for ${recipient}` }).toContain("/profile/email/confirm?token=");
  return link;
};

const waitForActivationEmail = async (recipient, after) => {
  let messageID = "";
  await expect.poll(async () => {
    try {
      const response = await fetch(`http://127.0.0.1:${mailpitHTTPPort}/api/v1/messages`);
      if (response.status !== 200) return "";
      const page = await response.json();
      const message = (page.messages ?? []).find(item =>
        Date.parse(item.Created) >= after &&
        item.Subject?.includes("Активируйте аккаунт") &&
        item.To?.some(address => address.Address?.toLowerCase() === recipient.toLowerCase()),
      );
      messageID = message?.ID ?? "";
      return messageID;
    } catch {
      return "";
    }
  }, { timeout: 20000, intervals: [20, 50, 100, 250], message: `activation email for ${recipient}` }).not.toBe("");
  return messageID;
};

const resetParticipantPassword = async (page, account, retroURL, cardID) => {
  await page.goto(`${baseURL}/password/recover`);
  const form = page.locator('form[action="/password/recover"]');
  await expect(form.locator("#email")).toHaveAttribute("autocomplete", "email");
  await form.locator("#email").fill(account.email);
  const requestedAt = Date.now() - 1000;
  await form.getByRole("button", { name: "Отправить код" }).click();
  await expect(page.getByRole("status")).toContainText("Если аккаунт существует и активирован");
  const username = page.locator('#recovery-username[name="email"]');
  await expect(username).toHaveAttribute("type", "email");
  await expect(username).toHaveAttribute("autocomplete", "username");
  await expect(username).toHaveAttribute("readonly", "");
  await expect(username).toHaveAttribute("aria-hidden", "true");
  await expect(username).toHaveAttribute("tabindex", "-1");
  await expect(username).toHaveValue(account.email);
  const code = await waitForRecoveryCode(account.email, requestedAt);
  const newPassword = "VotingE2E-Reset-Password-456";
  await page.getByLabel("Код из письма").fill(code);
  await page.getByLabel("Новый пароль").fill(newPassword);
  await page.getByLabel("Повторите пароль").fill(newPassword);
  await page.getByRole("button", { name: "Сохранить пароль" }).click();
  await page.waitForURL(url => !url.pathname.endsWith("/login"));
  account.password = newPassword;
  passwordResetAccountEmails.add(account.email);

  await page.goto(retroURL);
  await expect(page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "voting");
  await expect(page.locator(".board-vote-controls, .kudos-vote-control")).toHaveCount(0);
  await expect(page.locator("#retro-board-action")).toContainText("Закончили 0 из 10");
  const csrf = await page.locator('#retro-board-action input[name="csrf"]').first().inputValue();
  const refusal = await page.request.post(`${baseURL}${new URL(retroURL).pathname}/votes/add`, {
    form: { csrf, kind: "card", entry_id: cardID },
    maxRedirects: 0,
  });
  assert.equal(refusal.status(), 303, "vote after password reset should be refused and redirected to the board");
  await page.goto(retroURL);
  await expect(page.getByRole("alert")).toContainText("Пароль изменён во время голосования. Ваши голоса учтены, но доголосовать в этом раунде нельзя.");
};

const assertVoteColor = async (locator, cssVariable) => {
  const colors = await locator.evaluate((element, cssVariable) => {
    const probe = document.createElement("span");
    probe.style.color = `var(${cssVariable})`;
    document.body.append(probe);
    const expected = getComputedStyle(probe).color;
    const actual = getComputedStyle(element).color;
    const icon = element.querySelector("svg");
    const iconStyle = getComputedStyle(icon);
    probe.remove();
    return { actual, expected, iconColor: iconStyle.color, iconFill: iconStyle.fill };
  }, cssVariable);
  assert.equal(colors.actual, colors.expected, `vote total should use ${cssVariable}`);
  assert.equal(colors.iconColor, colors.actual, "vote heart should match the number color");
  assert.equal(colors.iconFill, colors.actual, "vote heart fill should match the number color");
};

const assertEntryBoundary = async locator => {
  const styles = await locator.evaluate(element => {
    const entryStyle = getComputedStyle(element);
    const backgroundColor = entryStyle.backgroundColor;
    const alphaMatch = backgroundColor.startsWith("rgba(")
      ? backgroundColor.match(/,\s*([\d.]+)\s*\)$/)
      : backgroundColor.match(/\/\s*([\d.]+)(%)?\s*\)$/);
    const backgroundAlpha = alphaMatch
      ? Number(alphaMatch[1]) / (alphaMatch[2] ? 100 : 1)
      : 1;
    const containingGroup = element.closest(".board-theme-cards")?.closest(".board-theme");
    const panel = containingGroup ?? element.closest(".board-column-live");
    if (!panel || panel.closest(".board-tab-panel")?.hidden) {
      throw new Error("entry must belong to a visible board panel");
    }
    let backing = panel;
    while (backing) {
      const color = getComputedStyle(backing).backgroundColor;
      if (color !== "rgba(0, 0, 0, 0)" && color !== "transparent") break;
      backing = backing.parentElement;
    }
    if (!backing) throw new Error("could not find the visible backing surface for entry");
    return {
      background: backgroundColor,
      backgroundAlpha,
      borderColor: entryStyle.borderTopColor,
      borderStyle: entryStyle.borderTopStyle,
      borderWidth: entryStyle.borderTopWidth,
      panelBackground: getComputedStyle(backing).backgroundColor,
    };
  });
  assert.equal(styles.backgroundAlpha, 1, "entry surface should be opaque");
  assert.equal(styles.borderWidth, "1px", "entry should have a thin perimeter border");
  assert.equal(styles.borderStyle, "solid", "entry perimeter should be visible without hover");
  assert.notEqual(styles.borderColor, styles.background, "entry border should differ from its surface");
  assert.notEqual(styles.background, styles.panelBackground, "entry surface should differ from its visible panel");
};

const assertKudosMessageStyle = async (locator) => {
  const styles = await locator.evaluate(element => {
    const marker = element.querySelector(".kudos-message-marker");
    const text = element.querySelector(".kudos-message-content > span");
    const recipient = element.closest(".kudos-recipient");
    const rgb = value => {
      const channels = value.match(/[\d.]+/g).slice(0, 3).map(Number);
      return value.startsWith("color(srgb ") ? channels : channels.map(channel => channel / 255);
    };
    const luminance = color => {
      const channels = rgb(color).map(channel => {
        return channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4;
      });
      return channels[0] * 0.2126 + channels[1] * 0.7152 + channels[2] * 0.0722;
    };
    const markerStyle = getComputedStyle(marker);
    const messageStyle = getComputedStyle(element);
    const recipientStyle = getComputedStyle(recipient);
    const colorProbe = document.createElement("span");
    colorProbe.style.color = "var(--phase-collect-color)";
    document.body.append(colorProbe);
    const expectedColor = getComputedStyle(colorProbe).color;
    colorProbe.remove();
    const messageBox = text.getBoundingClientRect();
    const markerBox = marker.getBoundingClientRect();
    return {
      markerColor: markerStyle.stroke,
      expectedColor,
      markerFill: markerStyle.fill,
      background: messageStyle.backgroundColor,
      contrast: (() => {
        const foreground = luminance(markerStyle.stroke);
        const background = luminance(messageStyle.backgroundColor);
        return (Math.max(foreground, background) + 0.05) / (Math.min(foreground, background) + 0.05);
      })(),
      messageBorder: messageStyle.borderInlineStartWidth,
      recipientBorder: recipientStyle.borderInlineStartWidth,
      gridColumns: messageStyle.gridTemplateColumns,
      textLeft: messageBox.left,
      markerLeft: markerBox.left,
    };
  });
  assert.equal(styles.markerColor, styles.expectedColor, "kudos message star should use the current phase blue");
  assert.equal(styles.markerFill, "none", "kudos message star should remain outlined");
  assert.ok(styles.contrast >= 4.5, `kudos message star should contrast with its card (${styles.contrast.toFixed(2)}:1, ${styles.markerColor} on ${styles.background})`);
  assert.equal(styles.messageBorder, "0px", "individual kudos messages should not have a colored stripe");
  assert.equal(styles.recipientBorder, "3px", "recipient card should retain its purple accent stripe");
  assert.notEqual(styles.gridColumns, "none", "message marker and text should align in grid columns");
  assert.ok(styles.textLeft > styles.markerLeft, "message text should start after its star marker");
};

const chooseKudosReaction = async (message, emoji) => {
  const picker = message.locator(".kudos-reaction-picker");
  if (!(await picker.getAttribute("open"))) await picker.locator("summary").click();
  await expect(picker).toHaveAttribute("open", "");
  await picker.getByRole("button", { name: `Поставить реакцию ${emoji}`, exact: true }).click();
};

const assertVotingReactionPillsHaveNoCounts = async (page, label) => {
  const pills = await page.locator(".kudos-reaction-pill").allTextContents();
  for (const pill of pills) assert.equal(/\d/.test(pill), false, `${label} reaction pill must not show a count: ${pill}`);
};

const assertCollectionTabCount = async (page, tab, ownItems, label) => {
  const expected = await ownItems.count();
  const count = tab.locator(".board-tab-count");
  const details = await tab.evaluate(element => ({
    title: element.querySelector(".board-tab-count")?.dataset.hintTitle ?? "",
    text: element.querySelector(".board-tab-count")?.textContent.trim() ?? "",
    hidden: element.querySelector(".board-tab-count")?.hidden ?? true,
  }));
  assert.equal(details.title, `Ваших записей: ${expected}`, `${label}: collection tab title should describe the member's own entries`);
  if (expected === 0) {
    assert.equal(details.hidden, true, `${label}: empty collection counter should stay hidden`);
    return;
  }
  await expect(count).toHaveText(String(expected));
  await expect(count).toBeVisible();
};

const assertKudosInlinePickerLayout = async (page, label) => {
  const messages = page.locator("#panel-kudos .kudos-messages li:not(:has(.kudos-reaction-pill))");
  const metrics = await messages.evaluateAll(items => items.map(item => {
    const text = item.querySelector(".kudos-message-text");
    const content = item.querySelector(".kudos-message-content");
    const summary = item.querySelector(".kudos-reaction-picker > summary");
    const range = document.createRange();
    range.selectNodeContents(text);
    const lines = [...range.getClientRects()].filter(rect => rect.width && rect.height);
    const itemBounds = item.getBoundingClientRect();
    const itemStyle = getComputedStyle(item);
    return {
      textHeight: content.getBoundingClientRect().height,
      itemHeight: itemBounds.height,
      verticalPadding: parseFloat(itemStyle.paddingTop) + parseFloat(itemStyle.paddingBottom),
      finalLineTop: lines.at(-1)?.top ?? 0,
      pickerTop: summary?.getBoundingClientRect().top ?? null,
    };
  }));
  assert.ok(metrics.length, `${label} should have kudos messages without reaction pills`);
  for (const item of metrics) {
    assert.ok(Math.abs(item.itemHeight - item.textHeight - item.verticalPadding) <= 1,
      `${label}: empty reaction picker must not add message height: ${JSON.stringify(item)}`);
    if (item.pickerTop !== null) {
      assert.ok(item.pickerTop <= item.finalLineTop + 1,
        `${label}: picker should stay level with the last text line: ${JSON.stringify(item)}`);
    }
  }
};

const assertCardVoteTotalsDoNotOverlapText = async (page, label) => {
  const totalBadges = page.locator(".board-tab-panel:not([hidden]) .board-card .board-vote-total");
  if (!(await totalBadges.count())) return;
  const overlaps = await totalBadges.evaluateAll(totals => totals.flatMap(total => {
    const text = total.closest(".board-card")?.querySelector("p");
    if (!text) return [{ error: "vote total has no card text" }];
    const badge = total.getBoundingClientRect();
    const range = document.createRange();
    range.selectNodeContents(text);
    const lineRects = [...range.getClientRects()];
    return lineRects.some(line => badge.left < line.right && badge.right > line.left && badge.top < line.bottom && badge.bottom > line.top)
      ? [{ badge: { left: badge.left, top: badge.top, right: badge.right, bottom: badge.bottom }, text: lineRects.map(line => ({ left: line.left, top: line.top, right: line.right, bottom: line.bottom })) }]
      : [];
  }));
  assert.deepEqual(overlaps, [], `${label}: vote total must not overlap card text`);
};

const textLineCount = async locator => locator.evaluate(element => {
  const range = document.createRange();
  range.selectNodeContents(element);
  const tops = [...range.getClientRects()]
    .filter(rect => rect.width > 0 && rect.height > 0)
    .map(rect => rect.top)
    .sort((left, right) => left - right);
  return tops.reduce((count, top, index) => count + (index === 0 || top - tops[index - 1] > 2 ? 1 : 0), 0);
});

const findSingleLineBoardCard = async (page, columnID, excludedText) => {
  const cards = page.locator(`#board-column-live-${columnID} > .board-card:not(.board-card--grouped)`);
  for (const card of await cards.all()) {
    const text = (await card.locator(":scope > p").textContent())?.trim() ?? "";
    if (text === excludedText || !text || await textLineCount(card.locator(":scope > p")) !== 1) continue;
    return { card, text };
  }
  throw new Error("fixture needs a single-line standalone card in the selected column");
};

const assertActionIconsStayInsideAndSeparate = async (container, selector, label, allowEmpty = false) => {
  const result = await container.evaluate((root, selectorValue) => {
    const bounds = root.getBoundingClientRect();
    const icons = [...root.querySelectorAll(selectorValue)].filter(element => {
      const style = getComputedStyle(element);
      const localVariables = getComputedStyle(element);
      return element.getClientRects().length > 0 && style.visibility !== "hidden" && style.display !== "none";
    }).map(element => {
      const rect = element.getBoundingClientRect();
      return { label: element.getAttribute("aria-label") || element.className, left: rect.left, top: rect.top, right: rect.right, bottom: rect.bottom };
    });
    const outside = icons.filter(icon => icon.left < bounds.left - 1 || icon.top < bounds.top - 1 || icon.right > bounds.right + 1 || icon.bottom > bounds.bottom + 1);
    const overlaps = [];
    for (let left = 0; left < icons.length; left++) {
      for (let right = left + 1; right < icons.length; right++) {
        const a = icons[left];
        const b = icons[right];
        if (a.left < b.right - 0.5 && a.right > b.left + 0.5 && a.top < b.bottom - 0.5 && a.bottom > b.top + 0.5) overlaps.push([a, b]);
      }
    }
    return { icons, outside, overlaps, height: bounds.height };
  }, selector);
  assert.ok(result.icons.length || allowEmpty, `${label}: expected visible action icons`);
  assert.deepEqual(result.outside, [], `${label}: action icons must stay inside their card: ${JSON.stringify(result)}`);
  assert.deepEqual(result.overlaps, [], `${label}: action icons must not overlap: ${JSON.stringify(result)}`);
  return result;
};

const assertSingleLineBoardActions = async (page, columnID, cardText, kudosID, phase, cardScreenshot, kudosScreenshot) => {
  await page.locator(`#tab-${columnID}`).click();
  const cards = page.locator(`#board-column-live-${columnID} > .board-card:not(.board-card--grouped)`);
  let card;
  for (const candidate of await cards.all()) {
    if ((await candidate.locator(":scope > p").textContent())?.trim() === cardText) {
      card = candidate;
      break;
    }
  }
  assert.ok(card, `${phase}: expected a standalone card with exact text ${cardText}`);
  await expect(card).toBeVisible();
  assert.equal(await textLineCount(card.locator(":scope > p")), 1, `${phase}: card fixture must stay on one line`);
  if (phase === "voting") {
    await expect(card.locator(".board-vote-controls button")).toBeVisible();
  }
  if (phase === "grouping") {
    await expect(card.locator(".moderated-card-delete button")).toBeVisible();
  } else {
    await expect(card.locator(".moderated-card-delete button")).toHaveCount(0, `${phase}: moderator delete must be unavailable`);
  }
  await card.hover();
  const cardLayout = await assertActionIconsStayInsideAndSeparate(
    card,
    ".board-vote-controls button, .board-vote-total, .moderated-card-delete button, .group-card-actions button, .owned-item-actions button",
    `${phase} card at ${await page.evaluate(() => innerWidth)}px ${await page.evaluate(() => document.documentElement.dataset.theme)}`,
    phase === "discussion",
  );
  if (cardScreenshot) await card.screenshot({ path: cardScreenshot });

  await page.locator("#tab-kudos").click();
  const message = page.locator(`#panel-kudos .kudos-messages li[data-kudos-id="${kudosID}"]`);
  await expect(message).toBeVisible();
  assert.equal(await textLineCount(message.locator(".kudos-message-text")), 1, `${phase}: kudos fixture must stay on one line`);
  const recipient = message.locator("xpath=ancestor::article[contains(concat(' ', normalize-space(@class), ' '), ' kudos-recipient ')]");
  await message.hover();
  const kudosLayout = await assertActionIconsStayInsideAndSeparate(
    recipient,
    ".kudos-vote-control button, .kudos-messages .moderated-entry-delete button, .kudos-reaction-picker > summary",
    `${phase} kudos at ${await page.evaluate(() => innerWidth)}px ${await page.evaluate(() => document.documentElement.dataset.theme)}`,
  );
  if (kudosScreenshot) await message.screenshot({ path: kudosScreenshot });
  return { cardLayout, kudosLayout };
};

const assertRetroPhaseBadges = async (page, expectedPhase) => {
  const styles = await page.locator(".retro-table .phase-badge").evaluateAll(badges => badges.map(badge => {
    const style = getComputedStyle(badge);
    return {
      display: style.display,
      padding: style.padding,
      radius: style.borderRadius,
      background: style.backgroundColor,
      label: badge.textContent.trim(),
    };
  }));
  assert.equal(styles.length, 0, "past retrospectives are completed and should not show phase badges in the table");
  if (expectedPhase === "results") {
    await expect(page.locator(".current-retro-main .phase-badge")).toHaveCount(0);
    return;
  }
  const currentBadge = page.locator(".current-retro-main .phase-badge");
  await expect(currentBadge).toHaveCount(1);
  const language = await page.locator("html").getAttribute("lang");
  const expectedLabel = {
    ru: { collect: "Сбор", grouping: "Группировка", voting: "Голосование", discussion: "Обсуждение" },
    en: { collect: "Collection", grouping: "Grouping", voting: "Voting", discussion: "Discussion" },
  }[language][expectedPhase];
  await expect(currentBadge).toHaveText(expectedLabel);
  const badgeStyles = await currentBadge.evaluate(badge => ({ display: getComputedStyle(badge).display, padding: getComputedStyle(badge).padding, background: getComputedStyle(badge).backgroundColor }));
  assert.ok(["block", "inline-block"].includes(badgeStyles.display), `${expectedLabel} should use the shared phase pill layout`);
  assert.notEqual(badgeStyles.padding, "0px", `${expectedLabel} should retain the shared phase pill padding`);
  assert.notEqual(badgeStyles.background, "rgba(0, 0, 0, 0)", `${expectedLabel} should have a visible pill background`);
};

const captureKudosReactionStates = async (page, phase) => {
  const panel = page.locator("#panel-kudos");
  const messageWithReactions = panel.locator(".kudos-messages li:has(.kudos-reaction-pill)").first();
  const messageWithoutReactions = panel.locator(".kudos-messages li:has(.kudos-reaction-picker):not(:has(.kudos-reaction-pill))").first();
  const firstMessageInCard = panel.locator(".kudos-recipient .kudos-messages li:first-child:has(.kudos-reaction-picker)").first();
  await expect(messageWithReactions).toBeVisible();
  await expect(messageWithoutReactions).toBeVisible();
  await expect(firstMessageInCard).toBeVisible();

  for (const theme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: theme });
    await page.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    for (const width of [1024, 1400]) {
      await page.setViewportSize({ width, height: 900 });
      await assertNoHorizontalOverflow(page, `kudos ${phase} at ${width}px`);
      await panel.locator(".kudos-reaction-picker[open]").evaluateAll(pickers => pickers.forEach(picker => { picker.open = false; }));

      const summaryStyles = await messageWithoutReactions.locator(".kudos-reaction-picker > summary").evaluate(summary => ({
        after: getComputedStyle(summary, "::after").content,
        marker: getComputedStyle(summary, "::marker").content,
      }));
      assert.equal(summaryStyles.after, "none", "picker summary should not render Pico's chevron");
      assert.equal(summaryStyles.marker, "none", "picker summary should not render a marker");

      await page.mouse.move(0, 0);
      await messageWithoutReactions.locator(".kudos-message-text").click();
      await page.mouse.move(0, 0);
      await page.evaluate(() => document.activeElement?.blur());
      await expect(panel.locator(".kudos-reaction-picker[open]")).toHaveCount(0);
      const emptySummary = messageWithoutReactions.locator(".kudos-reaction-picker > summary");
      await expect.poll(() => emptySummary.evaluate(summary => getComputedStyle(summary).opacity)).toBe("0");
      await messageWithoutReactions.hover();
      await expect.poll(() => emptySummary.evaluate(summary => getComputedStyle(summary).opacity)).toBe("1");
      await messageWithoutReactions.screenshot({
        path: path.join(artifacts, `kudos-reaction-empty-${width}-${theme}.png`),
      });
      await page.mouse.move(0, 0);
      await messageWithReactions.hover();
      const lastPill = messageWithReactions.locator(".kudos-reactions .kudos-reaction-pill").last();
      const pillContrast = await messageWithReactions.evaluate(element => {
        const selected = element.querySelector(".kudos-reaction-pill.is-selected");
        const unselected = element.querySelector(".kudos-reaction-pill:not(.is-selected)");
        if (!selected || !unselected) return null;
        const selectedStyle = getComputedStyle(selected);
        const unselectedStyle = getComputedStyle(unselected);
        return {
          selectedBorder: selectedStyle.borderColor,
          selectedBackground: selectedStyle.backgroundColor,
          unselectedBorder: unselectedStyle.borderColor,
          unselectedBackground: unselectedStyle.backgroundColor,
          cardBackground: getComputedStyle(element.closest(".kudos-recipient")).backgroundColor,
        };
      });
      assert.ok(pillContrast, `${theme}: fixture needs selected and unselected reaction pills`);
      assert.ok(
        pillContrast.selectedBorder !== pillContrast.unselectedBorder || pillContrast.selectedBackground !== pillContrast.unselectedBackground,
        `${theme}: own reaction must look different from another participant's: ${JSON.stringify(pillContrast)}`,
      );
      assert.ok(
        pillContrast.unselectedBorder !== pillContrast.cardBackground || pillContrast.unselectedBackground !== pillContrast.cardBackground,
        `${theme}: unselected reaction pill must stand out from its card: ${JSON.stringify(pillContrast)}`,
      );
      const lastPillBounds = await lastPill.boundingBox();
      const rowSummary = messageWithReactions.locator(".kudos-reactions .kudos-reaction-picker > summary");
      const rowSummaryBounds = await rowSummary.boundingBox();
      assert.ok(lastPillBounds && rowSummaryBounds, "reaction row should contain pills and its picker");
      assert.ok(Math.abs((rowSummaryBounds.y + rowSummaryBounds.height / 2) - (lastPillBounds.y + lastPillBounds.height / 2)) <= 2, "picker should align vertically with the last reaction pill");
      assert.ok(rowSummaryBounds.x >= lastPillBounds.x + lastPillBounds.width, "picker should follow the last reaction pill");
      await messageWithReactions.screenshot({
        path: path.join(artifacts, `kudos-reaction-pills-${width}-${theme}.png`),
      });

      const emptyPicker = messageWithoutReactions.locator(".kudos-reaction-picker");
      const emptyLiBefore = await messageWithoutReactions.boundingBox();
      const emptySummaryBounds = await emptySummary.boundingBox();
      const textLocator = messageWithoutReactions.locator(".kudos-message-text");
      const textBounds = await textLocator.boundingBox();
      assert.ok(emptyLiBefore && emptySummaryBounds && textBounds, "message without pills should have text and an inline picker");
      const lastTextLineTop = await textLocator.evaluate(element => {
        const range = document.createRange();
        range.selectNodeContents(element);
        return [...range.getClientRects()].at(-1)?.top;
      });
      assert.ok(
        Number.isFinite(lastTextLineTop) && emptySummaryBounds.y >= lastTextLineTop - 1 && emptySummaryBounds.y <= lastTextLineTop + 4,
        `inline picker should start at the last text line: ${JSON.stringify({ summary: emptySummaryBounds, text: textBounds })}`,
      );
      const emptyRecipient = messageWithoutReactions.locator("xpath=../..");
      const emptyCardBefore = await emptyRecipient.boundingBox();
      await emptySummary.click();
      await expect(emptyPicker).toHaveAttribute("open", "");
      await expect(emptyPicker.locator(".kudos-reaction-option")).toHaveCount(4);
      const emptyPopup = emptyPicker.locator(".kudos-reaction-picker-options");
      const emptyPopupBounds = await emptyPopup.boundingBox();
      const emptyButtonBounds = await emptySummary.boundingBox();
      const emptyDetailsBounds = await emptyPicker.boundingBox();
      const emptyLiAfter = await messageWithoutReactions.boundingBox();
      const emptyCardAfter = await emptyRecipient.boundingBox();
      assert.ok(emptyPopupBounds && emptyButtonBounds && emptyDetailsBounds && emptyLiAfter && emptyCardAfter, "empty reaction picker and its message should have bounds");
      assert.ok(Math.abs(emptyDetailsBounds.height - emptyButtonBounds.height) <= 1, "empty picker details should match its summary height");
      const opensDown = await emptyPicker.evaluate(element => element.classList.contains("kudos-reaction-picker--opens-down"));
      const emptyGap = opensDown
        ? emptyPopupBounds.y - emptyButtonBounds.y - emptyButtonBounds.height
        : emptyButtonBounds.y - emptyPopupBounds.y - emptyPopupBounds.height;
      assert.ok(emptyGap >= 3 && emptyGap <= 8, `picker without pills should have a 3-8px gap above its button: ${emptyGap}`);
      assert.ok(emptyPopupBounds.y + emptyPopupBounds.height <= emptyButtonBounds.y || emptyPopupBounds.y >= emptyButtonBounds.y + emptyButtonBounds.height, "picker panel should not overlap its button");
      assert.ok(Math.abs(emptyLiAfter.height - emptyLiBefore.height) <= 1, "opening a picker without pills should not change message height");
      assert.ok(emptyCardBefore && Math.abs(emptyCardAfter.height - emptyCardBefore.height) <= 1, "opening a picker without pills should not change recipient card height");
      const emptyOptions = await emptyPicker.locator(".kudos-reaction-option").evaluateAll(options => options.map(option => {
        const rect = option.getBoundingClientRect();
        const hit = document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2);
        return hit === option || option.contains(hit);
      }));
      assert.equal(emptyOptions.length, 4, "picker without pills should show four options");
      assert.ok(emptyOptions.every(Boolean), "all empty-picker options should receive pointer hits");
      await emptyRecipient.screenshot({
        path: path.join(artifacts, `kudos-reaction-picker-empty-${width}-${theme}.png`),
      });

      await page.setViewportSize({ width, height: 400 });
      await firstMessageInCard.scrollIntoViewIfNeeded();
      const picker = firstMessageInCard.locator(".kudos-reaction-picker");
      const summary = picker.locator("summary");
      await summary.evaluate(element => {
        const bounds = element.getBoundingClientRect();
        window.scrollTo(0, window.scrollY + bounds.top - 4);
      });
      await page.keyboard.press("Escape");
      await expect(emptyPicker).not.toHaveAttribute("open", "");
      const recipientCard = firstMessageInCard.locator("xpath=../..");
      const cardBoundsBefore = await recipientCard.boundingBox();
      const summaryBoundsBefore = await summary.boundingBox();
      assert.ok(cardBoundsBefore && summaryBoundsBefore, "first message and recipient card should have bounds");
      assert.ok(Math.abs(summaryBoundsBefore.y - 4) <= 1, `picker button should be at the top of the scroll area: ${summaryBoundsBefore.y}`);
      const cardBefore = await recipientCard.boundingBox();
      await summary.click();
      await expect(picker).toHaveAttribute("open", "");
      await expect(picker.locator(".kudos-reaction-option")).toHaveCount(4);
      await expect(picker).toHaveClass(/kudos-reaction-picker--opens-down/);
      const firstOption = picker.locator(".kudos-reaction-option").first();
      await expect(firstOption).not.toBeFocused();
      assert.equal(await picker.locator(".kudos-reaction-option:focus-visible").count(), 0, "mouse opening should not focus any reaction option");
      const popupBounds = await picker.locator(".kudos-reaction-picker-options").boundingBox();
      const recipientBounds = await recipientCard.boundingBox();
      const summaryBounds = await summary.boundingBox();
      assert.ok(popupBounds && recipientBounds, "reaction picker and recipient card should have bounds");
      assert.ok(summaryBounds, "reaction picker button should have bounds");
      const openDetailsBounds = await picker.boundingBox();
      assert.ok(openDetailsBounds && Math.abs(openDetailsBounds.height - summaryBounds.height) <= 1, "open details should be the same height as its summary");
      const downGap = popupBounds.y - summaryBounds.y - summaryBounds.height;
      assert.ok(downGap >= 3 && downGap <= 8, `picker should have a 3-8px gap below its button: ${downGap}`);
      assert.ok(Math.abs(popupBounds.x + popupBounds.width - (summaryBounds.x + summaryBounds.width)) <= 1, "picker panel should align its right edge with the button");
      assert.ok(popupBounds.x >= recipientBounds.x - 1, "reaction picker should stay inside the recipient card on the left");
      assert.ok(popupBounds.x + popupBounds.width <= recipientBounds.x + recipientBounds.width + 1, "reaction picker should stay inside the recipient card on the right");
      assert.ok(popupBounds.y >= recipientBounds.y - 1, "reaction picker should stay inside the recipient card at the top");
      assert.ok(popupBounds.y + popupBounds.height <= recipientBounds.y + recipientBounds.height + 1, "reaction picker should stay inside the recipient card at the bottom");
      assert.ok(popupBounds.y >= 0 && popupBounds.y + popupBounds.height <= 400, "reaction picker should stay inside the visible viewport");
      const downStyles = await picker.locator(".kudos-reaction-picker-options").evaluate(options => ({
        border: getComputedStyle(options).borderColor,
        background: getComputedStyle(options).backgroundColor,
        shadow: getComputedStyle(options).boxShadow,
        cardBorder: getComputedStyle(options.closest(".kudos-recipient")).borderColor,
        cardBackground: getComputedStyle(options.closest(".kudos-recipient")).backgroundColor,
      }));
      assert.notEqual(downStyles.border, downStyles.cardBorder, "picker border should differ from its recipient card");
      assert.notEqual(downStyles.background, downStyles.cardBackground, "picker background should differ from its recipient card");
      assert.notEqual(downStyles.shadow, "none", "picker should have a shadow");
      const ownPills = firstMessageInCard.locator(".kudos-reaction-pill");
      const optionBounds = await picker.locator(".kudos-reaction-option").evaluateAll(options => options.map(option => {
        const rect = option.getBoundingClientRect();
        return { x: rect.x, y: rect.y, width: rect.width, height: rect.height };
      }));
      assert.equal(optionBounds.length, 4, "picker should display all four reaction options");
      for (const option of optionBounds) {
        assert.ok(option.x >= popupBounds.x - 1 && option.x + option.width <= popupBounds.x + popupBounds.width + 1, "reaction option should fit inside its popup");
        assert.ok(option.width >= 28 && option.height >= 28, `reaction options should be at least 28px square: ${JSON.stringify(option)}`);
        assert.ok(Math.abs(option.y - optionBounds[0].y) <= 1, "reaction options should stay on one row");
        assert.equal(option.width, optionBounds[0].width, "reaction options should have equal width");
        assert.equal(option.height, optionBounds[0].height, "reaction options should have equal height");
      }
      for (let index = 0; index < optionBounds.length; index++) {
        for (let otherIndex = index + 1; otherIndex < optionBounds.length; otherIndex++) {
          const option = optionBounds[index];
          const other = optionBounds[otherIndex];
          const overlaps = option.x < other.x + other.width && option.x + option.width > other.x && option.y < other.y + other.height && option.y + option.height > other.y;
          assert.equal(overlaps, false, "reaction options should not overlap");
        }
      }
      const hitTargets = await picker.locator(".kudos-reaction-option").evaluateAll(options => options.map(option => {
        const rect = option.getBoundingClientRect();
        const hit = document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2);
        return hit === option || option.contains(hit);
      }));
      assert.ok(hitTargets.every(Boolean), "all reaction options should receive pointer hits without clipping or overlap");
      const popupStyle = await picker.locator(".kudos-reaction-picker-options").evaluate(options => getComputedStyle(options).boxShadow);
      assert.notEqual(popupStyle, "none", "reaction picker should have a visible shadow");
      const ownPillBounds = await ownPills.evaluateAll(pills => pills.map(pill => {
        const rect = pill.getBoundingClientRect();
        return { x: rect.x, y: rect.y, right: rect.right, bottom: rect.bottom };
      }));
      assert.ok(ownPillBounds.every(pill => popupBounds.x >= pill.right || popupBounds.x + popupBounds.width <= pill.x || popupBounds.y >= pill.bottom || popupBounds.y + popupBounds.height <= pill.y), "picker should not overlap any reaction pill in its message");
      const cardAfter = await recipientCard.boundingBox();
      assert.ok(cardBefore && cardAfter && Math.abs(cardAfter.height - cardBefore.height) <= 1, "opening the picker should not change recipient card height");
      await picker.evaluate(element => { element.open = false; });
      await expect(picker).not.toHaveAttribute("open", "");
      await page.setViewportSize({ width, height: 900 });
      await page.evaluate(() => window.scrollTo(0, 0));
      await summary.click();
      await expect(picker).toHaveAttribute("open", "");
      await page.evaluate(() => document.activeElement?.blur());
      await recipientCard.screenshot({
        path: path.join(artifacts, `kudos-reaction-picker-first-${width}-${theme}.png`),
      });
      await picker.evaluate(element => { element.open = false; });
      await expect(picker).not.toHaveAttribute("open", "");

      const pillPicker = messageWithReactions.locator(".kudos-reaction-picker");
      const pillMessageBefore = await messageWithReactions.boundingBox();
      const pillRecipient = messageWithReactions.locator("xpath=../..");
      const pillCardBefore = await pillRecipient.boundingBox();
      await pillPicker.locator("summary").click();
      await expect(pillPicker).toHaveAttribute("open", "");
      const pillPopup = pillPicker.locator(".kudos-reaction-picker-options");
      const pillPopupBounds = await pillPopup.boundingBox();
      const pillButtonBounds = await pillPicker.locator("summary").boundingBox();
      const pillDetailsBounds = await pillPicker.boundingBox();
      const pillCardBounds = await pillRecipient.boundingBox();
      const allPillBounds = await messageWithReactions.locator(".kudos-reaction-pill").evaluateAll(pills => pills.map(pill => {
        const rect = pill.getBoundingClientRect();
        return { x: rect.x, y: rect.y, right: rect.right, bottom: rect.bottom };
      }));
      assert.ok(pillPopupBounds && pillButtonBounds && pillCardBounds && pillDetailsBounds, "picker on a message with pills should have bounds");
      assert.ok(Math.abs(pillDetailsBounds.height - pillButtonBounds.height) <= 1, "open details with pills should be the same height as its summary");
      assert.equal(await pillPopup.evaluate(options => getComputedStyle(options).margin), "0px", "reaction picker panel should not inherit the Pico group margin");
      const upGap = pillButtonBounds.y - pillPopupBounds.y - pillPopupBounds.height;
      assert.ok(upGap >= 3 && upGap <= 8, `picker should have a 3-8px gap above its button: ${JSON.stringify({ upGap, picker: pillDetailsBounds, button: pillButtonBounds, popup: pillPopupBounds, styles: await pillPicker.evaluate(element => ({ margin: getComputedStyle(element).margin, summaryMargin: getComputedStyle(element.querySelector("summary")).margin, bottom: getComputedStyle(element.querySelector(".kudos-reaction-picker-options")).bottom, top: getComputedStyle(element.querySelector(".kudos-reaction-picker-options")).top })) })}`);
      assert.ok(pillPopupBounds.x >= pillCardBounds.x - 1 && pillPopupBounds.x + pillPopupBounds.width <= pillCardBounds.x + pillCardBounds.width + 1, "picker with pills should stay within the recipient card horizontally");
      assert.ok(pillPopupBounds.y >= pillCardBounds.y - 1 && pillPopupBounds.y + pillPopupBounds.height <= pillCardBounds.y + pillCardBounds.height + 1, "picker with pills should stay within the recipient card vertically");
      assert.ok(pillPopupBounds.y >= 0 && pillPopupBounds.y + pillPopupBounds.height <= 900, "picker with pills should stay within the visible viewport");
      assert.ok(allPillBounds.every(pill => pillPopupBounds.x >= pill.right || pillPopupBounds.x + pillPopupBounds.width <= pill.x || pillPopupBounds.y >= pill.bottom || pillPopupBounds.y + pillPopupBounds.height <= pill.y), "picker should not overlap reaction pills");
      await expect.poll(() => pillPopup.evaluate(options => getComputedStyle(options).boxShadow)).not.toBe("none");
      const pillStyles = await pillPopup.evaluate(options => ({
        border: getComputedStyle(options).borderColor,
        background: getComputedStyle(options).backgroundColor,
        shadow: getComputedStyle(options).boxShadow,
        cardBorder: getComputedStyle(options.closest(".kudos-recipient")).borderColor,
        cardBackground: getComputedStyle(options.closest(".kudos-recipient")).backgroundColor,
      }));
      assert.notEqual(pillStyles.border, pillStyles.cardBorder, "picker border should differ from its recipient card");
      assert.notEqual(pillStyles.background, pillStyles.cardBackground, "picker background should differ from its recipient card");
      const pillOptions = await pillPicker.locator(".kudos-reaction-option").evaluateAll(options => options.map(option => {
        const rect = option.getBoundingClientRect();
        const hit = document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2);
        return { x: rect.x, y: rect.y, right: rect.right, bottom: rect.bottom, width: rect.width, height: rect.height, hit: hit === option || option.contains(hit) };
      }));
      assert.equal(pillOptions.length, 4, "picker with pills should show all four options");
      for (const option of pillOptions) {
        assert.ok(option.width >= 28 && option.height >= 28, "reaction options should be at least 28px square");
        assert.equal(option.hit, true, "reaction options should receive pointer hits");
      }
      for (let index = 0; index < pillOptions.length; index++) {
        for (let otherIndex = index + 1; otherIndex < pillOptions.length; otherIndex++) {
          const option = pillOptions[index];
          const other = pillOptions[otherIndex];
          const overlaps = option.x < other.right && option.right > other.x && option.y < other.bottom && option.bottom > other.y;
          assert.equal(overlaps, false, "reaction options should not overlap");
        }
      }
      const pillMessageAfter = await messageWithReactions.boundingBox();
      const pillCardAfter = await pillRecipient.boundingBox();
      assert.ok(pillMessageBefore && pillMessageAfter && Math.abs(pillMessageAfter.height - pillMessageBefore.height) <= 1, "opening the picker should not change message height");
      assert.ok(pillCardBefore && pillCardAfter && Math.abs(pillCardAfter.height - pillCardBefore.height) <= 1, "opening the picker should not change recipient card height");
      await page.evaluate(() => document.activeElement?.blur());
      await pillRecipient.screenshot({
        path: path.join(artifacts, `kudos-reaction-picker-pills-${width}-${theme}.png`),
      });
      await pillPicker.evaluate(element => { element.open = false; });
      await expect(pillPicker).not.toHaveAttribute("open", "");
      await pillPicker.locator("summary").focus();
      await page.keyboard.press("Enter");
      await expect(pillPicker).toHaveAttribute("open", "");
      const pillFirstOption = pillPicker.locator(".kudos-reaction-option").first();
      await page.keyboard.press("Tab");
      await expect(pillFirstOption).toBeFocused();
      assert.equal(await pillFirstOption.evaluate(option => option.matches(":focus-visible")), true, "keyboard focus should be visible on a reaction");
      await page.keyboard.press("Escape");
      await expect(pillPicker).not.toHaveAttribute("open", "");
      await emptySummary.click();
      await expect(emptyPicker).toHaveAttribute("open", "");
      await page.mouse.click(5, 5);
      await expect(emptyPicker).not.toHaveAttribute("open", "");
    }
  }
  await page.setViewportSize({ width: 1440, height: 1100 });
};

const assertRetroHeaderLayout = async page => {
  const heading = page.locator(".site-retro-title");
  const originalTitle = await heading.textContent();
  const originalTitleAttribute = await heading.getAttribute("title");
  const teamName = page.locator(".site-brand .team-name");
  const originalTeamName = await teamName.textContent();
  const originalTeamNameAttribute = await teamName.getAttribute("title");
  const facilitatorName = page.locator(".retro-facilitator-name");
  const originalFacilitatorName = await facilitatorName.textContent();
  const originalFacilitatorTitle = await facilitatorName.getAttribute("title");
  const minimumTeamNameWidth = 80;
  await page.setViewportSize({ width: 1024, height: 1100 });
  await heading.evaluate(element => {
    const longTitle = "R".repeat(200);
    element.textContent = longTitle;
    element.title = longTitle;
  });
  await teamName.evaluate(element => {
    const longName = "Демо команда с очень длинным названием для проверки обрезки в хлебных крошках";
    element.textContent = longName;
    element.title = longName;
  });
  await facilitatorName.evaluate(element => {
    const longName = "Елена Морозова с исключительно длинным полным именем ведущего ретроспективы";
    element.textContent = longName;
    element.title = longName;
  });
  const styles = await heading.evaluate(element => {
    const headingStyle = getComputedStyle(element);
    const phaseSteps = document.querySelector("#retro-phase-live .phase-steps").getBoundingClientRect();
    const lastPhase = document.querySelector("#retro-phase-live .phase-steps li:last-child").getBoundingClientRect();
    const facilitator = document.querySelector(".retro-facilitator").getBoundingClientRect();
    const leaderName = document.querySelector(".retro-facilitator-name");
    const leaderNameStyle = getComputedStyle(leaderName);
    const leaderNameBox = leaderName.getBoundingClientRect();
    const user = document.querySelector(".site-user-name").getBoundingClientRect();
    const brandLink = document.querySelector(".site-brand .brand").getBoundingClientRect();
    const teamNameElement = document.querySelector(".site-brand .team-name");
    const teamName = teamNameElement.getBoundingClientRect();
    const teamTrigger = (document.querySelector(".team-switcher > summary") ?? teamNameElement).getBoundingClientRect();
    const retroSeparator = document.querySelector(".site-retro-title-separator").getBoundingClientRect();
    const logout = document.querySelector(".site-logout-button").getBoundingClientRect();
    return {
      current: element.getAttribute("aria-current"),
      separator: document.querySelector(".site-retro-title-separator")?.textContent,
      textOverflow: headingStyle.textOverflow,
      whiteSpace: headingStyle.whiteSpace,
      clientWidth: element.clientWidth,
      scrollWidth: element.scrollWidth,
      fontSize: headingStyle.fontSize,
      navFontSize: getComputedStyle(document.querySelector(".site-brand")).fontSize,
      fontWeight: headingStyle.fontWeight,
      phaseCenter: phaseSteps.top + phaseSteps.height / 2,
      facilitatorCenter: facilitator.top + facilitator.height / 2,
      phaseRight: lastPhase.right,
      facilitatorLeft: facilitator.left,
      facilitatorRight: facilitator.right,
      nameRight: leaderNameBox.right,
      nameClientWidth: leaderName.clientWidth,
      nameScrollWidth: leaderName.scrollWidth,
      nameOverflow: leaderNameStyle.textOverflow,
      nameWhiteSpace: leaderNameStyle.whiteSpace,
      nameTitle: leaderName.title,
      teamNameWhiteSpace: getComputedStyle(document.querySelector(".team-name")).whiteSpace,
      teamNameOverflow: getComputedStyle(document.querySelector(".team-name")).textOverflow,
      teamNameClientWidth: document.querySelector(".team-name").clientWidth,
      teamNameScrollWidth: document.querySelector(".team-name").scrollWidth,
      teamNameTitle: document.querySelector(".team-name").title,
      retroTitle: element.title,
      facilitatorLabel: document.querySelector(".retro-facilitator > span:first-child").textContent,
      hasAvatar: document.querySelector(".retro-facilitator .member-avatar") !== null,
      boardHeadingRight: document.querySelector(".board-phase-leader").getBoundingClientRect().right,
      userRight: user.right,
      logoutRight: logout.right,
      brandLinkRight: brandLink.right,
      teamNameLeft: teamTrigger.left,
      teamNameWidth: teamName.width,
      teamNameRight: teamTrigger.right,
      separatorLeft: retroSeparator.left,
      viewportWidth: window.innerWidth,
      boardHeadingHasTitle: document.querySelector(".board-heading h1") !== null,
    };
  });
  assert.equal(styles.current, "page", "retro title should be marked as the current page");
  assert.equal(styles.separator.trim(), "/", "retro title should follow a muted slash separator");
  assert.equal(styles.textOverflow, "ellipsis", "long retro title should use an ellipsis");
  assert.equal(styles.whiteSpace, "nowrap", "retro title should remain on one navigation line");
  assert.equal(styles.retroTitle.length, 200, "the long-title fixture should contain 200 characters");
  assert.ok(styles.scrollWidth > styles.clientWidth, "test title should be shortened at 1024px");
  assert.equal(styles.fontSize, styles.navFontSize, "retro title should use navigation-sized text");
  assert.equal(styles.fontWeight, "700", "retro title should use semibold emphasis");
  assert.ok(Math.abs(styles.phaseCenter - styles.facilitatorCenter) < 2, "phase steps and facilitator should share a centered row");
  assert.ok(styles.phaseRight < styles.facilitatorLeft, "last phase should end left of the facilitator");
  assert.ok(styles.nameScrollWidth > styles.nameClientWidth, "long facilitator name should be shortened");
  assert.equal(styles.nameOverflow, "ellipsis", "facilitator name should truncate with an ellipsis");
  assert.equal(styles.nameWhiteSpace, "nowrap", "facilitator name should stay on one line");
  assert.equal(styles.nameTitle, "Елена Морозова с исключительно длинным полным именем ведущего ретроспективы", "full facilitator name should remain available on hover");
  assert.equal(styles.facilitatorLabel, "Ведёт", "facilitator label should remain visible");
  assert.equal(styles.teamNameWhiteSpace, "nowrap", "team name should remain on one navigation line");
  assert.equal(styles.teamNameOverflow, "ellipsis", "long team name should use an ellipsis");
  assert.ok(styles.teamNameScrollWidth > styles.teamNameClientWidth, "test team name should be shortened at 1024px");
  assert.equal(styles.teamNameTitle, "Демо команда с очень длинным названием для проверки обрезки в хлебных крошках", "full team name should remain available on hover");
  assert.equal(styles.hasAvatar, true, "facilitator avatar should remain visible");
  assert.ok(styles.nameRight <= styles.facilitatorRight && styles.facilitatorRight <= styles.boardHeadingRight, "facilitator name should stay inside the board");
  assert.ok(styles.userRight <= styles.viewportWidth && styles.logoutRight <= styles.viewportWidth, "profile and logout should remain visible");
  assert.ok(styles.brandLinkRight <= styles.teamNameLeft, `team name should not overlap the brand: ${styles.brandLinkRight} > ${styles.teamNameLeft}`);
  assert.ok(styles.teamNameWidth >= minimumTeamNameWidth, `long team name should keep at least ${minimumTeamNameWidth}px at 1024px: ${styles.teamNameWidth}px`);
  assert.ok(styles.teamNameRight <= styles.separatorLeft, `team name should not overlap the retrospective title: ${styles.teamNameRight} > ${styles.separatorLeft}`);
  assert.equal(styles.boardHeadingHasTitle, false, "retro title should not be repeated above the board");
  await page.setViewportSize({ width: 1024, height: 900 });
  await assertNoHorizontalOverflow(page, "board header with long title and facilitator");
  await expect(page.locator('.site-header .site-brand a[href="/retrospectives"]')).toHaveCount(1);
  await expect(page.locator(".site-header .site-nav")).toHaveCount(0);
  for (const theme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: theme });
    await page.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    const headerHeights = [];
    for (const width of [1024, 1400]) {
      await page.setViewportSize({ width, height: 1100 });
      const state = await page.locator(".site-header").evaluate(header => {
        const headerRect = header.getBoundingClientRect();
        const nav = header.querySelector(".site-nav-bar");
        const brand = header.querySelector(".site-brand").getBoundingClientRect();
        const user = header.querySelector(".site-user-nav").getBoundingClientRect();
        const team = header.querySelector(".team-name").getBoundingClientRect();
        const teamBlock = (header.querySelector(".team-switcher > summary") ?? header.querySelector(".site-team-name-item > .team-name")).getBoundingClientRect();
        const separator = header.querySelector(".site-retro-title-separator").getBoundingClientRect();
        const retroTitle = header.querySelector(".site-retro-title").getBoundingClientRect();
        const firstIcon = header.querySelector(".site-user-nav .site-header-icon-link svg, .site-user-nav .privacy-nav-link svg").getBoundingClientRect();
        const logout = header.querySelector(".site-logout-button").getBoundingClientRect();
        const navItems = [...header.querySelectorAll(".site-brand > li, .site-user-nav > li")].map(element => {
          const rect = element.getBoundingClientRect();
          return { left: rect.left, right: rect.right, top: rect.top, bottom: rect.bottom };
        });
        return {
          height: header.getBoundingClientRect().height,
          header: { left: headerRect.left, right: headerRect.right, top: headerRect.top, bottom: headerRect.bottom },
          flexWrap: getComputedStyle(nav).flexWrap,
          brandTop: brand.top,
          userTop: user.top,
          userBottom: user.bottom,
          brandBottom: brand.bottom,
          teamToSeparator: separator.left - teamBlock.right,
          separatorToRetro: retroTitle.left - separator.right,
          teamBlockRight: teamBlock.right,
          separatorLeft: separator.left,
          separatorRight: separator.right,
          retroTitleLeft: retroTitle.left,
          teamWidth: team.width,
          retroTitleWidth: retroTitle.width,
          retroTitleRight: retroTitle.right,
          firstIconLeft: firstIcon.left,
          logoutRight: logout.right,
          viewportWidth: window.innerWidth,
          navItems,
        };
      });
      headerHeights.push(state.height);
      assert.equal(state.flexWrap, "nowrap", `board header must not wrap at ${width}px`);
      assert.ok(Math.abs(state.teamToSeparator - state.separatorToRetro) <= 2, `breadcrumb gaps should match at ${width}px in ${theme} theme: ${state.teamToSeparator}px vs ${state.separatorToRetro}px`);
      assert.ok(state.teamBlockRight <= state.separatorLeft && state.separatorRight <= state.retroTitleLeft, `team, slash and retro title must not overlap at ${width}px in ${theme} theme: ${JSON.stringify(state)}`);
      assert.ok(state.teamWidth >= minimumTeamNameWidth, `team name should keep at least ${minimumTeamNameWidth}px at ${width}px in ${theme} theme: ${state.teamWidth}px`);
      assert.ok(state.retroTitleWidth >= 200, `retro title should keep at least 200px at ${width}px in ${theme} theme: ${state.retroTitleWidth}px`);
      assert.ok(state.retroTitleRight <= state.firstIconLeft, `retro title must end before the first header icon at ${width}px in ${theme} theme: ${JSON.stringify({ titleRight: state.retroTitleRight, iconLeft: state.firstIconLeft })}`);
      assert.ok(state.logoutRight <= state.viewportWidth, `logout link must remain in the viewport at ${width}px in ${theme} theme`);
      for (const item of state.navItems) {
        assert.ok(item.left >= state.header.left && item.right <= state.header.right && item.top >= state.header.top && item.bottom <= state.header.bottom, `header item must stay inside the header at ${width}px in ${theme} theme: ${JSON.stringify({ item, header: state.header })}`);
      }
      const sortedItems = [...state.navItems].sort((left, right) => left.left - right.left);
      for (let index = 1; index < sortedItems.length; index++) {
        assert.ok(sortedItems[index - 1].right <= sortedItems[index].left + 0.5, `header items must not overlap at ${width}px in ${theme} theme: ${JSON.stringify({ previous: sortedItems[index - 1], current: sortedItems[index] })}`);
      }
      assert.ok(Math.abs((state.brandTop + state.brandBottom) / 2 - (state.userTop + state.userBottom) / 2) <= 1, `board header groups should remain vertically aligned at ${width}px`);
      await page.locator(".site-header").screenshot({ path: path.join(artifacts, `header-board-${width}-${theme}.png`) });
    }
    assert.ok(Math.abs(headerHeights[0] - headerHeights[1]) <= 1, `board header height should not jump between widths: ${headerHeights.join(", ")}`);
  }
  const truncatedTitle = await heading.evaluate(element => ({
    clientWidth: element.clientWidth,
    scrollWidth: element.scrollWidth,
    overflow: getComputedStyle(element).textOverflow,
  }));
  assert.ok(truncatedTitle.scrollWidth > truncatedTitle.clientWidth, `long retro title should truncate at 1024px: ${JSON.stringify(truncatedTitle)}`);
  assert.equal(truncatedTitle.overflow, "ellipsis");
  await heading.evaluate((element, title) => { element.textContent = title; }, originalTitle);
  await heading.evaluate((element, title) => { element.title = title; }, originalTitleAttribute);
  await teamName.evaluate((element, name) => { element.textContent = name; }, originalTeamName);
  await teamName.evaluate((element, title) => { element.title = title; }, originalTeamNameAttribute);
  await facilitatorName.evaluate((element, name) => { element.textContent = name; }, originalFacilitatorName);
  await facilitatorName.evaluate((element, title) => { element.title = title; }, originalFacilitatorTitle);
  await page.setViewportSize({ width: 1440, height: 1100 });
};

const assertHeaderStableAcrossWidthsAndThemes = async (page, label, screenshotPrefix = "") => {
  for (const theme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: theme });
    await page.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    const heights = [];
    for (const width of [1024, 1400]) {
      await page.setViewportSize({ width, height: 1100 });
      await assertIconButtonGeometry(page, `${label} ${width}px ${theme}`);
      await page.mouse.move(2, 2);
      await waitForAnimations(page.locator(".site-header-icon-link, .privacy-nav-link, .theme-toggle, .language-toggle-form, .team-switcher > summary"));
      await assertHeaderIconStyles(page, `${label} ${width}px ${theme}`);
      const duplicateHints = await page.locator("[data-hint-title][title]").count();
      assert.equal(duplicateHints, 0, `${label} ${width}px ${theme}: hinted controls must not have a native title`);
      const state = await page.locator(".site-header").evaluate(header => {
        // clientWidth floors fractional CSS pixels; scrollWidth is integral.
        const roundedBoxWidth = element => Math.ceil(element.getBoundingClientRect().width);
        const nav = header.querySelector(".site-nav-bar");
        const logout = header.querySelector(".site-logout-button");
        const logoutIcon = logout?.querySelector("svg");
        const navigationIcon = header.querySelector(".site-header-icon-link:not(.site-logout-button) svg, .privacy-nav-link svg");
        const navigationButton = header.querySelector(".site-header-icon-link:not(.site-logout-button), .privacy-nav-link");
        const avatar = header.querySelector(".site-user-identity .member-avatar");
        const userName = header.querySelector(".site-user-name");
        const brand = header.querySelector(".site-brand").getBoundingClientRect();
        const user = header.querySelector(".site-user-nav").getBoundingClientRect();
        return {
          height: header.getBoundingClientRect().height,
          flexWrap: getComputedStyle(nav).flexWrap,
          brandCenter: brand.top + brand.height / 2,
          userCenter: user.top + user.height / 2,
          logoCurrent: header.querySelector('.site-brand a[href="/retrospectives"]')?.getAttribute("aria-current"),
          retroLinks: header.querySelectorAll('a[href="/retrospectives"]').length,
          language: document.documentElement.lang,
          teamNameWhiteSpace: getComputedStyle(header.querySelector(".team-name")).whiteSpace,
          logout: logout && { width: logout.getBoundingClientRect().width, height: logout.getBoundingClientRect().height, ariaLabel: logout.getAttribute("aria-label"), hasHint: logout.hasAttribute("data-hint-title"), hasNativeTitle: logout.hasAttribute("title") },
          logoutIconWidth: logoutIcon?.getBoundingClientRect().width,
          navIconWidth: navigationIcon?.getBoundingClientRect().width,
          navButtonSize: navigationButton && [navigationButton.getBoundingClientRect().width, navigationButton.getBoundingClientRect().height],
          identityCenters: avatar && userName && logout ? [avatar, userName, logout].map(element => { const rect = element.getBoundingClientRect(); return rect.top + rect.height / 2; }) : [],
          userNameWidth: userName ? roundedBoxWidth(userName) : 0,
          userNameScrollWidth: userName?.scrollWidth,
          userNameToLogoutGap: userName && logout ? logout.getBoundingClientRect().left - userName.getBoundingClientRect().right : null,
        };
      });
      heights.push(state);
      assert.equal(state.flexWrap, "nowrap", `${label} header should not wrap at ${width}px`);
      assert.ok(Math.abs(state.brandCenter - state.userCenter) <= 1, `${label} header groups should align vertically at ${width}px`);
      assert.equal(state.retroLinks, 1, `${label} header should have one link to the retrospective list`);
      assert.equal(state.teamNameWhiteSpace, "nowrap", `${label} team name should not wrap at ${width}px`);
      if (state.logout) {
        assert.deepEqual([state.logout.width, state.logout.height], state.navButtonSize, `${label} logout button should match neighboring header icon buttons`);
        assert.equal(state.logout.ariaLabel, state.language === "en" ? "Sign out" : "Выйти", `${label} logout label should follow the interface language`);
        assert.equal(state.logout.hasHint, true, `${label} logout button should use the shared hint`);
        assert.equal(state.logout.hasNativeTitle, false, `${label} logout button should not have a duplicate native title`);
        assert.equal(state.logoutIconWidth, state.navIconWidth, `${label} logout SVG should match neighboring navigation icons`);
        assert.ok(Math.max(...state.identityCenters) - Math.min(...state.identityCenters) <= 2, `${label} logout button, avatar and name should align vertically: ${JSON.stringify(state.identityCenters)}`);
        assert.ok(state.userNameToLogoutGap >= 8, `${label} should retain spacing before logout: ${state.userNameToLogoutGap}px`);
        assert.ok(state.userNameWidth > 0 && state.userNameScrollWidth <= state.userNameWidth, `${label} username should remain fully visible on pages without a retro breadcrumb: ${JSON.stringify(state)}`);
      }
      if (state.logout && !(await page.locator(".site-retro-title").count())) {
        const userName = page.locator(".site-user-name");
        const originalName = await userName.textContent();
        await userName.evaluate(element => { element.textContent = "Alexandria Montgomery"; });
        const longName = await userName.evaluate(element => ({
          width: Math.ceil(element.getBoundingClientRect().width),
          scrollWidth: element.scrollWidth,
        }));
        assert.ok(longName.width > 0 && longName.scrollWidth <= longName.width, `${label} should leave room for a long username when there is no retro breadcrumb: ${JSON.stringify(longName)}`);
        await userName.evaluate((element, name) => { element.textContent = name; }, originalName);
      }
      if (screenshotPrefix && width === 1024) {
        await page.locator(".site-header").screenshot({ path: path.join(artifacts, `${screenshotPrefix}-${width}-${theme}.png`) });
      }
    }
    assert.ok(Math.abs(heights[0].height - heights[1].height) <= 1, `${label} header height should not jump between widths: ${JSON.stringify(heights)}`);
  }
  await page.setViewportSize({ width: 1440, height: 1100 });
};

const assertTeamBreadcrumbSpacing = async (page, label, hasSwitcher, screenshotPrefix) => {
  await page.locator(".site-brand .team-name").evaluate(element => {
    element.textContent = "Demo Team";
    element.title = "Demo Team";
  });
  for (const theme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: theme });
    await page.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    for (const width of [1024, 1400]) {
      await page.setViewportSize({ width, height: 1100 });
      const geometry = await page.locator(".site-header").evaluate(header => {
        // clientWidth floors fractional CSS pixels; scrollWidth is integral.
        const roundedBoxWidth = element => Math.ceil(element.getBoundingClientRect().width);
        const team = header.querySelector(".team-switcher > summary") ?? header.querySelector(".site-team-name-item > .team-name");
        const separator = header.querySelector(".site-retro-title-separator");
        const retro = header.querySelector(".site-retro-title");
        const user = header.querySelector(".site-user-name");
        const textBounds = element => {
          const range = document.createRange();
          range.selectNodeContents(element);
          const rect = range.getBoundingClientRect();
          return { left: rect.left, right: rect.right };
        };
        const teamRect = team.getBoundingClientRect();
        const separatorRect = separator.getBoundingClientRect();
        const retroText = textBounds(retro);
        return {
          teamGap: separatorRect.left - teamRect.right,
          retroGap: retroText.left - separatorRect.right,
          teamWidth: teamRect.width,
          teamScrollWidth: team.querySelector(".team-name")?.scrollWidth ?? team.scrollWidth,
          teamFitWidth: roundedBoxWidth(team.querySelector(".team-name") ?? team),
          retroScrollWidth: retro.scrollWidth,
          retroFitWidth: roundedBoxWidth(retro),
          userScrollWidth: user.scrollWidth,
          userFitWidth: roundedBoxWidth(user),
          userOverflow: getComputedStyle(user).textOverflow,
          userWhiteSpace: getComputedStyle(user).whiteSpace,
          navWrap: getComputedStyle(header.querySelector(".site-nav-bar")).flexWrap,
        };
      });
      assert.equal(await page.locator(".team-switcher").count(), hasSwitcher ? 1 : 0, `${label}: unexpected number of team switchers`);
      assert.ok(Math.abs(geometry.teamGap - geometry.retroGap) <= 2, `${label} breadcrumb gaps differ at ${width}px in ${theme}: ${JSON.stringify(geometry)}`);
      assert.ok(geometry.teamWidth > 0, `${label}: team name block should have a visible width`);
      assert.ok(geometry.teamScrollWidth <= geometry.teamFitWidth, `${label}: short team name should not be shortened: ${JSON.stringify(geometry)}`);
      assert.ok(geometry.retroScrollWidth <= geometry.retroFitWidth, `${label}: short retro title should not be shortened: ${JSON.stringify(geometry)}`);
      assert.ok(geometry.userScrollWidth <= geometry.userFitWidth, `${label}: short user name should not be shortened: ${JSON.stringify(geometry)}`);
      assert.equal(geometry.userOverflow, "ellipsis", `${label}: user name should keep its truncation style`);
      assert.equal(geometry.userWhiteSpace, "nowrap", `${label}: user name should stay on one line`);
      const userName = page.locator(".site-user-name");
      const originalName = await userName.textContent();
      const originalTitle = await userName.getAttribute("title");
      const longName = "Alexandria Montgomery";
      await userName.evaluate((element, value) => {
        element.textContent = value;
        element.title = value;
      }, longName);
      const longNameGeometry = await userName.evaluate(element => ({
        scrollWidth: element.scrollWidth,
        fitWidth: Math.ceil(element.getBoundingClientRect().width),
        textOverflow: getComputedStyle(element).textOverflow,
        whiteSpace: getComputedStyle(element).whiteSpace,
      }));
      assert.ok(longNameGeometry.scrollWidth > longNameGeometry.fitWidth, `${label}: long user name should be shortened: ${JSON.stringify(longNameGeometry)}`);
      assert.equal(longNameGeometry.textOverflow, "ellipsis", `${label}: long user name should use an ellipsis`);
      assert.equal(longNameGeometry.whiteSpace, "nowrap", `${label}: long user name should stay on one line`);
      await userName.evaluate((element, value) => {
        element.textContent = value.name;
        if (value.title === null) element.removeAttribute("title");
        else element.title = value.title;
      }, { name: originalName, title: originalTitle });
      assert.equal(geometry.navWrap, "nowrap", `${label}: header must remain on one line`);
      await page.locator(".site-header").screenshot({ path: path.join(artifacts, `${screenshotPrefix}-${width}-${theme}.png`) });
    }
  }
};

const assertHeaderItemsShareCenterline = async (page, label) => {
  const geometry = await page.locator(".site-header").evaluate(header => {
    const visible = selector => [...header.querySelectorAll(selector)].filter(element => element.getClientRects().length);
    const centerSelectors = [
      ".site-brand .brand > span",
      ".team-switcher > summary .team-name, .site-team-name-item > .team-name",
      ".team-switcher > summary svg",
      ".site-retro-title-separator",
      ".site-retro-title",
      ".site-user-nav .site-header-icon-link svg",
      ".site-user-nav .privacy-nav-link svg",
      ".site-user-nav .theme-toggle svg",
      ".language-toggle-segment",
      ".site-user-identity .member-avatar",
      ".site-user-name",
    ];
    const gapSelectors = [
      ".site-brand .brand > span",
      ".team-switcher > summary, .site-team-name-item > .team-name",
      ".site-retro-title-separator",
      ".site-retro-title",
      ".site-user-nav .site-header-icon-link svg",
      ".site-user-nav .privacy-nav-link svg",
      ".language-toggle-form",
      ".site-user-nav .theme-toggle svg",
      ".site-user-identity",
    ];
    const boxes = selectors => selectors.flatMap(selector => visible(selector).map(element => {
      const rect = element.getBoundingClientRect();
      return { selector, top: rect.top, bottom: rect.bottom, left: rect.left, right: rect.right, width: rect.width, center: rect.top + rect.height / 2 };
    }));
    const teamText = header.querySelector(".team-switcher > summary .team-name");
    const chevron = header.querySelector(".team-switcher > summary svg");
    const languageForm = header.querySelector(".language-toggle-form");
    const languageStyle = languageForm ? getComputedStyle(languageForm) : null;
    const teamTextRect = teamText?.getBoundingClientRect();
    const chevronRect = chevron?.getBoundingClientRect();
    return {
      centers: boxes(centerSelectors),
      gaps: boxes(gapSelectors).sort((left, right) => left.left - right.left),
      teamChevronGap: teamTextRect && chevronRect ? chevronRect.left - teamTextRect.right : null,
      languageSegmentWidths: visible(".language-toggle-segment").map(element => element.getBoundingClientRect().width),
      languageBorder: languageStyle ? { width: languageStyle.borderTopWidth, style: languageStyle.borderTopStyle, color: languageStyle.borderTopColor } : null,
      userIdentityGaps: (() => {
        const avatar = header.querySelector(".site-user-identity .member-avatar")?.getBoundingClientRect();
        const name = header.querySelector(".site-user-name")?.getBoundingClientRect();
        const logout = header.querySelector(".site-logout-button")?.getBoundingClientRect();
        return { avatarToName: avatar && name ? name.left - avatar.right : null, nameToLogout: name && logout ? logout.left - name.right : null };
      })(),
    };
  });
  const centers = geometry.centers.map(item => item.center);
  assert.ok(centers.length >= 6, `${label}: expected the main header controls, got ${JSON.stringify(geometry.centers)}`);
  assert.ok(Math.max(...centers) - Math.min(...centers) <= 2, `${label}: visible header elements must share a centerline within 2px: ${JSON.stringify(geometry.centers)}`);
  const visibleItems = [...geometry.centers].sort((left, right) => left.left - right.left);
  for (let index = 1; index < visibleItems.length; index++) {
    assert.ok(visibleItems[index - 1].right <= visibleItems[index].left + 0.5, `${label}: visible header elements overlap: ${JSON.stringify([visibleItems[index - 1], visibleItems[index]])}`);
  }
  for (let index = 1; index < geometry.gaps.length; index++) {
    const gap = geometry.gaps[index].left - geometry.gaps[index - 1].right;
    assert.ok(gap >= 8, `${label}: adjacent header elements need at least 8px spacing: ${JSON.stringify({ previous: geometry.gaps[index - 1], current: geometry.gaps[index], gap })}`);
  }
  assert.ok(geometry.teamChevronGap !== null && geometry.teamChevronGap >= 0 && geometry.teamChevronGap <= 8, `${label}: chevron should follow the team name within 8px: ${geometry.teamChevronGap}`);
  assert.ok(geometry.languageSegmentWidths.length === 2 && geometry.languageSegmentWidths.every(width => width >= 28), `${label}: language segments should be at least 28px wide: ${JSON.stringify(geometry.languageSegmentWidths)}`);
  assert.equal(geometry.languageBorder?.width, "1px", `${label}: language switch should keep its frame`);
  assert.equal(geometry.languageBorder?.style, "solid", `${label}: language switch frame should be solid`);
  assert.ok(geometry.languageBorder?.color && geometry.languageBorder.color !== "rgba(0, 0, 0, 0)", `${label}: language switch frame should be visible`);
  for (const [name, gap] of Object.entries(geometry.userIdentityGaps)) {
    assert.ok(gap === null || gap >= 8, `${label}: ${name} spacing should be at least 8px: ${gap}`);
  }
};

const login = async (account, retroTitle = "Спринт 2", expectedPhase = "grouping", role = "participant") => {
  const email = typeof account === "string" ? account : account.email;
  const password = typeof account === "string" ? "VotingE2E-Password-123" : account.password;
  const context = await browser.newContext({ locale: "ru-RU", viewport: { width: 1440, height: 1100 } });
  await context.grantPermissions(["clipboard-read", "clipboard-write"], { origin: baseURL });
  context.setDefaultTimeout(10000);
  context.setDefaultNavigationTimeout(15000);
  await context.tracing.start({ screenshots: true, snapshots: true, sources: true });
  const page = await context.newPage();
  sessions.push({ context, page, email });
  await page.goto(`${baseURL}/login`);
  await expect(page.locator('#email[name="email"]')).toHaveAttribute("type", "email");
  await expect(page.locator('#email[name="email"]')).toHaveAttribute("autocomplete", "username");
  await page.locator("#email").fill(email);
  await page.locator("#password").fill(password);
  await page.getByRole("button", { name: "Войти" }).click();
  try {
    await page.waitForURL(/\/(?:team|teams)(?:\?|$)/);
  } catch (error) {
    const messages = await page.locator('[role="alert"], .form-error, .form-error-message').allTextContents().catch(() => []);
    throw new Error(`login did not reach team selection for ${email} (current URL: ${page.url()}, messages: ${messages.join(" | ") || "none"}): ${error.message}`);
  }
  if (typeof account !== "string") authenticatedAccountEmails.add(account.email);
  const escapedTitle = retroTitle.replaceAll("'", "''");
  if (new URL(page.url()).pathname === "/teams") {
    await expect(page.locator(".site-user-identity, .site-user-name")).toHaveCount(0, "team selection must not show a placeholder user in the header");
    const teamName = execFileSync("sqlite3", [databasePath, `SELECT name FROM teams WHERE id='${e2eTeamID}';`], { encoding: "utf8" }).trim();
    assert.ok(teamName, `the fixture should identify the team for ${retroTitle}`);
    const teamSelect = page.locator("main #member-id");
    const option = teamSelect.locator("option").filter({ hasText: teamName }).first();
    await expect(option).toHaveCount(1);
    await teamSelect.selectOption(await option.getAttribute("value"));
    await page.locator("main form[action='/teams/select']").evaluate(form => form.requestSubmit());
    await expect(page.locator(".site-header .team-name")).toContainText(teamName);
  }
  const retroID = execFileSync("sqlite3", [databasePath, `SELECT id FROM retrospectives WHERE team_id='${e2eTeamID}' AND title='${escapedTitle}' LIMIT 1;`], { encoding: "utf8" }).trim();
  const teamID = execFileSync("sqlite3", [databasePath, `SELECT team_id FROM retrospectives WHERE id='${retroID}';`], { encoding: "utf8" }).trim();
  const phaseBudget = expectedPhase === "collect" || expectedPhase === "grouping" ? "NULL" : "1";
  const resetRollups = expectedPhase === "results" ? "" : `DELETE FROM kudos_vote_totals WHERE retro_id='${retroID}';
    DELETE FROM kudos_reaction_totals WHERE retro_id='${retroID}';
    UPDATE cards SET vote_count=NULL WHERE retro_id='${retroID}';
    UPDATE themes SET vote_count=NULL WHERE retro_id='${retroID}';`;
  execFileSync("sqlite3", [databasePath, `${resetRollups}
    UPDATE retrospectives SET phase='results', votes_per_column=COALESCE(votes_per_column, 1) WHERE team_id='${teamID}' AND id<>'${retroID}' AND phase<>'results';
    UPDATE retrospectives SET phase='${expectedPhase}', votes_per_column=${phaseBudget} WHERE team_id='${teamID}' AND id='${retroID}';`]);
  await page.goto(`${baseURL}/retrospectives`);
  await page.setViewportSize({ width: 1024, height: 900 });
  await assertNoHorizontalOverflow(page, "retrospectives list");
  await page.setViewportSize({ width: 1440, height: 1100 });
  const retroLink = expectedPhase === "results"
    ? page.locator(".retro-table").getByRole("link", { name: retroTitle, exact: true })
    : page.locator(".current-retro-title-link");
  await expect(retroLink).toBeVisible();
  await assertRetroPhaseBadges(page, expectedPhase);
  await retroLink.click();
  await expect(page.locator("#retro-phase-live")).toHaveAttribute("data-phase", expectedPhase);
  await assertCompactBoardButtons(page, `board ${expectedPhase}`);
  await assertPhasePanelAcrossThemes(page, role, expectedPhase);
  await page.setViewportSize({ width: 1024, height: 900 });
  await assertNoHorizontalOverflow(page, `board in ${expectedPhase}`);
  await page.setViewportSize({ width: 1440, height: 1100 });
  return page;
};

const loginDirect = async account => {
  const context = await browser.newContext({ locale: "ru-RU", viewport: { width: 1440, height: 1100 } });
  context.setDefaultTimeout(10000);
  context.setDefaultNavigationTimeout(15000);
  await context.tracing.start({ screenshots: true, snapshots: true, sources: true });
  const page = await context.newPage();
  sessions.push({ context, page, email: account.email });
  await page.goto(`${baseURL}/login`);
  await page.locator("#email").fill(account.email);
  await page.locator("#password").fill(account.password);
  await page.getByRole("button", { name: "Войти" }).click();
  await page.waitForURL(/\/team(?:\?|$)/);
  authenticatedAccountEmails.add(account.email);
  return page;
};

const emailChangeAndRosterNameScenario = async (memberLogins, rosterAdminPage, accountName) => {
  await mkdir(path.join(artifacts, "settings-forms"), { recursive: true });
  const account = memberLogins.get(accountName);
  assert.ok(rosterAdminPage && account?.email, "the fixture needs an administrator and a regular member for profile changes");
  const memberID = execFileSync("sqlite3", [databasePath, `SELECT id FROM team_members WHERE account_id=(SELECT id FROM accounts WHERE email='${account.email}') AND archived_at IS NULL;`], { encoding: "utf8" }).trim();
  assert.ok(memberID, "the profile email fixture should have an active team membership");
  const page = rosterAdminPage;
  const rowSelector = `#roster-member-${memberID}`;

  await page.goto(`${baseURL}/admin/members/${memberID}`);
  const memberProfileForm = page.locator('form[action$="/profile"]');
  await expect(memberProfileForm.getByRole("button", { name: "Сохранить" })).toBeDisabled();
  await memberProfileForm.locator('input[name="display_name"]').fill("Alice Updated E2E");
  await memberProfileForm.locator('input[name="job_title"]').fill("Quality engineer");
  await memberProfileForm.locator('input[name="confluence_user"]').fill("alice.updated");
  await expect(memberProfileForm.getByRole("button", { name: "Сохранить" })).toBeEnabled();
  await memberProfileForm.getByRole("button", { name: "Сохранить" }).click();
  await expect(page.getByRole("status")).toContainText("Данные участника обновлены");
  await expect(page.locator('input[name="display_name"]')).toHaveValue("Alice Updated E2E");
  await expect(page.locator('input[name="job_title"]')).toHaveValue("Quality engineer");
  await expect(page.locator('input[name="confluence_user"]')).toHaveValue("alice.updated");

  for (const theme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: theme });
    await page.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    for (const width of [390, 1024]) {
      await page.setViewportSize({ width, height: 900 });
      await page.goto(`${baseURL}/admin/members`);
      const row = page.locator(rowSelector);
      await expect(row.locator(`a.roster-member-link[href="/admin/members/${memberID}"]`)).toBeVisible();
      await row.locator(`a.roster-member-link[href="/admin/members/${memberID}"]`).click();
      await expect(page).toHaveURL(new RegExp(`/admin/members/${memberID}$`));
      const editForm = page.locator('form[action$="/profile"]');
      await expect(editForm.locator('input[name=display_name]')).toBeVisible();
      await expect(editForm.getByRole("button", { name: "Сохранить" })).toBeVisible();
      if (theme === "light" && width === 390) {
        await editForm.locator('input[name="display_name"]').fill("Alice Error State");
        await editForm.locator('input[name="job_title"]').evaluate(input => input.removeAttribute("maxlength"));
        await editForm.locator('input[name="job_title"]').fill("x".repeat(61));
        await editForm.getByRole("button", { name: "Сохранить" }).click();
        await expect(page.locator('.feedback[role="alert"]')).toContainText("Должность должна содержать не больше 60 символов");
        await expect(editForm.locator('input[name="display_name"]')).toHaveValue("Alice Error State");
        await expect(editForm.locator('input[name="job_title"]')).toHaveValue("x".repeat(61));
        await expect(editForm.locator('input[name="job_title"]')).toHaveAttribute("aria-invalid", "true");
        await expect(editForm.locator('input[name="job_title"]')).toHaveAttribute("aria-describedby", "admin-member-job-title-error");
        await expect(editForm.locator("#admin-member-job-title-error")).toContainText("Должность должна содержать не больше 60 символов");
        await page.screenshot({ path: path.join(artifacts, "settings-forms-member-validation-light-390.png"), fullPage: false });
        await page.setViewportSize({ width: 1024, height: 900 });
        await page.screenshot({ path: path.join(artifacts, "settings-forms-member-validation-light-1024.png"), fullPage: true });
        await editForm.locator('input[name="display_name"]').fill("Alice Updated E2E");
        await editForm.locator('input[name="job_title"]').fill("Quality engineer");
        await editForm.getByRole("button", { name: "Сохранить" }).click();
        await expect(page.getByRole("status")).toContainText("Данные участника обновлены");
        await page.setViewportSize({ width, height: 900 });
      }
      await page.screenshot({ path: path.join(artifacts, `settings-forms-member-${width}-${theme}.png`), fullPage: width !== 390 });
    }
  }

  const profilePage = await loginDirect(account);
  await profilePage.goto(`${baseURL}/profile`);
  await profilePage.locator('#profile-about').fill("Writes clear notes and likes small, reliable changes.");
  await profilePage.locator('.profile-about-form button[type="submit"]').click();
  await expect(profilePage.getByRole("status")).toContainText("Сведения «О себе» обновлены");
  await profilePage.locator('#profile-about').evaluate(textarea => textarea.removeAttribute("maxlength"));
  await profilePage.locator('#profile-about').fill("x".repeat(201));
  await profilePage.locator('.profile-about-form button[type="submit"]').click();
  await expect(profilePage.locator('.feedback[role="alert"]')).toContainText("Текст «О себе» должен содержать не больше 200 символов");
  await expect(profilePage.locator('#profile-about')).toHaveValue("x".repeat(201));
  await expect(profilePage.locator('#profile-about')).toHaveAttribute("aria-invalid", "true");
  await expect(profilePage.locator('#profile-about')).toHaveAttribute("aria-describedby", "profile-about-error");
  await expect(profilePage.locator("#profile-about-error")).toContainText("Текст «О себе» должен содержать не больше 200 символов");
  await profilePage.emulateMedia({ colorScheme: "light" });
  await profilePage.evaluate(() => { localStorage.setItem("kudoretro-theme", "light"); document.documentElement.dataset.theme = "light"; });
  await profilePage.setViewportSize({ width: 390, height: 900 });
  await profilePage.screenshot({ path: path.join(artifacts, "settings-forms-profile-validation-light-390.png"), fullPage: false });
  await profilePage.setViewportSize({ width: 1024, height: 900 });
  await profilePage.screenshot({ path: path.join(artifacts, "settings-forms-profile-validation-light-1024.png"), fullPage: true });
  await expect(profilePage.locator('.profile-about-form label')).toHaveClass(/profile-field-label/);
  await profilePage.locator('#profile-about').fill("Writes clear notes and likes small, reliable changes.");
  await profilePage.locator('.profile-about-form button[type="submit"]').click();
  await expect(profilePage.getByRole("status")).toContainText("Сведения «О себе» обновлены");
  await expect(profilePage.locator('form[action="/profile/email"]')).toBeVisible();
  for (const theme of ["light", "dark"]) {
    await profilePage.emulateMedia({ colorScheme: theme });
    await profilePage.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    for (const width of [390, 1024]) {
      await profilePage.setViewportSize({ width, height: 900 });
      await profilePage.locator(".profile-avatar-picker").hover();
      await profilePage.screenshot({ path: path.join(artifacts, `settings-forms-profile-${width}-${theme}.png`), fullPage: width !== 390 });
      await expect(profilePage.locator("#profile-job-title")).toContainText("Quality engineer");
      await expect(profilePage.locator("#profile-about")).toHaveValue("Writes clear notes and likes small, reliable changes.");
      const aboutLayout = await profilePage.locator(".profile-about-form").evaluate(form => {
        const textarea = form.querySelector("textarea").getBoundingClientRect();
        const save = form.querySelector("button[type=submit]").getBoundingClientRect();
        const labelStyles = [...document.querySelectorAll(".profile-field-label")].map(fieldLabel => {
          const style = getComputedStyle(fieldLabel);
          return { fontSize: style.fontSize, color: style.color, fontWeight: style.fontWeight };
        });
        const submitHeights = [...document.querySelectorAll(".profile-card .form-actions button[type=submit]")].filter(button => button.getClientRects().length > 0).map(button => button.getBoundingClientRect().height);
        return { labelClass: form.querySelector("label").className, labelStyles, textarea: { top: textarea.top, bottom: textarea.bottom, left: textarea.left, right: textarea.right }, save: { top: save.top, left: save.left }, submitHeights };
      });
      assert.match(aboutLayout.labelClass, /profile-field-label/);
      assert.ok(aboutLayout.labelStyles.every(style => JSON.stringify(style) === JSON.stringify(aboutLayout.labelStyles[0])), `profile field labels should share one size, color, and weight: ${JSON.stringify(aboutLayout.labelStyles)}`);
      assert.ok(aboutLayout.save.top >= aboutLayout.textarea.bottom, `about save button should sit below the full-width field: ${JSON.stringify(aboutLayout)}`);
      assert.ok(Math.abs(aboutLayout.save.left - aboutLayout.textarea.left) <= 1, `about save button should align with the left edge of the field: ${JSON.stringify(aboutLayout)}`);
      assert.ok(aboutLayout.submitHeights.length >= 2 && Math.max(...aboutLayout.submitHeights) - Math.min(...aboutLayout.submitHeights) <= 1, `visible profile form buttons should share one size: ${JSON.stringify(aboutLayout.submitHeights)}`);
    }
  }

  let activeRetroID = execFileSync("sqlite3", [databasePath, `SELECT id FROM retrospectives WHERE team_id='${e2eTeamID}' AND phase <> 'results' ORDER BY created_at DESC LIMIT 1;`], { encoding: "utf8" }).trim();
  if (!activeRetroID) {
    await page.goto(`${baseURL}/retrospectives/new`);
    await page.locator("#title").fill(`Member profile card ${Date.now()}`);
    await page.locator("#facilitator").selectOption(memberID);
    await page.locator('#new-retro-form button[type="submit"]').click();
    await expect(page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "collect");
    activeRetroID = new URL(page.url()).pathname.split("/").at(-1);
  }
  if (activeRetroID) {
    execFileSync("sqlite3", [databasePath, `UPDATE retrospectives SET facilitator_member_id='${memberID}' WHERE id='${activeRetroID}';`]);
    for (const theme of ["light", "dark"]) {
      await profilePage.emulateMedia({ colorScheme: theme });
      await profilePage.evaluate(selectedTheme => {
        localStorage.setItem("kudoretro-theme", selectedTheme);
        document.documentElement.dataset.theme = selectedTheme;
      }, theme);
      await profilePage.setViewportSize({ width: 1024, height: 900 });
      await profilePage.goto(`${baseURL}/retrospectives/${activeRetroID}`);
      const profileTrigger = profilePage.locator(".retro-facilitator .member-profile-trigger").first();
      await expect(profileTrigger).toBeVisible();
      await profileTrigger.hover();
      await expect(profilePage.locator("#control-hint")).toBeVisible({ timeout: 300 });
      await expect(profilePage.locator("#control-hint")).toContainText("Quality engineer");
      await expect(profilePage.locator("#control-hint")).toContainText("Writes clear notes");
      await profilePage.screenshot({ path: path.join(artifacts, `member-profile-card-board-1024-${theme}.png`), fullPage: true });
      await profilePage.keyboard.press("Escape");
      await expect(profilePage.locator("#control-hint")).toBeHidden();
      await profilePage.locator("body").click({ position: { x: 2, y: 2 } });
      for (let tab = 0; tab < 20; tab++) {
        if (await profilePage.evaluate(() => document.activeElement?.classList.contains("member-profile-trigger"))) break;
        await profilePage.keyboard.press("Tab");
      }
      await expect(profileTrigger).toBeFocused();
      await expect(profilePage.locator("#control-hint")).toBeVisible({ timeout: 300 });
      await profilePage.keyboard.press("Escape");
      await expect(profilePage.locator("#control-hint")).toBeHidden();
    }
  }
  await page.goto(`${baseURL}/admin/members/${memberID}`);
  const clearAboutButton = page.locator('form[action$="/about/clear"] button[type="submit"]');
  await expect(clearAboutButton).toBeVisible();
  page.once("dialog", dialog => dialog.accept());
  await clearAboutButton.click();
  await expect(page.getByRole("status")).toContainText("Сведения «О себе» очищены");

  await profilePage.goto(`${baseURL}/profile`);
  await profilePage.setViewportSize({ width: 1400, height: 900 });
  const emailForm = profilePage.locator('form[action="/profile/email"]');
  const changedEmail = account.email.replace("@", ".changed@");
  await emailForm.locator('[name="new_email"]').fill(changedEmail);
  await emailForm.locator('[name="current_password"]').fill(account.password);
  const requestedAt = Date.now() - 1000;
  await emailForm.getByRole("button").click();
  await expect(profilePage.getByRole("status")).toContainText("Проверьте новый адрес");
  const confirmationLink = await waitForEmailChangeLink(changedEmail, requestedAt);
  await profilePage.goto(confirmationLink);
	await expect(profilePage.getByRole("heading", { name: "Подтверждение нового email" })).toBeVisible();
	await expect(profilePage.getByText(`${changedEmail[0]}***@${changedEmail.split("@")[1]}`)).toBeVisible();
	for (const theme of ["light", "dark"]) {
	  await profilePage.emulateMedia({ colorScheme: theme });
	  await profilePage.evaluate(selectedTheme => {
	    localStorage.setItem("kudoretro-theme", selectedTheme);
	    document.documentElement.dataset.theme = selectedTheme;
	  }, theme);
	  for (const width of [1024, 1400]) {
	    await profilePage.setViewportSize({ width, height: 900 });
	    await profilePage.goto(confirmationLink);
	    await expect(profilePage.getByRole("button", { name: "Подтвердить" })).toBeVisible();
	    await profilePage.screenshot({ path: path.join(artifacts, `profile-email-confirm-${width}-${theme}.png`), fullPage: true });
	  }
	}
	await profilePage.goto(confirmationLink);
	await profilePage.getByRole("button", { name: "Подтвердить" }).click();
  await expect(profilePage).toHaveURL(/\/login\?message=email-updated/);
  await profilePage.locator("#email").fill(changedEmail);
  await profilePage.locator("#password").fill(account.password);
  await profilePage.getByRole("button", { name: "Войти" }).click();
  await profilePage.waitForURL(/\/team(?:\?|$)/);
  if (passwordResetAccountEmails.delete(account.email)) passwordResetAccountEmails.add(changedEmail);
  account.email = changedEmail;
  authenticatedAccountEmails.add(changedEmail);
};

const sharedFormValidationScenario = async (memberLogins, page) => {
  const retroInfo = execFileSync("sqlite3", [databasePath, `SELECT retro.id || '|' || accounts.email
    FROM retrospectives retro
    JOIN team_members ON team_members.id = retro.facilitator_member_id
    JOIN accounts ON accounts.id = team_members.account_id
    WHERE retro.team_id='${e2eTeamID}' AND EXISTS (SELECT 1 FROM action_items WHERE team_id='${e2eTeamID}' AND retro_id=retro.id)
    ORDER BY retro.created_at DESC LIMIT 1;`], { encoding: "utf8" }).trim();
  const [retroID, email] = retroInfo.split("|");
  const account = [...memberLogins.values()].find(value => value.email === email);
  assert.ok(retroID && account, "the fixture should identify a facilitator account with action items");
  execFileSync("sqlite3", [databasePath, `UPDATE retrospectives SET phase='results', votes_per_column=COALESCE(votes_per_column, 1) WHERE team_id='${e2eTeamID}';
    UPDATE retrospectives SET phase='discussion' WHERE team_id='${e2eTeamID}' AND id='${retroID}';`]);
  const commonMessage = "Проверьте данные формы и попробуйте ещё раз.";

  const boardResponse = await page.goto(`${baseURL}/retrospectives/${retroID}`);
  const actionItemsTab = page.locator('#tab-action-items');
  assert.equal(await actionItemsTab.count(), 1, `discussion board should render its action items tab: ${JSON.stringify({ status: boardResponse?.status(), url: page.url(), retroID, facilitatorEmail: email, pageText: (await page.locator("main").textContent())?.slice(0, 400) })}`);
  await actionItemsTab.click();
  const completionForm = page.locator(".action-item-completion-form:visible").first();
  await expect(completionForm).toBeVisible();
  const completed = completionForm.locator('input[type="checkbox"]');
  const originalCompleted = await completed.isChecked();
  await completionForm.locator('input[name="action_item_id"]').evaluate(field => field.remove());
  // Ошибка ответа возвращает прежнее состояние чекбокса сразу после change.
  await completed.click({ force: true });
  await expect(completionForm.locator(".action-item-completion-error")).toHaveText(commonMessage);
  assert.equal(await completed.isChecked(), originalCompleted, "a rejected status update should restore the previous checkbox state");

  await page.locator("#tab-action-items").click();
  const actionForm = page.locator(".action-item-create-form");
  await actionForm.locator('textarea[name="body"]').evaluate(field => field.removeAttribute("name"));
  await actionForm.evaluate(form => form.requestSubmit());
  await expect(page.locator("#form-error-message")).toHaveText(commonMessage);

  await page.goto(`${baseURL}/profile`);
  const emailForm = page.locator('form[action="/profile/email"]');
  await emailForm.locator('input[name="new_email"]').evaluate(field => {
    field.removeAttribute("name");
    field.removeAttribute("required");
  });
  await emailForm.locator('input[name="current_password"]').fill(account.password);
  await emailForm.locator('button[type="submit"]').click();
  await expect(page.locator("body")).toContainText(commonMessage);
};

const assertActionItemsHeaderDoesNotOverlap = async (page, label) => {
  const overlap = await page.evaluate(() => {
    const link = document.querySelector(".site-action-items-link");
    const target = link?.parentElement;
    if (!link || !target) return ["missing action items link"];
    const rect = target.getBoundingClientRect();
    return [...document.querySelectorAll(".site-user-nav > li")]
      .filter(item => item !== target && item.getClientRects().length > 0)
      .filter(item => {
        const other = item.getBoundingClientRect();
        return rect.left < other.right && rect.right > other.left && rect.top < other.bottom && rect.bottom > other.top;
      })
      .map(item => item.textContent.trim());
  });
  assert.deepEqual(overlap, [], `${label}: action items link does not overlap another header item`);
  const icon = await page.locator(".site-action-items-link").evaluate(link => ({
    label: link.getAttribute("aria-label"),
    title: link.getAttribute("data-hint-title"),
    svgWidth: link.querySelector("svg")?.getBoundingClientRect().width,
    svgHeight: link.querySelector("svg")?.getBoundingClientRect().height,
  }));
  assert.equal(icon.label, "Договорённости", `${label}: action items link has an accessible name`);
  assert.equal(icon.title, "Договорённости", `${label}: action items link has a tooltip`);
  assert.equal(icon.svgWidth, 20, `${label}: action items icon is 20px wide`);
  assert.equal(icon.svgHeight, 20, `${label}: action items icon is 20px high`);
  if (await page.locator('.site-action-items-link[aria-current="page"]').count()) {
    const activeColor = await page.locator(".site-action-items-link").evaluate(link => getComputedStyle(link).color);
    const mutedColor = await page.evaluate(() => {
      const probe = document.createElement("span");
      probe.style.color = "var(--pico-muted-color)";
      document.body.append(probe);
      const color = getComputedStyle(probe).color;
      probe.remove();
      return color;
    });
    assert.notEqual(activeColor, mutedColor, `${label}: current action items link uses an accent color`);
  }
  const memberLink = page.locator('.site-user-nav a[href="/admin/members"]');
  if (await memberLink.count()) {
    await expect(memberLink).toHaveAttribute("aria-label", "Участники");
    await expect(memberLink).toHaveAttribute("data-hint-title", "Участники");
    assert.equal(await memberLink.locator("svg").evaluate(svg => svg.getBoundingClientRect().width), 20, `${label}: members icon is 20px wide`);
    if (await memberLink.getAttribute("aria-current") === "page") {
      const activeColor = await memberLink.evaluate(link => getComputedStyle(link).color);
      const mutedColor = await page.evaluate(() => {
        const probe = document.createElement("span");
        probe.style.color = "var(--pico-muted-color)";
        document.body.append(probe);
        const color = getComputedStyle(probe).color;
        probe.remove();
        return color;
      });
      assert.notEqual(activeColor, mutedColor, `${label}: current members link uses an accent color`);
    }
  }
};

const assertLightFormControlBackgrounds = async (page, label) => {
  const darkControls = await page.evaluate(() => {
    const controls = [...document.querySelectorAll('select, textarea, input:not([type="hidden"],[type="range"],[type="file"],[type="submit"],[type="button"],[type="reset"])')]
      .filter(element => element.getClientRects().length > 0 && getComputedStyle(element).visibility !== "hidden")
      .filter(element => !["checkbox", "radio"].includes(element.type) || !element.checked);
    const compositeBackground = element => {
      const ancestors = [];
      for (let node = element; node; node = node.parentElement) ancestors.push(node);
      let color = [255, 255, 255];
      for (const node of ancestors.reverse()) {
        const channels = getComputedStyle(node).backgroundColor.match(/[\d.]+/g)?.map(Number);
        if (!channels || channels.length < 3) continue;
        const alpha = channels.length > 3 ? channels[3] : 1;
        color = channels.slice(0, 3).map((channel, index) => channel * alpha + color[index] * (1 - alpha));
      }
      const linear = color.map(channel => {
        const value = channel / 255;
        return value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4;
      });
      return { rgb: color.map(Math.round), luminance: linear[0] * 0.2126 + linear[1] * 0.7152 + linear[2] * 0.0722 };
    };
    return controls.flatMap(element => {
      const background = compositeBackground(element);
      if (background.luminance >= 0.75) return [];
      return [{
        control: element.id || element.name || element.getAttribute("aria-label") || element.tagName.toLowerCase(),
        background: getComputedStyle(element).backgroundColor,
        effectiveBackground: background,
        transition: getComputedStyle(element).transition,
      }];
    });
  });
  assert.deepEqual(darkControls, [], `${label}: visible fields should retain a light effective background`);
};

const colorsMatchWithinRounding = (actual, expected) => {
  const actualChannels = actual.match(/[\d.]+/g)?.map(Number);
  const expectedChannels = expected.match(/[\d.]+/g)?.map(Number);
  return Boolean(actualChannels && expectedChannels && actualChannels.length === expectedChannels.length && actualChannels.every((channel, index) => Math.abs(channel - expectedChannels[index]) <= 1));
};

const waitForActionItemCheckboxTheme = async (page, theme, label) => {
  const checkbox = page.locator('.action-item-completion-form input[type="checkbox"]:not(:checked)').first();
  await expect(checkbox).toBeVisible();
  await expect.poll(async () => checkbox.evaluate(element => {
    const root = getComputedStyle(document.documentElement);
    const actual = getComputedStyle(element).backgroundColor.match(/[\d.]+/g)?.map(Number);
    const expected = root.getPropertyValue("--pico-form-element-background-color").match(/[\d.]+/g)?.map(Number);
    return Boolean(actual && expected && actual.length === expected.length && actual.every((channel, index) => Math.abs(channel - expected[index]) <= 1));
  }), { message: `${label}: action item checkbox should use the settled ${theme} Pico colors` }).toBe(true);
};

const assertActionItemsFilterTabs = async (page, label) => {
  const nav = page.locator("#team-action-items-list .board-tab-list--links");
  await expect(nav.locator("a.board-tab")).toHaveCount(3);
  await expect(nav.locator("button, a.primary, a.secondary, a.button, a[role=button]")).toHaveCount(0);
  const itemsByStatus = new Map();
  const counts = new Map();
  for (const status of ["open", "done", "all"]) {
    const link = nav.locator(`a[href="/action-items?status=${status}"]`);
    await link.click();
    await expect(link).toHaveAttribute("aria-current", "page");
    const count = Number((await link.locator(".board-tab-count").textContent()).trim());
    const items = await page.locator("#team-action-items-list .team-action-item-list > li").evaluateAll(elements => elements.map(element => element.querySelector('input[name="action_item_id"]')?.value).filter(Boolean));
    assert.equal(count, items.length, `${label}: ${status} tab badge should match the visible list`);
    counts.set(status, count);
    itemsByStatus.set(status, new Set(items));
  }
  const openItems = itemsByStatus.get("open");
  const doneItems = itemsByStatus.get("done");
  const allItems = itemsByStatus.get("all");
  assert.equal(openItems.size + doneItems.size, allItems.size, `${label}: changing filters should divide the list into open and completed items`);
  assert.ok([...openItems].every(id => allItems.has(id)), `${label}: open items should be present in the all filter`);
  assert.ok([...doneItems].every(id => allItems.has(id)), `${label}: completed items should be present in the all filter`);
  await nav.locator('a[href="/action-items?status=open"]').click();
  await expect(nav.locator('a[href="/action-items?status=open"]')).toHaveAttribute("aria-current", "page");
  return counts;
};

const teamActionItemsScenario = async (memberLogins, adminBoard) => {
  const participantEmail = execFileSync("sqlite3", [databasePath, `SELECT a.email
    FROM team_members m JOIN accounts a ON a.id=m.account_id
    WHERE m.team_id='${e2eTeamID}' AND m.archived_at IS NULL AND m.is_admin=0
      AND NOT EXISTS (SELECT 1 FROM retrospectives r WHERE r.team_id=m.team_id AND r.facilitator_member_id=m.id AND r.phase <> 'results')
      AND NOT EXISTS (SELECT 1 FROM action_items ai WHERE ai.team_id=m.team_id AND ai.responsible_member_id=m.id AND ai.completed=0)
    ORDER BY m.position, m.id LIMIT 1;`], { encoding: "utf8" }).trim();
  const participantAccount = [...memberLogins.values()].find(account => account.email === participantEmail);
  assert.ok(adminBoard && participantAccount, "the fixture needs an admin session and a regular participant");
  execFileSync("sqlite3", [databasePath, `UPDATE retrospectives SET phase='results', votes_per_column=COALESCE(votes_per_column, 1);
    UPDATE retrospectives SET phase='grouping', votes_per_column=NULL WHERE id='${teamActionItemsFixture.currentRetroID}';`]);
  const currentRetroURL = `${baseURL}/retrospectives/${teamActionItemsFixture.currentRetroID}`;
  const participantBoard = await loginDirect(participantAccount);
  const teamPage = await adminBoard.context().newPage();
  await adminBoard.goto(currentRetroURL);
  await participantBoard.goto(currentRetroURL);
  await expect(adminBoard.locator("#retro-phase-live")).toHaveAttribute("data-phase", "grouping");
  await expect(participantBoard.locator("#retro-phase-live")).toHaveAttribute("data-phase", "grouping");
  await expect(adminBoard.locator(".phase-open-action-items-toggle, #phase-open-action-items-popup")).toHaveCount(0);
  await expect(participantBoard.locator(".phase-open-action-items-toggle, #phase-open-action-items-popup")).toHaveCount(0);

  await teamPage.goto(`${baseURL}/action-items`);
  await participantBoard.goto(`${baseURL}/action-items`);
  await expect(teamPage.locator('.site-action-items-link[aria-current="page"]')).toBeVisible();
  await expect(teamPage.locator(".team-action-item-retro-group").filter({ hasText: "Review deployment checklist" }).first()).toBeVisible();
  assert.ok(await teamPage.locator(".team-action-item-retro-group").count() > 1, "team action items are grouped by retrospective");
  await mkdir(artifacts, { recursive: true });
  for (const theme of ["light", "dark"]) {
    await teamPage.emulateMedia({ colorScheme: theme });
    await teamPage.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    await adminBoard.emulateMedia({ colorScheme: theme });
    await adminBoard.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    await participantBoard.emulateMedia({ colorScheme: theme });
    await participantBoard.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    for (const width of [1024, 1400]) {
      await teamPage.setViewportSize({ width, height: 900 });
      await participantBoard.setViewportSize({ width, height: 900 });
      await expect.poll(() => teamPage.evaluate(() => getComputedStyle(document.documentElement).colorScheme)).toBe(theme);
      if (theme === "light") await assertLightFormControlBackgrounds(teamPage, `team action items ${width}px`);
      await waitForActionItemCheckboxTheme(teamPage, theme, `team list ${width}px`);
      const activeCheckbox = teamPage.locator('.team-action-item-list input[type="checkbox"]:not(:disabled)').first();
      assert.ok(await activeCheckbox.count(), `admin should have an active action item checkbox at ${width}px ${theme}`);
      const activeCheckboxStyle = await assertControlContrast(teamPage, activeCheckbox, `active team action item checkbox ${width}px ${theme}`);
      const disabledCheckbox = participantBoard.locator('.team-action-item-list input[type="checkbox"]:disabled').first();
      assert.ok(await disabledCheckbox.count(), `participant should have a disabled action item checkbox at ${width}px ${theme}`);
      await assertControlContrast(participantBoard, disabledCheckbox, `disabled team action item checkbox ${width}px ${theme}`, { activeBorder: activeCheckboxStyle.border });
      const filterCounts = await assertActionItemsFilterTabs(teamPage, `team action items ${width}px ${theme}`);
      const checkboxStyle = await teamPage.locator('.team-action-item-list input[type="checkbox"]').first().evaluate(element => ({
        background: getComputedStyle(element).backgroundColor,
        colorScheme: getComputedStyle(element).colorScheme,
        formBackground: getComputedStyle(document.documentElement).getPropertyValue("--pico-form-element-background-color").trim(),
        disabled: element.disabled,
      }));
      assert.equal(checkboxStyle.colorScheme, theme, `team action item checkbox uses the ${theme} color scheme`);
      assert.equal(checkboxStyle.disabled, false, `admin can toggle team action item status: ${JSON.stringify(checkboxStyle)}`);
      assert.ok(colorsMatchWithinRounding(checkboxStyle.background, checkboxStyle.formBackground), `team action item checkbox uses Pico form background: ${JSON.stringify(checkboxStyle)}`);
      assert.ok(filterCounts.get("all") >= filterCounts.get("open") && filterCounts.get("all") >= filterCounts.get("done"), `filter counts should include each subset: ${JSON.stringify(Object.fromEntries(filterCounts))}`);
      await assertActionItemsHeaderDoesNotOverlap(teamPage, `team action items ${width}px ${theme}`);
      await adminBoard.setViewportSize({ width, height: 900 });
      await assertActionItemsHeaderDoesNotOverlap(adminBoard, `board ${width}px ${theme}`);
      if (theme === "light") await assertLightFormControlBackgrounds(adminBoard, `action items board ${width}px`);
      await assertCompactBoardButtons(adminBoard, `action items phase header ${theme} ${width}px`);
      await teamPage.screenshot({ path: path.join(artifacts, `team-action-items-${width}-${theme}.png`), fullPage: true });
      await teamPage.screenshot({ path: path.join(artifacts, `issue127-action-items-can-toggle-${width}-${theme}.png`), fullPage: true });
      await participantBoard.screenshot({ path: path.join(artifacts, `issue127-action-items-cannot-toggle-${width}-${theme}.png`), fullPage: true });
      for (const route of ["/retrospectives", "/profile", "/admin/members", "/retrospectives/new"]) {
        await teamPage.goto(`${baseURL}${route}`);
        await assertActionItemsHeaderDoesNotOverlap(teamPage, `${route} ${width}px ${theme}`);
        if (theme === "light") await assertLightFormControlBackgrounds(teamPage, `${route} ${width}px`);
        if (route === "/admin/members") await teamPage.screenshot({ path: path.join(artifacts, `issue127-members-${width}-${theme}.png`), fullPage: true });
        if (route === "/profile") await teamPage.screenshot({ path: path.join(artifacts, `issue127-profile-${width}-${theme}.png`), fullPage: true });
      }
      await teamPage.goto(`${baseURL}/action-items`);
    }
  }
  const firstItem = teamPage.locator(`.team-action-item-list input[name="action_item_id"][value="${teamActionItemsFixture.itemIDs[0]}"]`);
  const openBeforeToggle = Number((await teamPage.locator('.team-action-item-filters a[href="/action-items?status=open"] .board-tab-count').textContent()).trim());
  const doneBeforeToggle = Number((await teamPage.locator('.team-action-item-filters a[href="/action-items?status=done"] .board-tab-count').textContent()).trim());
  const allBeforeToggle = Number((await teamPage.locator('.team-action-item-filters a[href="/action-items?status=all"] .board-tab-count').textContent()).trim());
  await firstItem.locator("xpath=..//input[@type='checkbox']").check();
  await expect(teamPage.locator(`.team-action-item-list input[name="action_item_id"][value="${teamActionItemsFixture.itemIDs[0]}"]`)).toHaveCount(0);
  await expect(teamPage.locator('.team-action-item-filters a[href="/action-items?status=open"] .board-tab-count')).toHaveText(String(openBeforeToggle - 1));
  await expect(teamPage.locator('.team-action-item-filters a[href="/action-items?status=done"] .board-tab-count')).toHaveText(String(doneBeforeToggle + 1));
  await expect(teamPage.locator('.team-action-item-filters a[href="/action-items?status=all"] .board-tab-count')).toHaveText(String(allBeforeToggle));

  await teamPage.goto(`${baseURL}/action-items?status=done`);
  const completedTeamItem = teamPage.locator(`.team-action-item-list input[name="action_item_id"][value="${teamActionItemsFixture.itemIDs[0]}"]`);
  const completedTeamCheckbox = completedTeamItem.locator("xpath=..//input[@type='checkbox']");
  await expect(completedTeamCheckbox).toBeChecked();
  await expect(teamPage.locator('.team-action-item-filters a[href="/action-items?status=open"] .board-tab-count')).toHaveText(String(openBeforeToggle - 1));
  await expect(teamPage.locator('.team-action-item-filters a[href="/action-items?status=done"] .board-tab-count')).toHaveText(String(doneBeforeToggle + 1));
  for (const theme of ["light", "dark"]) {
    await teamPage.emulateMedia({ colorScheme: theme });
    await teamPage.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    for (const width of [1024, 1400]) {
      await teamPage.setViewportSize({ width, height: 900 });
      await expect(completedTeamCheckbox).toBeChecked();
      await waitForAnimations(completedTeamCheckbox);
      await assertCheckedActionItemCheckbox(completedTeamCheckbox, `checked action item checkbox ${width}px ${theme}`);
      await teamPage.screenshot({ path: path.join(artifacts, `issue127-action-items-checked-${width}-${theme}.png`), fullPage: true });
    }
  }
  await teamPage.route("**/action-items/toggle", route => route.abort());
  await completedTeamCheckbox.uncheck();
  await expect(completedTeamCheckbox).toBeChecked();
  await expect(completedTeamItem.locator("xpath=ancestor::form").locator(".action-item-completion-error")).toHaveText("Не удалось сохранить. Обновите страницу и попробуйте ещё раз.");
  await teamPage.unroute("**/action-items/toggle");
  await completedTeamCheckbox.uncheck();
  await expect(teamPage.locator(`.team-action-item-list input[name="action_item_id"][value="${teamActionItemsFixture.itemIDs[0]}"]`)).toHaveCount(0);
  await expect(teamPage.locator('.team-action-item-filters a[href="/action-items?status=open"] .board-tab-count')).toHaveText(String(openBeforeToggle));
  await expect(teamPage.locator('.team-action-item-filters a[href="/action-items?status=done"] .board-tab-count')).toHaveText(String(doneBeforeToggle));
  await teamPage.goto(`${baseURL}/action-items?status=open`);
  await teamPage.reload();
  await expect(teamPage.locator(`.team-action-item-list input[name="action_item_id"][value="${teamActionItemsFixture.itemIDs[0]}"]`)).toHaveCount(1);
  await expect(teamPage.locator(`.team-action-item-list input[name="action_item_id"][value="${teamActionItemsFixture.itemIDs[0]}"]`).locator("xpath=..//input[@type='checkbox']")).not.toBeChecked();
  await expect(teamPage.locator('.team-action-item-filters a[href="/action-items?status=open"] .board-tab-count')).toHaveText(String(openBeforeToggle));
  await expect(teamPage.locator('.team-action-item-filters a[href="/action-items?status=done"] .board-tab-count')).toHaveText(String(doneBeforeToggle));
  await expect(teamPage.locator('.team-action-item-filters a[href="/action-items?status=all"] .board-tab-count')).toHaveText(String(allBeforeToggle));

  await adminBoard.keyboard.press("Escape");
  await participantBoard.keyboard.press("Escape");
  await participantBoard.goto(currentRetroURL);

  await adminBoard.locator("#voting-budget").selectOption("1");
  adminBoard.once("dialog", dialog => dialog.accept());
  await adminBoard.getByRole("button", { name: "Начать голосование" }).click();
  await expect(adminBoard.locator("#retro-phase-live")).toHaveAttribute("data-phase", "voting", { timeout: 20000 });
  await expect(participantBoard.locator("#retro-phase-live")).toHaveAttribute("data-phase", "voting", { timeout: 20000 });
  adminBoard.once("dialog", dialog => dialog.accept());
  await adminBoard.getByRole("button", { name: "Завершить голосование" }).click();
  await expect(adminBoard.locator("#retro-phase-live")).toHaveAttribute("data-phase", "discussion", { timeout: 20000 });
  await expect(participantBoard.locator("#retro-phase-live")).toHaveAttribute("data-phase", "discussion", { timeout: 20000 });
  await adminBoard.locator("#tab-action-items").click();
  await participantBoard.locator("#tab-action-items").click();
  await expect(adminBoard.locator(".retro-previous-action-items li").filter({ hasText: "Review alert thresholds" })).toBeVisible();
  await expect(participantBoard.locator(".retro-previous-action-items li").filter({ hasText: "Review alert thresholds" }).locator("input[type=checkbox]")).toBeDisabled();
  for (const theme of ["light", "dark"]) {
    await adminBoard.emulateMedia({ colorScheme: theme });
    await adminBoard.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    for (const width of [1024, 1400]) {
      await adminBoard.setViewportSize({ width, height: 900 });
      await waitForActionItemCheckboxTheme(adminBoard, theme, `previous retros ${width}px`);
      await adminBoard.screenshot({ path: path.join(artifacts, `team-action-items-previous-retros-${width}-${theme}.png`), fullPage: true });
    }
  }

  const newActionText = `Track action item export ${Date.now()}`;
  await adminBoard.locator(".action-item-create-form textarea").fill(newActionText);
  await adminBoard.locator(".action-item-create-form textarea").press("Control+Enter");
  const currentItem = adminBoard.locator(".retro-action-item-list > li").filter({ hasText: newActionText });
  await expect(currentItem).toBeVisible({ timeout: 20000 });
  await currentItem.locator('.action-item-completion-form input[type="checkbox"]').check();
  await expect(currentItem.locator('.action-item-completion-form input[type="checkbox"]')).toBeChecked();
  adminBoard.once("dialog", dialog => dialog.accept());
  await adminBoard.getByRole("button", { name: "Завершить обсуждение" }).click();
  await expect(adminBoard.locator("#retro-phase-live")).toHaveAttribute("data-phase", "results", { timeout: 20000 });
  const exported = await adminBoard.request.get(`${currentRetroURL}/export.md`);
  assert.equal(exported.status(), 200);
  assert.ok((await exported.text()).includes(`[x] ${newActionText}`), "completed action items are exported as a Markdown task list");
};

const seededRoleForRetro = (account, retroTitle) => {
  const email = account.email.replaceAll("'", "''");
  const title = retroTitle.replaceAll("'", "''");
  const role = execFileSync("sqlite3", [databasePath, `SELECT CASE WHEN member.is_admin = 1 THEN 'admin' WHEN member.id = retro.facilitator_member_id THEN 'facilitator' ELSE 'participant' END
    FROM accounts
    JOIN team_members AS member ON member.account_id = accounts.id
    JOIN retrospectives AS retro ON retro.title = '${title}' AND retro.team_id = '${e2eTeamID}'
    WHERE accounts.email = '${email}' AND member.archived_at IS NULL
    LIMIT 1;`], { encoding: "utf8" }).trim();
  assert.ok(["admin", "facilitator", "participant"].includes(role), `could not determine seeded role for ${email}`);
  return role;
};

const assertNoHorizontalOverflow = async (page, label) => {
  await assertHintSourcesHaveBoxes(page, label);
  const state = await page.evaluate(() => {
    const scrollStrips = ["#retro-phase-live", ".board-tab-list"]
      .map(selector => {
        const element = document.querySelector(selector);
        if (!element) return null;
        const style = getComputedStyle(element);
        return {
          selector,
          clientWidth: element.clientWidth,
          scrollWidth: element.scrollWidth,
          overflowX: style.overflowX,
        };
      })
      .filter(Boolean);
    const offenders = [...document.body.querySelectorAll("*")]
      .filter(element => {
        const bounds = element.getBoundingClientRect();
        return bounds.width > 0 && bounds.right > window.innerWidth + 1;
      })
      .filter(element => !element.closest("[hidden]"))
      .map(element => ({
        tag: element.tagName.toLowerCase(),
        className: typeof element.className === "string" ? element.className : "",
        id: element.id,
        right: Math.round(element.getBoundingClientRect().right),
        overflowX: getComputedStyle(element).overflowX,
      }))
      .slice(0, 12);
    return {
      scrollWidth: document.documentElement.scrollWidth,
      innerWidth: window.innerWidth,
      scrollStrips,
      offenders,
    };
  });
  assert.ok(state.scrollWidth <= state.innerWidth, `${label} overflows horizontally: ${JSON.stringify(state)}`);
  for (const strip of state.scrollStrips) {
    if (strip.scrollWidth > strip.clientWidth) {
      assert.ok(["auto", "scroll"].includes(strip.overflowX), `${label} ${strip.selector} content does not scroll: ${JSON.stringify(strip)}`);
    }
  }
};

const assertHintSourcesHaveBoxes = async (page, label) => {
  const invalid = await page.locator("[data-hint-title]:visible").evaluateAll(elements => elements.flatMap(element => {
    const bounds = element.getBoundingClientRect();
    return bounds.width > 0 && bounds.height > 0 ? [] : [{ key: element.dataset.hintKey, title: element.dataset.hintTitle, tag: element.tagName, className: element.className }];
  }));
  assert.deepEqual(invalid, [], `${label}: visible hint sources must have a non-zero box`);
};

const assertSelectedBoardTabMatchesPanel = async page => {
  await page.mouse.move(0, 0);
  const state = await page.evaluate(() => {
    const selected = document.querySelector('#board-tab-list [role="tab"][aria-selected="true"]');
    const visible = document.querySelector('.board-tab-panel:not([hidden])');
    return {
      selectedTab: selected?.id ?? "",
      selectedPanel: selected?.getAttribute("aria-controls") ?? "",
      visiblePanel: visible?.id ?? "",
      visibleLabel: visible?.getAttribute("aria-labelledby") ?? "",
      tabs: [...document.querySelectorAll('#board-tab-list [role="tab"]')].map(tab => ({
        id: tab.id,
        selected: tab.getAttribute("aria-selected"),
        borderBottomColor: getComputedStyle(tab).borderBottomColor,
      })),
    };
  });
  assert.ok(state.selectedTab, `no selected board tab: ${JSON.stringify(state)}`);
  assert.equal(state.tabs.filter(tab => tab.selected === "true").length, 1, `board must have exactly one selected tab: ${JSON.stringify(state)}`);
  assert.equal(state.selectedPanel, state.visiblePanel, `selected tab and visible panel differ: ${JSON.stringify(state)}`);
  assert.equal(state.visibleLabel, state.selectedTab, `visible panel label and selected tab differ: ${JSON.stringify(state)}`);
  const selectedColor = state.tabs.find(tab => tab.selected === "true")?.borderBottomColor;
  assert.ok(selectedColor && selectedColor !== "rgba(0, 0, 0, 0)", `selected tab has no underline: ${JSON.stringify(state)}`);
  assert.ok(state.tabs.every(tab => tab.selected === "true" || tab.borderBottomColor !== selectedColor), `unselected tab shares the selected underline: ${JSON.stringify(state)}`);
};

const assertCompactBoardButtons = async (page, label) => {
  await assertIconButtonGeometry(page, label);
  const wideButtons = await page.locator("#retro-live button:visible").evaluateAll(buttons => buttons.flatMap(button => {
    if (button.matches(".recipient-combobox-trigger") || button.closest(".phase-transition-form")) return [];
    const container = button.closest(".board-column-live, .board-theme, .board-card, .kudos-recipient, .retro-action-items, .board-tab-list, .phase-panel, .retro-facilitator")
      ?? button.closest("[role='group']")
      ?? button.parentElement;
    if (!container) return [];
    const buttonBounds = button.getBoundingClientRect();
    const containerBounds = container.getBoundingClientRect();
    if (!containerBounds.width || buttonBounds.width <= containerBounds.width * 0.6) return [];
    return [{
      label: button.getAttribute("aria-label") || button.textContent.trim(),
      className: button.className,
      buttonWidth: Math.round(buttonBounds.width),
      containerWidth: Math.round(containerBounds.width),
    }];
  }));
  assert.deepEqual(wideButtons, [], `${label}: action buttons should not fill their containers; exceptions are phase transition buttons and recipient selectors`);
  const duplicateHints = await page.locator("[data-hint-title][title]").evaluateAll(elements => elements.map(element => element.outerHTML));
  assert.deepEqual(duplicateHints, [], `${label}: hinted controls must not also show a native title tooltip`);
};

const assertHintVisible = async (page, locator, label, screenshotPath) => {
  const started = performance.now();
  await locator.hover();
  const tooltip = page.locator("#control-hint");
  await expect(tooltip).toBeVisible({ timeout: 300 });
  assert.ok(performance.now() - started <= 300, `${label}: hint took longer than 300ms`);
  const state = await locator.evaluate(element => {
    const tip = document.querySelector("#control-hint");
    const bounds = tip.getBoundingClientRect();
    const source = element.getBoundingClientRect();
    return {
      hasNativeTitle: element.hasAttribute("title"),
      described: element.getAttribute("aria-describedby") === "control-hint",
      title: tip.querySelector(".control-hint-title").textContent,
      text: tip.querySelector(".control-hint-text").textContent,
      inside: bounds.left >= 0 && bounds.right <= innerWidth && bounds.top >= 0 && bounds.bottom <= innerHeight,
      adjacentVertically: Math.abs(bounds.bottom - source.top) <= 12 || Math.abs(bounds.top - source.bottom) <= 12,
      alignedHorizontally: bounds.left < source.right && bounds.right > source.left || bounds.left <= 8 || bounds.right >= innerWidth - 8,
      fontSize: Number.parseFloat(getComputedStyle(tip).fontSize),
    };
  });
  assert.equal(state.hasNativeTitle, false, `${label}: native title tooltip duplicates the hint`);
  assert.equal(state.described, true, `${label}: source should reference the visible tooltip`);
  assert.ok(state.title && state.text, `${label}: hint should have a title and explanation`);
  assert.ok(state.inside, `${label}: tooltip extends outside the viewport`);
  assert.ok(state.adjacentVertically, `${label}: tooltip is not vertically adjacent to its source`);
  assert.ok(state.alignedHorizontally, `${label}: tooltip is not horizontally aligned with its source`);
  assert.ok(state.fontSize >= 13, `${label}: tooltip text is smaller than 13px`);
  if (screenshotPath) await page.screenshot({ path: screenshotPath });
  return tooltip;
};

const assertIconButtonGeometry = async (page, label) => {
  const violations = await page.evaluate(() => [...document.querySelectorAll(".owned-icon-button, .phase-icon-button, .compact-icon-link, .board-theme-title-save, .board-vote-controls button, .kudos-vote-control button, .kudos-reaction-picker > summary, .team-switcher > summary, .group-card-actions button") ]
    .filter(button => button.getClientRects().length > 0 && button.querySelector(":scope > svg"))
    .flatMap(button => {
      const svg = button.querySelector(":scope > svg");
      const buttonBounds = button.getBoundingClientRect();
      const iconBounds = svg.getBoundingClientRect();
      const style = getComputedStyle(button);
      const gaps = {
        left: iconBounds.left - buttonBounds.left - parseFloat(style.borderLeftWidth),
        right: buttonBounds.right - iconBounds.right - parseFloat(style.borderRightWidth),
        top: iconBounds.top - buttonBounds.top - parseFloat(style.borderTopWidth),
        bottom: buttonBounds.bottom - iconBounds.bottom - parseFloat(style.borderBottomWidth),
      };
      const width = iconBounds.width;
      const height = iconBounds.height;
      if (width <= 18 && height <= 18 && Object.values(gaps).every(gap => gap >= 5)) return [];
      return [{
        label: button.getAttribute("aria-label") || button.title || button.textContent.trim(),
        buttonSize: [Math.round(buttonBounds.width * 10) / 10, Math.round(buttonBounds.height * 10) / 10],
        width: Math.round(width * 10) / 10,
        height: Math.round(height * 10) / 10,
        padding: style.padding,
        display: style.display,
        gaps: Object.fromEntries(Object.entries(gaps).map(([side, gap]) => [side, Math.round(gap * 10) / 10])),
      }];
    }));
  assert.deepEqual(violations, [], `${label}: icon buttons need SVGs <=18px with >=5px clearance from each border`);
  await assertHintSourcesHaveBoxes(page, label);
};

const assertHeaderIconStyles = async (page, label) => {
  const styles = await page.locator(".site-header").evaluate(header => {
    const root = getComputedStyle(document.documentElement);
    const resolveColor = value => {
      const probe = document.createElement("span");
      probe.style.color = value;
      document.body.append(probe);
      const color = getComputedStyle(probe).color;
      probe.remove();
      return color;
    };
    const resolveBorder = value => {
      const probe = document.createElement("span");
      probe.style.borderColor = value;
      probe.style.borderStyle = "solid";
      document.body.append(probe);
      const color = getComputedStyle(probe).borderTopColor;
      probe.remove();
      return color;
    };
    const selectors = [".site-header-icon-link", ".privacy-nav-link", ".theme-toggle"];
    const icons = selectors.flatMap(selector => [...header.querySelectorAll(selector)].map(element => {
      const style = getComputedStyle(element);
      const localVariables = getComputedStyle(element);
      const icon = [...element.querySelectorAll("svg")].find(candidate => candidate.getClientRects().length > 0);
      const iconStyle = icon && getComputedStyle(icon);
      const expectedColor = resolveColor(element.matches('[aria-current="page"]') ? localVariables.getPropertyValue("--pico-primary").trim() : localVariables.getPropertyValue("--pico-muted-color").trim());
      const colorDelta = style.color.match(/[\d.]+/g).slice(0, 3).map(Number).reduce((largest, channel, index) => Math.max(largest, Math.abs(channel - Number(expectedColor.match(/[\d.]+/g)[index]))), 0);
      return {
        selector,
        width: element.getBoundingClientRect().width,
        height: element.getBoundingClientRect().height,
        borderWidth: style.borderTopWidth,
        borderColor: style.borderTopColor,
        background: style.backgroundColor,
        color: style.color,
        expectedColor,
        colorDelta,
        iconWidth: icon?.getBoundingClientRect().width,
        iconHeight: icon?.getBoundingClientRect().height,
        iconStrokeWidth: iconStyle?.strokeWidth,
      };
    }));
    const language = header.querySelector(".language-toggle-form");
    const switcher = header.querySelector(".team-switcher > summary");
    return {
      rem: Number.parseFloat(root.fontSize),
      icons,
      language: language && {
        height: language.getBoundingClientRect().height,
        borderWidth: getComputedStyle(language).borderTopWidth,
        borderColor: getComputedStyle(language).borderTopColor,
        expectedBorder: resolveBorder(root.getPropertyValue("--language-toggle-border").trim()),
        segments: [...language.querySelectorAll(".language-toggle-segment")].map(segment => ({ width: segment.getBoundingClientRect().width, background: getComputedStyle(segment).backgroundColor })),
      },
      switcher: switcher && {
        borderWidth: getComputedStyle(switcher).borderTopWidth,
        background: getComputedStyle(switcher).backgroundColor,
        color: getComputedStyle(switcher).color,
        expectedColor: resolveColor(root.getPropertyValue("--pico-muted-color").trim()),
        iconWidth: switcher.querySelector("svg")?.getBoundingClientRect().width,
      },
    };
  });
  assert.ok(styles.icons.length >= 2, `${label}: header icon links should be present`);
  for (const icon of styles.icons) {
    assert.equal(icon.width, styles.rem * 1.75, `${label}: ${icon.selector} keeps its 1.75rem header width`);
    assert.equal(icon.height, styles.rem * 1.75, `${label}: ${icon.selector} keeps its 1.75rem header height`);
    assert.equal(icon.borderWidth, "0px", `${label}: ${icon.selector} keeps its borderless header style`);
    assert.equal(icon.background, "rgba(0, 0, 0, 0)", `${label}: ${icon.selector} keeps its transparent header background`);
    assert.ok(icon.colorDelta <= 5, `${label}: ${icon.selector} keeps its Pico header color (delta ${icon.colorDelta}, ${icon.color} vs ${icon.expectedColor})`);
    assert.equal(icon.iconWidth, 20, `${label}: ${icon.selector} keeps its 20px icon`);
    assert.equal(icon.iconHeight, 20, `${label}: ${icon.selector} keeps its 20px icon`);
    assert.equal(icon.iconStrokeWidth, "1.8px", `${label}: ${icon.selector} keeps its header stroke`);
  }
  if (styles.language) {
    assert.equal(styles.language.height, styles.rem * 1.75, `${label}: language toggle keeps its 1.75rem header height`);
    assert.equal(styles.language.borderWidth, "1px", `${label}: language toggle keeps its border`);
    assert.equal(styles.language.borderColor, styles.language.expectedBorder, `${label}: language toggle keeps its theme border color`);
    assert.ok(styles.language.segments.every(segment => segment.width === styles.rem * 2), `${label}: language toggle segments keep their 2rem width`);
  }
  if (styles.switcher) {
    assert.equal(styles.switcher.borderWidth, "0px", `${label}: team switcher keeps its borderless style`);
    assert.equal(styles.switcher.background, "rgba(0, 0, 0, 0)", `${label}: team switcher keeps its transparent background`);
    assert.equal(styles.switcher.color, styles.switcher.expectedColor, `${label}: team switcher keeps its Pico header color`);
    assert.equal(styles.switcher.iconWidth, 16, `${label}: team switcher keeps its 16px chevron`);
  }
};

const assertControlContrast = async (page, locator, label, expectedDisabled) => {
  await page.mouse.move(2, 2);
  await waitForAnimations(locator);
  const metrics = await locator.evaluate(element => {
    const parse = value => {
      const channels = value.match(/[\d.]+/g)?.map(Number) ?? [];
      const alpha = channels.length > 3 ? channels[3] : 1;
      const [red, green, blue] = channels.slice(0, 3).map(channel => {
        channel /= 255;
        return channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4;
      });
      return { luminance: red * 0.2126 + green * 0.7152 + blue * 0.0722, alpha };
    };
    const style = getComputedStyle(element);
    const svg = element.matches("input[type=checkbox]") ? null : element.querySelector("svg");
    const path = svg?.querySelector("path, circle, rect, polygon");
    const pathStyle = path && getComputedStyle(path);
    const foreground = pathStyle?.stroke && pathStyle.stroke !== "none" ? pathStyle.stroke : pathStyle?.fill && pathStyle.fill !== "none" ? pathStyle.fill : style.color;
    const border = style.borderTopColor;
    let backgroundElement = element;
    let background = getComputedStyle(backgroundElement).backgroundColor;
    while (parse(background).alpha < 1 && backgroundElement.parentElement) {
      backgroundElement = backgroundElement.parentElement;
      background = getComputedStyle(backgroundElement).backgroundColor;
    }
    const backgroundLuminance = parse(background).luminance;
    const iconLuminance = parse(foreground).luminance;
    const borderLuminance = parse(border).luminance;
    const lighterIcon = [iconLuminance, backgroundLuminance].sort((left, right) => right - left);
    const lighterBorder = [borderLuminance, backgroundLuminance].sort((left, right) => right - left);
    return {
      iconContrast: (lighterIcon[0] + 0.05) / (lighterIcon[1] + 0.05),
      borderContrast: (lighterBorder[0] + 0.05) / (lighterBorder[1] + 0.05),
      iconWidth: svg?.getBoundingClientRect().width ?? element.getBoundingClientRect().width,
      iconHeight: svg?.getBoundingClientRect().height ?? element.getBoundingClientRect().height,
      border: style.borderTopColor,
      iconColor: foreground,
      iconColorVariable: style.getPropertyValue("--icon-button-color"),
      isHovered: element.matches(":hover"),
      isCheckbox: element.matches("input[type=checkbox]"),
      opacity: style.opacity,
      cursor: style.cursor,
      disabled: element.disabled ?? false,
      background,
    };
  });
  if (expectedDisabled === undefined || !expectedDisabled) {
    assert.ok(metrics.borderContrast >= 3, `${label}: control border contrast is below 3:1: ${JSON.stringify(metrics)}`);
    if (!metrics.isCheckbox) assert.ok(metrics.iconContrast >= 3, `${label}: icon contrast is below 3:1: ${JSON.stringify(metrics)}`);
  } else {
    assert.equal(metrics.disabled, true, `${label}: checkbox should be disabled`);
    assert.equal(metrics.cursor, "not-allowed", `${label}: disabled checkbox should show an unavailable cursor`);
    assert.ok(metrics.opacity < 1 || metrics.border !== expectedDisabled.activeBorder, `${label}: disabled checkbox should look different from an active checkbox: ${JSON.stringify(metrics)}`);
    assert.ok(metrics.iconWidth > 0 && metrics.iconHeight > 0, `${label}: disabled checkbox should remain visible`);
  }
  return metrics;
};

const assertCheckedActionItemCheckbox = async (checkbox, label) => {
  const colors = await checkbox.evaluate(element => ({
    checked: element.checked,
    border: getComputedStyle(element).borderTopColor,
    accent: getComputedStyle(document.documentElement).getPropertyValue("--pico-primary-background").trim(),
  }));
  assert.equal(colors.checked, true, `${label}: checkbox should be checked`);
  const accent = await checkbox.evaluate((element, value) => {
    const probe = document.createElement("span");
    probe.style.backgroundColor = value;
    document.body.append(probe);
    const resolved = getComputedStyle(probe).backgroundColor;
    probe.remove();
    return resolved;
  }, colors.accent);
  assert.equal(colors.border, accent, `${label}: checked checkbox border should match its accent fill (${JSON.stringify(colors)})`);
};

const assertPhasePanelAcrossThemes = async (page, role, phase) => {
  const expectedStep = { collect: 0, grouping: 1, voting: 2, discussion: 3, results: 4 }[phase];
  for (const theme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: theme });
    await page.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    for (const width of [1024, 1400]) {
      await page.setViewportSize({ width, height: 900 });
      const stepState = await page.locator("#retro-phase-live .phase-steps li").evaluateAll(items => items.map(item => ({
        className: item.className,
        current: item.getAttribute("aria-current"),
        number: item.querySelector(".phase-step-number")?.textContent.trim() ?? "",
        check: item.querySelector(".phase-step-check")?.textContent.trim() ?? "",
      })));
      assert.equal(stepState.filter(step => step.current === "step").length, 1, `${role} ${phase}: exactly one phase should be current`);
      assert.equal(stepState[expectedStep].current, "step", `${role} ${phase}: current phase should expose aria-current=step`);
      for (let index = 0; index < stepState.length; index++) {
        const step = stepState[index];
        if (index < expectedStep) {
          assert.match(step.className, /is-done/, `${role} ${phase}: earlier step ${index + 1} should be complete`);
          assert.equal(step.check, "✓", `${role} ${phase}: completed step ${index + 1} should show a check`);
          assert.equal(step.number, "", `${role} ${phase}: completed step should not show a number`);
        } else {
          assert.equal(step.number, String(index + 1), `${role} ${phase}: current and future steps should show their number`);
          assert.equal(step.check, "", `${role} ${phase}: current and future steps should not show a check`);
          assert.match(step.className, index === expectedStep ? /is-current/ : /is-future/);
        }
      }
      await waitForAnimations(page.locator("#retro-live .owned-icon-button, #retro-live .phase-icon-button, #retro-live .board-vote-controls button, #retro-live .kudos-vote-control button, #retro-live .kudos-reaction-picker > summary, #retro-live .group-card-actions button"));
      if (theme === "light") await assertLightFormControlBackgrounds(page, `${role} ${phase} board ${width}px`);
      await assertIconButtonGeometry(page, `${role} ${phase} ${width}px ${theme}`);
      if (phase === "collect") {
        const addButton = page.locator(".column-entry .owned-icon-button").first();
        if (await addButton.count()) await assertControlContrast(page, addButton, `${role} collection add ${width}px ${theme}`);
        const editButton = page.locator(".owned-entry-edit-actions .owned-icon-button").first();
        if (await editButton.count()) await assertControlContrast(page, editButton, `${role} card edit ${width}px ${theme}`);
      }
      await page.locator("#retro-live").screenshot({ path: path.join(artifacts, `issue127-board-${phase}-${role}-${width}-${theme}.png`) });
      const panel = page.locator("#retro-board-action");
      await expect(panel).toBeVisible();
      const compactHeaderButtons = await page.evaluate(() => [...document.querySelectorAll(".board-heading button:not([role='tab']), .board-heading [role='button'], #board-tab-row button:not([role='tab']):not([data-results-export]), #board-tab-row [role='button']")].filter(button => button.getClientRects().length > 0 && getComputedStyle(button).visibility !== "hidden").map(button => {
        const bounds = button.getBoundingClientRect();
        const transition = button.matches(".phase-transition-form button.primary");
        const container = button.closest("#retro-board-action, #board-tab-row, .board-phase-leader");
        const containerBounds = container.getBoundingClientRect();
        return {
          label: button.getAttribute("aria-label") || button.textContent.trim(),
          height: bounds.height,
          maxHeight: transition ? 36 : 32,
          contained: bounds.top >= containerBounds.top && bounds.bottom <= containerBounds.bottom,
        };
      }));
      for (const button of compactHeaderButtons) {
        assert.ok(button.height <= button.maxHeight, `${role} ${phase} ${width}px ${theme}: ${button.label} is ${button.height}px high`);
        assert.ok(button.contained, `${role} ${phase} ${width}px ${theme}: ${button.label} extends beyond its container`);
      }
      if (phase === "results") {
        await expect(panel.locator(".phase-panel-status")).toContainText("договорённост");
        await expect(panel.locator(".phase-panel-status")).toContainText("выполнено:");
        const panelHeight = await panel.evaluate(element => element.getBoundingClientRect().height);
        assert.ok(Math.abs(panelHeight - 48) <= 1, `${role} results ${width}px ${theme}: phase panel should keep a 48px slot`);
        if (width === 1024) await panel.screenshot({ path: path.join(artifacts, `phase-panel-results-${role}-1024-${theme}.png`) });
        await expect(page.locator("#results-tab-actions")).toBeVisible();
        if (role === "admin") {
          const buttonStyles = await page.evaluate(() => {
            const plus = document.querySelector("#results-tab-actions .next-retro-action");
            const exportButton = document.querySelector("#results-tab-actions .results-export-menu > summary");
            const read = element => {
              const bounds = element.getBoundingClientRect();
              const style = getComputedStyle(element);
              const icon = element.querySelector("svg").getBoundingClientRect();
              return {
                width: bounds.width,
                height: bounds.height,
                centerY: bounds.top + bounds.height / 2,
                borderWidth: style.borderTopWidth,
                borderStyle: style.borderTopStyle,
                borderColor: style.borderTopColor,
                borderRadius: style.borderTopLeftRadius,
                background: style.backgroundColor,
                color: style.color,
                iconWidth: icon.width,
                iconHeight: icon.height,
              };
            };
            return { plus: read(plus), exportButton: read(exportButton) };
          });
          assert.deepEqual(buttonStyles.exportButton, buttonStyles.plus, `${role} ${width}px ${theme}: Export trigger should match the new retro button`);
        }
        assert.equal(await page.locator("#retro-board-action button.primary:visible").count(), 0, `${role} results should not show a primary action`);
        await assertNoHorizontalOverflow(page, `results tab actions for ${role} at ${width}px in ${theme} theme`);
        continue;
      }
      if (phase === "voting" && role === "admin") {
        const progressHint = page.locator("#retro-board-action .phase-panel-status");
        const screenshotPath = width === 1024
          ? path.join(artifacts, `control-hint-voting-progress-${width}-${theme}.png`)
          : undefined;
        await assertHintVisible(page, progressHint, `${role} voting progress ${width}px ${theme}`, screenshotPath);
        await page.mouse.move(2, 2);
        await expect(page.locator("#control-hint")).toBeHidden();
        const voteButton = page.locator(".board-vote-controls button:visible").first();
        await voteButton.evaluate(element => element.focus({ focusVisible: true }));
        await expect(page.locator("#control-hint")).toBeVisible({ timeout: 300 });
        assert.equal(await voteButton.getAttribute("aria-describedby"), "control-hint", `${role} vote button focus should be associated with the hint`);
        await voteButton.evaluate(element => element.blur());
        await expect(page.locator("#control-hint")).toBeHidden();
      }
      const state = await page.evaluate(() => {
        const panel = document.querySelector("#retro-board-action");
        const state = panel.querySelector(".phase-panel-state");
        const status = panel.querySelector(".phase-panel-status");
        const actions = panel.querySelector(".phase-panel-actions");
        const panelBounds = panel.getBoundingClientRect();
        const stateBounds = state.getBoundingClientRect();
        const actionsBounds = actions.getBoundingClientRect();
        return {
          height: panelBounds.height,
          width: panelBounds.width,
          scrollWidth: panel.scrollWidth,
          clientWidth: panel.clientWidth,
          documentWidth: document.documentElement.scrollWidth,
          viewportWidth: window.innerWidth,
          stateTop: stateBounds.top,
          stateHeight: stateBounds.height,
          actionsTop: actionsBounds.top,
          actionsHeight: actionsBounds.height,
          nowrap: [...panel.querySelectorAll(".phase-panel-status, .phase-panel-counts, .voting-budget-label, .voting-done-label, .phase-voting-action-button")].every(element => getComputedStyle(element).whiteSpace === "nowrap"),
          statusClipped: status.scrollWidth > status.clientWidth,
        };
      });
      assert.ok(state.height <= 48, `${role} ${phase} ${width}px ${theme}: phase panel is ${state.height}px tall`);
      assert.ok(Math.abs(state.height - 48) <= 1, `${role} ${phase} ${width}px ${theme}: phase panel should keep a 48px slot`);
      assert.equal(state.scrollWidth, state.clientWidth, `${role} ${phase} ${width}px ${theme}: phase panel has horizontal overflow`);
      assert.ok(state.documentWidth <= state.viewportWidth, `${role} ${phase} ${width}px ${theme}: page has horizontal overflow`);
      assert.ok(state.nowrap, `${role} ${phase} ${width}px ${theme}: phase panel text wraps`);
      assert.equal(state.statusClipped, false, `${role} ${phase} ${width}px ${theme}: phase status text is clipped`);
      assert.ok(Math.abs((state.stateTop + state.stateHeight / 2) - (state.actionsTop + state.actionsHeight / 2)) <= 1, `${role} ${phase} ${width}px ${theme}: phase state and actions are not vertically aligned`);
      const key = `${role}-${width}-${theme}`;
      const previous = phasePanelHeights.get(key);
      if (previous !== undefined) assert.ok(Math.abs(previous - state.height) <= 1, `${role} ${phase} panel height changed at ${width}px ${theme}`);
      phasePanelHeights.set(key, state.height);

      const expectedPrimaryCount = role === "participant" ? 0 : 1;
      assert.equal(await page.locator("#retro-board-action button.primary:visible").count(), expectedPrimaryCount, `${role} ${phase} should show ${expectedPrimaryCount} primary phase action(s): ${await page.locator("#retro-board-action").evaluate(element => element?.outerHTML)}`);
      const focusStyles = await panel.locator("button:visible, select:visible").evaluateAll(elements => elements.map(element => {
        element.focus({ focusVisible: true });
        const style = getComputedStyle(element);
        const bounds = element.getBoundingClientRect();
        const panelBounds = element.closest(".phase-panel").getBoundingClientRect();
        return {
          focusVisible: element.matches(":focus-visible"),
          boxShadow: style.boxShadow,
          contained: bounds.left >= panelBounds.left && bounds.right <= panelBounds.right && bounds.top >= panelBounds.top && bounds.bottom <= panelBounds.bottom,
        };
      }));
      for (const focus of focusStyles) {
        assert.ok(focus.focusVisible, `${role} ${phase} ${width}px ${theme}: keyboard focus is not visible`);
        assert.match(focus.boxShadow, /inset/, `${role} ${phase} ${width}px ${theme}: focus frame should stay inside the phase panel`);
        assert.ok(focus.contained, `${role} ${phase} ${width}px ${theme}: focused control leaves the panel`);
      }
    }
  }
  await page.emulateMedia({ colorScheme: null });
  await page.setViewportSize({ width: 1440, height: 1100 });
};

const capturePhasePanel = async (page, role, phase) => {
  await mkdir(artifacts, { recursive: true });
  for (const theme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: theme });
    await page.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    await page.setViewportSize({ width: 1024, height: 900 });
    await page.locator(".board-heading").screenshot({ path: path.join(artifacts, `phase-panel-${phase}-${role}-1024-${theme}.png`) });
  }
  await page.emulateMedia({ colorScheme: null });
  await page.setViewportSize({ width: 1440, height: 1100 });
};

const assertStickyHeaderAfterScroll = async (page, role, phase) => {
  for (const viewport of [{ width: 1024, height: 768 }, { width: 1440, height: 900 }]) {
    await page.setViewportSize(viewport);
    await expect(page.locator("#board-sticky-header")).toHaveCSS("position", "sticky");
    await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
    await page.waitForFunction(() => document.querySelector("#board-sticky-header")?.classList.contains("is-stuck"));
    const geometry = await page.locator("#board-sticky-header").evaluate(header => {
      const bounds = header.getBoundingClientRect();
      const style = getComputedStyle(header);
      const background = style.backgroundColor.match(/[\d.]+/g)?.map(Number) ?? [];
      return {
        top: bounds.top,
        bottom: bounds.bottom,
        height: bounds.height,
        backgroundAlpha: background.length === 4 ? background[3] : 1,
        shadow: style.boxShadow,
        borderColor: style.borderBottomColor,
        scrollY: window.scrollY,
        viewportHeight: window.innerHeight,
      };
    });
    assert.ok(geometry.scrollY > 0, `${role} ${phase} ${viewport.width}x${viewport.height}: page should scroll normally`);
    assert.ok(Math.abs(geometry.top) <= 1, `${role} ${phase} ${viewport.width}x${viewport.height}: sticky header should stay at the top: ${JSON.stringify(geometry)}`);
    if (viewport.width === 1024) assert.ok(geometry.height <= 170, `${role} ${phase} 1024x768: sticky header is too tall: ${JSON.stringify(geometry)}`);
    assert.ok(geometry.backgroundAlpha >= 1, `${role} ${phase} ${viewport.width}x${viewport.height}: sticky surface must be opaque`);
    assert.notEqual(geometry.shadow, "none", `${role} ${phase} ${viewport.width}x${viewport.height}: pinned header should have a lower edge`);
    if (role === "facilitator" && phase !== "results") {
      const phaseAction = page.locator("#retro-board-action button:visible").first();
      await expect(phaseAction).toBeVisible();
      await phaseAction.click({ trial: true });
    }
    await page.evaluate(() => window.scrollTo(0, 0));
    await page.waitForFunction(() => !document.querySelector("#board-sticky-header")?.classList.contains("is-stuck"));
    const restingShadow = await page.locator("#board-sticky-header").evaluate(header => getComputedStyle(header).boxShadow);
    assert.equal(restingShadow, "none", `${role} ${phase}: header should not cast a shadow at the top of the page`);
  }

  await page.setViewportSize({ width: 1024, height: 600 });
  await expect(page.locator("#board-sticky-header")).toHaveCSS("position", "relative");
  await page.setViewportSize({ width: 900, height: 768 });
  await expect(page.locator("#board-sticky-header")).toHaveCSS("position", "relative");
  await page.setViewportSize({ width: 1440, height: 900 });
};

const captureStickyBoardScreenshots = async (page, name, role, overlay) => {
  await mkdir(artifacts, { recursive: true });
  for (const theme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: theme });
    await page.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    for (const viewport of [{ width: 1024, height: 768 }, { width: 1440, height: 900 }]) {
      await page.setViewportSize(viewport);
      await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
      await page.waitForFunction(() => document.querySelector("#board-sticky-header")?.classList.contains("is-stuck"));
      let popup;
      if (overlay === "voting") {
        const toggle = page.locator("[data-voting-not-done-toggle]");
        if (await toggle.getAttribute("aria-expanded") !== "true") await toggle.click();
        popup = page.locator("#voting-not-done-popup");
      } else if (overlay === "results") {
        const menu = page.locator(".results-export-menu");
        if (!(await menu.getAttribute("open"))) await menu.locator(":scope > summary").click();
        popup = menu.locator(".results-export-menu-items");
      }
      if (popup) {
        await expect(popup).toBeVisible();
        const overlayState = await page.evaluate(selector => {
          const header = document.querySelector("#board-sticky-header").getBoundingClientRect();
          const popup = document.querySelector(selector);
          const bounds = popup.getBoundingClientRect();
          const point = document.elementFromPoint(bounds.left + bounds.width / 2, bounds.top + bounds.height / 2);
          return { headerBottom: header.bottom, popupTop: bounds.top, popupBottom: bounds.bottom, containsHit: popup.contains(point) };
        }, overlay === "voting" ? "#voting-not-done-popup" : ".results-export-menu-items");
        assert.ok(overlayState.popupBottom > overlayState.headerBottom, `${role} ${name} popup should extend below the sticky header: ${JSON.stringify(overlayState)}`);
        assert.ok(overlayState.containsHit, `${role} ${name} popup should be above content at its center: ${JSON.stringify(overlayState)}`);
      }
      await page.screenshot({ path: path.join(artifacts, `sticky-board-${name}-${role}-${viewport.width}-${theme}.png`) });
      if (overlay === "voting") await page.locator("[data-voting-not-done-toggle]").click();
      if (overlay === "results") await page.locator(".results-export-menu > summary").click();
      await page.evaluate(() => window.scrollTo(0, 0));
      await page.waitForFunction(() => !document.querySelector("#board-sticky-header")?.classList.contains("is-stuck"));
    }
  }
  await page.setViewportSize({ width: 1440, height: 1100 });
};

const stickyBoardScenario = async (memberLogins, facilitatorName) => {
  const facilitatorAccount = memberLogins.get(facilitatorName);
  assert.ok(facilitatorAccount, "the sticky board fixture needs a facilitator");
  const hasSession = account => sessions.some(session => session.email === account.email);
  const participantEntry = [...memberLogins.entries()].find(([name, account]) => name !== facilitatorName && hasSession(account) && seededRoleForRetro(account, "Спринт 2") === "participant");
  assert.ok(participantEntry, "the sticky board fixture needs a participant");
  const [, participantAccount] = participantEntry;
  const retroID = randomUUID();
  const facilitatorMemberID = execFileSync("sqlite3", [databasePath, `SELECT id FROM team_members WHERE team_id='${e2eTeamID}' AND account_id=(SELECT id FROM accounts WHERE email='${facilitatorAccount.email}') AND archived_at IS NULL;`], { encoding: "utf8" }).trim();
  const title = `E2E Sticky board ${Date.now()}`;
  const columnIDs = [randomUUID(), randomUUID(), randomUUID()];
  execFileSync("sqlite3", [databasePath, `UPDATE retrospectives SET phase='results', votes_per_column=COALESCE(votes_per_column, 1) WHERE team_id='${e2eTeamID}';
    INSERT INTO retrospectives (id, team_id, title, phase, facilitator_member_id, created_at)
    VALUES ('${retroID}', '${e2eTeamID}', '${title}', 'collect', '${facilitatorMemberID}', '2031-01-01T00:00:00Z');
    INSERT INTO retro_columns (id, retro_id, title, title_key, kind, position) VALUES
      ('${columnIDs[0]}', '${retroID}', 'What went well?', NULL, 'regular', 0),
      ('${columnIDs[1]}', '${retroID}', 'What could improve?', NULL, 'regular', 1),
      ('${columnIDs[2]}', '${retroID}', NULL, 'retros.kudos', 'kudos', 2);`]);

  const leader = sessions.find(session => session.email === facilitatorAccount.email)?.page;
  const participant = sessions.find(session => session.email === participantAccount.email)?.page;
  assert.ok(leader && participant, "sticky board fixture needs already-authenticated facilitator and participant sessions");
  await Promise.all([leader.goto(`${baseURL}/retrospectives/${retroID}`), participant.goto(`${baseURL}/retrospectives/${retroID}`)]);
  const addLongCards = async (page, label) => {
    await page.locator(`#tab-${columnIDs[0]}`).click();
    const form = page.locator(`#board-column-inputs-${columnIDs[0]} form.column-entry`);
    const firstBody = `${label} ${"Long sticky header fixture text ".repeat(60)}`;
    await form.locator('textarea[name="body"]').fill(firstBody);
    await form.getByRole("button", { name: "Добавить карточку" }).click();
    await expect(page.locator(".owned-item").filter({ hasText: firstBody.slice(0, 40) })).toBeVisible();
    assert.ok([...firstBody].length <= 2000, "the sticky collect card should fit the normal card length limit");
  };
  await addLongCards(leader, "Facilitator long entry");
  await addLongCards(participant, "Participant long entry");
  await leader.locator(`#tab-${columnIDs[0]}`).click();
  await participant.locator(`#tab-${columnIDs[0]}`).click();
  await assertStickyHeaderAfterScroll(leader, "facilitator", "collect");
  await assertStickyHeaderAfterScroll(participant, "participant", "collect");
  await captureStickyBoardScreenshots(leader, "collect", "facilitator", "none");
  await participant.setViewportSize({ width: 1024, height: 768 });
  await participant.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
  const bottomCardButtons = participant.locator(`#board-column-inputs-${columnIDs[0]} .owned-item button:visible`);
  const buttonCount = await bottomCardButtons.count();
  assert.ok(buttonCount >= 2, "the sticky focus check needs multiple owned-card controls");
  const lastButton = bottomCardButtons.nth(buttonCount - 1);
  await bottomCardButtons.nth(buttonCount - 2).focus();
  await participant.keyboard.press("Tab");
  await expect(lastButton).toBeFocused();
  const focusedCard = await lastButton.evaluate(button => {
    const bounds = button.getBoundingClientRect();
    const header = document.querySelector("#board-sticky-header").getBoundingClientRect();
    return { top: bounds.top, bottom: bounds.bottom, headerBottom: header.bottom, viewportHeight: innerHeight, focusVisible: button.matches(":focus-visible") };
  });
  assert.ok(focusedCard.top >= focusedCard.headerBottom - 1 && focusedCard.bottom <= focusedCard.viewportHeight && focusedCard.focusVisible, `Tab focus at the bottom of the board should stay visible below the sticky header: ${JSON.stringify(focusedCard)}`);

  const boardURL = `${baseURL}/retrospectives/${retroID}`;
  const setPhase = async phase => {
    const budget = phase === "collect" || phase === "grouping" ? "NULL" : "1";
    execFileSync("sqlite3", [databasePath, `UPDATE retrospectives SET phase='${phase}', votes_per_column=${budget} WHERE id='${retroID}';`]);
    await Promise.all([leader.goto(boardURL), participant.goto(boardURL)]);
    for (const page of [leader, participant]) {
      await expect(page.locator("#retro-phase-live")).toHaveAttribute("data-phase", phase);
      await page.locator(`#tab-${columnIDs[0]}`).click();
    }
  };
  await setPhase("grouping");
  await assertStickyHeaderAfterScroll(leader, "facilitator", "grouping");
  await assertStickyHeaderAfterScroll(participant, "participant", "grouping");

  const panel = leader.locator(`#board-column-live-${columnIDs[0]}`);
  const ungrouped = panel.locator('.board-card[data-group-drop="card"]:not(.board-card--grouped)');
  const firstCard = ungrouped.nth(0);
  const secondCard = ungrouped.nth(1);
  await expect(ungrouped).toHaveCount(2);
  const firstGroupResponse = leader.waitForResponse(response => response.request().method() === "POST" && new URL(response.url()).pathname === `${new URL(leader.url()).pathname}/group`, { timeout: 10000 });
  await firstCard.dragTo(secondCard);
  const firstGroupResult = await firstGroupResponse;
  assert.equal(firstGroupResult.status(), 204, "grouping cards should still work with the sticky board wrapper");
  const theme = panel.locator(".board-theme").first();
  await expect(theme).toBeVisible();
  const themeHeading = theme.locator(".board-theme-heading");
  await themeHeading.scrollIntoViewIfNeeded();
  const themeBelowHeader = await themeHeading.evaluate(element => {
    const header = document.querySelector("#board-sticky-header").getBoundingClientRect();
    const bounds = element.getBoundingClientRect();
    return { top: bounds.top, headerBottom: header.bottom };
  });
  assert.ok(themeBelowHeader.top >= themeBelowHeader.headerBottom, `group target should remain reachable below the sticky header: ${JSON.stringify(themeBelowHeader)}`);

  await setPhase("voting");
  for (const page of [leader, participant]) {
    await assertStickyHeaderAfterScroll(page, page === leader ? "facilitator" : "participant", "voting");
  }
  await leader.evaluate(() => { window.__stickyHeaderNode = document.querySelector("#board-sticky-header"); });
  const retroPath = new URL(leader.url()).pathname;
  const leaderFragmentAfterVote = leader.waitForResponse(response => response.url().includes(`${retroPath}/fragment`) && response.status() === 200, { timeout: 20000 });
  await participant.locator(`#board-column-live-${columnIDs[0]} .board-vote-controls button:enabled`).first().click();
  await leaderFragmentAfterVote;
  assert.equal(await leader.evaluate(() => document.querySelector("#board-sticky-header") === window.__stickyHeaderNode), true, "SSE fragment swaps should preserve the sticky wrapper node");
  await captureStickyBoardScreenshots(leader, "voting-not-done", "facilitator", "voting");

  await setPhase("discussion");
  await assertStickyHeaderAfterScroll(leader, "facilitator", "discussion");
  await assertStickyHeaderAfterScroll(participant, "participant", "discussion");
  await setPhase("results");
  await assertStickyHeaderAfterScroll(leader, "facilitator", "results");
  await assertStickyHeaderAfterScroll(participant, "participant", "results");
  await captureStickyBoardScreenshots(leader, "results-export", "facilitator", "results");
};

const retroTimerScenario = async (memberLogins, facilitatorName) => {
  const facilitatorAccount = memberLogins.get(facilitatorName);
  assert.ok(facilitatorAccount, "the timer fixture needs a facilitator");
  const participantEntry = [...memberLogins.entries()].find(([name, account]) => name !== facilitatorName && sessions.some(session => session.email === account.email));
  assert.ok(participantEntry, "the timer fixture needs a participant");
  const [, participantAccount] = participantEntry;
  const facilitatorSession = sessions.find(session => session.email === facilitatorAccount.email);
  const participantSession = sessions.find(session => session.email === participantAccount.email);
  assert.ok(facilitatorSession && participantSession, "timer fixture sessions must already be authenticated");
  const leader = await facilitatorSession.context.newPage();
  const participant = await participantSession.context.newPage();
  await Promise.all([leader.clock.install({ time: new Date() }), participant.clock.install({ time: new Date() })]);

  const retroID = randomUUID();
  const title = `E2E Timer ${Date.now()}`;
  const columnIDs = [randomUUID(), randomUUID(), randomUUID()];
  const facilitatorMemberID = execFileSync("sqlite3", [databasePath, `SELECT id FROM team_members WHERE team_id='${e2eTeamID}' AND account_id=(SELECT id FROM accounts WHERE email='${facilitatorAccount.email}') AND archived_at IS NULL;`], { encoding: "utf8" }).trim();
  execFileSync("sqlite3", [databasePath, `UPDATE retrospectives SET phase='results' WHERE team_id='${e2eTeamID}';
    INSERT INTO retrospectives (id, team_id, title, phase, facilitator_member_id, created_at)
    VALUES ('${retroID}', '${e2eTeamID}', '${title}', 'collect', '${facilitatorMemberID}', '2032-01-01T00:00:00Z');
    INSERT INTO retro_columns (id, retro_id, title, kind, position) VALUES
      ('${columnIDs[0]}', '${retroID}', 'What went well?', 'regular', 0),
      ('${columnIDs[1]}', '${retroID}', 'What could improve?', 'regular', 1),
      ('${columnIDs[2]}', '${retroID}', 'Kudos', 'kudos', 2);`]);

  const boardURL = `${baseURL}/retrospectives/${retroID}`;
  await Promise.all([leader.goto(boardURL), participant.goto(boardURL)]);
  for (const page of [leader, participant]) {
    await page.evaluate(() => {
      window.__retroTimerSettles = 0;
      document.body.addEventListener("htmx:afterSettle", () => { window.__retroTimerSettles += 1; });
    });
  }
  for (const page of [leader, participant]) {
    await expect(page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "collect");
    await page.setViewportSize({ width: 1024, height: 900 });
    await page.locator(`#tab-${columnIDs[0]}`).click();
  }

  const screenshots = path.join(artifacts, "retro-timer");
  await mkdir(screenshots, { recursive: true });
  const setTheme = async theme => {
    for (const page of [leader, participant]) {
      await page.emulateMedia({ colorScheme: theme });
      await page.evaluate(selectedTheme => {
        localStorage.setItem("kudoretro-theme", selectedTheme);
        document.documentElement.dataset.theme = selectedTheme;
      }, theme);
      await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
    }
  };
  const capture = async (phase, state, theme, target) => {
    await setTheme(theme);
    await leader.evaluate(() => document.activeElement instanceof HTMLElement && document.activeElement.blur());
    await leader.mouse.move(1, 1);
    await expect(leader.locator("#control-hint")).toBeHidden();
    const element = phase === "collect" ? leader.locator("#retro-board-action") : leader.locator(`.board-theme[data-theme-id="${columnIDs[0]}"]`);
    await expect(element).toBeVisible();
    await waitForAnimations(element);
    await element.screenshot({ path: path.join(screenshots, `${phase}-${state}-1024-${theme}.png`) });
    if (target === "theme") {
      assert.equal(await leader.locator(`.board-theme[data-theme-id="${columnIDs[0]}"]`).evaluate(node => node.classList.contains("board-theme--timer-active")), true, "the active discussion theme is highlighted");
    }
  };
  const startTimer = async (page, container) => {
    await container.locator(".retro-timer-menu > summary").click();
    await container.locator(".retro-timer-menu-item").filter({ hasText: "3 мин" }).click();
    await expect(page.locator("[data-retro-timer][data-running='true']").first()).toBeVisible();
  };
  const waitForSSEState = async (selector, running) => {
    for (const page of [leader, participant]) {
      await expect(page.locator(selector).first()).toHaveAttribute("data-running", String(running));
    }
  };
  const movePastTimerDeadline = async selector => {
    for (const page of [leader, participant]) {
      const state = await page.locator(selector).evaluate(node => ({
        clientNow: Date.now(),
        serverNow: Number(node.dataset.serverNowMs),
        endAt: Number(node.dataset.endAtMs),
      }));
      await page.clock.setFixedTime(new Date(state.clientNow + state.endAt - state.serverNow + 1000));
      await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    }
  };

  const collectPanel = leader.locator("#retro-board-action");
  await startTimer(leader, collectPanel);
  await expect(participant.locator("#retro-board-action [data-retro-timer]")).toBeVisible();
  const leaderEndAt = await leader.locator("#retro-board-action [data-retro-timer]").getAttribute("data-end-at-ms");
  const participantEndAt = await participant.locator("#retro-board-action [data-retro-timer]").getAttribute("data-end-at-ms");
  assert.equal(leaderEndAt, participantEndAt, "the facilitator and participant receive the same timer deadline through SSE");
  await capture("collect", "running", "light", "panel");
  await capture("collect", "running", "dark", "panel");
  await leader.getByRole("button", { name: "Пауза" }).click();
  await waitForSSEState("#retro-board-action [data-retro-timer]", false);
  const pausedText = await participant.locator("#retro-board-action [data-timer-countdown]").textContent();
  await capture("collect", "paused", "light", "panel");
  await capture("collect", "paused", "dark", "panel");
  await Promise.all([leader.clock.fastForward(10000), participant.clock.fastForward(10000)]);
  await expect(participant.locator("#retro-board-action [data-timer-countdown]")).toHaveText(pausedText.trim());
  const pausedRemaining = Number(await participant.locator("#retro-board-action [data-retro-timer]").getAttribute("data-remaining-ms"));
  await leader.getByRole("button", { name: "+1 мин" }).click();
  for (const page of [leader, participant]) {
    await expect.poll(async () => Number(await page.locator("#retro-board-action [data-retro-timer]").getAttribute("data-remaining-ms"))).toBeGreaterThan(pausedRemaining);
  }
  const settleCounts = await Promise.all([leader, participant].map(page => page.evaluate(() => window.__retroTimerSettles)));
  await leader.getByRole("button", { name: "Продолжить" }).click();
  await waitForSSEState("#retro-board-action [data-retro-timer]", true);
  for (const [index, page] of [leader, participant].entries()) {
    await expect.poll(() => page.evaluate(() => window.__retroTimerSettles)).toBeGreaterThan(settleCounts[index]);
  }
  await movePastTimerDeadline("#retro-board-action [data-retro-timer]");
  await expect(leader.locator("#retro-board-action [data-timer-expired]")).toBeVisible();
  await expect(participant.locator("#retro-board-action [data-timer-expired]")).toBeVisible();
  assert.equal(await leader.locator("#retro-board-action [data-timer-action='pause'], #retro-board-action [data-timer-action='resume']").evaluateAll(actions => actions.every(action => action.hidden)), true);
  await expect(leader.locator("#retro-board-action [data-timer-action='add-minute'], #retro-board-action [data-timer-action='stop']")).toHaveCount(2);
  await capture("collect", "expired", "light", "panel");
  await capture("collect", "expired", "dark", "panel");

  const themeID = columnIDs[0];
  execFileSync("sqlite3", [databasePath, `UPDATE retrospectives SET phase='discussion', votes_per_column=3, timer_phase='', timer_theme_id='', timer_end_at_ms=0, timer_remaining_ms=0 WHERE id='${retroID}';
    INSERT INTO themes (id, retro_id, column_id, title, position) VALUES ('${themeID}', '${retroID}', '${columnIDs[0]}', 'Timer theme', 0);`]);
  await Promise.all([leader.goto(boardURL), participant.goto(boardURL)]);
  for (const page of [leader, participant]) {
    await page.evaluate(() => {
      window.__retroTimerSettles = 0;
      document.body.addEventListener("htmx:afterSettle", () => { window.__retroTimerSettles += 1; });
    });
  }
  for (const page of [leader, participant]) {
    await expect(page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "discussion");
    await page.locator(`#tab-${columnIDs[0]}`).click();
  }
  const discussionTheme = leader.locator(`.board-theme[data-theme-id="${themeID}"]`);
  await startTimer(leader, discussionTheme);
  await expect(participant.locator(`.board-theme[data-theme-id="${themeID}"]`)).toHaveClass(/board-theme--timer-active/);
  await capture("discussion", "running", "light", "theme");
  await capture("discussion", "running", "dark", "theme");
  await leader.getByRole("button", { name: "Пауза" }).click();
  await waitForSSEState(`.board-theme[data-theme-id="${themeID}"] [data-retro-timer]`, false);
  await capture("discussion", "paused", "light", "theme");
  await capture("discussion", "paused", "dark", "theme");
  const discussionSettles = await Promise.all([leader, participant].map(page => page.evaluate(() => window.__retroTimerSettles)));
  await leader.getByRole("button", { name: "Продолжить" }).click();
  await waitForSSEState(`.board-theme[data-theme-id="${themeID}"] [data-retro-timer]`, true);
  for (const [index, page] of [leader, participant].entries()) {
    await expect.poll(() => page.evaluate(() => window.__retroTimerSettles)).toBeGreaterThan(discussionSettles[index]);
  }
  await movePastTimerDeadline(`.board-theme[data-theme-id="${themeID}"] [data-retro-timer]`);
  await expect(leader.locator(`.board-theme[data-theme-id="${themeID}"] [data-timer-expired]`)).toBeVisible();
  await expect(participant.locator(`.board-theme[data-theme-id="${themeID}"] [data-timer-expired]`)).toBeVisible();
  assert.equal(await leader.locator(`.board-theme[data-theme-id="${themeID}"] [data-timer-action='pause'], .board-theme[data-theme-id="${themeID}"] [data-timer-action='resume']`).evaluateAll(actions => actions.every(action => action.hidden)), true);
  await expect(leader.locator(`.board-theme[data-theme-id="${themeID}"] [data-timer-action='add-minute'], .board-theme[data-theme-id="${themeID}"] [data-timer-action='stop']`)).toHaveCount(2);
  await capture("discussion", "expired", "light", "theme");
  await capture("discussion", "expired", "dark", "theme");

  const persistedDeadline = await leader.locator(`.board-theme[data-theme-id="${themeID}"] [data-retro-timer]`).getAttribute("data-end-at-ms");
  await leader.reload();
  const reloadedTimer = leader.locator(`.board-theme[data-theme-id="${themeID}"] [data-retro-timer]`);
  await expect(reloadedTimer).toBeVisible();
  await expect(reloadedTimer).toHaveAttribute("data-running", "true");
  await expect(reloadedTimer).toHaveAttribute("data-end-at-ms", persistedDeadline);
  await movePastTimerDeadline(`.board-theme[data-theme-id="${themeID}"] [data-retro-timer]`);
  await expect(leader.locator(`.board-theme[data-theme-id="${themeID}"] [data-timer-expired]`)).toBeVisible();
  await leader.once("dialog", dialog => dialog.accept());
  await leader.getByRole("button", { name: "Завершить обсуждение" }).click();
  await expect(leader.locator("#retro-phase-live")).toHaveAttribute("data-phase", "results");
  await expect(participant.locator("#retro-phase-live")).toHaveAttribute("data-phase", "results");
  await expect(leader.locator("[data-retro-timer]")).toHaveCount(0);
  await expect(participant.locator("[data-retro-timer]")).toHaveCount(0);
  await expect(participant.locator(`.board-theme[data-theme-id="${themeID}"]`)).not.toHaveClass(/board-theme--timer-active/);
  await leader.close();
  await participant.close();
};

const assertActionItemsTab = async (page, width, phase, label) => {
  await page.setViewportSize({ width, height: 900 });
  await assertCompactBoardButtons(page, `${label} ${phase} ${width}px`);
  const actionTab = page.locator("#tab-action-items");
  const actionPanel = page.locator("#panel-action-items");
  await expect(actionTab).toBeVisible();
  const tabLayout = await page.locator("#board-tab-list").evaluate(list => {
    list.scrollLeft = 0;
    const listRect = list.getBoundingClientRect();
    const tabs = [...list.querySelectorAll(":scope > [role='tab']")].map(tab => {
      const rect = tab.getBoundingClientRect();
      return { left: rect.left, right: rect.right };
    });
    return {
      left: listRect.left,
      right: listRect.right,
      clientWidth: list.clientWidth,
      scrollWidth: list.scrollWidth,
      tabs,
    };
  });
  assert.ok(tabLayout.scrollWidth <= tabLayout.clientWidth, `${label} ${phase} ${width}px: board tabs require horizontal scrolling: ${JSON.stringify(tabLayout)}`);
  assert.ok(tabLayout.tabs.every(tab => tab.left >= tabLayout.left - 1 && tab.right <= tabLayout.right + 1), `${label} ${phase} ${width}px: one or more board tabs are clipped: ${JSON.stringify(tabLayout)}`);
  const tabs = page.locator('#board-tab-list [role="tab"]');
  for (let index = 0; index < await tabs.count(); index++) {
    await tabs.nth(index).click();
    await assertSelectedBoardTabMatchesPanel(page);
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), `${label} ${phase} ${width}px: page overflows horizontally`);
  }
  await actionTab.click();
  await expect(actionPanel).toBeVisible();
  if (await actionPanel.locator(".retro-action-item-list > li").count() > 0) {
    await expect(actionPanel.locator(".retro-action-item-list > li").first().locator(".retro-action-item-number")).toHaveText("1.");
  }
  const actionCheckbox = actionPanel.locator('.action-item-completion-form input[type="checkbox"]').first();
  if (await actionCheckbox.count()) {
    const disabled = await actionCheckbox.isDisabled();
    if (disabled) {
      const activeBorder = await page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue("--icon-button-border").trim());
      await assertControlContrast(page, actionCheckbox, `${label} ${phase} action item checkbox ${width}px`, { activeBorder });
    } else {
      await assertControlContrast(page, actionCheckbox, `${label} ${phase} action item checkbox ${width}px`);
    }
  }
  const geometry = await actionPanel.evaluate(panel => {
    const bounds = panel.getBoundingClientRect();
    const content = panel.querySelector(".retro-action-items-content").getBoundingClientRect();
    return {
      panelWidth: bounds.width,
      contentWidth: content.width,
      scrollWidth: panel.scrollWidth,
      clientWidth: panel.clientWidth,
      documentWidth: document.documentElement.scrollWidth,
      viewportWidth: window.innerWidth,
    };
  });
  assert.ok(Math.abs(geometry.panelWidth - geometry.contentWidth) <= 1, `${label} ${phase} ${width}px: action items do not use full tab width`);
  assert.ok(geometry.scrollWidth <= geometry.clientWidth, `${label} ${phase} ${width}px: action items overflow horizontally`);
  assert.ok(geometry.documentWidth <= geometry.viewportWidth, `${label} ${phase} ${width}px: page overflows horizontally`);

  const createForm = actionPanel.locator(".action-item-create-form");
  if (label === "participant" || phase === "results") {
    await expect(createForm).toHaveCount(0);
    await expect(actionPanel.locator(".action-item-edit-form")).toHaveCount(0);
    await expect(page.locator("[data-action-item-quick-toggle], .phase-open-action-items-toggle, #phase-open-action-items-popup")).toHaveCount(0);
  } else {
    await expect(createForm).toBeVisible();
    const formHeight = await createForm.evaluate(element => element.getBoundingClientRect().height);
    assert.ok(formHeight <= 140, `${label} ${phase} ${width}px: action-item form is ${formHeight}px tall`);
    const addButton = createForm.getByRole("button", { name: "Добавить договорённость" });
    await expect(addButton).toHaveAttribute("aria-label", "Добавить договорённость");
    await expect(addButton).toHaveAttribute("data-hint-title", "Добавить договорённость");
    const addButtonWidth = await addButton.evaluate(element => element.getBoundingClientRect().width);
    assert.ok(addButtonWidth <= 40, `${label} ${phase} ${width}px: add icon is ${addButtonWidth}px wide`);
    await expect(createForm.locator("#action-item-new-body")).toHaveAttribute("placeholder", "Новая договорённость");
    await expect(createForm.locator("#action-item-new-responsible")).toHaveAttribute("aria-label", "Ответственный");
    await expect(createForm.locator("#action-item-new-responsible option").first()).toHaveText("Без ответственного");
    await assertActionItemControlsCompact(createForm, `${label} ${phase} create`);
    await expect(page.locator("[data-action-item-quick-toggle], .phase-open-action-items-toggle, #phase-open-action-items-popup")).toHaveCount(0);
  }
};

const assertActionItemControlsCompact = async (form, label) => {
  const geometry = await form.locator(".action-item-control-row").evaluate(row => {
    const select = row.querySelector("select").getBoundingClientRect();
    const actions = row.querySelector(".owned-entry-edit-actions, .owned-icon-button").getBoundingClientRect();
    return { selectWidth: select.width, gap: actions.left - select.right, paddingRight: Number.parseFloat(getComputedStyle(row.querySelector("select")).paddingRight) };
  });
  assert.ok(geometry.selectWidth <= 280, `${label}: responsible select is ${geometry.selectWidth}px wide`);
  assert.ok(geometry.gap >= -1 && geometry.gap <= 12, `${label}: action button is not beside the select: ${JSON.stringify(geometry)}`);
  assert.ok(geometry.paddingRight >= 32, `${label}: select has only ${geometry.paddingRight}px of right padding`);
};

const captureKudosBoardScreenshots = async (page, phase, restoreTab) => {
  const kudosTab = page.locator("#tab-kudos");
  await kudosTab.click();
  await assertSelectedBoardTabMatchesPanel(page);
  for (const theme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: theme });
    await page.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    for (const width of [1400, 1024]) {
      await page.setViewportSize({ width, height: 1000 });
      await assertNoHorizontalOverflow(page, `${phase} board`);
      await page.screenshot({ path: path.join(artifacts, `board-${phase}-${width}-${theme}.png`) });
    }
  }
  await page.setViewportSize({ width: 1440, height: 1100 });
  await restoreTab.click();
  await assertSelectedBoardTabMatchesPanel(page);
};

const assertOwnedEditActionsAligned = async (page, label) => {
  const actions = page.locator(".owned-entry-edit-actions");
  await expect(actions).toBeVisible();
  for (const width of [1400, 1024]) {
    await page.setViewportSize({ width, height: 900 });
    if (width === 1024) await assertNoHorizontalOverflow(page, `${label} edit form`);
    const metrics = await actions.evaluate(container => {
      const save = container.querySelector('button[aria-label="Сохранить"]');
      const cancel = container.querySelector('a[aria-label="Отмена"]');
      const details = element => {
        const style = getComputedStyle(element);
        const rect = element.getBoundingClientRect();
        return {
          top: rect.top,
          height: rect.height,
          margin: style.margin,
          padding: style.padding,
          lineHeight: style.lineHeight,
          verticalAlign: style.verticalAlign,
          computedHeight: style.height,
        };
      };
      return {
        rootFontSize: Number.parseFloat(getComputedStyle(document.documentElement).fontSize),
        save: details(save),
        cancel: details(cancel),
      };
    });
    assert.ok(Math.abs(metrics.save.top - metrics.cancel.top) <= 1, `${label} action top differs at ${width}px: ${JSON.stringify(metrics)}`);
    assert.ok(Math.abs(metrics.save.height - metrics.cancel.height) <= 1, `${label} action height differs at ${width}px: ${JSON.stringify(metrics)}`);
    assert.ok(Math.abs(metrics.save.height - 28) <= 1, `${label} action icons should be 28px square at ${width}px: ${JSON.stringify(metrics)}`);
    for (const property of ["margin", "padding", "lineHeight", "verticalAlign", "computedHeight"]) {
      assert.equal(metrics.save[property], metrics.cancel[property], `${label} ${property} differs at ${width}px: ${JSON.stringify(metrics)}`);
    }
    for (const theme of ["light", "dark"]) {
      await page.evaluate(selectedTheme => {
        document.documentElement.dataset.theme = selectedTheme;
        localStorage.setItem("kudoretro-theme", selectedTheme);
      }, theme);
      await actions.locator("xpath=../..").screenshot({
        path: path.join(artifacts, "owned-" + label + "-edit-" + width + "-" + theme + ".png"),
      });
    }
  }
  await page.setViewportSize({ width: 1440, height: 1100 });
};

const assertPrivacyNavStaysOnHeaderLine = async (page, width) => {
  await page.setViewportSize({ width, height: 900 });
  const positions = await page.locator(".privacy-nav-link").evaluate(link => {
    const themeButton = link.closest(".site-user-nav").querySelector(".theme-toggle");
    const privacy = link.getBoundingClientRect();
    const theme = themeButton.getBoundingClientRect();
    return {
      privacyCenter: privacy.top + privacy.height / 2,
      themeCenter: theme.top + theme.height / 2,
      privacyHeight: privacy.height,
      themeHeight: theme.height,
      privacyPadding: getComputedStyle(link).padding,
      themePadding: getComputedStyle(themeButton).padding,
    };
  });
  assert.ok(Math.abs(positions.privacyCenter - positions.themeCenter) < 1, `privacy icon wrapped or misaligned at ${width}px: ${JSON.stringify(positions)}`);
};

const editEntriesAndCheckActionAlignment = async (account, recipientName, updateAccount) => {
  const page = await login(account, "Спринт 3", "collect", seededRoleForRetro(account, "Спринт 3"));
  const consoleErrors = [];
  let fragmentRequests = 0;
  page.on("console", message => {
    if (message.type() === "error") consoleErrors.push(message.text());
  });
  page.on("request", request => {
    if (request.url().includes("/fragment")) fragmentRequests++;
  });
  const firstColumnTab = page.locator('#board-tab-list [role="tab"][data-column-id]').first();
  const columnID = await firstColumnTab.getAttribute("data-column-id");
  assert.ok(columnID, "collect retro should have a regular column");
  await firstColumnTab.click();

  const cardText = `E2E кнопки карточки ${Date.now()}`;
  const cardForm = page.locator(`#board-column-inputs-${columnID} form.column-entry`);
  await cardForm.locator('textarea[name="body"]').fill(cardText);
  const cardSubmissionStartedAt = Date.now();
  await cardForm.getByRole("button", { name: "Добавить карточку" }).click();
  const ownCard = page.locator(".owned-item").filter({ hasText: cardText });
  await expect(ownCard).toBeVisible();
  const ownColumnItems = page.locator(`#board-column-inputs-${columnID} .owned-item`);
  const ownColumnCount = await ownColumnItems.count();
  await assertCollectionTabCount(
    page,
    firstColumnTab,
    ownColumnItems,
    "own card count",
  );
  await ownCard.getByRole("button", { name: "Изменить карточку" }).click();
  await expect(ownCard.locator(".owned-entry-edit textarea")).toBeVisible();
  await assertOwnedEditActionsAligned(page, "card");
  await page.getByRole("button", { name: "Отмена" }).click();

  await page.locator("#tab-kudos").click();
  const kudosForm = page.locator('form[aria-label="Отправить kudos"]');
  await kudosForm.locator("[data-recipient-trigger]").click();
  await kudosForm.locator("[data-recipient-search]").fill(recipientName);
  await kudosForm.getByRole("listbox", { name: "Участники" }).getByRole("option", { name: recipientName, exact: false }).click();
  const message = `E2E кнопки kudos ${Date.now()}`;
  await kudosForm.locator('textarea[name="message"]').fill(message);
  await expect.poll(() => Date.now() - cardSubmissionStartedAt, { timeout: 3000 }).toBeGreaterThan(2000);
  await kudosForm.getByRole("button", { name: "Отправить kudos" }).click();
  const ownKudos = page.locator(".owned-item").filter({ hasText: message });
  await expect(ownKudos).toBeVisible();
  const kudosTab = page.locator("#tab-kudos");
  await assertCollectionTabCount(page, kudosTab, page.locator("#panel-kudos .owned-item"), "own kudos count");
  await mkdir(artifacts, { recursive: true });
  for (const theme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: theme });
    await page.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    for (const width of [1024, 1400]) {
      await page.setViewportSize({ width, height: 900 });
      await page.screenshot({ path: path.join(artifacts, `collection-tabs-${width}-${theme}.png`) });
    }
  }
  await page.setViewportSize({ width: 1440, height: 1100 });
  await ownKudos.getByRole("button", { name: "Изменить kudos" }).click();
  await expect(ownKudos.locator(".owned-entry-edit textarea")).toBeVisible();
  await assertOwnedEditActionsAligned(page, "kudos");
  await page.getByRole("button", { name: "Отмена" }).click();
  const liveColumn = page.locator('#board-tab-list [role="tab"][data-column-id]').first();
  await liveColumn.click();
  const liveColumnID = await liveColumn.getAttribute("data-column-id");
  assert.ok(liveColumnID, "live-update fixture should have a regular column");

  await page.locator(".site-user-name").click();
  await expect(page).toHaveURL(/\/profile(?:\?|$)/);
  await page.goBack();
  await expect(page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "collect");
  const [restoredResponse] = await Promise.all([
    page.waitForNavigation({ waitUntil: "domcontentloaded" }),
    page.evaluate(() => window.dispatchEvent(new PageTransitionEvent("pageshow", { persisted: true }))),
  ]);
  assert.ok(restoredResponse, "pageshow persisted should reload the restored board");
  await expect(page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "collect");
  const requestsBeforeUpdate = fragmentRequests;

  const updatePage = await login(updateAccount, "Спринт 3", "collect", seededRoleForRetro(updateAccount, "Спринт 3"));
  await updatePage.locator(`#tab-${liveColumnID}`).click();
  const updateForm = updatePage.locator(`#board-column-inputs-${liveColumnID} form.column-entry`);
  const liveCard = `E2E bfcache update ${Date.now()}`;
  await updateForm.locator('textarea[name="body"]').fill(liveCard);
  await updateForm.getByRole("button", { name: "Добавить карточку" }).click();
  await expect(updatePage.locator(".owned-item").filter({ hasText: liveCard })).toBeVisible({ timeout: 20000 });
  await expect(page.locator(`#tab-${liveColumnID} .board-tab-count`)).toHaveText(String(ownColumnCount), { timeout: 20000 });
  await expect(page.locator(`#tab-${liveColumnID} .board-tab-count`)).toHaveAttribute("data-hint-title", `Ваших записей: ${ownColumnCount}`);
  await expect.poll(() => fragmentRequests, { timeout: 20000 }).toBeGreaterThan(requestsBeforeUpdate);
  assert.deepEqual(consoleErrors, [], "back-forward cache restore and live update should not log console errors");
  await page.setViewportSize({ width: 1440, height: 1100 });
};

const groupingScenario = async (memberLogins, facilitatorName) => {
  const facilitatorAccount = memberLogins.get(facilitatorName);
  assert.ok(facilitatorAccount, `missing facilitator account for ${facilitatorName}`);
  const facilitatorAccountRole = seededRoleForRetro(facilitatorAccount, "Спринт 2");
  const adminBoard = await login(facilitatorAccount, "Спринт 2", "grouping", facilitatorAccountRole);
  const retroFacilitatorName = await adminBoard.locator(".retro-facilitator span[title]").getAttribute("title");
  assert.ok(retroFacilitatorName, "the seeded retrospective should have a facilitator");
  assert.ok(memberLogins.get(retroFacilitatorName), `missing account for seeded facilitator ${retroFacilitatorName}`);
  const leader = retroFacilitatorName === facilitatorName
    ? adminBoard
    : await login(memberLogins.get(retroFacilitatorName), "Спринт 2", "grouping", "facilitator");
  await capturePhasePanel(leader, "facilitator", "grouping");
  const kudosNames = await leader.locator(".kudos-recipient h3").allTextContents();
  const longLineRecipient = (await leader.locator(".kudos-recipient").filter({ hasText: "Спасибо за быстрый ответ" }).locator("h3").textContent())?.trim();
  const firstName = kudosNames.map(name => name.trim()).find(name =>
    name !== facilitatorName && name !== retroFacilitatorName && name !== longLineRecipient &&
    seededRoleForRetro(memberLogins.get(name), "Спринт 2") === "participant",
  );
  assert.ok(firstName, "the fixture needs a kudos recipient other than the facilitator");
  const secondName = [...memberLogins.keys()].find(name =>
    name !== facilitatorName && name !== retroFacilitatorName && name !== firstName &&
    seededRoleForRetro(memberLogins.get(name), "Спринт 2") === "participant",
  );
  assert.ok(secondName, "the fixture needs a second participant");
  await editEntriesAndCheckActionAlignment(memberLogins.get(secondName), firstName, memberLogins.get(firstName));
  const firstRole = seededRoleForRetro(memberLogins.get(firstName), "Спринт 2");
  const secondRole = seededRoleForRetro(memberLogins.get(secondName), "Спринт 2");
  assert.ok(firstRole === "participant" || secondRole === "participant", "the fixture needs an ordinary participant on the grouping retro");
  const first = await login(memberLogins.get(firstName), "Спринт 2", "grouping", firstRole);
  const second = await login(memberLogins.get(secondName), "Спринт 2", "grouping", secondRole);
  const leaderRole = seededRoleForRetro(memberLogins.get(retroFacilitatorName), "Спринт 2");
  const usedNames = [facilitatorName, retroFacilitatorName, firstName, secondName];

  const tabCount = await leader.locator('#board-tab-list [role="tab"][data-column-id]').count();
  assert.ok(tabCount >= 3, "the fixture needs two regular columns and kudos");
  const secondColumnTab = leader.locator('#board-tab-list [role="tab"][data-column-id]').nth(1);
  const columnID = await secondColumnTab.getAttribute("data-column-id");
  const panelID = await secondColumnTab.getAttribute("aria-controls");
  assert.ok(columnID && panelID, "second regular column should have a tab and panel");

  const budget = leader.locator("#voting-budget");
  const leaderGroupCount = await leader.locator(`#board-column-live-${columnID} .board-theme`).count();
  await budget.selectOption("1");
  await second.locator(`#tab-${columnID}`).click();
  await assertSelectedBoardTabMatchesPanel(second);
  const secondPanel = second.locator(`#${panelID}`);
  const freeCards = secondPanel.locator('.board-card[data-group-drop="card"]:not(.board-card--grouped)');
  await expect(freeCards).toHaveCount(10);
  const sourceCard = freeCards.nth(0);
  const targetCard = freeCards.nth(1);
  const targetCardID = await targetCard.getAttribute("data-group-id");
  const groupedCardText = (await targetCard.locator("p").textContent())?.trim();
  const sourceCardText = (await sourceCard.locator("p").textContent())?.trim();
  const separateCardText = (await freeCards.nth(2).locator("p").textContent())?.trim();
  assert.ok(targetCardID, "target card should have a grouping ID");
  assert.ok(groupedCardText && sourceCardText && separateCardText, "fixture cards should have text");
  await sourceCard.dragTo(targetCard);

  const newTheme = secondPanel.locator(`.board-theme:has(.board-card[data-theme-id][data-group-id="${targetCardID}"])`);
  await expect(newTheme).toBeVisible({ timeout: 20000 });
  await expect(leader.locator(`#board-column-live-${columnID} .board-theme`)).toHaveCount(leaderGroupCount + 1, { timeout: 20000 });
  await expect(leader.locator("#voting-budget")).toHaveValue("1", { timeout: 20000 });
  const groupID = await newTheme.getAttribute("data-group-id");
  assert.ok(groupID, "new group should have an ID");
  const groupFirstCardText = (await newTheme.locator(".board-card").first().locator("p").textContent())?.trim();
  assert.ok(groupFirstCardText, "group should contain a first card for the untitled-theme check");

  const firstColumnTab = leader.locator('#board-tab-list [role="tab"][data-column-id]').first();
  const firstColumnID = await firstColumnTab.getAttribute("data-column-id");
  assert.ok(firstColumnID && firstColumnID !== columnID, "the fixture needs another regular column for collapse isolation");
  const otherColumn = leader.locator(`#board-column-live-${firstColumnID}`);
  const otherFreeCards = otherColumn.locator('.board-card[data-group-drop="card"]:not(.board-card--grouped)');
  assert.ok(await otherFreeCards.count() >= 2, "the other regular column needs two free cards for a second theme");
  const otherSource = otherFreeCards.nth(0);
  const otherTarget = otherFreeCards.nth(1);
  const otherTargetID = await otherTarget.getAttribute("data-group-id");
  const otherGroupedCardText = (await otherTarget.locator("p").textContent())?.trim();
  assert.ok(otherTargetID && otherGroupedCardText, "the second grouping fixture needs a target card");
  await otherSource.dragTo(otherTarget);
  await expect(otherColumn.locator(`.board-theme:has(.board-card[data-group-id="${otherTargetID}"])`)).toHaveCount(1, { timeout: 20000 });
  await expect(leader.locator(".board-column-live [data-theme-collapse-toggle], .board-column-live [data-theme-column-toggle]")).toHaveCount(0, "theme collapse controls should not appear during grouping");
  await captureKudosBoardScreenshots(leader, "grouping", leader.locator(`#tab-${columnID}`));
  await mkdir(artifacts, { recursive: true });
  for (const theme of ["light", "dark"]) {
    await leader.emulateMedia({ colorScheme: theme });
    await leader.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    await leader.setViewportSize({ width: 1024, height: 900 });
    await leader.locator(`#tab-${columnID}`).click();
    const standaloneModerationCard = leader.locator(`#board-column-live-${columnID} > .board-card`).first();
    await standaloneModerationCard.hover();
    await standaloneModerationCard.screenshot({ path: path.join(artifacts, `moderation-card-delete-facilitator-1024-${theme}.png`) });
    await leader.locator("#tab-kudos").click();
    const moderationKudosMessage = leader.locator("#panel-kudos .kudos-messages li").first();
    await moderationKudosMessage.hover();
    await moderationKudosMessage.screenshot({ path: path.join(artifacts, `moderation-kudos-delete-facilitator-1024-${theme}.png`) });
  }
  for (const theme of ["light", "dark"]) {
    await leader.emulateMedia({ colorScheme: theme });
    await leader.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    await leader.setViewportSize({ width: 1024, height: 900 });
    await leader.mouse.move(5, 5);
    const moderationIconStyles = await Promise.all([
      leader.locator(`#${panelID} .board-column-live > .board-card .moderated-card-delete svg`).first(),
      leader.locator(`#${panelID} .board-theme .moderated-card-delete svg`).first(),
      leader.locator("#panel-kudos .kudos-message-delete svg").first(),
    ].map(icon => icon.evaluate(element => {
      const style = getComputedStyle(element);
      return {
        fill: style.fill,
        stroke: element.getAttribute("stroke"),
        strokeWidth: style.strokeWidth,
        path: element.querySelector("path").getAttribute("d"),
      };
    })));
    assert.ok(moderationIconStyles.every(style => style.fill === "none" && style.stroke === "currentColor"), `${theme}: moderation trash icons should be outline SVGs`);
    assert.deepEqual(moderationIconStyles[1], moderationIconStyles[0], `${theme}: grouped card trash icon should match standalone card`);
    assert.deepEqual(moderationIconStyles[2], moderationIconStyles[0], `${theme}: kudos trash icon should match card`);
  }
  await leader.setViewportSize({ width: 1440, height: 1100 });
  await leader.locator(`#tab-${columnID}`).click();

  leader.once("dialog", dialog => dialog.accept());
  await leader.getByRole("button", { name: "Начать голосование" }).click();
  await expect(leader.locator("#retro-phase-live")).toHaveAttribute("data-phase", "voting", { timeout: 20000 });
  await expect(first.locator("#retro-phase-live")).toHaveAttribute("data-phase", "voting", { timeout: 20000 });
  await expect(second.locator("#retro-phase-live")).toHaveAttribute("data-phase", "voting", { timeout: 20000 });
  await expect(leader.locator(".moderated-card-delete, .moderated-entry-delete")).toHaveCount(0, "moderation delete controls must disappear once voting starts");
  await expect(leader.locator(".board-column-live [data-theme-collapse-toggle], .board-column-live [data-theme-column-toggle]")).toHaveCount(0, "theme collapse controls should not appear during voting");
  for (const [page, label, role] of [[leader, "voting leader", leaderRole], [first, "voting participant", firstRole], [second, "voting second participant", secondRole]]) {
    await assertCompactBoardButtons(page, label);
    await assertPhasePanelAcrossThemes(page, role, "voting");
  }
  await first.setViewportSize({ width: 1024, height: 560 });
  await first.locator(`#tab-${columnID}`).click();
  const observedVote = first.locator(`#${panelID} .board-column-live > .board-card .board-vote-controls`).first();
  const observedVoteID = await observedVote.getAttribute("data-entry-id");
  const observedHeart = observedVote.locator("button");
  const otherVote = second.locator(`#${panelID} .board-column-live > .board-card .board-vote-controls:not([data-entry-id=\"${observedVoteID}\"])`).first();
  const otherHeart = otherVote.locator("button");
  await expect(observedHeart).toBeEnabled();
  await expect(otherHeart).toBeEnabled();
  await observedHeart.evaluate(element => element.scrollIntoView({ block: "end", inline: "nearest" }));
  await first.evaluate(observedID => {
    const originalSource = [...document.querySelectorAll(".board-vote-controls button[data-hint-instance]")].find(element => element.closest("form")?.dataset.entryId === observedID);
    window.__voteHintProbe = { events: [], originalSource };
    for (const name of ["htmx:sseMessage", "htmx:beforeCleanupElement", "htmx:afterSettle"]) {
      document.addEventListener(name, event => {
        const source = [...document.querySelectorAll(".board-vote-controls [data-hint-instance]")].find(element => element.closest("form")?.dataset.entryId === observedID);
        const target = event.detail?.elt || event.detail?.target;
        const originalSource = window.__voteHintProbe.originalSource;
        window.__voteHintProbe.events.push({ name, hidden: document.querySelector("#control-hint").hidden, sourceConnected: source?.isConnected ?? false, originalSourceConnected: originalSource?.isConnected ?? false, touchesOriginal: Boolean(originalSource && target && (target === originalSource || target.contains(originalSource) || originalSource.contains(target))), sourceBox: source ? { width: source.getBoundingClientRect().width, height: source.getBoundingClientRect().height } : null });
      }, true);
    }
  }, observedVoteID);
  await observedHeart.hover();
  await expect(first.locator("#control-hint")).toBeVisible();
  const observedBounds = await observedHeart.evaluate(button => {
    const form = button.closest("form");
    const rect = element => {
      const bounds = element.getBoundingClientRect();
      return { x: bounds.x, y: bounds.y, width: bounds.width, height: bounds.height };
    };
    return { button: rect(button), form: rect(form) };
  });
  assert.ok(first.viewportSize().height - (observedBounds.button.y + observedBounds.button.height) <= 48, `the hovered card should sit at the lower viewport edge after scrolling: ${JSON.stringify(observedBounds)}`);
  const hintBeforeRemoteVote = await first.locator("#control-hint").evaluate(tip => ({ text: tip.innerText, left: tip.style.left, top: tip.style.top }));
  for (const [x, y] of [[0.2, 0.5], [0.8, 0.5], [0.5, 0.5], [0.02, 0.12], [0.98, 0.88]]) {
    await first.mouse.move(observedBounds.button.x + observedBounds.button.width * x, observedBounds.button.y + observedBounds.button.height * y);
    await expect(first.locator("#control-hint")).toBeVisible();
  }
  const retroIDForHintProbe = new URL(first.url()).pathname.split("/").at(-1);
  const firstRemoteFragment = first.waitForResponse(response => response.url().includes(`/retrospectives/${retroIDForHintProbe}/fragment`) && response.status() === 200);
  await otherHeart.click();
  await firstRemoteFragment;
  await expect(otherHeart).toHaveAttribute("aria-label", "Убрать голос");
  const hintAfterRemoteVote = await first.evaluate(() => ({ events: window.__voteHintProbe.events, originalSourceConnected: window.__voteHintProbe.originalSource?.isConnected ?? false }));
  assert.ok(hintAfterRemoteVote.events.some(event => event.name === "htmx:sseMessage"), `remote vote should arrive over SSE: ${JSON.stringify(hintAfterRemoteVote)}`);
  assert.ok(hintAfterRemoteVote.events.some(event => event.name === "htmx:beforeCleanupElement" && event.touchesOriginal), `the OOB swap should clean up the hovered hint source: ${JSON.stringify(hintAfterRemoteVote.events.filter(event => event.name === "htmx:beforeCleanupElement").slice(0, 3))}`);
  const hintAfterRemoteVoteTip = await first.locator("#control-hint").evaluate(tip => ({ hidden: tip.hidden, text: tip.innerText, left: tip.style.left, top: tip.style.top }));
  assert.equal(hintAfterRemoteVoteTip.hidden, false, "the vote hint should remain visible during a remote SSE update");
  assert.equal(hintAfterRemoteVoteTip.text, hintBeforeRemoteVote.text, "a remote vote should not change this heart's hint text");
  assert.equal(hintAfterRemoteVoteTip.left, hintBeforeRemoteVote.left, "a remote vote should not move the heart hint horizontally");
  assert.equal(hintAfterRemoteVoteTip.top, hintBeforeRemoteVote.top, "a remote vote should not move the heart hint vertically");
  assert.equal(hintAfterRemoteVote.events.find(event => event.name === "htmx:sseMessage")?.hidden, false, "the hint should not be hidden when an SSE message arrives");
  assert.equal(hintAfterRemoteVote.originalSourceConnected, false, "the hovered source is replaced by the OOB swap");

  const firstRemoteUnvote = first.waitForResponse(response => response.url().includes(`/retrospectives/${retroIDForHintProbe}/fragment`) && response.status() === 200);
  await otherHeart.click();
  await firstRemoteUnvote;
  await expect(otherHeart).toHaveAttribute("aria-label", "Нравится");
  await first.evaluate(() => window.scrollTo(0, 0));
  await first.setViewportSize({ width: 1024, height: 900 });
  await observedHeart.hover();
  await expect(observedHeart).toHaveAttribute("aria-describedby", "control-hint");
  const hintBeforeOwnVote = await first.locator("#control-hint").evaluate(tip => ({ text: tip.innerText, left: tip.style.left, top: tip.style.top }));
  const ownVoteFragment = first.waitForResponse(response => response.url().includes(`/retrospectives/${retroIDForHintProbe}/fragment`) && response.status() === 200);
  await observedHeart.click();
  await ownVoteFragment;
  await expect(observedHeart).toHaveAttribute("aria-label", "Убрать голос");
  await expect(first.locator("#control-hint")).toBeVisible();
  const hintAfterOwnVote = await first.locator("#control-hint").evaluate(tip => ({ text: tip.innerText, left: tip.style.left, top: tip.style.top }));
  assert.notEqual(hintAfterOwnVote.text, hintBeforeOwnVote.text, "the heart hint should change from add-vote to remove-vote after clicking");
  assert.equal(hintAfterOwnVote.left, hintBeforeOwnVote.left, "clicking the heart should keep the hint's horizontal position");
  assert.equal(hintAfterOwnVote.top, hintBeforeOwnVote.top, "clicking the heart should keep the hint's vertical position");

  const disabledHeart = first.locator(".board-vote-controls button:disabled").first();
  assert.ok(await first.locator(".board-vote-controls button:disabled").count(), "voting budget should leave disabled hearts to test");
  const disabledForm = disabledHeart.locator("xpath=..");
  const disabledBounds = await disabledForm.boundingBox();
  assert.ok(disabledBounds, "disabled vote control should have a hit area");
  await first.mouse.move(disabledBounds.x + disabledBounds.width / 2, disabledBounds.y + disabledBounds.height / 2);
  await expect(first.locator("#control-hint")).toBeVisible();
  const disabledHintBefore = await first.locator("#control-hint").evaluate(tip => ({ text: tip.innerText, left: tip.style.left, top: tip.style.top }));
  await first.mouse.move(disabledBounds.x + disabledBounds.width - 1, disabledBounds.y + disabledBounds.height / 2);
  await expect(first.locator("#control-hint")).toBeVisible();
  const disabledHintAfter = await first.locator("#control-hint").evaluate(tip => ({ text: tip.innerText, left: tip.style.left, top: tip.style.top }));
  assert.deepEqual(disabledHintAfter, disabledHintBefore, "the disabled heart hint should stay visible in the same position while moving over the control");
  console.log(`Vote hint regression: active bounds=${JSON.stringify(observedBounds)}, remote=${JSON.stringify(hintAfterRemoteVoteTip)}, clicked=${JSON.stringify(hintAfterOwnVote)}, disabled=${JSON.stringify(disabledHintAfter)}`);
  const restoreVoteBudget = first.waitForResponse(response => response.url().includes(`/retrospectives/${retroIDForHintProbe}/fragment`) && response.status() === 200);
  await observedHeart.click();
  await restoreVoteBudget;
  await expect(observedHeart).toHaveAttribute("aria-label", "Нравится");
  await first.evaluate(() => window.scrollTo(0, 0));
  await first.setViewportSize({ width: 1024, height: 900 });
  await leader.setViewportSize({ width: 1024, height: 900 });
  await leader.locator(`#tab-${columnID}`).click();
  const singleLineCandidate = await findSingleLineBoardCard(leader, columnID, separateCardText);
  const escapedCandidateText = singleLineCandidate.text.replaceAll("'", "''");
  execFileSync("sqlite3", [databasePath, `UPDATE cards SET body = 'ZXQ' WHERE retro_id = (SELECT id FROM retrospectives WHERE title = 'Спринт 2') AND column_id = '${columnID}' AND body = '${escapedCandidateText}'`]);
  await leader.reload();
  await expect(leader.locator("#retro-phase-live")).toHaveAttribute("data-phase", "voting", { timeout: 20000 });
  await leader.locator(`#tab-${columnID}`).click();
  const singleLineVotingCard = await findSingleLineBoardCard(leader, columnID, separateCardText);
  const singleLineVotingCardText = "ZXQ";
  for (const theme of ["light", "dark"]) {
    await leader.emulateMedia({ colorScheme: theme });
    await leader.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    for (const width of [1024, 1400]) {
      await leader.setViewportSize({ width, height: 900 });
      const cardScreenshot = width === 1024 ? path.join(artifacts, `card-action-icons-card-voting-1024-${theme}.png`) : undefined;
      const kudosScreenshot = width === 1024 ? path.join(artifacts, `card-action-icons-kudos-voting-1024-${theme}.png`) : undefined;
      await assertSingleLineBoardActions(leader, columnID, singleLineVotingCardText, singleLineActionKudosID, "voting", cardScreenshot, kudosScreenshot);
    }
  }
  await leader.setViewportSize({ width: 1440, height: 1100 });
  await leader.locator(`#tab-${columnID}`).click();
  await capturePhasePanel(leader, "facilitator", "voting");
  await capturePhasePanel(first, "participant-before-done", "voting");
  for (const [page, label] of [[leader, "grouping to voting leader"], [first, "voting participant"], [second, "voting second participant"]]) {
    await page.setViewportSize({ width: 1024, height: 900 });
    await assertNoHorizontalOverflow(page, label);
    await page.setViewportSize({ width: 1440, height: 1100 });
  }
  await first.locator("#tab-kudos").click();
  await assertSelectedBoardTabMatchesPanel(first);
  for (const theme of ["light", "dark"]) {
    await first.emulateMedia({ colorScheme: theme });
    await first.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    for (const width of [1024, 1400]) {
      await first.setViewportSize({ width, height: 900 });
      await assertKudosInlinePickerLayout(first, `voting kudos at ${width}px in ${theme} theme`);
      const sample = first.locator('#panel-kudos .kudos-messages li:has(.kudos-reaction-picker):not(:has(.kudos-reaction-pill))').filter({ hasText: "Спасибо за быстрый ответ" });
      await sample.hover();
      await sample.screenshot({ path: path.join(artifacts, `kudos-voting-inline-${width}-${theme}.png`) });
    }
  }
  await first.setViewportSize({ width: 1440, height: 1100 });
  await first.locator(`#tab-${columnID}`).click();
  await assertSelectedBoardTabMatchesPanel(first);
  await captureKudosBoardScreenshots(first, "voting", first.locator(`#tab-${columnID}`));

  await first.locator(`#tab-${columnID}`).click();
  await assertSelectedBoardTabMatchesPanel(first);
  const firstPanel = first.locator(`#${panelID}`);
  const groupLike = firstPanel.locator(`.board-theme form[data-entry-kind="theme"][data-entry-id="${groupID}"] button`);
  const leaderNotDoneToggle = leader.locator("[data-voting-not-done-toggle]");
  await expect(leaderNotDoneToggle).toBeVisible();
  await leaderNotDoneToggle.click();
  await expect(leader.locator("#voting-not-done-popup")).toBeVisible();
  const popoverTopBeforeUpdate = await leader.locator("#voting-not-done-popup").evaluate(element => element.getBoundingClientRect().top);
  const leaderFragmentAfterVote = leader.waitForResponse(response => response.url().includes(`/retrospectives/${new URL(leader.url()).pathname.split("/")[2]}/fragment`) && response.status() === 200, { timeout: 20000 });
  await groupLike.click();
  await leaderFragmentAfterVote;
  await expect(leader.locator("[data-voting-not-done-toggle]")).toHaveAttribute("aria-expanded", "true");
  await expect(leader.locator("#voting-not-done-popup")).toBeVisible();
  const popoverTopAfterUpdate = await leader.locator("#voting-not-done-popup").evaluate(element => element.getBoundingClientRect().top);
  assert.ok(Math.abs(popoverTopAfterUpdate - popoverTopBeforeUpdate) <= 1, "unfinished voters popup should stay open in place after fragment update");
  await expect(groupLike).toHaveAttribute("aria-label", "Убрать голос", { timeout: 20000 });
  await expect(first.locator(`#tab-${columnID} .board-tab-vote-remaining`)).toHaveText("осталось 0");
  const neighborColumnID = await leader.locator('#board-tab-list [role="tab"][data-column-id]').nth(0).getAttribute("data-column-id");
  await expect(first.locator(`#tab-${neighborColumnID} .board-tab-vote-remaining`)).toHaveText("осталось 1");
  await expect(second.locator(`#${panelID} .board-theme form[data-entry-kind="theme"][data-entry-id="${groupID}"] button`)).toHaveAttribute("aria-label", "Нравится");

  await groupLike.click();
  const deletedCardText = separateCardText;
  const cardToDelete = leader.locator(`#${panelID} .board-column-live > .board-card`).filter({ hasText: deletedCardText }).first();
  const deletedCardID = await cardToDelete.locator('.board-vote-controls input[name="entry_id"]').inputValue();
  assert.ok(deletedCardID, "the card to delete should have an ID");
  await expect(cardToDelete).toBeVisible();
  const moderationStatus = await leader.evaluate(async ({ retroPath, entryID }) => {
    const csrf = document.querySelector('meta[name="csrf-token"]').content;
    const response = await fetch(`${retroPath}/entries/delete`, {
      method: "POST",
      headers: { "Content-Type": "application/x-www-form-urlencoded" },
      body: new URLSearchParams({ csrf, entry_type: "card", entry_id: entryID }),
    });
    return response.status;
  }, { retroPath: new URL(leader.url()).pathname, entryID: deletedCardID });
  assert.equal(moderationStatus, 409, "server must reject moderator deletion after voting starts");
  await expect(leader.locator(`#${panelID} .board-column-live > .board-card`).filter({ hasText: deletedCardText })).toBeVisible();
  await expect(first.locator(".moderated-entry-delete, .moderated-card-delete")).toHaveCount(0);
  await expect(second.locator(".moderated-entry-delete, .moderated-card-delete")).toHaveCount(0);
  await leader.setViewportSize({ width: 1440, height: 1100 });

  const replacementCard = leader.locator(`#${panelID} .board-column-live > .board-card`).nth(3);
  const cardText = (await replacementCard.locator("p").textContent())?.trim();
  assert.ok(cardText, "replacement card should have text");
  const cardLike = replacementCard.locator(".board-vote-controls button");
  const cardID = await replacementCard.locator('.board-vote-controls input[name="entry_id"]').inputValue();
  await cardLike.click();
  await expect(cardLike).toHaveAttribute("aria-label", "Убрать голос", { timeout: 20000 });
  const otherCard = second.locator(`#${panelID} .board-column-live > .board-card`).filter({ hasText: cardText }).first();
  const otherCardLike = otherCard.locator(".board-vote-controls button");
  await otherCardLike.click();
  await expect(otherCardLike).toHaveAttribute("aria-label", "Убрать голос", { timeout: 20000 });

  await first.locator('#tab-kudos').click();
  await assertSelectedBoardTabMatchesPanel(first);
  const ownKudos = first.locator(".kudos-recipient").filter({ has: first.locator("h3").getByText(firstName, { exact: true }) });
  await expect(ownKudos).toHaveCount(1);
  await expect(ownKudos.locator(".kudos-vote-control")).toHaveCount(0);
  const kudosTarget = first.locator(".kudos-recipient")
    .filter({ hasNot: first.locator("h3").getByText(firstName, { exact: true }) })
    .filter({ hasNot: first.locator("h3").getByText(secondName, { exact: true }) })
    .filter({ hasNot: first.locator("h3").getByText(retroFacilitatorName, { exact: true }) })
    .filter({ has: first.locator('.kudos-vote-control button[aria-label="Нравится"]') }).first();
  await expect(kudosTarget).toBeVisible();
  const kudosTargetName = (await kudosTarget.locator("h3").textContent())?.trim();
  assert.ok(kudosTargetName, "target kudos recipient should be named");
  const kudosTargetCard = first.locator(".kudos-recipient").filter({ hasText: kudosTargetName }).first();
  const kudosLike = kudosTargetCard.locator(".kudos-vote-control button");
  await second.locator('#tab-kudos').click();
  await assertSelectedBoardTabMatchesPanel(second);
  const secondKudosTargetForVote = second.locator(".kudos-recipient").filter({ has: second.locator("h3").getByText(kudosTargetName, { exact: true }) });
  const secondKudosLike = secondKudosTargetForVote.locator('.kudos-vote-control button[aria-label="Нравится"]');
  await expect(secondKudosLike).toBeVisible();
  await kudosLike.hover();
  await expect(kudosLike).toHaveAttribute("aria-describedby", "control-hint");
  const kudosVoteHintBefore = await first.locator("#control-hint").evaluate(tip => ({ text: tip.innerText, left: tip.style.left, top: tip.style.top }));
  const kudosVoteBoundsBefore = await kudosLike.boundingBox();
  const firstKudosVoteFragment = first.waitForResponse(response => response.url().includes(`/retrospectives/${new URL(first.url()).pathname.split("/")[2]}/fragment`) && response.status() === 200);
  await secondKudosLike.click();
  await firstKudosVoteFragment;
  const kudosVoteBoundsAfter = await kudosLike.boundingBox();
  assert.ok(kudosVoteBoundsBefore && kudosVoteBoundsAfter, "recipient vote control should stay in the document after SSE");
  const kudosVoteMoved = Math.abs(kudosVoteBoundsBefore.x - kudosVoteBoundsAfter.x) > 1 || Math.abs(kudosVoteBoundsBefore.y - kudosVoteBoundsAfter.y) > 1;
  if (kudosVoteMoved) {
    await expect(first.locator("#control-hint")).toBeHidden();
  } else {
    await expect(first.locator("#control-hint")).toBeVisible();
    assert.deepEqual(await first.locator("#control-hint").evaluate(tip => ({ text: tip.innerText, left: tip.style.left, top: tip.style.top })), kudosVoteHintBefore, "a remote kudos vote SSE update should preserve the recipient heart hint when its source stays put");
  }
  const secondKudosUnvote = secondKudosTargetForVote.locator('.kudos-vote-control button[aria-label="Убрать голос"]');
  await kudosLike.hover();
  await expect(kudosLike).toHaveAttribute("aria-describedby", "control-hint");
  const kudosVoteHintBeforeUnvote = await first.locator("#control-hint").evaluate(tip => ({ text: tip.innerText, left: tip.style.left, top: tip.style.top }));
  const kudosVoteBoundsBeforeUnvote = await kudosLike.boundingBox();
  const firstKudosUnvoteFragment = first.waitForResponse(response => response.url().includes(`/retrospectives/${new URL(first.url()).pathname.split("/")[2]}/fragment`) && response.status() === 200);
  await secondKudosUnvote.click();
  await firstKudosUnvoteFragment;
  const kudosVoteBoundsAfterUnvote = await kudosLike.boundingBox();
  assert.ok(kudosVoteBoundsBeforeUnvote && kudosVoteBoundsAfterUnvote, "recipient vote control should stay in the document after unvote SSE");
  const kudosVoteMovedAfterUnvote = Math.abs(kudosVoteBoundsBeforeUnvote.x - kudosVoteBoundsAfterUnvote.x) > 1 || Math.abs(kudosVoteBoundsBeforeUnvote.y - kudosVoteBoundsAfterUnvote.y) > 1;
  if (kudosVoteMovedAfterUnvote) {
    await expect(first.locator("#control-hint")).toBeHidden();
  } else {
    await expect(first.locator("#control-hint")).toBeVisible();
    assert.deepEqual(await first.locator("#control-hint").evaluate(tip => ({ text: tip.innerText, left: tip.style.left, top: tip.style.top })), kudosVoteHintBeforeUnvote, "removing a remote kudos vote should preserve the recipient heart hint when its source stays put");
  }
  await first.mouse.move(2, 2);
  await kudosLike.click();
  await expect(kudosLike).toHaveAttribute("aria-label", "Убрать голос", { timeout: 20000 });

  const firstKudosMessage = kudosTargetCard.locator(".kudos-messages li").first();
  await chooseKudosReaction(firstKudosMessage, "👏");
  await expect(firstKudosMessage.locator('.kudos-reactions .kudos-reaction-pill[aria-label="Убрать реакцию 👏"]')).toHaveAttribute("aria-pressed", "true");
  await assertVotingReactionPillsHaveNoCounts(first, "voting after reaction");
  await second.locator('#tab-kudos').click();
  await assertSelectedBoardTabMatchesPanel(second);
  const secondKudosTarget = second.locator(".kudos-recipient").filter({ has: second.locator("h3").getByText(kudosTargetName, { exact: true }) });
  const secondKudosMessage = secondKudosTarget.locator(".kudos-messages li").first();
  const secondClapReaction = secondKudosMessage.locator('.kudos-reaction-picker .kudos-reaction-option[aria-label="Поставить реакцию 👏"]');
  await expect(secondClapReaction).toHaveAttribute("aria-pressed", "false");
  await expect(secondKudosMessage.locator(".kudos-reaction-pill")).toHaveCount(0);
  await firstKudosMessage.locator('.kudos-reactions .kudos-reaction-pill[aria-label="Убрать реакцию 👏"]').click();
  await expect(firstKudosMessage.locator(".kudos-reaction-pill")).toHaveCount(0);
  await chooseKudosReaction(firstKudosMessage, "👏");
  await expect(firstKudosMessage.locator('.kudos-reactions .kudos-reaction-pill[aria-label="Убрать реакцию 👏"]')).toHaveAttribute("aria-pressed", "true");
  await expect(secondClapReaction).toHaveAttribute("aria-pressed", "false");

  const markVotingDoneButton = first.getByRole("button", { name: "Я закончил" });
  await expect(markVotingDoneButton).toBeVisible();
  await expect(markVotingDoneButton).toContainText("Я закончил");
  await expect(markVotingDoneButton).not.toHaveClass(/primary/);
  await expect(first.locator("#retro-board-action button.primary:visible")).toHaveCount(0);
  await markVotingDoneButton.click();
  await assertPhasePanelAcrossThemes(first, firstRole, "voting");
  await capturePhasePanel(first, "participant-after-done", "voting");
  await expect(leader.locator("#retro-board-action")).toContainText("Закончили 1 из 10", { timeout: 20000 });
  await expect(firstKudosMessage.locator(".kudos-reaction-picker")).toHaveCount(0);
  await expect(firstKudosMessage.locator(".kudos-reactions .kudos-reaction-pill")).toHaveCount(1);
  await expect(firstKudosMessage.locator(".kudos-reactions button")).toHaveCount(0);
  await expect(firstKudosMessage.locator(".kudos-reactions .kudos-reaction-pill")).toHaveText("👏");
  const finishedReactionPill = firstKudosMessage.locator('.kudos-reactions .kudos-reaction-pill[aria-label="👏"]');
  await expect(finishedReactionPill).toHaveCount(1);
  await expect(finishedReactionPill).toHaveClass(/is-selected/);
  await assertVotingReactionPillsHaveNoCounts(first, "voting after marking done");
  const resumeVotingButton = first.getByRole("button", { name: "Вернуться к голосованию" });
  await expect(resumeVotingButton).toBeVisible();
  await expect(resumeVotingButton).toContainText("Вернуться");
  await expect(resumeVotingButton).not.toHaveClass(/primary/);
  await expect(first.locator("#retro-board-action button.primary:visible")).toHaveCount(0);
  const leaderProgressStatus = leader.locator("#retro-board-action .phase-panel-status");
  await leaderProgressStatus.hover();
  await expect(leader.locator("#control-hint")).toBeVisible();
  const leaderProgressHintBefore = await leader.locator("#control-hint").evaluate(tip => ({ text: tip.innerText, left: tip.style.left, top: tip.style.top }));
  await resumeVotingButton.click();
  await expect(leader.locator("#retro-board-action")).toContainText("Закончили 0 из 10", { timeout: 20000 });
  await expect(leader.locator("#control-hint")).toBeVisible();
  assert.deepEqual(await leader.locator("#control-hint").evaluate(tip => ({ text: tip.innerText, left: tip.style.left, top: tip.style.top })), leaderProgressHintBefore, "phase progress hint should stay in place after an SSE update");
  await leader.mouse.move(2, 2);
  await expect(firstKudosMessage.locator(".kudos-reaction-picker")).toHaveCount(1);
  await expect(firstKudosMessage.locator('.kudos-reactions .kudos-reaction-pill[aria-label="Убрать реакцию 👏"]')).toBeEnabled();
  await chooseKudosReaction(firstKudosMessage, "❤️");
  await expect(firstKudosMessage.locator('.kudos-reactions .kudos-reaction-pill[aria-label="Убрать реакцию ❤️"]')).toHaveAttribute("aria-pressed", "true");

  await resetParticipantPassword(first, memberLogins.get(firstName), first.url(), cardID);

  leader.once("dialog", dialog => dialog.accept());
  await leader.getByRole("button", { name: "Завершить голосование" }).click();
  await expect(leader.locator("#retro-phase-live")).toHaveAttribute("data-phase", "discussion", { timeout: 20000 });
  await expect(first.locator("#retro-phase-live")).toHaveAttribute("data-phase", "discussion", { timeout: 20000 });
  await expect(second.locator("#retro-phase-live")).toHaveAttribute("data-phase", "discussion", { timeout: 20000 });
  await expect(leader.locator(".moderated-card-delete, .moderated-entry-delete")).toHaveCount(0, "moderation delete controls must stay unavailable during discussion");

  const collapseTheme = leader.locator(`#board-column-live-${columnID} > .board-theme`).filter({ hasText: groupedCardText }).first();
  const otherCollapseTheme = leader.locator(`#board-column-live-${firstColumnID} > .board-theme`).filter({ hasText: otherGroupedCardText }).first();
  const participantTheme = second.locator(`#board-column-live-${columnID} > .board-theme`).filter({ hasText: groupedCardText }).first();
  const collapseButton = collapseTheme.locator("[data-theme-collapse-toggle]");
  const columnCollapseButton = leader.locator(`#board-column-live-${columnID} [data-theme-column-toggle]`);
  await expect(collapseButton).toBeVisible();
  const collapseButtonStyle = await collapseButton.evaluate(button => {
    const icon = getComputedStyle(button.querySelector("svg"));
    return { background: getComputedStyle(button).backgroundColor, iconFill: icon.fill, iconStroke: icon.stroke };
  });
  assert.equal(collapseButtonStyle.background, "rgba(0, 0, 0, 0)", `theme collapse control should have a transparent background: ${JSON.stringify(collapseButtonStyle)}`);
  assert.equal(collapseButtonStyle.iconFill, "none", `theme chevron should be an outline icon: ${JSON.stringify(collapseButtonStyle)}`);
  assert.notEqual(collapseButtonStyle.iconStroke, "none", `theme chevron should have a visible stroke: ${JSON.stringify(collapseButtonStyle)}`);
  assert.equal(await collapseButton.locator("[data-theme-collapse-icon]").getAttribute("d"), "m7 14 5-5 5 5", "an expanded theme should show the collapse chevron pointing up");
  const controlledCardsID = await collapseButton.getAttribute("aria-controls");
  assert.ok(controlledCardsID, "theme collapse control should identify its card region");
  await expect(leader.locator(`#${controlledCardsID}`)).toHaveCount(1);
  await expect(columnCollapseButton).toBeVisible();
  await expect(participantTheme).not.toHaveClass(/is-collapsed/);
  await collapseTheme.locator("[data-theme-collapse-title]").click();
  await expect(collapseTheme).toHaveClass(/is-collapsed/);
  await expect(collapseButton).toHaveAttribute("aria-expanded", "false");
  assert.equal(await collapseButton.locator("[data-theme-collapse-icon]").getAttribute("d"), "m7 10 5 5 5-5", "a collapsed theme should show the expand chevron pointing down");
  await expect(collapseTheme.locator(".board-theme-card-count")).toContainText("2 карточки");
  await expect(participantTheme).not.toHaveClass(/is-collapsed/);
  await collapseButton.focus();
  await collapseButton.press("Enter");
  await expect(collapseTheme).not.toHaveClass(/is-collapsed/);
  assert.equal(await collapseButton.evaluate(button => document.activeElement === button), true, "Enter should keep focus on the theme toggle");
  await collapseButton.press("Space");
  await expect(collapseTheme).toHaveClass(/is-collapsed/);
  assert.equal(await collapseButton.evaluate(button => document.activeElement === button), true, "Space should keep focus on the theme toggle");
  await leader.reload();
  await expect(leader.locator("#retro-phase-live")).toHaveAttribute("data-phase", "discussion", { timeout: 20000 });
  await leader.locator(`#tab-${columnID}`).click();
  const restoredCollapseTheme = leader.locator(`#board-column-live-${columnID} > .board-theme`).filter({ hasText: groupedCardText }).first();
  await expect(restoredCollapseTheme).toHaveClass(/is-collapsed/);
  await expect(participantTheme).not.toHaveClass(/is-collapsed/);

  await columnCollapseButton.click();
  await expect(restoredCollapseTheme).not.toHaveClass(/is-collapsed/);
  await expect(columnCollapseButton).toHaveText("Свернуть все темы");
  await columnCollapseButton.click();
  await expect(restoredCollapseTheme).toHaveClass(/is-collapsed/);
  await expect(otherCollapseTheme).not.toHaveClass(/is-collapsed/);
  await expect(columnCollapseButton).toHaveText("Развернуть все темы");
  await columnCollapseButton.click();
  await expect(restoredCollapseTheme).not.toHaveClass(/is-collapsed/);
  await expect(otherCollapseTheme).not.toHaveClass(/is-collapsed/);

  await mkdir(artifacts, { recursive: true });
  for (const theme of ["light", "dark"]) {
    await leader.emulateMedia({ colorScheme: theme });
    await leader.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    await leader.setViewportSize({ width: 1024, height: 900 });
    await waitForAnimations(leader.locator(".board-theme-column-toggle, .board-theme-collapse-toggle"));
    await leader.screenshot({ path: path.join(artifacts, `theme-collapse-expanded-1024-${theme}.png`) });
    await restoredCollapseTheme.locator("[data-theme-collapse-toggle]").click();
    await expect(restoredCollapseTheme).toHaveClass(/is-collapsed/);
    await waitForAnimations(leader.locator(".board-theme-column-toggle, .board-theme-collapse-toggle"));
    await leader.screenshot({ path: path.join(artifacts, `theme-collapse-single-1024-${theme}.png`) });
    await columnCollapseButton.click();
    await expect(restoredCollapseTheme).not.toHaveClass(/is-collapsed/);
    await columnCollapseButton.click();
    await expect(restoredCollapseTheme).toHaveClass(/is-collapsed/);
    await expect(otherCollapseTheme).not.toHaveClass(/is-collapsed/);
    await waitForAnimations(leader.locator(".board-theme-column-toggle, .board-theme-collapse-toggle"));
    await leader.screenshot({ path: path.join(artifacts, `theme-collapse-all-1024-${theme}.png`) });
    await columnCollapseButton.click();
    await expect(restoredCollapseTheme).not.toHaveClass(/is-collapsed/);
  }
  await leader.setViewportSize({ width: 1440, height: 1100 });

  for (const [page, label, role] of [[leader, "discussion leader", leaderRole], [first, "discussion participant", firstRole], [second, "discussion second participant", secondRole]]) {
    await assertCompactBoardButtons(page, label);
    await assertPhasePanelAcrossThemes(page, role, "discussion");
    await page.setViewportSize({ width: 1024, height: 900 });
    await assertNoHorizontalOverflow(page, label);
    for (const tab of await page.locator('#board-tab-list [role="tab"]').all()) {
      await tab.click();
      await assertSelectedBoardTabMatchesPanel(page);
      await assertCardVoteTotalsDoNotOverlapText(page, `${label} at 1024px`);
    }
    await page.setViewportSize({ width: 1400, height: 900 });
    for (const tab of await page.locator('#board-tab-list [role="tab"]').all()) {
      await tab.click();
      await assertSelectedBoardTabMatchesPanel(page);
      await assertCardVoteTotalsDoNotOverlapText(page, `${label} at 1400px`);
    }
    await page.setViewportSize({ width: 1440, height: 1100 });
  }
  for (const theme of ["light", "dark"]) {
    await leader.emulateMedia({ colorScheme: theme });
    await leader.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    for (const width of [1024, 1400]) {
      await leader.setViewportSize({ width, height: 900 });
      await assertSingleLineBoardActions(leader, columnID, singleLineVotingCardText, singleLineActionKudosID, "discussion");
    }
  }
  await leader.setViewportSize({ width: 1440, height: 1100 });
  await leader.locator(`#tab-${columnID}`).click();
  await capturePhasePanel(leader, "facilitator", "discussion");
  await captureKudosBoardScreenshots(leader, "discussion", leader.locator(`#tab-${columnID}`));

  const resultPanel = leader.locator(`#${panelID}`);
  const resultCard = resultPanel.locator(".board-column-live > .board-card").filter({ hasText: cardText }).locator(".board-vote-total");
  const resultGroup = resultPanel.locator(".board-theme").filter({ hasText: groupedCardText }).locator(":scope > .board-vote-total");
  await expect(resultCard).toHaveText("2");
  await expect(resultGroup).toHaveCount(0);
  const resultRecipient = leader.locator(".kudos-recipient").filter({ hasText: kudosTargetName }).locator(".recipient-vote-total");
  await expect(resultRecipient).toHaveText("1");
  await leader.locator("#tab-kudos").click();
  const leaderKudosMessage = leader.locator(".kudos-recipient").filter({ has: leader.locator("h3").getByText(kudosTargetName, { exact: true }) }).locator(".kudos-messages li").first();
  await expect(leaderKudosMessage.getByRole("button", { name: "Поставить реакцию 👏" })).toContainText("1");
  await expect(leaderKudosMessage.getByRole("button", { name: "Поставить реакцию ❤️" })).toContainText("1");
  await first.locator("#tab-kudos").click();
  await assertSelectedBoardTabMatchesPanel(first);
  const firstDiscussionKudosMessage = first.locator(".kudos-recipient").filter({ has: first.locator("h3").getByText(kudosTargetName, { exact: true }) }).locator(".kudos-messages li").first();
  await expect(firstDiscussionKudosMessage.getByRole("button", { name: "Поставить реакцию 👏" })).toContainText("1");
  await expect(firstDiscussionKudosMessage.getByRole("button", { name: "Поставить реакцию ❤️" })).toContainText("1");
  await chooseKudosReaction(firstDiscussionKudosMessage, "😂");
  await expect(firstDiscussionKudosMessage.locator('.kudos-reaction-pill.is-selected[aria-label^="Убрать реакцию 😂"]')).toBeVisible();
  const lastMessageInRecipient = first.locator(".kudos-recipient:has(.kudos-messages > li:last-child .kudos-reaction-picker) .kudos-messages > li:last-child").first();
  await chooseKudosReaction(lastMessageInRecipient, "🔥");
  await expect(lastMessageInRecipient.locator('.kudos-reactions .kudos-reaction-pill.is-selected[aria-label^="Убрать реакцию 🔥"]')).toBeVisible();
  await captureKudosReactionStates(first, "discussion");
  const resultOrder = await resultPanel.locator(".board-column-live > :is(.board-card, .board-theme)").evaluateAll((items, texts) => items.findIndex(item => item.classList.contains("board-card") && item.textContent.includes(texts.cardText)) < items.findIndex(item => item.classList.contains("board-theme") && item.textContent.includes(texts.groupedCardText)), { cardText, groupedCardText });
  assert.equal(resultOrder, true, "card with two likes should appear before the group with zero");
  await expect(resultPanel.locator(".board-vote-controls")).toHaveCount(0);

  const participantResultPanel = second.locator(`#${panelID}`);
  await expect(participantResultPanel.locator(".board-column-live > .board-card").filter({ hasText: cardText }).locator(".board-vote-total")).toHaveText("2");
  await expect(participantResultPanel.locator(".board-theme").filter({ hasText: groupedCardText }).locator(":scope > .board-vote-total")).toHaveCount(0);
  await second.locator("#tab-kudos").click();
  await assertSelectedBoardTabMatchesPanel(second);
  await expect(second.locator(".kudos-recipient").filter({ hasText: kudosTargetName }).locator(".recipient-vote-total")).toHaveText("1");
  const secondDiscussionKudosMessage = second.locator(".kudos-recipient").filter({ has: second.locator("h3").getByText(kudosTargetName, { exact: true }) }).locator(".kudos-messages li").first();
  await expect(secondDiscussionKudosMessage.getByRole("button", { name: "Поставить реакцию 👏" })).toContainText("1");
  await expect(secondDiscussionKudosMessage.getByRole("button", { name: "Поставить реакцию ❤️" })).toContainText("1");
  await expect(second.locator(".board-vote-controls, .kudos-vote-control")).toHaveCount(0);

  const discussionActionText = `Align the next release checklist ${Date.now()}`;
  const selectedTabBeforeAction = `tab-${columnID}`;
  await leader.locator("#tab-action-items").click();
  await assertSelectedBoardTabMatchesPanel(leader);
  const actionItemCountAfterCreate = Number(await leader.locator("#tab-action-items .board-tab-count").textContent()) + 1;
  const actionCreateForm = leader.locator(".action-item-create-form");
  await assertActionItemControlsCompact(actionCreateForm, "action-item tab create");
  await actionCreateForm.locator("#action-item-new-body").fill(discussionActionText);
  await actionCreateForm.locator("#action-item-new-responsible").selectOption({ label: secondName });
  await leader.locator(`#${selectedTabBeforeAction}`).click();
  await assertSelectedBoardTabMatchesPanel(leader);
  await leader.evaluate(themeID => {
    window.__themeCollapseFrames = [];
    document.addEventListener("htmx:oobAfterSwap", event => {
      const target = event.detail?.target;
      if (!target?.matches?.(".board-column-live") && !target?.querySelector?.(".board-column-live")) return;
      const sample = () => {
        const theme = document.querySelector(`.board-theme[data-theme-id="${CSS.escape(themeID)}"]`);
        window.__themeCollapseFrames.push(Boolean(theme?.classList.contains("is-collapsed")));
      };
      sample();
      requestAnimationFrame(sample);
    });
  }, await restoredCollapseTheme.getAttribute("data-theme-id"));
  await restoredCollapseTheme.locator("[data-theme-collapse-toggle]").click();
  await expect(restoredCollapseTheme).toHaveClass(/is-collapsed/);
  const secondReactionMessage = second.locator(".kudos-messages li").filter({ has: second.locator(".kudos-reaction-picker") }).first();
  const secondReactionPill = secondReactionMessage.locator(".kudos-reaction-pill").filter({ hasText: "😂" });
  const reactionCountBeforeToggle = Number((await secondReactionPill.textContent()).match(/\d+/)?.[0] ?? 0);
  const reactionWasSelected = await secondReactionPill.getAttribute("aria-pressed") === "true";
  const expectedReactionCount = reactionCountBeforeToggle + (reactionWasSelected ? -1 : 1);
  const secondReactionKudosID = await secondReactionMessage.locator('input[name="kudos_id"]').first().inputValue();
  await leader.locator("#tab-kudos").click();
  await assertSelectedBoardTabMatchesPanel(leader);
  const leaderReactionMessage = leader.locator(`.kudos-messages li[data-kudos-id="${secondReactionKudosID}"]`);
  const leaderReactionHintSource = leaderReactionMessage.locator('.kudos-reactions button[data-hint-instance]').first();
  await leaderReactionHintSource.hover();
  await expect(leaderReactionHintSource).toHaveAttribute("aria-describedby", "control-hint");
  const leaderReactionHintBefore = await leader.locator("#control-hint").evaluate(tip => ({ text: tip.innerText, left: tip.style.left, top: tip.style.top }));
  const leaderReactionHintBoundsBefore = await leaderReactionHintSource.boundingBox();
  const leaderFragmentUpdate = leader.waitForResponse(response => response.url().includes(`/retrospectives/${new URL(leader.url()).pathname.split("/")[2]}/fragment`) && response.status() === 200, { timeout: 20000 });
  const secondBoardPath = new URL(second.url()).pathname;
  const secondFragmentUpdate = second.waitForResponse(response => response.url().includes(`${secondBoardPath}/fragment`) && response.status() === 200, { timeout: 20000 });
  await chooseKudosReaction(secondReactionMessage, "😂");
  await leaderFragmentUpdate;
  await secondFragmentUpdate;
  const leaderReactionHintBoundsAfter = await leaderReactionHintSource.boundingBox();
  assert.ok(leaderReactionHintBoundsBefore && leaderReactionHintBoundsAfter, "reaction hint source should remain available after SSE");
  const leaderReactionHintMoved = Math.abs(leaderReactionHintBoundsBefore.x - leaderReactionHintBoundsAfter.x) > 1 || Math.abs(leaderReactionHintBoundsBefore.y - leaderReactionHintBoundsAfter.y) > 1;
  if (leaderReactionHintMoved) {
    await expect(leader.locator("#control-hint")).toBeHidden();
  } else {
    await expect(leader.locator("#control-hint")).toBeVisible();
    assert.deepEqual(await leader.locator("#control-hint").evaluate(tip => ({ text: tip.innerText, left: tip.style.left, top: tip.style.top })), leaderReactionHintBefore, "reaction hint should stay in place after a remote reaction SSE update when its source stays put");
  }
  await expect(actionCreateForm.locator("#action-item-new-body")).toHaveValue(discussionActionText);
  await expect(actionCreateForm.locator("#action-item-new-responsible")).toHaveValue(await actionCreateForm.locator("#action-item-new-responsible option").filter({ hasText: secondName }).getAttribute("value"));
  await expect(leaderReactionMessage.locator(".kudos-reaction-pill").filter({ hasText: "😂" })).toContainText(String(expectedReactionCount));

  await second.setViewportSize({ width: 1024, height: 600 });
  const secondRetroPath = new URL(second.url()).pathname;
  const fragmentURL = `${baseURL}${secondRetroPath}/fragment`;
  const cdp = await second.context().newCDPSession(second);
  await cdp.send("Network.enable");
  const emulateNetwork = latency => cdp.send("Network.emulateNetworkConditions", {
    offline: false,
    latency,
    downloadThroughput: -1,
    uploadThroughput: -1,
    connectionType: "wifi",
  });
  await emulateNetwork(500);
  let participantFragmentResponseReceived = false;
  const onParticipantFragmentResponse = response => {
    if (response.url().startsWith(fragmentURL)) participantFragmentResponseReceived = true;
  };
  second.on("response", onParticipantFragmentResponse);
  const participantFragmentRequest = second.waitForRequest(request => request.url().startsWith(fragmentURL), { timeout: 20000 });
  await leader.locator("#tab-action-items").click();
  await assertSelectedBoardTabMatchesPanel(leader);
  await actionCreateForm.locator("#action-item-new-body").scrollIntoViewIfNeeded();
  const pageScrollBeforeAction = await leader.evaluate(() => window.scrollY);
  await actionCreateForm.locator("#action-item-new-body").press("Control+Enter");
  await expect.poll(() => leader.evaluate(() => window.__themeCollapseFrames.length)).toBeGreaterThan(0);
  assert.ok((await leader.evaluate(() => window.__themeCollapseFrames)).every(Boolean), "collapsed themes should stay collapsed from OOB insertion through the next paint frame");
  await expect(leader.locator("#tab-action-items .board-tab-count")).toHaveText(String(actionItemCountAfterCreate), { timeout: 20000 });
  await expect(leader.locator('#board-tab-list [role="tab"][aria-selected="true"]')).toHaveAttribute("id", "tab-action-items");
  await expect(leader).toHaveURL(/#tab-action-items$/);
  await expect(leader.locator("#retro-board-action")).toContainText(`Договорённостей ${actionItemCountAfterCreate}`);
  try {
    await participantFragmentRequest;
    await second.evaluate(() => window.scrollTo(0, Math.min(220, document.documentElement.scrollHeight - window.innerHeight)));
    const participantScrollDuringFragment = await second.evaluate(() => window.scrollY);
    assert.ok(participantScrollDuringFragment > 0, "participant should scroll while the board fragment is in flight");
    assert.equal(participantFragmentResponseReceived, false, "fragment response should still be in flight when the participant scrolls");
    await emulateNetwork(0);
    await expect(second.locator("#tab-action-items .board-tab-count")).toHaveText(String(actionItemCountAfterCreate));
    await expect.poll(() => second.evaluate(() => window.scrollY)).toBe(participantScrollDuringFragment);
  } finally {
    second.off("response", onParticipantFragmentResponse);
    await emulateNetwork(0);
    await cdp.detach();
  }
  await expect(leader.locator('#board-tab-list [role="tab"][aria-selected="true"]')).toHaveAttribute("id", "tab-action-items");
  await expect.poll(async () => Math.abs(await leader.evaluate(() => window.scrollY) - pageScrollBeforeAction)).toBeLessThanOrEqual(32);
  await leader.locator("#tab-action-items").click();
  await assertSelectedBoardTabMatchesPanel(leader);
  const actionItemRow = leader.locator(".retro-action-item-list li").filter({ hasText: discussionActionText });
  const actionItemID = await actionItemRow.locator('input[name="action_item_id"]').first().inputValue();
  const secondCSRF = await second.locator('meta[name="csrf-token"]').getAttribute("content");
  const retroPath = new URL(leader.url()).pathname;
  for (const [suffix, form] of [
    ["action-items", { csrf: secondCSRF, body: "Unauthorized" }],
    ["action-items/edit", { csrf: secondCSRF, action_item_id: actionItemID }],
    ["action-items/update", { csrf: secondCSRF, action_item_id: actionItemID, body: "Unauthorized" }],
    ["action-items/delete", { csrf: secondCSRF, action_item_id: actionItemID }],
    ["discussion/finish", { csrf: secondCSRF }],
  ]) {
    const response = await second.request.post(`${baseURL}${retroPath}/${suffix}`, { form, maxRedirects: 0 });
    assert.equal(response.status(), 403, `participant POST ${suffix} should be forbidden`);
  }
  await expect(second.locator(".action-item-create-form, .action-item-edit-form, .finish-discussion-form")).toHaveCount(0);

  const createActionItem = async (body, responsibleID = "") => {
    await leader.locator("#tab-action-items").click();
    const form = leader.locator(".action-item-create-form");
    await form.locator("#action-item-new-body").fill(body);
    if (responsibleID) await form.locator("#action-item-new-responsible").selectOption(responsibleID);
    await form.locator("button[type=submit]").click();
    return form;
  };
  const emptyActionForm = await createActionItem("");
  await expect(emptyActionForm.locator('[role="alert"]')).toHaveText("Введите текст длиной не больше 500 символов.");
  await expect(emptyActionForm.locator("#action-item-new-body")).toHaveValue("");
  const unavailableResponsibleID = randomUUID();
  await emptyActionForm.locator("#action-item-new-responsible").evaluate((select, id) => select.add(new Option("Unavailable participant", id)), unavailableResponsibleID);
  const responsibleDraft = `Keep this action item draft ${Date.now()}`;
  const invalidOwnerForm = await createActionItem(responsibleDraft, unavailableResponsibleID);
  await expect(invalidOwnerForm.locator('[role="alert"]')).toHaveText("Этого участника нет в команде, выберите другого");
  await expect(invalidOwnerForm.locator("#action-item-new-body")).toHaveValue(responsibleDraft);
  await expect(invalidOwnerForm.locator("#action-item-new-responsible")).toHaveValue(unavailableResponsibleID);

  const longFixtureIDs = Array.from({ length: 30 }, () => `e2e-long-${randomUUID()}`);
  const longFixtureBodies = longFixtureIDs.map((_, index) => `Long action item ${String(index + 1).padStart(2, "0")} `.padEnd(500, "x"));
  const longRetroID = new URL(leader.url()).pathname.split("/")[2];
  const longFixtureRows = longFixtureIDs.map((id, index) => {
    const body = longFixtureBodies[index].replaceAll("'", "''");
    const second = String(index).padStart(2, "0");
    return `INSERT INTO action_items (id, team_id, retro_id, body, responsible_member_id, created_at) SELECT '${id}', team_id, id, '${body}', NULL, '2026-03-01T00:00:${second}.000000000Z' FROM retrospectives WHERE id = '${longRetroID}';`;
  }).join("\n");
  execFileSync("sqlite3", [databasePath, `DELETE FROM action_items WHERE retro_id = '${longRetroID}';`], { encoding: "utf8" });
  execFileSync("sqlite3", [databasePath, longFixtureRows], { encoding: "utf8" });
  await leader.reload();
  await second.reload();
  await leader.locator("#tab-action-items").click();
  await second.locator("#tab-action-items").click();
  await expect(leader.locator("#panel-action-items .retro-action-item-list > li")).toHaveCount(30);
  await expect(second.locator("#tab-action-items .board-tab-count")).toHaveText("30");
  const limitDraft = `Attempt 31st agreement ${Date.now()}`;
  const limitForm = await createActionItem(limitDraft);
  await expect(limitForm.locator('[role="alert"]')).toHaveText("Можно записать не больше 30 договорённостей");
  await expect(limitForm.locator("#action-item-new-body")).toHaveValue(limitDraft);
  for (const theme of ["light", "dark"]) {
    await leader.emulateMedia({ colorScheme: theme });
    await leader.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    for (const width of [1024, 1400]) {
      await leader.setViewportSize({ width, height: 900 });
      const longContentState = await leader.locator("#panel-action-items .retro-action-item-body").evaluateAll(elements => ({
        bodies: elements.filter(element => element.textContent.length === 500).map(element => {
          const style = getComputedStyle(element);
          const rect = element.getBoundingClientRect();
          const textRange = document.createRange();
          textRange.selectNodeContents(element);
          const textRects = [...textRange.getClientRects()].map(textRect => ({
            left: textRect.left,
            right: textRect.right,
            top: textRect.top,
            bottom: textRect.bottom,
          }));
          const actions = element.closest("li").querySelector(".retro-action-item-actions").getBoundingClientRect();
          return {
            length: element.textContent.length,
            width: rect.width,
            scrollWidth: element.scrollWidth,
            whiteSpace: style.whiteSpace,
            textOverflow: style.textOverflow,
            lineClamp: style.webkitLineClamp,
            textRects,
            actions: { left: actions.left, right: actions.right, top: actions.top, bottom: actions.bottom },
            overlapsActions: textRects.some(textRect => textRect.right > actions.left && textRect.left < actions.right && textRect.bottom > actions.top && textRect.top < actions.bottom),
          };
        }),
        documentWidth: document.documentElement.scrollWidth,
        viewportWidth: window.innerWidth,
      }));
      assert.equal(longContentState.bodies.length, 30, `${width}px ${theme}: expected all long action items`);
      const clippedBodies = longContentState.bodies.filter(body => body.width <= 0 || body.scrollWidth > body.width + 1 || body.whiteSpace !== "pre-wrap" || body.textOverflow === "ellipsis" || body.lineClamp !== "none");
      assert.equal(clippedBodies.length, 0, `${width}px ${theme}: long action item text was clipped: ${JSON.stringify(clippedBodies[0])}`);
      assert.ok(longContentState.bodies.every(body => !body.overlapsActions), `${width}px ${theme}: action item icons overlap text: ${JSON.stringify(longContentState.bodies.find(body => body.overlapsActions))}`);
      assert.ok(longContentState.documentWidth <= longContentState.viewportWidth, `${width}px ${theme}: long action items overflow the page`);
    }
  }
  execFileSync("sqlite3", [databasePath, `DELETE FROM action_items WHERE id IN (${longFixtureIDs.map(id => `'${id}'`).join(",")})`], { encoding: "utf8" });
  await leader.reload();
  await second.reload();
  await leader.locator("#tab-action-items").click();
  await second.locator("#tab-action-items").click();
  await createActionItem(discussionActionText, await leader.locator("#action-item-new-responsible option").filter({ hasText: secondName }).getAttribute("value"));
  await expect(leader.locator("#tab-action-items .board-tab-count")).toHaveText("1");

  const actionItemRowAfterFixtures = leader.locator(".retro-action-item-list li").filter({ hasText: discussionActionText });
  const actionItemIDAfterFixtures = await actionItemRowAfterFixtures.locator('input[name="action_item_id"]').first().inputValue();
  await actionItemRowAfterFixtures.locator('form[action*="/action-items/edit"] button').click();
  await expect(actionItemRowAfterFixtures.locator('.action-item-completion-form input[type="checkbox"]')).toBeVisible();
  await assertActionItemControlsCompact(leader.locator(".action-item-edit-form"), "action-item edit");
  const editActionBody = leader.locator(`#action-item-body-${actionItemIDAfterFixtures}`);
  await expect(editActionBody).toBeVisible();
  const updatedActionText = `Keep the checklist current ${Date.now()}`;
  await editActionBody.fill(updatedActionText);
  await leader.locator(".action-item-edit-form").getByRole("button", { name: "Сохранить" }).click();
  await expect(leader.locator(".retro-action-item-body").filter({ hasText: updatedActionText })).toBeVisible({ timeout: 20000 });
  await expect(second.locator(".retro-action-item-body").filter({ hasText: updatedActionText })).toBeVisible({ timeout: 20000 });
  await leader.goto(`${baseURL}${retroPath}#tab-action-items`);
  await leader.locator("#tab-action-items").click();
  await expect(leader.locator(".retro-action-item-body").filter({ hasText: updatedActionText })).toBeVisible();

  await mkdir(artifacts, { recursive: true });
  for (const theme of ["light", "dark"]) {
    for (const page of [leader, second]) {
      await page.emulateMedia({ colorScheme: theme });
      await page.evaluate(selectedTheme => {
        localStorage.setItem("kudoretro-theme", selectedTheme);
        document.documentElement.dataset.theme = selectedTheme;
      }, theme);
      const role = page === leader ? "facilitator" : "participant";
      for (const width of [1024, 1400]) {
        await page.setViewportSize({ width, height: 900 });
        if (page === leader) {
          await leader.locator(".action-item-create-form textarea").fill("Field background comparison");
          await leader.locator(".action-item-create-form textarea").evaluate(element => element.blur());
          for (const selector of [".action-item-create-form textarea", ".action-item-create-form select"]) {
            await expect.poll(async () => {
              const expected = collectFieldColors[theme];
              const actual = await leader.locator(selector).evaluate(element => getComputedStyle(element).backgroundColor);
              return actual === expected;
            }, { message: `${selector} background should match the collect card field at ${width}px in ${theme} theme` }).toBe(true);
          }
          await leader.locator(".action-item-create-form textarea").fill("");
          await leader.locator(".action-item-create-form textarea").evaluate(element => element.blur());
        }
        await assertActionItemsTab(page, width, "discussion", role);
        if (width === 1024) {
          await page.screenshot({ path: path.join(artifacts, `discussion-action-items-tab-${role}-${width}-${theme}.png`), fullPage: true });
        }
      }
    }
  }
  await leader.setViewportSize({ width: 1440, height: 1100 });
  await second.setViewportSize({ width: 1440, height: 1100 });

  const updatedActionRow = leader.locator(".retro-action-item-list li").filter({ hasText: updatedActionText });
  leader.once("dialog", dialog => dialog.accept());
  await updatedActionRow.locator('form[action$="/action-items/delete"] button').click();
  await expect(leader.locator(".retro-action-items-empty")).toHaveText("Пока нет договорённостей", { timeout: 20000 });
  await expect(second.locator(".retro-action-items-empty")).toHaveText("Пока нет договорённостей", { timeout: 20000 });
  const finalActionText = `Send release notes ${Date.now()}`;
  await leader.locator(".action-item-create-form textarea").fill(finalActionText);
  await leader.locator(".action-item-create-form textarea").press("Control+Enter");
  await expect(leader.locator("#tab-action-items .board-tab-count")).toHaveText("1", { timeout: 20000 });
  await expect(second.locator("#tab-action-items .board-tab-count")).toHaveText("1", { timeout: 20000 });
  await expect(second.locator(".retro-action-item-body").filter({ hasText: finalActionText })).toHaveCount(1);

  const actionItemBeforeStaleToggle = leader.locator(".retro-action-item-list li").filter({ hasText: finalActionText });
  const actionItemIDBeforeStaleToggle = await actionItemBeforeStaleToggle.locator('input[name="action_item_id"]').first().inputValue();
  const completedBoardCheckbox = actionItemBeforeStaleToggle.locator('.action-item-completion-form input[type="checkbox"]');
  await completedBoardCheckbox.check();
  await expect(completedBoardCheckbox).toBeChecked();
  const staleTogglePage = await leader.context().newPage();
  await staleTogglePage.goto(`${baseURL}/action-items?status=done`);
  const staleCompletedItem = staleTogglePage.locator(`.team-action-item-list input[name="action_item_id"][value="${actionItemIDBeforeStaleToggle}"]`);
  const staleCompletedCheckbox = staleCompletedItem.locator("xpath=..//input[@type='checkbox']");
  await expect(staleCompletedCheckbox).toBeChecked();
  leader.once("dialog", dialog => dialog.accept());
  await actionItemBeforeStaleToggle.locator('form[action$="/action-items/delete"] button').click();
  await expect(leader.locator(`.retro-action-item-list input[name="action_item_id"][value="${actionItemIDBeforeStaleToggle}"]`)).toHaveCount(0);
  await staleCompletedCheckbox.uncheck();
  await expect(staleCompletedCheckbox).toBeChecked();
  await expect(staleCompletedItem.locator("xpath=ancestor::form").locator(".action-item-completion-error")).toHaveText("Договорённость уже удалена.");
  await staleTogglePage.close();
  await leader.locator(".action-item-create-form textarea").fill(finalActionText);
  await leader.locator(".action-item-create-form textarea").press("Control+Enter");
  await expect(leader.locator("#tab-action-items .board-tab-count")).toHaveText("1", { timeout: 20000 });

  const discussionCompletion = leader.locator(".retro-action-item-list li").filter({ hasText: finalActionText }).locator('.action-item-completion-form input[type="checkbox"]');
  await discussionCompletion.check();
  await expect(discussionCompletion).toBeChecked();
  await leader.reload();
  await expect(leader.locator("#retro-phase-live")).toHaveAttribute("data-phase", "discussion");
  await leader.locator("#tab-action-items").click();
  const discussionCompletionAfterReload = leader.locator(".retro-action-item-list li").filter({ hasText: finalActionText }).locator('.action-item-completion-form input[type="checkbox"]');
  await expect(discussionCompletionAfterReload).toBeChecked();
  await discussionCompletionAfterReload.uncheck();
  await expect(discussionCompletionAfterReload).not.toBeChecked();
  await leader.reload();
  await expect(leader.locator("#retro-phase-live")).toHaveAttribute("data-phase", "discussion");
  await leader.locator("#tab-action-items").click();
  await expect(leader.locator(".retro-action-item-list li").filter({ hasText: finalActionText }).locator('.action-item-completion-form input[type="checkbox"]')).not.toBeChecked();
  await expect(leader.locator(".retro-action-item-body").filter({ hasText: finalActionText })).toBeVisible();
  await expect(leader.locator(`#${panelID} .board-column-live > .board-card`).filter({ hasText: cardText }).locator(".board-vote-total")).toHaveText("2");

  leader.once("dialog", dialog => dialog.dismiss());
  await leader.getByRole("button", { name: "Завершить обсуждение" }).click();
  await expect(leader.locator("#retro-phase-live")).toHaveAttribute("data-phase", "discussion");
  await expect(leader.getByRole("button", { name: "Завершить обсуждение" })).toBeVisible();
  leader.once("dialog", dialog => dialog.accept());
  await leader.getByRole("button", { name: "Завершить обсуждение" }).click();
  await expect(leader.locator("#retro-phase-live")).toHaveAttribute("data-phase", "results", { timeout: 20000 });
  await expect(second.locator("#retro-phase-live")).toHaveAttribute("data-phase", "results", { timeout: 20000 });
  await expect(leader.locator(".moderated-card-delete, .moderated-entry-delete")).toHaveCount(0, "moderation delete controls must stay unavailable in results");
  await leader.locator(`#tab-${columnID}`).click();
  const resultsTheme = leader.locator(`#board-column-live-${columnID} > .board-theme`).filter({ hasText: groupedCardText }).first();
  await expect(resultsTheme.locator("[data-theme-collapse-toggle]")).toBeVisible();
  await expect(resultsTheme).toHaveClass(/is-collapsed/);
  await resultsTheme.locator("[data-theme-collapse-toggle]").click();
  await expect(resultsTheme).not.toHaveClass(/is-collapsed/);
  await leader.locator("#tab-action-items").click();
  const resultsCompletion = leader.locator(".retro-action-item-list li").filter({ hasText: finalActionText }).locator('.action-item-completion-form input[type="checkbox"]');
  await resultsCompletion.check();
  await expect(resultsCompletion).toBeChecked();
  await leader.reload();
  await expect(leader.locator("#retro-phase-live")).toHaveAttribute("data-phase", "results");
  await leader.locator("#tab-action-items").click();
  const resultsCompletionAfterReload = leader.locator(".retro-action-item-list li").filter({ hasText: finalActionText }).locator('.action-item-completion-form input[type="checkbox"]');
  await expect(resultsCompletionAfterReload).toBeChecked();
  await resultsCompletionAfterReload.uncheck();
  await expect(resultsCompletionAfterReload).not.toBeChecked();
  await leader.reload();
  await expect(leader.locator("#retro-phase-live")).toHaveAttribute("data-phase", "results");
  await leader.locator("#tab-action-items").click();
  await expect(leader.locator(".retro-action-item-list li").filter({ hasText: finalActionText }).locator('.action-item-completion-form input[type="checkbox"]')).not.toBeChecked();
  for (const page of [leader, second]) {
    await expect(page.locator(".board-vote-total--empty, .recipient-vote-total--empty")).toHaveCount(0);
    await expect(page.locator(".board-vote-total, .recipient-vote-total").filter({ hasText: /0/ })).toHaveCount(0);
  }
  await assertCompactBoardButtons(leader, "results leader");
  await assertCompactBoardButtons(second, "results participant");
  await assertPhasePanelAcrossThemes(leader, "facilitator", "results");
  await capturePhasePanel(leader, "facilitator", "results");
  await assertPhasePanelAcrossThemes(first, "participant", "results");
  await assertPhasePanelAcrossThemes(second, "participant", "results");
  const resultsRetroPath = new URL(leader.url()).pathname;
  execFileSync("sqlite3", [databasePath, `UPDATE themes SET title = '', vote_count = 1 WHERE id = '${groupID}'`]);
  await leader.goto(`${baseURL}${resultsRetroPath}?e2e-results-default=1`);
  await expect(leader.locator("#retro-phase-live")).toHaveAttribute("data-phase", "results");
  await leader.locator(`#tab-${columnID}`).click();
  const votedCollapseTheme = leader.locator(`#board-column-live-${columnID} > .board-theme`).filter({ hasText: groupedCardText }).first();
  await expect(votedCollapseTheme.locator(":scope > .board-vote-total")).toContainText("1");
  if (!await votedCollapseTheme.evaluate(theme => theme.classList.contains("is-collapsed"))) {
    await votedCollapseTheme.locator("[data-theme-collapse-toggle]").click();
  }
  await expect(votedCollapseTheme).toHaveClass(/is-collapsed/);
  for (const theme of ["light", "dark"]) {
    await leader.emulateMedia({ colorScheme: theme });
    await leader.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    await leader.setViewportSize({ width: 1024, height: 900 });
    await waitForAnimations(leader.locator(".board-theme-column-toggle, .board-theme-collapse-toggle"));
    await votedCollapseTheme.screenshot({ path: path.join(artifacts, `theme-collapse-voted-1024-${theme}.png`) });
  }
  for (const [page, role] of [[leader, "facilitator"], [second, "participant"]]) {
    await page.goto(`${baseURL}${resultsRetroPath}?e2e-results-default=1`);
    await expect(page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "results");
    for (const theme of ["light", "dark"]) {
      await page.emulateMedia({ colorScheme: theme });
      await page.evaluate(selectedTheme => {
        localStorage.setItem("kudoretro-theme", selectedTheme);
        document.documentElement.dataset.theme = selectedTheme;
      }, theme);
      for (const width of [1024, 1400]) {
        await page.setViewportSize({ width, height: 900 });
        await expect(page.locator('#tab-results[aria-selected="true"]')).toBeVisible();
        await expect(page.locator("#panel-results")).toBeVisible();
        await assertNoHorizontalOverflow(page, `results tab for ${role} at ${width}px in ${theme} theme`);
        const sortedKudos = await page.locator("#panel-results .retro-results-kudos > li").evaluateAll(items => items.map(item => ({
          name: item.querySelector(".retro-results-recipient > span:nth-child(2)")?.textContent?.trim() ?? "",
          votes: Number.parseInt(item.querySelector("[data-result-votes]")?.textContent ?? "0", 10),
          messages: Number.parseInt(item.querySelector("[data-result-kudos-count]")?.textContent ?? "0", 10),
        })));
        assert.equal(await page.locator("#panel-results .retro-results-recipient-stat[data-hint-title]").count(), await page.locator("#panel-results .retro-results-recipient-stat").count(), "results recipient counters should expose descriptive hints");
        assert.ok(sortedKudos.length >= 2, "results fixture should include multiple kudos recipients");
        assert.equal(await page.locator("#panel-results .kudos-message-text, #panel-results .retro-results-kudos-messages").count(), 0, "results summary should not render kudos message text");
        assert.equal(await page.locator("#panel-results .retro-results-votes, #panel-results .retro-results-recipient-stat").filter({ hasText: /^0/ }).count(), 0, "results summary should omit zero vote counts");
        const unnamedTheme = page.locator("#panel-results .retro-results-highlights > li").filter({ has: page.locator(".retro-results-item-title").getByText(groupFirstCardText, { exact: true }) });
        await expect(unnamedTheme.locator(".retro-results-item-title")).toHaveText(groupFirstCardText);
        await expect(unnamedTheme.locator(".retro-results-theme-cards")).toContainText(groupedCardText);
        assert.match(await unnamedTheme.innerText(), /2 карточки/);
        assert.doesNotMatch(await unnamedTheme.innerText(), /2\s+2\s+карточки/, "theme card count should not be duplicated");
        assert.ok(sortedKudos.some((item, index) => index > 0 && item.votes === sortedKudos[index - 1].votes), "results fixture should include tied kudos vote totals");
        for (let index = 1; index < sortedKudos.length; index++) {
          const previous = sortedKudos[index - 1];
          const current = sortedKudos[index];
          assert.ok(previous.votes > current.votes || previous.votes === current.votes && (previous.messages > current.messages || previous.messages === current.messages && previous.name <= current.name), `kudos recipients should have deterministic vote/message/name order: ${JSON.stringify(sortedKudos)}`);
        }
        if (role === "participant" && width === 1024) {
          await page.screenshot({ path: path.join(artifacts, `results-summary-participant-1024-${theme}.png`), fullPage: true });
        }
        await page.locator("#board-tab-row").screenshot({ path: path.join(artifacts, `results-tab-row-${role}-${width}-${theme}.png`) });
        if (role === "facilitator" && width === 1024) {
          await page.locator("#board-tab-row").screenshot({ path: path.join(artifacts, `results-phase-panel-facilitator-1024-${theme}.png`) });
          const exportHint = page.locator(".results-export-menu > summary");
          await assertHintVisible(page, exportHint, `results export hint ${theme}`, path.join(artifacts, `control-hint-results-${width}-${theme}.png`));
          await page.mouse.move(2, 2);
          await expect(page.locator("#control-hint")).toBeHidden();
        }
      }
    }
  }
  const resultTitle = (await second.locator(".site-retro-title").textContent())?.trim();
  assert.ok(resultTitle, "results board should show its title in navigation");
  const exportMenu = second.locator(".results-export-menu");
  const exportSummary = exportMenu.locator(":scope > summary");
  await expect(exportSummary).toHaveAttribute("aria-label", "Экспорт");
  await expect(exportMenu.locator("[data-results-export]")).toHaveText(["Markdown", "Confluence"]);
  for (const theme of ["light", "dark"]) {
    await second.emulateMedia({ colorScheme: theme });
    await second.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    for (const width of [390, 1024]) {
      await second.setViewportSize({ width, height: 900 });
      await second.locator("#results-copy-feedback").evaluate(element => {
        element.textContent = "";
        element.hidden = true;
      });
      await exportSummary.scrollIntoViewIfNeeded();
      await expect(exportSummary).toBeVisible();
      await second.screenshot({ path: path.join(artifacts, `results-export-closed-${width}-${theme}.png`) });

      const beforeOpen = await exportSummary.boundingBox();
      await exportSummary.focus();
      await second.keyboard.press("Enter");
      await expect(exportMenu).toHaveAttribute("open", "");
      await waitForAnimations(exportMenu.locator(".results-export-menu-item"));
      const openState = await second.evaluate(() => {
        const summary = document.querySelector(".results-export-menu > summary");
        const menu = document.querySelector(".results-export-menu-items");
        const panel = getComputedStyle(menu).backgroundColor;
        const parse = color => {
          const channels = color.match(/[\d.]+/g).map(Number);
          const linear = channels.slice(0, 3).map(channel => {
            const value = channel / 255;
            return value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4;
          });
          return linear[0] * 0.2126 + linear[1] * 0.7152 + linear[2] * 0.0722;
        };
        const menuBounds = menu.getBoundingClientRect();
        const summaryBounds = summary.getBoundingClientRect();
        const textStyles = [...menu.querySelectorAll(".results-export-menu-item")].map(item => {
          const style = getComputedStyle(item);
          const background = style.backgroundColor === "rgba(0, 0, 0, 0)" ? panel : style.backgroundColor;
          const values = [parse(style.color), parse(background)].sort((left, right) => right - left);
          return { color: style.color, background, contrast: (values[0] + 0.05) / (values[1] + 0.05) };
        });
        return {
          summary: { x: summaryBounds.x, y: summaryBounds.y, width: summaryBounds.width, height: summaryBounds.height },
          menu: { left: menuBounds.left, right: menuBounds.right, top: menuBounds.top, bottom: menuBounds.bottom, width: menuBounds.width },
          viewport: { width: innerWidth, height: innerHeight },
          textStyles,
        };
      });
      const afterOpen = await exportSummary.boundingBox();
      assert.ok(Math.abs(afterOpen.y - beforeOpen.y) <= 0.5, `Export trigger should not move when menu opens at ${width}px ${theme}`);
      assert.ok(Math.abs(afterOpen.x - beforeOpen.x) <= 0.5, `Export trigger should not move horizontally when menu opens at ${width}px ${theme}`);
      assert.ok(Math.abs(openState.menu.right - (openState.summary.x + openState.summary.width)) <= 1, `Export menu should align to the trigger's right edge at ${width}px ${theme}`);
      assert.ok(openState.menu.top >= openState.summary.y + openState.summary.height, `Export menu should be below its trigger at ${width}px ${theme}`);
      assert.ok(openState.menu.left >= 0 && openState.menu.right <= openState.viewport.width, `Export menu should stay inside the viewport at ${width}px ${theme}: ${JSON.stringify(openState)}`);
      assert.ok(openState.menu.bottom <= openState.viewport.height, `Export menu should stay vertically inside the viewport at ${width}px ${theme}`);
      assert.ok(openState.textStyles.every(style => style.contrast >= 4.5), `Export menu text contrast should be at least 4.5:1 at ${width}px ${theme}: ${JSON.stringify(openState.textStyles)}`);
      await second.screenshot({ path: path.join(artifacts, `results-export-open-${width}-${theme}.png`) });

      const markdownOption = exportMenu.locator('[data-results-export][data-export-url$="export.md"]');
      await markdownOption.hover();
      await waitForAnimations(markdownOption);
      await second.screenshot({ path: path.join(artifacts, `results-export-hover-${width}-${theme}.png`) });
      await exportSummary.focus();
      await second.keyboard.press("Tab");
      await expect(markdownOption).toBeFocused();
      await waitForAnimations(markdownOption);
      const focusedTextContrast = await markdownOption.evaluate(item => {
        const parse = color => {
          const channels = color.match(/[\d.]+/g).map(Number);
          const linear = channels.slice(0, 3).map(channel => {
            const value = channel / 255;
            return value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4;
          });
          return linear[0] * 0.2126 + linear[1] * 0.7152 + linear[2] * 0.0722;
        };
        const style = getComputedStyle(item);
        const parentBackground = getComputedStyle(item.parentElement).backgroundColor;
        const background = style.backgroundColor === "rgba(0, 0, 0, 0)" ? parentBackground : style.backgroundColor;
        const values = [parse(style.color), parse(background)].sort((left, right) => right - left);
        return (values[0] + 0.05) / (values[1] + 0.05);
      });
      assert.ok(focusedTextContrast >= 4.5, `Focused export item contrast should be at least 4.5:1 at ${width}px ${theme}: ${focusedTextContrast}`);
      await second.screenshot({ path: path.join(artifacts, `results-export-focus-${width}-${theme}.png`) });
      await second.keyboard.press("Enter");
      await expect(second.locator("#results-copy-feedback")).toHaveText("Скопировано");
      const copiedResults = await second.evaluate(() => navigator.clipboard.readText());
      assert.ok(copiedResults.includes(`# ${resultTitle}`), `clipboard should contain the Markdown results title at ${width}px ${theme}`);

      await exportSummary.focus();
      await second.keyboard.press("Enter");
      const confluenceOption = exportMenu.locator('[data-results-export][data-export-url$="export.confluence"]');
      await confluenceOption.click();
      await expect(second.locator("#results-copy-feedback")).toHaveText("Скопировано");
      const confluenceResults = await second.evaluate(() => navigator.clipboard.readText());
      assert.ok(confluenceResults.includes(`h1. ${resultTitle}`), `clipboard should contain the Confluence results title at ${width}px ${theme}`);
    }
  }
  await second.setViewportSize({ width: 1024, height: 900 });
  await exportSummary.focus();
  await second.keyboard.press("Enter");
  await expect(exportMenu).toHaveAttribute("open", "");
  await second.keyboard.press("Escape");
  await expect(exportMenu).not.toHaveAttribute("open", "");
  assert.equal(await second.evaluate(() => document.activeElement?.matches(".results-export-menu > summary")), true, "Escape should return focus to the Export button");
  await exportSummary.click();
  await expect(exportMenu).toHaveAttribute("open", "");
  await second.locator("#panel-results h2").first().click();
  await expect(exportMenu).not.toHaveAttribute("open", "");
  await second.evaluate(() => {
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText: async () => { throw new Error("clipboard unavailable"); } },
    });
  });
  await exportSummary.focus();
  await second.keyboard.press("Enter");
  await exportMenu.locator('[data-results-export][data-export-url$="export.md"]').click();
  const fallback = second.locator("#results-copy-fallback");
  await expect(fallback).toBeVisible();
  const fallbackSelection = await fallback.evaluate(element => ({
    value: element.value,
    start: element.selectionStart,
    end: element.selectionEnd,
  }));
  assert.ok(fallbackSelection.value.includes(`# ${resultTitle}`), "manual copy fallback should show the export text");
  assert.equal(fallbackSelection.start, 0, "manual copy fallback should select from the start");
  assert.equal(fallbackSelection.end, fallbackSelection.value.length, "manual copy fallback should select all export text");
  await expect(second.locator(".results-copy-instruction")).toHaveText("Скопируйте вручную: Ctrl+C");
  const markdownResults = await (await second.request.get(new URL(`/retrospectives/${new URL(second.url()).pathname.split("/")[2]}/export.md`, baseURL).toString())).text();
  assert.ok(markdownResults.includes("## Kudos спринта"));
  assert.match(markdownResults, /\*\*1 голос, группа:\*\* Тема \(\d+ карточки?\)/, "untitled groups should have a non-empty Markdown heading");
  assert.doesNotMatch(markdownResults, /отправитель|автор:/i, "export must not include kudos senders");
  const recipientNames = new Set(await second.locator("#panel-results .retro-results-recipient > span:nth-child(2)").allTextContents().then(names => names.map(name => name.trim())));
  const actionItemResponsibleNames = new Set(await second.locator("#panel-results .retro-action-item-responsible span").allTextContents().then(names => names.map(name => name.trim())));
  const hiddenSenderName = [firstName, secondName, ...memberLogins.keys()].find(name => name !== retroFacilitatorName && !recipientNames.has(name) && !actionItemResponsibleNames.has(name));
  assert.ok(hiddenSenderName, "results fixture should include a team member who is not a kudos recipient");
  assert.equal(markdownResults.includes(hiddenSenderName), false, "export must not disclose a team member as a kudos sender");
  for (const account of memberLogins.values()) assert.equal(markdownResults.includes(account.email), false, "export must not include participant emails");
  assert.equal(await leader.locator(".next-retro-action").count(), 1, "facilitator should be offered a next retrospective");
  assert.equal(await second.locator(".next-retro-action").count(), 0, "participants should not be offered a next retrospective");
  await expect(leader.locator("#panel-results .retro-action-item-body").filter({ hasText: finalActionText })).toBeVisible();
  await expect(second.locator("#panel-results .retro-action-item-body").filter({ hasText: finalActionText })).toBeVisible();
  await expect(leader.locator(".action-item-create-form, .action-item-edit-form, .finish-discussion-form")).toHaveCount(0);
  await expect(second.locator(".action-item-create-form, .action-item-edit-form, .finish-discussion-form")).toHaveCount(0);
  await expect(leader.locator(`#${panelID} .board-column-live > .board-card`).filter({ hasText: cardText }).locator(".board-vote-total")).toHaveText("2");
  await expect(leader.locator(`#${panelID} .board-theme`).filter({ hasText: groupedCardText }).locator(":scope > .board-vote-total")).toHaveText("1");
  await expect(leader.locator(".kudos-recipient").filter({ hasText: kudosTargetName }).locator(".recipient-vote-total")).toHaveText("1");
  await expect(second.locator(`#${panelID} .board-column-live > .board-card`).filter({ hasText: cardText }).locator(".board-vote-total")).toHaveText("2");
  await expect(second.locator(`#${panelID} .board-theme`).filter({ hasText: groupedCardText }).locator(":scope > .board-vote-total")).toHaveText("1");
  await expect(second.locator(".kudos-recipient").filter({ hasText: kudosTargetName }).locator(".recipient-vote-total")).toHaveText("1");
  const retroID = new URL(leader.url()).pathname.split("/")[2];
  const remainingReactionRows = execFileSync("sqlite3", [databasePath, `SELECT count(*) FROM kudos_reactions WHERE retro_id = '${retroID}'`], { encoding: "utf8" }).trim();
  assert.equal(remainingReactionRows, "0", "results should retain only reaction totals, not private reaction keys");
  await leader.locator("#tab-kudos").click();
  await second.locator("#tab-kudos").click();
  const resultKudosMessage = second.locator(".kudos-recipient").filter({ hasText: kudosTargetName }).locator(".kudos-messages li").first();
  await expect(resultKudosMessage.locator('.kudos-reaction-pill[aria-label^="👏"]')).toContainText("1");
  await expect(resultKudosMessage.locator('.kudos-reaction-pill[aria-label^="❤️"]')).toContainText("1");
  const kudosMessageID = await resultKudosMessage.getAttribute("data-kudos-id");
  assert.ok(kudosMessageID, "results kudos message should expose its ID for the moderator form");
  const moderatorKudosMessage = leader.locator(`.kudos-messages li[data-kudos-id="${kudosMessageID}"]`);
  await expect(second.locator(".moderated-entry-delete")).toHaveCount(0);
  for (const theme of ["light", "dark"]) {
    await leader.emulateMedia({ colorScheme: theme });
    await leader.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    await leader.setViewportSize({ width: 1024, height: 900 });
    await leader.locator("#tab-kudos").click();
    await moderatorKudosMessage.hover();
    await moderatorKudosMessage.screenshot({ path: path.join(artifacts, `moderation-kudos-results-no-delete-1024-${theme}.png`) });
  }
  await leader.setViewportSize({ width: 1440, height: 1100 });
  await leader.locator("#tab-kudos").click();
  await expect(moderatorKudosMessage.locator('.kudos-message-delete button[aria-label="Удалить запись"]')).toHaveCount(0);
  const kudosModerationStatus = await leader.evaluate(async ({ retroPath, entryID }) => {
    const csrf = document.querySelector('meta[name="csrf-token"]').content;
    const response = await fetch(`${retroPath}/entries/delete`, {
      method: "POST",
      headers: { "Content-Type": "application/x-www-form-urlencoded" },
      body: new URLSearchParams({ csrf, entry_type: "kudos", entry_id: entryID }),
    });
    return response.status;
  }, { retroPath: new URL(leader.url()).pathname, entryID: kudosMessageID });
  assert.equal(kudosModerationStatus, 409, "server must reject moderator deletion in results");
  await expect(leader.locator(`.kudos-messages li[data-kudos-id="${kudosMessageID}"]`)).toHaveCount(1);
  await expect(second.locator(`.kudos-messages li[data-kudos-id="${kudosMessageID}"]`)).toHaveCount(1);
  for (const theme of ["light", "dark"]) {
    for (const page of [leader, second]) {
      await page.emulateMedia({ colorScheme: theme });
      await page.evaluate(selectedTheme => {
        localStorage.setItem("kudoretro-theme", selectedTheme);
        document.documentElement.dataset.theme = selectedTheme;
      }, theme);
      const role = page === leader ? "facilitator" : "participant";
      for (const width of [1024, 1400]) {
        await assertActionItemsTab(page, width, "results", role);
        if (page === second && width === 1024) {
          await page.screenshot({ path: path.join(artifacts, `results-action-items-tab-participant-${width}-${theme}.png`), fullPage: true });
        }
      }
    }
  }
  return usedNames;
};

const facilitatorReassignmentScenario = async (memberLogins, adminPage) => {
  const transferTeamID = e2eTeamID;
  const isAdminAccount = account => execFileSync("sqlite3", [databasePath, `SELECT is_admin FROM team_members WHERE team_id='${transferTeamID}' AND account_id=(SELECT id FROM accounts WHERE email='${account.email}') AND archived_at IS NULL;`], { encoding: "utf8" }).trim() === "1";
  const facilitatorAccount = [...memberLogins.values()].find(account => !isAdminAccount(account) && authenticatedAccountEmails.has(account.email) && !passwordResetAccountEmails.has(account.email));
  const nextFacilitatorAccount = [...memberLogins.values()].find(account => account !== facilitatorAccount && !isAdminAccount(account) && authenticatedAccountEmails.has(account.email) && !passwordResetAccountEmails.has(account.email));
  const adminAccount = [...memberLogins.values()].find(isAdminAccount);
  assert.ok(facilitatorAccount && nextFacilitatorAccount && adminAccount, "the fixture needs an admin and two participants");
  const facilitatorName = [...memberLogins.entries()].find(([, account]) => account.email === facilitatorAccount.email)?.[0];
  const nextFacilitatorName = [...memberLogins.entries()].find(([, account]) => account.email === nextFacilitatorAccount.email)?.[0];
  assert.ok(facilitatorName && nextFacilitatorName, "the fixture should map transfer accounts to member names");
  const facilitatorMemberID = execFileSync("sqlite3", [databasePath, `SELECT id FROM team_members WHERE account_id=(SELECT id FROM accounts WHERE email='${facilitatorAccount.email}') AND archived_at IS NULL;`], { encoding: "utf8" }).trim();
  const nextFacilitatorMemberID = execFileSync("sqlite3", [databasePath, `SELECT id FROM team_members WHERE account_id=(SELECT id FROM accounts WHERE email='${nextFacilitatorAccount.email}') AND archived_at IS NULL;`], { encoding: "utf8" }).trim();
  execFileSync("sqlite3", [databasePath, "UPDATE retrospectives SET phase='results', votes_per_column=COALESCE(votes_per_column, 1);"]);
  execFileSync("sqlite3", [databasePath, `INSERT INTO retrospectives (id, team_id, title, phase, facilitator_member_id, created_at)
    SELECT '${facilitatorTransferRetroID}', team_id, 'E2E Facilitator Transfer', 'grouping', '${facilitatorMemberID}', '2026-01-03T00:00:00Z'
    FROM team_members WHERE id='${facilitatorMemberID}';
    INSERT INTO retro_columns (id, retro_id, title, kind, position) VALUES
      ('${facilitatorTransferColumnIDs[0]}', '${facilitatorTransferRetroID}', 'What went well?', 'regular', 0),
      ('${facilitatorTransferColumnIDs[1]}', '${facilitatorTransferRetroID}', 'What could improve?', 'regular', 1),
      ('${facilitatorTransferColumnIDs[2]}', '${facilitatorTransferRetroID}', 'Kudos', 'kudos', 2);
    INSERT INTO cards (id, retro_id, column_id, body, position) VALUES
      ('${facilitatorTransferCardIDs[0]}', '${facilitatorTransferRetroID}', '${facilitatorTransferColumnIDs[0]}', 'Transfer fixture card one', 0),
      ('${facilitatorTransferCardIDs[1]}', '${facilitatorTransferRetroID}', '${facilitatorTransferColumnIDs[0]}', 'Transfer fixture card two', 1);`]);
  assert.equal(seededRoleForRetro(facilitatorAccount, "E2E Facilitator Transfer"), "facilitator");
  assert.equal(seededRoleForRetro(nextFacilitatorAccount, "E2E Facilitator Transfer"), "participant");

  const leader = await login(facilitatorAccount, "E2E Facilitator Transfer", "grouping", "facilitator");
  const target = await login(nextFacilitatorAccount, "E2E Facilitator Transfer", "grouping", "participant");
  const archiveAdmin = adminPage;
  await archiveAdmin.setViewportSize({ width: 1024, height: 900 });
  await archiveAdmin.goto(`${baseURL}/admin/members/${facilitatorMemberID}/archive/confirm`);
  await expect(archiveAdmin.getByText("E2E Facilitator Transfer", { exact: true })).toBeVisible();
  await expect(archiveAdmin.getByText("Ведёт ретро, которые ещё не завершены. После архивации смените ведущего на доске каждого из них, это может сделать админ.", { exact: true })).toBeVisible();
  await expect(archiveAdmin.locator(".form-card")).toContainText("Email участника будет удалён из ростера.");
  await expect(archiveAdmin.locator(".archive-facilitated-retros li").filter({ hasText: "E2E Facilitator Transfer" }).locator(".phase-badge")).toHaveText("Группировка");
  const archiveListStyle = await archiveAdmin.locator(".archive-facilitated-retros ul").evaluate(element => ({
    paddingLeft: getComputedStyle(element).paddingLeft,
    listStyle: getComputedStyle(element).listStyleType,
    itemDisplay: getComputedStyle(element.querySelector("li")).display,
    itemPadding: getComputedStyle(element.querySelector("li")).padding,
    itemGaps: [...element.querySelectorAll("li")].slice(0, -1).map((item, index) => {
      const current = item.getBoundingClientRect();
      const next = element.querySelectorAll("li")[index + 1].getBoundingClientRect();
      return next.top - current.bottom;
    }),
  }));
  assert.equal(archiveListStyle.paddingLeft, "0px");
  assert.equal(archiveListStyle.listStyle, "none");
  assert.equal(archiveListStyle.itemDisplay, "flex");
  assert.equal(archiveListStyle.itemPadding, "0px");
  assert.ok(archiveListStyle.itemGaps.every(gap => gap >= 6 && gap <= 8), `archive retrospective list should have 6-8px between rows: ${JSON.stringify(archiveListStyle)}`);
  await mkdir(artifacts, { recursive: true });
  for (const theme of ["light", "dark"]) {
    await leader.emulateMedia({ colorScheme: theme });
    await leader.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    await leader.setViewportSize({ width: 1024, height: 900 });
    const chooserToggle = leader.locator("[data-facilitator-reassignment-toggle]");
    if (await chooserToggle.getAttribute("aria-expanded") !== "true") await chooserToggle.click();
    const chooser = leader.locator("[data-facilitator-reassignment-popover]");
    await expect(chooser).toBeVisible();
    const chooserColors = await chooser.evaluate(element => ({
      panel: getComputedStyle(element).color,
      item: getComputedStyle(element.querySelector(".facilitator-reassignment-choice > span:nth-child(2)")).color,
      page: getComputedStyle(document.body).color,
    }));
    assert.equal(chooserColors.panel, chooserColors.page, `${theme}: facilitator chooser should use the current theme text color`);
    assert.equal(chooserColors.item, chooserColors.page, `${theme}: facilitator options should use the current theme text color`);
    const facilitatorBlock = leader.locator(".retro-facilitator");
    const screenshotClip = await facilitatorBlock.evaluate(element => {
      const bounds = [element, element.querySelector("[data-facilitator-reassignment-popover]")]
        .map(item => item.getBoundingClientRect());
      const left = Math.min(...bounds.map(rect => rect.left));
      const top = Math.min(...bounds.map(rect => rect.top));
      const right = Math.max(...bounds.map(rect => rect.right));
      const bottom = Math.max(...bounds.map(rect => rect.bottom));
      return { x: left, y: top, width: right - left, height: bottom - top };
    });
    await leader.screenshot({ path: path.join(artifacts, `facilitator-reassignment-popover-1024-${theme}.png`), clip: screenshotClip });
    await archiveAdmin.emulateMedia({ colorScheme: theme });
    await archiveAdmin.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    await archiveAdmin.locator(".archive-facilitated-retros").screenshot({ path: path.join(artifacts, `facilitator-archive-warning-1024-${theme}.png`) });
  }

  await target.locator(`#tab-${facilitatorTransferColumnIDs[0]}`).click();
  const transferCards = target.locator(`#panel-${facilitatorTransferColumnIDs[0]} .board-card:not(.board-card--grouped)`);
  await expect(transferCards).toHaveCount(2);
  await transferCards.nth(0).dragTo(transferCards.nth(1));
  await expect(leader.locator(`#board-column-live-${facilitatorTransferColumnIDs[0]} .board-theme`)).toHaveCount(1, { timeout: 20000 });
  await expect(leader.locator("[data-facilitator-reassignment-popover]")).toBeVisible({ timeout: 20000 });

  const targetChoice = leader.locator(".facilitator-reassignment-choice").filter({ hasText: nextFacilitatorName });
  await expect(targetChoice).toBeVisible();
  leader.once("dialog", dialog => {
    assert.equal(dialog.message(), "Вы перестанете вести это ретро");
    dialog.accept();
  });
  await targetChoice.click();
  await expect(leader.locator("[data-facilitator-reassignment-toggle]")).toHaveCount(0, { timeout: 20000 });
  await expect(leader.locator("#retro-board-action button.primary:visible")).toHaveCount(0, { timeout: 20000 });
  await expect(leader.locator(".moderated-entry-delete")).toHaveCount(0, { timeout: 20000 });
  await expect(target.locator("[data-facilitator-reassignment-toggle]")).toBeVisible({ timeout: 20000 });
  await expect(target.locator("#retro-board-action button.primary:visible")).toHaveCount(1, { timeout: 20000 });
  await expect(target.locator(".moderated-entry-delete")).toHaveCount(2, { timeout: 20000 });
};

const emptyDiscussionScenario = async page => {
  assert.ok(page, "missing administrator for empty discussion fixture");
  execFileSync("sqlite3", [databasePath, `UPDATE retrospectives SET phase='results', votes_per_column=COALESCE(votes_per_column, 1) WHERE team_id='${e2eTeamID}';
    UPDATE retrospectives SET phase='discussion' WHERE team_id='${e2eTeamID}' AND title='E2E Empty Discussion';`]);
  await page.goto(`${baseURL}/retrospectives/${execFileSync("sqlite3", [databasePath, `SELECT id FROM retrospectives WHERE team_id='${e2eTeamID}' AND title='E2E Empty Discussion';`], { encoding: "utf8" }).trim()}`);
  await expect(page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "discussion");
  await page.locator("#tab-action-items").click();
  await expect(page.locator(".retro-action-items-empty")).toHaveText("Пока нет договорённостей");
  page.once("dialog", dialog => dialog.accept());
  await page.getByRole("button", { name: "Завершить обсуждение" }).click();
  await expect(page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "results", { timeout: 20000 });
  await assertCompactBoardButtons(page, "board results");
  await page.locator("#tab-action-items").click();
  await expect(page.locator(".retro-action-items-empty")).toHaveText("Пока нет договорённостей");
  await expect(page.locator(".finish-discussion-form, .action-item-create-form, .action-item-edit-form")).toHaveCount(0);
  await expect(page.locator("[data-action-item-quick-toggle], .phase-open-action-items-toggle, #phase-open-action-items-popup")).toHaveCount(0);
};

const adminParticipantScenario = async (memberLogins, adminName) => {
  await mkdir(artifacts, { recursive: true });
  const adminAccount = memberLogins.get(adminName);
  assert.ok(adminAccount, `missing administrator account for ${adminName}`);
  const admin = await login(adminAccount, "Спринт 2", "grouping", "admin");
  await assertTeamBreadcrumbSpacing(admin, "single-team account", false, "header-team-single");
  await admin.goto(`${baseURL}/retrospectives`);
  await expect(admin.locator('.site-header .site-brand a[href="/retrospectives"]')).toHaveAttribute("aria-current", "page");
  await expect(admin.locator(".site-nav")).toHaveCount(0);
  await assertHeaderStableAcrossWidthsAndThemes(admin, "retrospectives list", "header-list");
  const listParticipantAccount = [...memberLogins.values()].find(account => account.email !== adminAccount.email);
  assert.ok(listParticipantAccount, "the retro list fixture needs a regular participant");
  const listParticipant = await loginDirect(listParticipantAccount);
  await verifyRetroList(admin, listParticipant);
  await retroDeletionScenario(admin, listParticipantAccount);
  const rosterResponse = await admin.goto(`${baseURL}/admin/members`);
  assert.equal(rosterResponse.status(), 200, "the first demo member should have team management rights");
  await expect(admin.locator('.site-header .site-user-nav a[href="/admin/members"]')).toHaveAttribute("aria-current", "page");
  await assertHeaderStableAcrossWidthsAndThemes(admin, "administrator roster");
  const listParticipantName = [...memberLogins.entries()].find(([, account]) => account.email === listParticipantAccount.email)?.[0];
  assert.ok(listParticipantName, "the list participant should have a demo name");
  const recipientName = [...memberLogins.keys()].find(name => name !== adminName && name !== listParticipantName);
  assert.ok(recipientName, "the fixture needs a kudos recipient separate from both kudos senders");
  const recipientRow = admin.locator(".roster-table tbody tr").filter({ hasText: recipientName });
  const recipientID = new URL(await recipientRow.locator("a.roster-member-link").getAttribute("href"), baseURL).pathname.split("/").at(-1);
  const ownMemberID = execFileSync("sqlite3", [databasePath, `SELECT id FROM team_members WHERE account_id=(SELECT id FROM accounts WHERE email='${adminAccount.email}') AND archived_at IS NULL;`], { encoding: "utf8" }).trim();
  for (const theme of ["light", "dark"]) {
    await admin.goto(`${baseURL}/admin/members`);
    await admin.emulateMedia({ colorScheme: theme });
    await admin.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    for (const width of [1024, 1400]) {
      await admin.setViewportSize({ width, height: 900 });
      await assertIconButtonGeometry(admin, `roster ${width}px ${theme}`);
      const rosterLayout = await admin.evaluate(() => {
        const table = document.querySelector(".roster-table");
        const rows = [...table.querySelectorAll("tbody tr")];
        return {
          documentWidth: document.documentElement.scrollWidth,
          viewportWidth: innerWidth,
          tableWidth: table.scrollWidth,
          tableClientWidth: table.clientWidth,
          rowHeights: rows.map(row => row.getBoundingClientRect().height),
          links: rows.map(row => row.querySelector("a.roster-member-link")?.getAttribute("href")),
          legacy: [...document.querySelectorAll(".roster-email, .roster-actions-cell, .roster-name-popover, .roster-table form")].length,
          emails: [...document.querySelectorAll(".roster-table")].some(tableNode => tableNode.textContent.includes("@example.test")),
          rowActions: rows.map(row => row.querySelectorAll("button, form, [role=button]").length),
        };
      });
      assert.ok(rosterLayout.documentWidth <= rosterLayout.viewportWidth, `roster overflows at ${width}px ${theme}: ${JSON.stringify(rosterLayout)}`);
      assert.ok(rosterLayout.tableWidth <= rosterLayout.tableClientWidth, `roster table overflows at ${width}px ${theme}: ${JSON.stringify(rosterLayout)}`);
      assert.ok(Math.max(...rosterLayout.rowHeights) - Math.min(...rosterLayout.rowHeights) <= 1, `roster rows should have the same visible height: ${JSON.stringify(rosterLayout.rowHeights)}`);
      assert.ok(rosterLayout.links.every(href => /^\/admin\/members\/[0-9a-f-]+$/.test(href)), `each active row should link to its member page: ${JSON.stringify(rosterLayout.links)}`);
      assert.equal(rosterLayout.legacy, 0, `old row controls remain on roster: ${JSON.stringify(rosterLayout)}`);
      assert.equal(rosterLayout.emails, false, `emails should not appear on active roster: ${JSON.stringify(rosterLayout)}`);
      assert.ok(rosterLayout.rowActions.every(count => count === 0), `active roster rows should only link to member pages: ${JSON.stringify(rosterLayout.rowActions)}`);
      if (width === 1024) await admin.locator(".roster-table-wrap").screenshot({ path: path.join(artifacts, `roster-members-1024-${theme}.png`) });
    }

    for (const [memberLabel, memberID] of [["self", ownMemberID], ["other", recipientID]]) {
      if (!memberID) continue;
      for (const width of [1024, 1400]) {
        await admin.setViewportSize({ width, height: 900 });
        await admin.goto(`${baseURL}/admin/members/${memberID}`);
        await expect(admin.locator(".admin-member-page")).toBeVisible();
        await expect(admin.locator(".admin-member-action-row--archive .admin-member-action-state")).toContainText("В эту команду войти не сможет, записи участника останутся.");
        const actionEdges = await admin.locator(".admin-member-actions").evaluate(section => [...section.querySelectorAll(".admin-member-action-control")].map(control => control.getBoundingClientRect().right));
        assert.ok(actionEdges.length >= 1 && actionEdges.every(edge => Math.abs(edge - actionEdges[0]) <= 1), `member action buttons should align right: ${JSON.stringify(actionEdges)}`);
        const confluenceUserField = admin.locator("#admin-member-confluence-user");
        await expect(confluenceUserField).toHaveAttribute("data-hint-key", "confluence-user");
        await expect(confluenceUserField).toHaveAttribute("data-hint-text", "Используется для упоминаний [~логин] в экспорте для Confluence. Если не заполнено, в экспорт попадёт имя.");
        await expect(admin.locator('.site-header .site-user-nav a[href="/admin/members"]')).toHaveAttribute("aria-current", "page");
        const memberPageLayout = await admin.locator(".admin-member-page").evaluate(page => {
          const heading = page.querySelector(".admin-member-heading").getBoundingClientRect();
          const card = page.querySelector(".admin-member-card").getBoundingClientRect();
          const rows = [...page.querySelectorAll(".admin-member-detail-row")].map(row => {
            const rowRect = row.getBoundingClientRect();
            const labelRect = row.querySelector(".admin-member-detail-label").getBoundingClientRect();
            const action = row.querySelector(".owned-icon-button");
            const actionRect = action?.getBoundingClientRect();
            return { row: { top: rowRect.top, bottom: rowRect.bottom }, label: { top: labelRect.top, bottom: labelRect.bottom }, action: actionRect ? { top: actionRect.top, bottom: actionRect.bottom, width: actionRect.width } : null };
          });
          return {
            left: [heading.left, card.left],
            widths: [heading.width, card.width],
            rows,
            buttons: [...page.querySelectorAll("button, [role=button]")].map(button => ({ width: button.getBoundingClientRect().width, text: button.textContent.trim() })).filter(button => button.width > 0),
            actionButtons: [...page.querySelectorAll(".admin-member-action-button")].map(button => ({ className: button.className, height: button.getBoundingClientRect().height })),
            backLinks: page.querySelectorAll(".admin-member-back").length,
          };
        });
        assert.ok(Math.max(...memberPageLayout.left) - Math.min(...memberPageLayout.left) <= 2, `member heading and card should share a left edge: ${JSON.stringify(memberPageLayout)}`);
        assert.ok(Math.max(...memberPageLayout.widths) - Math.min(...memberPageLayout.widths) <= 2, `member heading and card should have the same width: ${JSON.stringify(memberPageLayout)}`);
        assert.equal(memberPageLayout.backLinks, 0, "member page should not render a separate back link");
        assert.ok(memberPageLayout.buttons.every(button => button.text.length > 0), `member actions should have visible text labels: ${JSON.stringify(memberPageLayout.buttons)}`);
        assert.ok(memberPageLayout.actionButtons.every(button => /secondary/.test(button.className) && /outline/.test(button.className)), `member row actions should use the secondary outline style: ${JSON.stringify(memberPageLayout.actionButtons)}`);
        assert.ok(Math.max(...memberPageLayout.actionButtons.map(button => button.height)) - Math.min(...memberPageLayout.actionButtons.map(button => button.height)) <= 1, `member row actions should share one compact size: ${JSON.stringify(memberPageLayout.actionButtons)}`);
        const pagePrimaryCount = await admin.locator(".admin-member-page .primary:visible").count();
        assert.ok(pagePrimaryCount <= 1, `member page has more than one primary action: ${memberLabel}`);
        await admin.screenshot({ path: path.join(artifacts, `settings-forms-member-${memberLabel}-${width}-${theme}.png`), fullPage: true });
        if (memberLabel === "self") {
          await expect(admin.locator('.admin-member-page [data-hint-key="last-admin"] button')).toBeDisabled();
          await expect(admin.locator('.admin-member-page [data-hint-key="archive-self"] button')).toBeDisabled();
        }
      }
    }
  }
  await admin.goto(`${baseURL}/admin/members`);
  const ownDetail = admin.locator(`a.roster-member-link[href="/admin/members/${ownMemberID}"]`);
  await expect(ownDetail).toBeVisible();
  const ownMemberPage = await admin.goto(`${baseURL}/admin/members/${ownMemberID}`);
  assert.equal(ownMemberPage.status(), 200);
  await expect(admin.locator('.admin-member-page [data-hint-key="last-admin"] button')).toBeDisabled();
  await expect(admin.locator('.admin-member-page [data-hint-key="archive-self"] button')).toBeDisabled();
  await admin.goto(`${baseURL}/admin/members`);
  const addMemberPage = await admin.goto(`${baseURL}/admin/members/new`);
  assert.equal(addMemberPage.status(), 200);
  const archiveCandidateName = `Archive Candidate ${Date.now()}`;
  const archiveCandidateEmail = `archive-candidate-${Date.now()}@example.test`;
  await admin.locator('textarea[name="members"]').fill(`${archiveCandidateName} <${archiveCandidateEmail}>`);
  await admin.locator('form[action="/admin/members"] button[type="submit"]').click();
  await expect(admin.getByRole("status")).toContainText(/Members added: 1|Добавлено участников: 1/);
  const archiveCandidateID = execFileSync("sqlite3", [databasePath, `SELECT tm.id FROM team_members tm JOIN accounts a ON a.id=tm.account_id WHERE a.email='${archiveCandidateEmail}' AND tm.archived_at IS NULL;`], { encoding: "utf8" }).trim();
  assert.ok(archiveCandidateID, "new archive candidate should be active");
  const activationMemberPath = `/admin/members/${archiveCandidateID}`;
  for (const theme of ["light", "dark"]) {
    await admin.emulateMedia({ colorScheme: theme });
    await admin.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    for (const width of [1024, 1440]) {
      await admin.setViewportSize({ width, height: 900 });
      await admin.goto(`${baseURL}${activationMemberPath}`);
      const resendButton = admin.locator('.admin-member-page form[action$="/activation"] button[type="submit"]');
      await expect(resendButton).toBeVisible();
      await expect(resendButton).toHaveText("Отправить письмо ещё раз");
      await admin.screenshot({ path: path.join(artifacts, `roster-member-activation-${width}-${theme}.png`), fullPage: true });
    }
  }
  await admin.goto(`${baseURL}${activationMemberPath}`);
  const resendActivation = admin.locator('form[action$="/activation"] button[type="submit"]');
  await expect(resendActivation).toBeVisible();
  const resendRequestedAt = Date.now();
  await resendActivation.click();
  await expect(admin.getByRole("status")).toContainText("Письмо активации отправлено");
  await waitForActivationEmail(archiveCandidateEmail, resendRequestedAt);
  await admin.goto(`${baseURL}/admin/members/${archiveCandidateID}/archive/confirm`);
  await admin.locator('form[action$="/archive"] button[type="submit"]').click();
  assert.equal(new URL(admin.url()).pathname, "/admin/members", "archiving a member should return to the roster");
  assert.equal(new URL(admin.url()).searchParams.get("notice"), "member-archived");
  await expect(admin.getByRole("status")).toContainText("Участник архивирован");
  await expect(admin.locator(".archive-list")).toContainText(archiveCandidateName);
  await expect(admin.locator(`#roster-member-${archiveCandidateID}`)).toHaveCount(0);

  await admin.goto(`${baseURL}/retrospectives/new`);
  const facilitatorRetroTitle = `Facilitator collect ${Date.now()}`;
  await admin.locator("#title").fill(facilitatorRetroTitle);
  await admin.locator("#facilitator").selectOption({ label: recipientName });
  await admin.getByRole("button", { name: "Создать" }).click();
  await expect(admin.locator("#retro-phase-live")).toHaveAttribute("data-phase", "collect");
  const facilitatorPage = await login(memberLogins.get(recipientName), facilitatorRetroTitle, "collect", "facilitator");
  await admin.goto(`${baseURL}/admin/members/${recipientID}/archive/confirm`);
  await expect(admin.locator(".archive-facilitated-retros li").filter({ hasText: facilitatorRetroTitle })).toBeVisible();
  await expect(admin.locator(".form-card")).toContainText("Email участника будет удалён из ростера.");
  const archivePageLayout = await admin.evaluate(() => {
    const heading = document.querySelector(".page-heading").getBoundingClientRect();
    const card = document.querySelector(".archive-confirm-page .form-card").getBoundingClientRect();
    const warning = document.querySelector(".archive-facilitated-retros");
    const colorProbe = document.createElement("span");
    colorProbe.style.color = "var(--pico-muted-border-color)";
    document.body.append(colorProbe);
    const mutedBorder = getComputedStyle(colorProbe).color;
    colorProbe.remove();
    return {
      headingLeft: heading.left,
      cardLeft: card.left,
      warningBorder: getComputedStyle(warning).borderInlineStartColor,
      mutedBorder,
      primaryCount: [...document.querySelectorAll(".archive-confirm-page .primary")].filter(button => button.getClientRects().length > 0).length,
      archiveButtonClass: document.querySelector('.archive-confirm-page form button[type="submit"]').className,
      cancelClass: document.querySelector('.archive-confirm-page a[href="/admin/members"]').className,
    };
  });
  assert.ok(Math.abs(archivePageLayout.headingLeft - archivePageLayout.cardLeft) <= 1, `archive heading and card should align: ${JSON.stringify(archivePageLayout)}`);
  assert.equal(archivePageLayout.warningBorder, archivePageLayout.mutedBorder, `archive warning should use neutral theme border: ${JSON.stringify(archivePageLayout)}`);
  assert.equal(archivePageLayout.primaryCount, 0, "archive confirmation should remain a destructive secondary action");
  assert.match(archivePageLayout.archiveButtonClass, /secondary.*outline.*settings-action-danger/);
  assert.match(archivePageLayout.cancelClass, /secondary.*outline/);
  for (const theme of ["light", "dark"]) {
    await admin.emulateMedia({ colorScheme: theme });
    await admin.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    await admin.setViewportSize({ width: 1024, height: 900 });
    await admin.screenshot({ path: path.join(artifacts, `roster-member-archive-1024-${theme}.png`), fullPage: true });
  }
  await admin.goto(`${baseURL}/retrospectives/${new URL(facilitatorPage.url()).pathname.split("/").at(-1)}`);
  await capturePhasePanel(facilitatorPage, "facilitator", "collect");
  await expect(facilitatorPage.locator("#retro-board-action .phase-panel-collect")).toBeVisible();
  await expect(facilitatorPage.locator("#retro-board-action")).toContainText("Написали 0 из 10");
  for (const theme of ["light", "dark"]) {
    await facilitatorPage.emulateMedia({ colorScheme: theme });
    collectFieldColors[theme] = await facilitatorPage.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
      const field = document.querySelector(".column-entry textarea");
      return getComputedStyle(field).backgroundColor;
    }, theme);
  }

  facilitatorPage.once("dialog", dialog => dialog.accept());
  await facilitatorPage.getByRole("button", { name: "Раскрыть карточки" }).click();
  await expect(facilitatorPage.locator("#retro-phase-live")).toHaveAttribute("data-phase", "grouping");
  await facilitatorPage.locator("#voting-budget").selectOption("3");
  facilitatorPage.once("dialog", dialog => dialog.accept());
  await facilitatorPage.getByRole("button", { name: "Начать голосование" }).click();
  await expect(facilitatorPage.locator("#retro-phase-live")).toHaveAttribute("data-phase", "voting");
  facilitatorPage.once("dialog", dialog => dialog.accept());
  await facilitatorPage.getByRole("button", { name: "Завершить голосование" }).click();
  await expect(facilitatorPage.locator("#retro-phase-live")).toHaveAttribute("data-phase", "discussion");
  facilitatorPage.once("dialog", dialog => dialog.accept());
  await facilitatorPage.getByRole("button", { name: "Завершить обсуждение" }).click();
  await expect(facilitatorPage.locator("#retro-phase-live")).toHaveAttribute("data-phase", "results");

  await admin.goto(`${baseURL}/retrospectives/new`);
  const retroTitle = `Admin participant ${Date.now()}`;
  await admin.locator("#title").fill(retroTitle);
  await admin.locator("#facilitator").selectOption({ label: adminName });
  await admin.getByRole("button", { name: "Создать" }).click();
  await expect(admin.locator("#retro-phase-live")).toHaveAttribute("data-phase", "collect");
  const retroID = new URL(admin.url()).pathname.split("/").at(-1);
  await assertPhasePanelAcrossThemes(admin, "admin", "collect");

  const regularTab = admin.locator('#board-tab-list [role="tab"][data-column-id]').first();
  const columnID = await regularTab.getAttribute("data-column-id");
  assert.ok(columnID, "new retrospective should have a regular column");
  await regularTab.click();
  const cardBody = `Admin authored card ${Date.now()}`;
  const cardForm = admin.locator(`#board-column-inputs-${columnID} form.column-entry`);
  await cardForm.locator('textarea[name="body"]').fill(cardBody);
  await cardForm.getByRole("button", { name: "Добавить карточку" }).click();
  await expect(admin.locator(".owned-item").filter({ hasText: cardBody })).toBeVisible();

  const kudosBody = `Admin authored kudos ${Date.now()}`;
  const profileResponse = await admin.goto(`${baseURL}/profile`);
  assert.equal(profileResponse.status(), 200, "administrator should have a regular participant profile");
  await expect(admin.locator("h1")).toContainText("Профиль");
  await assertHeaderStableAcrossWidthsAndThemes(admin, "administrator profile");
  for (const theme of ["light", "dark"]) {
    await admin.emulateMedia({ colorScheme: theme });
    await admin.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    for (const width of [1024, 1440]) {
      await admin.setViewportSize({ width, height: 900 });
      const avatarPicker = admin.locator(".profile-avatar-picker");
      await avatarPicker.hover();
      const camera = await admin.locator(".profile-avatar-overlay").evaluate(element => ({
        opacity: getComputedStyle(element).opacity,
        iconWidth: element.querySelector("svg")?.getBoundingClientRect().width,
        iconHeight: element.querySelector("svg")?.getBoundingClientRect().height,
        stroke: getComputedStyle(element.querySelector("svg")).stroke,
      }));
      assert.equal(camera.opacity, "1", `profile photo action should appear at ${width}px in ${theme} theme`);
      assert.ok(camera.iconWidth > 0 && camera.iconHeight > 0 && camera.stroke !== "none", `profile photo action icon should be visible at ${width}px in ${theme} theme`);
    }
  }
  await admin.goto(`${baseURL}/retrospectives/${retroID}`);

  for (const theme of ["light", "dark"]) {
    await admin.emulateMedia({ colorScheme: theme });
    await admin.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    for (const width of [1024, 1400]) {
      await admin.setViewportSize({ width, height: 900 });
      await expect(admin.locator('.site-user-nav a[href="/profile/summary"]')).toBeVisible();
      await expect(admin.locator('.site-user-nav a[href="/profile/summary"] svg')).toBeVisible();
      const summaryLinkIsAdjacent = await admin.locator(".site-action-items-link").evaluate(link => link.parentElement.nextElementSibling?.querySelector('a[href="/profile/summary"]') !== null);
      assert.ok(summaryLinkIsAdjacent, "the summary icon should sit beside the action-items icon in the header navigation group");
      await admin.locator("#retro-live").screenshot({ path: path.join(artifacts, `admin-collect-${width}-${theme}.png`) });
    }
  }
  await admin.setViewportSize({ width: 1440, height: 1100 });
  await admin.waitForTimeout(2100); // Лимит сервиса не позволяет добавлять карточку и kudos чаще одного раза в две секунды.
  await admin.locator("#tab-kudos").click();
  const kudosForm = admin.locator('#panel-kudos form.column-entry[aria-label="Отправить kudos"]');
  await kudosForm.locator("[data-recipient-trigger]").click();
  await kudosForm.locator("[data-recipient-listbox]").getByRole("option", { name: recipientName, exact: false }).click();
  await kudosForm.locator('textarea[name="message"]').fill(kudosBody);
  await kudosForm.getByRole("button", { name: "Отправить kudos" }).click();
  await expect(admin.locator(".owned-item").filter({ hasText: kudosBody })).toBeVisible();
  const summaryMessages = [kudosBody, `Summary sender ${Date.now()}`];
  await listParticipant.goto(`${baseURL}/retrospectives/${retroID}`);
  await listParticipant.locator("#tab-kudos").click();
  const summarySenderForm = listParticipant.locator('#panel-kudos form.column-entry[aria-label="Отправить kudos"]');
  await summarySenderForm.locator("[data-recipient-trigger]").click();
  await summarySenderForm.locator("[data-recipient-listbox]").getByRole("option", { name: recipientName, exact: false }).click();
  await summarySenderForm.locator('textarea[name="message"]').fill(summaryMessages[1]);
  await summarySenderForm.getByRole("button", { name: "Отправить kudos" }).click();
  await expect(listParticipant.locator(".owned-item").filter({ hasText: summaryMessages[1] })).toBeVisible();

  const emptySummaryPage = await loginDirect(summaryEmptyAccount);
  await emptySummaryPage.goto(`${baseURL}/profile/summary?member_id=${ownMemberID}`);
  await expect(emptySummaryPage.locator(".member-summary-page")).toContainText("История пока пустая.");
  for (const width of [1024, 1440]) {
    for (const theme of ["light", "dark"]) {
      await emptySummaryPage.emulateMedia({ colorScheme: theme });
      await emptySummaryPage.evaluate(selectedTheme => {
        localStorage.setItem("kudoretro-theme", selectedTheme);
        document.documentElement.dataset.theme = selectedTheme;
      }, theme);
      await emptySummaryPage.setViewportSize({ width, height: 900 });
      await emptySummaryPage.screenshot({ path: path.join(artifacts, `member-summary-empty-${width}-${theme}.png`), fullPage: true });
    }
  }
  await emptySummaryPage.close();

  const summaryTargetPage = facilitatorPage;
  await summaryTargetPage.goto(`${baseURL}/profile/summary?member_id=${ownMemberID}`);
  const preRevealSummary = await summaryTargetPage.locator(".member-summary-total").textContent().catch(() => "");
  const kudosCountBeforeReveal = Number(preRevealSummary?.match(/\d+/)?.[0] ?? 0);
  for (const message of summaryMessages) await expect(summaryTargetPage.locator(".member-summary-page")).not.toContainText(message);
  await expect(summaryTargetPage.locator(".member-summary-page")).not.toContainText(retroTitle);
  await admin.goto(`${baseURL}/retrospectives/${retroID}`);
  admin.removeAllListeners("dialog");
  admin.once("dialog", dialog => dialog.accept());
  await admin.getByRole("button", { name: "Раскрыть карточки" }).click();
  await expect(admin.locator("#retro-phase-live")).toHaveAttribute("data-phase", "grouping");
  await summaryTargetPage.reload();
  await expect(summaryTargetPage.locator(".member-summary-page")).toContainText(kudosBody);
  for (const message of summaryMessages) await expect(summaryTargetPage.locator(".member-summary-page")).toContainText(message);
  await expect(summaryTargetPage.locator(".member-summary-page")).not.toContainText(adminName);
  for (const senderName of [adminName, listParticipantName]) await expect(summaryTargetPage.locator(".member-summary-page")).not.toContainText(senderName);
  const visibleTotalText = await summaryTargetPage.locator(".member-summary-total").textContent();
  assert.equal(Number(visibleTotalText?.match(/\d+/)?.[0] ?? 0), kudosCountBeforeReveal + 2, "revealing the current retro adds its received kudos to the personal total");
  const visibleRetro = summaryTargetPage.locator(".member-summary-retro").filter({ hasText: retroTitle });
  await expect(visibleRetro).toContainText("2 kudos");
  await capturePhasePanel(admin, "admin", "grouping");
  await assertPhasePanelAcrossThemes(admin, "admin", "grouping");
  await assertCompactBoardButtons(admin, "board grouping");
  await admin.locator("#voting-budget").selectOption("1");
  await admin.once("dialog", dialog => dialog.accept());
  await admin.getByRole("button", { name: "Начать голосование" }).click();
  await expect(admin.locator("#retro-phase-live")).toHaveAttribute("data-phase", "voting");
  await capturePhasePanel(admin, "admin", "voting");
  await assertPhasePanelAcrossThemes(admin, "admin", "voting");
  await assertCompactBoardButtons(admin, "board voting");

  const participant = await login(memberLogins.get(recipientName), retroTitle, "voting");
  await expect(participant.locator('.site-header .site-user-nav a[href="/admin/members"]')).toHaveCount(0);
  const participantRosterStatus = await participant.evaluate(async () => (await fetch("/admin/members")).status);
  assert.equal(participantRosterStatus, 403, "ordinary participant must not open the admin roster");
  await participant.goto(`${baseURL}/profile`);
  await assertHeaderStableAcrossWidthsAndThemes(participant, "participant profile");
  for (const [pathname, expectedStatus] of [["/admin/members", 403], ["/route-that-does-not-exist", 404], ["/logout", 405]]) {
    const errorResponse = await participant.goto(`${baseURL}${pathname}`);
    assert.equal(errorResponse.status(), expectedStatus, `${pathname} should keep status ${expectedStatus}`);
    await expect(participant.locator(".error-page")).toBeVisible();
    await expect(participant.locator(".site-header")).toBeVisible();
    await expect(participant.locator('.error-page a[href="/"]')).toBeVisible();
  }
  await participant.goto(`${baseURL}/retrospectives/${retroID}`);
  const csrf = await participant.locator('meta[name="csrf-token"]').getAttribute("content");
  assert.ok(csrf, "participant session should expose its CSRF token");
  const forbiddenPaths = [
    ["/admin/members", { members: "Unauthorized <unauthorized@example.test>" }],
    [`/retrospectives/${retroID}/voting/start`, { budget: "1" }],
    [`/retrospectives/${retroID}/voting/finish`, {}],
  ];
  for (const [pathname, values] of forbiddenPaths) {
    const status = await participant.evaluate(async ({ pathname, values, csrf }) => {
      const response = await fetch(pathname, {
      method: "POST",
      headers: { "Content-Type": "application/x-www-form-urlencoded" },
      body: new URLSearchParams({ csrf, ...values }),
      });
      return response.status;
    }, { pathname, values, csrf });
    assert.equal(status, 403, `ordinary participant POST to ${pathname} must be forbidden`);
  }
  for (const pathname of ["/admin/retrospectives", `/admin/retrospectives/${retroID}/reveal`]) {
    const status = await participant.evaluate(async pathname => (await fetch(pathname, { method: "POST" })).status, pathname);
    assert.ok([404, 405].includes(status), `removed route ${pathname} should not exist, got ${status}`);
  }

  await admin.locator('#board-tab-list [role="tab"][data-column-id]').first().click();
  const card = admin.locator(".board-column-live > .board-card").filter({ hasText: cardBody });
  const like = card.locator(".board-vote-controls button");
  await expect(like).toHaveAttribute("aria-label", "Нравится");
  await like.click();
  await expect(like).toHaveAttribute("aria-label", "Убрать голос");
  const adminMessage = admin.locator(".kudos-message-text").filter({ hasText: kudosBody }).locator("xpath=ancestor::li");
  await admin.locator("#tab-kudos").click();
  await chooseKudosReaction(adminMessage, "👏");
  await expect(adminMessage.locator('.kudos-reactions .kudos-reaction-pill[aria-label="Убрать реакцию 👏"]')).toBeVisible();

  const staleAdminSession = await login(adminAccount, retroTitle, "voting", "admin");
  admin.once("dialog", dialog => dialog.accept());
  await admin.getByRole("button", { name: "Завершить голосование" }).click();
  await expect(admin.locator("#retro-phase-live")).toHaveAttribute("data-phase", "discussion");
  await admin.locator("#tab-action-items").click();
  const summaryActionBody = `Summary action item ${Date.now()}`;
  const summaryActionForm = admin.locator(".action-item-create-form");
  await summaryActionForm.locator('textarea[name="body"]').fill(summaryActionBody);
  await summaryActionForm.locator('select[name="responsible_member_id"]').selectOption(recipientID);
  await summaryActionForm.getByRole("button", { name: "Добавить договорённость" }).click();
  await expect(admin.locator(".retro-action-item-list")).toContainText(summaryActionBody);
  const summaryMultilineActionBody = `Summary multiline action item ${Date.now()} `.repeat(9).trim();
  await summaryActionForm.locator('textarea[name="body"]').fill(summaryMultilineActionBody);
  await summaryActionForm.locator('select[name="responsible_member_id"]').selectOption(recipientID);
  await summaryActionForm.getByRole("button", { name: "Добавить договорённость" }).click();
  await expect(admin.locator(".retro-action-item-list")).toContainText(summaryMultilineActionBody);
  await summaryTargetPage.goto(`${baseURL}/profile/summary`);
  const summaryAction = summaryTargetPage.locator(".member-summary-action-list > li").filter({ hasText: summaryActionBody });
  const summaryActionStatus = summaryAction.locator(".member-summary-action-row input[type=checkbox]");
  await expect(summaryActionStatus).toBeDisabled();
  await expect(summaryActionStatus).not.toBeChecked();
  await expect(summaryAction.locator(".member-summary-action-status")).toHaveCount(0);
  const summaryMultilineAction = summaryTargetPage.locator(".member-summary-action-list > li").filter({ hasText: summaryMultilineActionBody });
  const summaryMultilineCheckbox = summaryMultilineAction.locator(".member-summary-action-row input[type=checkbox]");
  await expect(summaryMultilineCheckbox).toBeDisabled();
  const actionAlignment = await summaryTargetPage.evaluate(({ singleText, multiText }) => {
    const measure = text => {
      const item = [...document.querySelectorAll(".member-summary-action-list > li")].find(row => row.textContent.includes(text));
      const checkbox = item?.querySelector(".member-summary-action-row input[type=checkbox]");
      const body = item?.querySelector(".member-summary-action-body");
      if (!checkbox || !body) return null;
      const range = document.createRange();
      range.selectNodeContents(body);
      return {
        checkboxTop: checkbox.getBoundingClientRect().top,
        bodyTop: body.getBoundingClientRect().top,
        bodyHeight: body.getBoundingClientRect().height,
        lineHeight: Number.parseFloat(getComputedStyle(body).lineHeight),
        textLines: range.getClientRects().length,
        beforeText: Boolean(checkbox.compareDocumentPosition(body) & Node.DOCUMENT_POSITION_FOLLOWING),
      };
    };
    return { single: measure(singleText), multi: measure(multiText) };
  }, { singleText: summaryActionBody, multiText: summaryMultilineActionBody });
  assert.ok(actionAlignment.single && actionAlignment.multi, "summary action rows should expose their checkbox and text geometry");
  assert.ok(actionAlignment.single.beforeText && actionAlignment.multi.beforeText, "summary checkboxes should precede action text");
  assert.ok(Math.abs(actionAlignment.single.checkboxTop - actionAlignment.single.bodyTop) <= 4, `single-line checkbox should align with its text: ${JSON.stringify(actionAlignment.single)}`);
  assert.ok(Math.abs(actionAlignment.multi.checkboxTop - actionAlignment.multi.bodyTop) <= 4, `multiline checkbox should align with its first line: ${JSON.stringify(actionAlignment.multi)}`);
  assert.ok(actionAlignment.multi.textLines > 1 && actionAlignment.multi.bodyHeight > actionAlignment.multi.lineHeight, `multiline action should wrap: ${JSON.stringify(actionAlignment.multi)}`);
  const summaryListMarkers = await summaryTargetPage.evaluate(() => ({
    retros: getComputedStyle(document.querySelector(".member-summary-retro-list > li")).listStyleType,
    actions: getComputedStyle(document.querySelector(".member-summary-action-list > li")).listStyleType,
    messages: getComputedStyle(document.querySelector(".member-summary-messages > li")).listStyleType,
  }));
  assert.equal(summaryListMarkers.retros, "none", `received-kudos retro rows should not have outer list markers: ${JSON.stringify(summaryListMarkers)}`);
  assert.equal(summaryListMarkers.actions, "none", `action-item rows should not have outer list markers: ${JSON.stringify(summaryListMarkers)}`);
  assert.notEqual(summaryListMarkers.messages, "none", `kudos messages should keep their list markers: ${JSON.stringify(summaryListMarkers)}`);
  for (const width of [1024, 1440]) {
    for (const theme of ["light", "dark"]) {
      await summaryTargetPage.emulateMedia({ colorScheme: theme });
      await summaryTargetPage.evaluate(selectedTheme => {
        localStorage.setItem("kudoretro-theme", selectedTheme);
        document.documentElement.dataset.theme = selectedTheme;
      }, theme);
      await summaryTargetPage.setViewportSize({ width, height: 900 });
      await summaryTargetPage.screenshot({ path: path.join(artifacts, `member-summary-data-${width}-${theme}.png`), fullPage: true });
    }
  }
  await summaryAction.locator("a").click();
  await expect(summaryTargetPage).toHaveURL(new RegExp(`/retrospectives/${retroID}#tab-action-items`));
  await summaryTargetPage.locator("#tab-action-items").click();
  const summaryActionCheckbox = summaryTargetPage.locator(".retro-action-item-list > li").filter({ hasText: summaryActionBody }).getByRole("checkbox");
  await summaryActionCheckbox.check();
  await expect(summaryActionCheckbox).toBeChecked();
  await summaryTargetPage.goto(`${baseURL}/profile/summary`);
  const completedSummaryAction = summaryTargetPage.locator(".member-summary-action-list > li").filter({ hasText: summaryActionBody });
  await expect(completedSummaryAction.locator(".member-summary-action-row input[type=checkbox]")).toBeDisabled();
  await expect(completedSummaryAction.locator(".member-summary-action-row input[type=checkbox]")).toBeChecked();
  await assertPhasePanelAcrossThemes(admin, "admin", "discussion");
  admin.once("dialog", dialog => dialog.accept());
  await admin.getByRole("button", { name: "Завершить обсуждение" }).click();
  await expect(admin.locator("#retro-phase-live")).toHaveAttribute("data-phase", "results");
  await assertPhasePanelAcrossThemes(admin, "admin", "results");
  await admin.goto(`${baseURL}/admin/members/${ownMemberID}`);
  await expect(admin.locator('.admin-member-page [data-hint-key="last-admin"] button')).toBeDisabled();
  const lastAdminCSRF = await admin.locator('.admin-member-page form[action$="/admin"] input[name="csrf"]').inputValue();
  const lastAdminStatus = await admin.evaluate(async ({ ownMemberID, csrf }) => {
    const response = await fetch(`/admin/members/${ownMemberID}/admin`, { method: "POST", headers: { "Content-Type": "application/x-www-form-urlencoded" }, body: new URLSearchParams({ csrf, is_admin: "false" }) });
    return response.status;
  }, { ownMemberID, csrf: lastAdminCSRF });
  assert.equal(lastAdminStatus, 409, "server must reject demoting the last active administrator");

  await admin.goto(`${baseURL}/admin/members/${recipientID}`);
  admin.once("dialog", dialog => dialog.accept());
  await admin.getByRole("button", { name: "Сделать администратором" }).click();
  await expect(admin.getByRole("status")).toContainText("Права администратора выданы");
  await expect(admin.locator(".admin-member-heading .roster-admin-badge")).toBeVisible();
  await expect(admin.locator('.admin-member-page form[action$="/admin"]')).toHaveAttribute("hx-confirm", /Снять права администратора/);

  await admin.goto(`${baseURL}/retrospectives/new`);
  const delegatedRetroTitle = `Delegated facilitator ${Date.now()}`;
  await admin.locator("#title").fill(delegatedRetroTitle);
  await admin.locator("#facilitator").selectOption({ label: recipientName });
  await admin.getByRole("button", { name: "Создать" }).click();
  await expect(admin.locator("#retro-phase-live")).toHaveAttribute("data-phase", "collect");
  const delegatedRetroID = new URL(admin.url()).pathname.split("/").at(-1);

  await admin.goto(`${baseURL}/admin/members/${ownMemberID}`);
  const selfDemotionButton = admin.getByRole("button", { name: "Снять права администратора" });
  await expect(admin.locator('.admin-member-page form[action$="/admin"]')).toHaveAttribute("hx-confirm", /Снять права администратора/);
  const dialogPromise = admin.waitForEvent("dialog");
  const selfDemotionClick = selfDemotionButton.click();
  const selfDemotionDialog = await dialogPromise;
  assert.equal(selfDemotionDialog.type(), "confirm", "self-demotion should require confirmation");
  assert.match(selfDemotionDialog.message(), /Снять права администратора/);
  await selfDemotionDialog.accept();
  await selfDemotionClick;
  await expect.poll(() => {
    const currentURL = new URL(admin.url());
    return `${currentURL.pathname}${currentURL.search}`;
  }).toBe("/team?notice=admin-removed");
  await expect(admin.getByRole("status")).toContainText("Права администратора сняты");
  const staleCSRF = await staleAdminSession.locator('meta[name="csrf-token"]').getAttribute("content");
  assert.ok(staleCSRF, "the already-open administrator session should keep its CSRF token");
  const staleStatus = await staleAdminSession.evaluate(async ({ delegatedRetroID, staleCSRF }) => {
    const response = await fetch(`/retrospectives/${delegatedRetroID}/reveal`, {
      method: "POST",
      headers: { "Content-Type": "application/x-www-form-urlencoded" },
      body: new URLSearchParams({ csrf: staleCSRF }),
    });
    return response.status;
  }, { delegatedRetroID, staleCSRF });
  assert.equal(staleStatus, 403, "a stale session must lose facilitator rights as soon as its admin flag is removed");
  const demotedProfile = await staleAdminSession.goto(`${baseURL}/profile`);
  assert.equal(demotedProfile.status(), 200, "a demoted administrator remains a regular team participant");
  await staleAdminSession.close();
  return { adminName, adminPage: admin, participantName: recipientName, participantPage: participant, promotedAdminPage: participant };
};

const verifyRetroList = async (page, participantPage) => {
  const longFacilitatorName = "Очень длинное имя ведущего для проверки обрезания многоточием в таблице";
  const longCurrentTitle = "Текущее ретро с очень длинным названием для проверки обрезания многоточием";
  assert.ok(longFacilitatorName.length >= 70, "long facilitator fixture should cover the 70-character case");
  await execFileSync("sqlite3", [databasePath, `UPDATE retrospectives SET phase='results', votes_per_column=COALESCE(votes_per_column, 1);
    UPDATE retrospectives SET phase='voting', votes_per_column=1 WHERE id='${retroListFixtures.voting}';`]);
  const targets = [page, participantPage].filter(Boolean);
  const localized = {
    ru: { past: "Прошлые ретро", title: "Название", facilitator: "Ведёт", created: "Создано", cards: "Карточки", kudos: "Kudos", actions: "Договорённости", current: "Текущее ретро", collected: "Собрано", phase: "Голосование", empty: "Сейчас нет ретро в работе", start: "Начать новое ретро" },
    en: { past: "Past retrospectives", title: "Title", facilitator: "Facilitator", created: "Created", cards: "Cards", kudos: "Kudos", actions: "Action items", current: "Current retrospective", collected: "Collected", phase: "Voting", empty: "No retro is in progress", start: "Start a new retro" },
  };
  for (const language of ["ru", "en"]) {
    const labels = localized[language];
    for (const targetPage of targets) {
      await targetPage.context().addCookies([{ name: "kudoretro_language", value: language, url: baseURL }]);
      await targetPage.goto(`${baseURL}/retrospectives`);
      await expect(targetPage.locator("html")).toHaveAttribute("lang", language);
      await expect(targetPage.locator("h1.visually-hidden")).toHaveText(language === "ru" ? "Ретроспективы" : "Retrospectives");
      await expect(targetPage.getByRole("table", { name: labels.past })).toBeVisible();
      await expect(targetPage.locator(".retro-table thead")).toContainText(labels.title);
      await expect(targetPage.locator(".retro-table thead")).toContainText(labels.facilitator);
      await expect(targetPage.locator(".retro-table thead")).toContainText(labels.created);
      await expect(targetPage.locator(".retro-table thead")).toContainText(labels.cards);
      await expect(targetPage.locator(".retro-table thead")).toContainText(labels.kudos);
      await expect(targetPage.locator(".retro-table thead")).toContainText(labels.actions);
      await expect(targetPage.locator(".retro-table")).not.toContainText("E2E list voting");
      await expect(targetPage.locator(".retro-table .retro-list-title .phase-badge")).toHaveCount(0);
      await expect(targetPage.locator(".current-retro-title-link")).toHaveText("E2E list voting");
      await expect(targetPage.locator(".current-retro-title-link")).toHaveAttribute("href", new RegExp(`/retrospectives/${retroListFixtures.voting}$`));
      await expect(targetPage.locator(".current-retro-title-link")).toHaveAttribute("aria-label", `${labels.current}: E2E list voting`);
      await expect(targetPage.locator(".current-retro-title-link")).toHaveAttribute("data-hint-title", labels.current);
      await expect(targetPage.locator(".current-retro-main .phase-badge")).toHaveText(labels.phase);
      await expect(targetPage.locator(".current-retro-main .phase-badge")).toHaveAttribute("data-hint-title", language === "ru" ? "Фаза ретро" : "Retrospective phase");
      await expect(targetPage.locator(".current-retro-main .phase-badge")).toHaveAttribute("data-hint-text", language === "ru" ? "Показывает, на каком этапе находится это ретро." : "Shows the current stage of this retrospective.");
      const shortTitleGap = await targetPage.locator(".current-retro-main").evaluate(main => {
        const title = main.querySelector(".current-retro-title-link").getBoundingClientRect();
        const badge = main.querySelector(".phase-badge").getBoundingClientRect();
        return { actual: badge.left - title.right, allowed: Number.parseFloat(getComputedStyle(main).columnGap) };
      });
      assert.ok(shortTitleGap.actual <= shortTitleGap.allowed + 1, `short current title should end within one banner gap of its phase badge: ${JSON.stringify(shortTitleGap)}`);
      await assertRetroPhaseBadges(targetPage, "voting");
      await expect(targetPage.locator(".current-retro-delete-form")).toHaveCount(0, "voting retros cannot be deleted");
      if (targetPage === page) await expect(targetPage.locator(".retro-table tbody tr")).not.toHaveCount(0);
      else await expect(targetPage.locator(".current-retro-delete-form")).toHaveCount(0);

      const table = targetPage.locator(".retro-table");
      const facilitatorRows = await table.locator("tbody .retro-list-facilitator").evaluateAll(elements => elements.map(element => ({
        whiteSpace: getComputedStyle(element).whiteSpace,
        avatar: Boolean(element.querySelector(".member-avatar")),
        name: element.querySelector(".retro-list-facilitator-name")?.textContent?.trim() ?? "",
        title: element.querySelector(".retro-list-facilitator-name")?.getAttribute("title") ?? "",
      })));
      assert.ok(facilitatorRows.length > 0, "finished retrospectives should remain in the table");
      for (const [index, facilitator] of facilitatorRows.entries()) {
        assert.equal(facilitator.whiteSpace, "nowrap", `facilitator row ${index + 1} should not wrap`);
        assert.ok(facilitator.avatar, `facilitator row ${index + 1} should show an avatar`);
        assert.ok(facilitator.name, `facilitator row ${index + 1} should show a name`);
        assert.equal(facilitator.title, facilitator.name, `facilitator row ${index + 1} should expose the full name`);
      }
      const headerFontSizes = await table.locator("thead th").evaluateAll(headers => headers.map(header => getComputedStyle(header).fontSize));
      assert.equal(new Set(headerFontSizes).size, 1, `all retrospective table headers should use the same font size: ${headerFontSizes}`);
      const compactColumnHeaders = await table.locator("thead .retro-table-count").evaluateAll(headers => headers.map(header => ({ text: header.textContent.trim(), whiteSpace: getComputedStyle(header).whiteSpace, clientWidth: header.clientWidth, scrollWidth: header.scrollWidth })));
      assert.ok(compactColumnHeaders.every(header => header.whiteSpace === "nowrap" && header.scrollWidth <= header.clientWidth), `count headers should stay on one line without clipping: ${JSON.stringify(compactColumnHeaders)}`);
      const createdValues = await table.locator("tbody .retro-table-date").allTextContents();
      assert.ok(createdValues.every(value => !/\d{1,2}:\d{2}/.test(value)), "created column should contain dates without time");
      const tableCounts = await table.locator("tbody .retro-table-count").allTextContents();
      assert.ok(tableCounts.every(value => /^\d+(?: (?:из|of) \d+)?$/.test(value.trim())), `table activity cells should contain only counts: ${tableCounts}`);
      await targetPage.locator(".retro-list-facilitator-name").first().evaluate((element, name) => {
        element.textContent = name;
        element.title = name;
      }, longFacilitatorName);
      await targetPage.locator(".current-retro-title-link").evaluate((element, title) => {
        element.textContent = title;
        element.title = title;
        element.setAttribute("aria-label", `${document.documentElement.lang === "ru" ? "Текущее ретро" : "Current retrospective"}: ${title}`);
      }, longCurrentTitle);
      await targetPage.locator(".current-retro-facilitator-name").evaluate((element, name) => {
        element.textContent = name;
        element.title = name;
      }, longFacilitatorName);

      for (const theme of ["light", "dark"]) {
        await targetPage.emulateMedia({ colorScheme: theme });
        await targetPage.evaluate(selectedTheme => {
          localStorage.setItem("kudoretro-theme", selectedTheme);
          document.documentElement.dataset.theme = selectedTheme;
        }, theme);
        await waitForAnimations(targetPage.locator(".current-retro-title-link"));
        for (const width of [1024, 1400]) {
          await targetPage.setViewportSize({ width, height: 1000 });
          if (width === 1024) {
            const headingGap = await table.locator("thead").evaluate(header => {
              const textBounds = selector => {
                const cell = header.querySelector(selector);
                const range = document.createRange();
                range.selectNodeContents(cell);
                return range.getBoundingClientRect();
              };
              return textBounds(".retro-table-cards").right - textBounds(".retro-table-kudos").left;
            });
            assert.ok(headingGap <= -6, `Cards and Kudos headings should have a visible gap at 1024px ${theme}: ${headingGap}`);
          }
          const layout = await targetPage.locator(".current-retro").evaluate(article => {
            const main = article.querySelector(".current-retro-main");
            const title = article.querySelector(".current-retro-title-link");
            const facilitator = article.querySelector(".current-retro-facilitator-name");
            const badge = article.querySelector(".phase-badge");
            const collected = article.querySelector(".current-retro-collected");
            const centers = [title, badge, collected, article.querySelector(".current-retro-facilitator")].map(element => {
              const bounds = element.getBoundingClientRect();
              return (bounds.top + bounds.bottom) / 2;
            });
            const lineHeight = Math.max(...[title, badge, collected, article.querySelector(".current-retro-facilitator")].map(element => {
              const style = getComputedStyle(element);
              const textLine = Number.parseFloat(style.lineHeight) || Number.parseFloat(style.fontSize) * 1.5;
              return Math.max(textLine, element.getBoundingClientRect().height);
            }));
            const articleStyle = getComputedStyle(article);
            return {
              wrap: getComputedStyle(main).flexWrap,
              mainHeight: main.getBoundingClientRect().height,
              lineHeight,
              maxCenterDelta: Math.max(...centers) - Math.min(...centers),
              bannerHeight: article.getBoundingClientRect().height,
              tableRowHeight: document.querySelector(".retro-table tbody tr").getBoundingClientRect().height,
              allowedHeight: main.getBoundingClientRect().height + Number.parseFloat(articleStyle.paddingTop) + Number.parseFloat(articleStyle.paddingBottom) + Number.parseFloat(articleStyle.borderTopWidth) + Number.parseFloat(articleStyle.borderBottomWidth),
              title: { width: title.clientWidth, scrollWidth: title.scrollWidth, overflow: getComputedStyle(title).textOverflow, whiteSpace: getComputedStyle(title).whiteSpace },
              facilitator: { width: facilitator.clientWidth, scrollWidth: facilitator.scrollWidth, overflow: getComputedStyle(facilitator).textOverflow, whiteSpace: getComputedStyle(facilitator).whiteSpace },
            };
          });
          assert.equal(layout.wrap, "nowrap", `current retro banner should stay on one line at ${width}px ${theme}: ${JSON.stringify(layout)}`);
          assert.ok(layout.mainHeight <= layout.lineHeight + 2, `current retro banner content should fit one text line at ${width}px ${theme}: ${JSON.stringify(layout)}`);
          assert.ok(layout.bannerHeight <= layout.allowedHeight + 1, `current retro banner should not gain a wrapped line at ${width}px ${theme}: ${JSON.stringify(layout)}`);
          assert.ok(layout.bannerHeight <= layout.tableRowHeight + 12, `current retro banner should stay close to a table row at ${width}px ${theme}: ${JSON.stringify(layout)}`);
          assert.ok(layout.maxCenterDelta <= 2, `current retro banner items should share a centerline at ${width}px ${theme}: ${JSON.stringify(layout)}`);
          assert.ok(layout.title.scrollWidth > layout.title.width && layout.title.overflow === "ellipsis" && layout.title.whiteSpace === "nowrap", `long current title should truncate without wrapping at ${width}px ${theme}: ${JSON.stringify(layout)}`);
          assert.ok(layout.facilitator.scrollWidth > layout.facilitator.width && layout.facilitator.overflow === "ellipsis" && layout.facilitator.whiteSpace === "nowrap", `long current facilitator should truncate without wrapping at ${width}px ${theme}: ${JSON.stringify(layout)}`);

          const tableBounds = await table.evaluate(element => {
            const wrapper = element.closest(".retro-table-wrap");
            const wrapperBounds = wrapper.getBoundingClientRect();
            const tableBounds = element.getBoundingClientRect();
            const cellRightEdges = Array.from(element.querySelectorAll("th, td"), cell => cell.getBoundingClientRect().right);
            const titleWidth = element.querySelector("thead .retro-table-title").getBoundingClientRect().width;
            const rootFontSize = Number.parseFloat(getComputedStyle(document.documentElement).fontSize);
            return { wrapperWidth: wrapper.clientWidth, wrapperRight: wrapperBounds.right, tableWidth: element.clientWidth, tableScrollWidth: element.scrollWidth, tableRight: tableBounds.right, titleWidth, minimumTitleWidth: rootFontSize * 13.5, cellRightEdges };
          });
          assert.ok(tableBounds.tableScrollWidth <= tableBounds.wrapperWidth, `table content should fit its wrapper at ${width}px ${theme}: ${JSON.stringify(tableBounds)}`);
          assert.ok(tableBounds.tableRight <= tableBounds.wrapperRight + 1, `table should stay inside its wrapper at ${width}px ${theme}: ${JSON.stringify(tableBounds)}`);
          assert.ok(tableBounds.titleWidth >= tableBounds.minimumTitleWidth, `retro title column should stay at least 13.5rem at ${width}px ${theme}: ${JSON.stringify(tableBounds)}`);
          assert.ok(tableBounds.cellRightEdges.every(right => right <= tableBounds.wrapperRight + 1), `table cells should stay inside their wrapper at ${width}px ${theme}: ${JSON.stringify(tableBounds)}`);
          const longTableFacilitator = await table.locator(".retro-list-facilitator-name").first().evaluate(element => ({ name: element.textContent.trim(), title: element.title, width: element.clientWidth, scrollWidth: element.scrollWidth, overflow: getComputedStyle(element).textOverflow, clippedShortNames: Array.from(element.closest("tbody").querySelectorAll(".retro-list-facilitator-name")).filter(name => name.textContent.trim().length <= 20 && name.scrollWidth > name.clientWidth).map(name => name.textContent.trim()) }));
          assert.equal(longTableFacilitator.name, longFacilitatorName);
          assert.equal(longTableFacilitator.title, longFacilitatorName);
          assert.equal(longTableFacilitator.overflow, "ellipsis");
          assert.ok(longTableFacilitator.scrollWidth > longTableFacilitator.width, `long table facilitator should truncate at ${width}px ${theme}: ${JSON.stringify(longTableFacilitator)}`);
          assert.deepEqual(longTableFacilitator.clippedShortNames, [], `short facilitator names should fit at ${width}px ${theme}`);
          const facilitatorAlignment = await table.locator("tbody tr").evaluateAll(rows => rows.map(row => {
            const name = row.querySelector(".retro-list-facilitator-name").getBoundingClientRect();
            const title = row.querySelector('th[scope="row"] a').getBoundingClientRect();
            return Math.abs((name.top + name.bottom) / 2 - (title.top + title.bottom) / 2);
          }));
          assert.ok(facilitatorAlignment.every(delta => delta <= 2), `facilitator names and retro titles should remain aligned at ${width}px ${theme}: ${facilitatorAlignment}`);
          assert.ok(await targetPage.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth), `page should not scroll horizontally at ${width}px ${theme}`);
          const role = targetPage === page ? "admin" : "participant";
          await targetPage.screenshot({ path: path.join(artifacts, `retro-list-current-banner-${role}-${language}-${width}-${theme}.png`), fullPage: true });
        }
      }
    }
  }

  await execFileSync("sqlite3", [databasePath, `UPDATE retrospectives SET phase='results', votes_per_column=1 WHERE id='${retroListFixtures.voting}';
    UPDATE retrospectives SET phase='collect', votes_per_column=NULL WHERE id='${retroListFixtures.collect}';`]);
  for (const language of ["ru", "en"]) {
    const labels = localized[language];
    for (const targetPage of targets) {
      await targetPage.context().addCookies([{ name: "kudoretro_language", value: language, url: baseURL }]);
      await targetPage.goto(`${baseURL}/retrospectives`);
      await expect(targetPage.locator(".current-retro-title-link")).toHaveText("E2E list collect");
      await expect(targetPage.locator(".current-retro")).not.toContainText(labels.start);
      await expect(targetPage.locator(".retro-table")).not.toContainText("E2E list collect");
      const deleteButton = targetPage.locator(".current-retro-delete-form button");
      if (targetPage === page) await expect(deleteButton).toBeVisible();
      else await expect(deleteButton).toHaveCount(0);
      await expect(targetPage.locator('.retro-table form[action$="/delete"]')).toHaveCount(0);
      for (const theme of ["light", "dark"]) {
        await targetPage.emulateMedia({ colorScheme: theme });
        await targetPage.evaluate(selectedTheme => {
          localStorage.setItem("kudoretro-theme", selectedTheme);
          document.documentElement.dataset.theme = selectedTheme;
        }, theme);
        for (const width of [1024, 1400]) {
          await targetPage.setViewportSize({ width, height: 1000 });
          await waitForAnimations(deleteButton);
          const role = targetPage === page ? "admin" : "participant";
          await targetPage.screenshot({ path: path.join(artifacts, `retro-list-current-banner-${role}-${language}-${width}-${theme}.png`), fullPage: true });
        }
      }
    }
  }

  await execFileSync("sqlite3", [databasePath, `UPDATE retrospectives SET phase='results', votes_per_column=1 WHERE id='${retroListFixtures.collect}';`]);
  for (const language of ["ru", "en"]) {
    const labels = localized[language];
    for (const targetPage of targets) {
      await targetPage.context().addCookies([{ name: "kudoretro_language", value: language, url: baseURL }]);
      await targetPage.goto(`${baseURL}/retrospectives`);
      await expect(targetPage.locator(".current-retro--empty")).toBeVisible();
      await expect(targetPage.locator(".current-retro--empty p")).toHaveText(labels.empty);
      const startButton = targetPage.locator(".current-retro-actions [role=button]");
      if (targetPage === page) await expect(startButton).toHaveText(labels.start);
      else await expect(startButton).toHaveCount(0);
      for (const theme of ["light", "dark"]) {
        await targetPage.emulateMedia({ colorScheme: theme });
        await targetPage.evaluate(selectedTheme => {
          localStorage.setItem("kudoretro-theme", selectedTheme);
          document.documentElement.dataset.theme = selectedTheme;
        }, theme);
        for (const width of [1024, 1400]) {
          await targetPage.setViewportSize({ width, height: 1000 });
          await waitForAnimations(startButton);
          const geometry = await targetPage.locator(".current-retro--empty").evaluate(article => {
            const text = article.querySelector("p");
            const button = article.querySelector(".current-retro-actions [role=button]");
            const textBounds = text.getBoundingClientRect();
            const articleBounds = article.getBoundingClientRect();
            const textStyle = getComputedStyle(text);
            const lineHeight = Number.parseFloat(textStyle.lineHeight) || Number.parseFloat(textStyle.fontSize) * 1.5;
            const buttonBounds = button?.getBoundingClientRect();
            return { lineHeight, textHeight: textBounds.height, bannerHeight: articleBounds.height, tableRowHeight: document.querySelector(".retro-table tbody tr").getBoundingClientRect().height, buttonHeight: buttonBounds?.height ?? 0, textWrap: getComputedStyle(text).whiteSpace, textCenter: (textBounds.top + textBounds.bottom) / 2, buttonCenter: buttonBounds ? (buttonBounds.top + buttonBounds.bottom) / 2 : null };
          });
          assert.equal(geometry.textWrap, "nowrap", `empty banner text should not wrap at ${width}px ${theme}: ${JSON.stringify(geometry)}`);
          assert.ok(geometry.textHeight <= geometry.lineHeight + 2, `empty banner text should stay on one line at ${width}px ${theme}: ${JSON.stringify(geometry)}`);
          assert.ok(geometry.bannerHeight <= geometry.tableRowHeight + 12, `empty banner should stay close to a table row at ${width}px ${theme}: ${JSON.stringify(geometry)}`);
          if (geometry.buttonCenter !== null) assert.ok(Math.abs(geometry.textCenter - geometry.buttonCenter) <= 2, `empty banner text and action should share a centerline: ${JSON.stringify(geometry)}`);
          const role = targetPage === page ? "admin" : "participant";
          await targetPage.screenshot({ path: path.join(artifacts, `retro-list-empty-banner-${role}-${language}-${width}-${theme}.png`), fullPage: true });
        }
      }
    }
  }
  for (const targetPage of targets) {
    await targetPage.context().addCookies([{ name: "kudoretro_language", value: "ru", url: baseURL }]);
    await targetPage.goto(`${baseURL}/retrospectives`);
  }
  await page.setViewportSize({ width: 1440, height: 1100 });
};

const retroDeletionScenario = async (adminPage, participantAccount) => {
  assert.ok(participantAccount, "the delete-retro scenario needs a regular participant");
  await execFileSync("sqlite3", [databasePath, `UPDATE retrospectives SET phase='results', votes_per_column=COALESCE(votes_per_column, 1);
    UPDATE retrospectives SET phase='collect', votes_per_column=NULL WHERE id='${retroListFixtures.collect}';`]);
  const participant = await loginDirect(participantAccount);
  await participant.goto(`${baseURL}/retrospectives/${retroListFixtures.collect}`);
  await expect(participant.locator("#retro-phase-live")).toHaveAttribute("data-phase", "collect");
  const adminRetroList = await adminPage.goto(`${baseURL}/retrospectives`);
  assert.equal(adminRetroList.status(), 200);
  const currentRetroBanner = adminPage.locator(".current-retro");
  await expect(currentRetroBanner.locator(".current-retro-title-link")).toHaveText("E2E list collect");
  const deleteButton = currentRetroBanner.locator('form[action$="/delete"] button');
  await expect(deleteButton).toBeVisible();
  await expect(adminPage.locator(".retro-table")).not.toContainText("E2E list collect");
  adminPage.once("dialog", dialog => dialog.accept());
  await deleteButton.click();
  await expect(adminPage.locator(".current-retro:not(.current-retro--empty)")).toHaveCount(0);
  await expect(participant).toHaveURL(/\/retrospectives\?notice=retro-deleted$/, { timeout: 20000 });
  await expect(participant.getByText("Ретро удалено.", { exact: true })).toBeVisible();
};

const screenshotScenario = async account => {
  const memberEmail = typeof account === "string" ? account : account.email;
  const password = typeof account === "string" ? "VotingE2E-Password-123" : account.password;
  const context = await browser.newContext({ locale: "ru-RU", viewport: { width: 1440, height: 1100 } });
  context.setDefaultTimeout(10000);
  context.setDefaultNavigationTimeout(15000);
  await context.tracing.start({ screenshots: true, snapshots: true, sources: true });
  const page = await context.newPage();
  const consoleErrors = [];
  page.on("console", message => {
    if (message.type() === "error") consoleErrors.push(message.text());
  });
  sessions.push({ context, page });
  await page.goto(`${baseURL}/login`);
  await page.locator("#email").fill(memberEmail);
  await page.locator("#password").fill(password);
  await page.getByRole("button", { name: "Войти" }).click();
  await page.waitForURL(/\/team(?:\?|$)/);
  execFileSync("sqlite3", [databasePath, `UPDATE retrospectives SET phase='results', votes_per_column=COALESCE(votes_per_column, 1) WHERE team_id='${e2eTeamID}';
    UPDATE retrospectives SET phase='discussion' WHERE team_id='${e2eTeamID}' AND title='Спринт 5';`]);
  const screenshotThemeID = randomUUID();
  const screenshotCardID = randomUUID();
  execFileSync("sqlite3", [databasePath, `INSERT INTO themes (id, retro_id, column_id, title, position, vote_count)
    SELECT '${screenshotThemeID}', retro.id, rc.id, 'Testing and feedback', 0, 2
    FROM retrospectives retro JOIN retro_columns rc ON rc.retro_id=retro.id AND rc.kind='regular' AND rc.position=0
    WHERE retro.team_id='${e2eTeamID}' AND retro.title='Спринт 5';
    INSERT INTO theme_cards (retro_id, card_id, theme_id)
    SELECT retro.id, card.id, '${screenshotThemeID}'
    FROM retrospectives retro JOIN retro_columns rc ON rc.retro_id=retro.id AND rc.kind='regular' AND rc.position=0
    JOIN cards card ON card.retro_id=retro.id AND card.column_id=rc.id
    WHERE retro.team_id='${e2eTeamID}' AND retro.title='Спринт 5' ORDER BY card.position, card.id LIMIT 2;
    UPDATE cards SET vote_count=NULL
    WHERE retro_id=(SELECT id FROM retrospectives WHERE team_id='${e2eTeamID}' AND title='Спринт 5');
    INSERT INTO cards (id, retro_id, column_id, body, position, vote_count)
    SELECT '${screenshotCardID}', retro.id, rc.id, 'The release notes are ready for review', 999, 1
    FROM retrospectives retro JOIN retro_columns rc ON rc.retro_id=retro.id AND rc.kind='regular' AND rc.position=0
    WHERE retro.team_id='${e2eTeamID}' AND retro.title='Спринт 5';
    UPDATE kudos_vote_totals SET vote_count=2
    WHERE retro_id=(SELECT id FROM retrospectives WHERE team_id='${e2eTeamID}' AND title='Спринт 5');
    INSERT OR IGNORE INTO kudos_vote_totals (retro_id, recipient_member_id, vote_count)
    SELECT retro.id, kudos.recipient_member_id, 2 FROM retrospectives retro JOIN kudos ON kudos.retro_id=retro.id
    WHERE retro.team_id='${e2eTeamID}' AND retro.title='Спринт 5' LIMIT 1;`]);
  await page.goto(`${baseURL}/retrospectives`);
  await mkdir(artifacts, { recursive: true });
  await assertRetroPhaseBadges(page, "discussion");
  for (const theme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: theme });
    await page.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    for (const width of [1024, 1400]) {
      await page.setViewportSize({ width, height: 900 });
      await page.locator(".retro-table").screenshot({ path: path.join(artifacts, `retro-phases-${width}-${theme}.png`) });
    }
  }
  await page.setViewportSize({ width: 1440, height: 1100 });
  const retroLink = page.locator(".current-retro-title-link");
  await expect(retroLink).toBeVisible();
  await retroLink.click();
  await expect(page.locator("#retro-phase-live")).toHaveAttribute("data-phase", "discussion");
  await page.setViewportSize({ width: 1024, height: 900 });
  await assertNoHorizontalOverflow(page, "discussion board");
  await page.setViewportSize({ width: 1440, height: 1100 });
  const firstRegularTab = page.locator('#board-tab-list [role="tab"][data-column-id]').first();
  await firstRegularTab.click();
  await assertSelectedBoardTabMatchesPanel(page);
  const visiblePanel = page.locator('.board-tab-panel:not([hidden])');
  const liveColumnID = await visiblePanel.locator(".board-column-live").getAttribute("id");
  assert.ok(liveColumnID, "selected column should have a live content container");
  await assertPrivacyNavStaysOnHeaderLine(page, 1400);
  await assertPrivacyNavStaysOnHeaderLine(page, 1024);
  await page.setViewportSize({ width: 1440, height: 1100 });
  await expect(visiblePanel.locator(".board-theme").first()).toBeVisible();
  const cardZero = visiblePanel.locator(".board-card:not(:has(.board-vote-total))").first();
  const cardPositive = visiblePanel.locator(".board-card .board-vote-total").first();
  const groupPositive = visiblePanel.locator(".board-theme > .board-vote-total").first();
  await expect(cardZero).toBeVisible();
  await expect(cardPositive).toBeVisible();
  await expect(groupPositive).toBeVisible();
  const standaloneCard = visiblePanel.locator(".board-column-live > .board-card").first();
  const groupedCard = visiblePanel.locator(".board-theme .board-card").first();
  const group = visiblePanel.locator(".board-theme").first();
  await expect(standaloneCard).toBeVisible();

  await mkdir(artifacts, { recursive: true });
  for (const theme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: theme });
    await page.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
    await assertRetroHeaderLayout(page);
    await assertVoteColor(cardPositive, "--retro-like");
    await assertVoteColor(groupPositive, "--retro-like");
    await expect(visiblePanel.locator(".board-vote-total--empty")).toHaveCount(0);
    await expect(visiblePanel.locator(".board-vote-total").filter({ hasText: /0/ })).toHaveCount(0);
    await assertEntryBoundary(standaloneCard);
    await assertEntryBoundary(group);
    await assertEntryBoundary(groupedCard);
    await visiblePanel.screenshot({ path: path.join(artifacts, `voting-${theme}.png`) });
    for (const width of [1024, 1400]) {
      await page.setViewportSize({ width, height: 900 });
      await assertCardVoteTotalsDoNotOverlapText(page, `discussion vote totals at ${width}px in ${theme} theme`);
      await visiblePanel.screenshot({ path: path.join(artifacts, `discussion-cards-no-zero-${width}-${theme}.png`) });
    }
    await page.setViewportSize({ width: 1440, height: 1100 });

    await page.locator("#tab-kudos").click();
    await assertSelectedBoardTabMatchesPanel(page);
    const kudosPanel = page.locator("#panel-kudos");
    const recipientZero = kudosPanel.locator(".kudos-recipient:not(:has(.recipient-vote-total))").first();
    const recipientPositive = kudosPanel.locator(".recipient-vote-total").first();
    await expect(recipientZero).toBeVisible();
    await expect(recipientPositive).toBeVisible();
    await assertVoteColor(recipientPositive, "--retro-like");
    await expect(kudosPanel.locator(".recipient-vote-total--empty")).toHaveCount(0);
    await expect(kudosPanel.locator(".recipient-vote-total").filter({ hasText: /0/ })).toHaveCount(0);
    const recipientCard = kudosPanel.locator(".kudos-recipient").first();
    const recipientTabStops = await kudosPanel.locator(".kudos-recipient").evaluateAll(cards => cards.map(card => card.querySelectorAll('.member-profile-trigger[tabindex="0"]').length));
    assert.ok(recipientTabStops.every(count => count <= 1), `a kudos recipient should have at most one profile-card tab stop: ${JSON.stringify(recipientTabStops)}`);
    await expect(kudosPanel.locator(".kudos-recipient h3[tabindex]")).toHaveCount(0);
    const kudosMessage = recipientCard.locator(".kudos-messages li").first();
    await expect(kudosMessage.locator(".kudos-message-marker[aria-hidden=\"true\"]")).toBeVisible();
    await assertEntryBoundary(recipientCard);
    await assertKudosMessageStyle(kudosMessage);
    for (const width of [1024, 1400]) {
      await page.setViewportSize({ width, height: 900 });
      await kudosPanel.screenshot({ path: path.join(artifacts, `discussion-kudos-no-zero-${width}-${theme}.png`) });
    }
    await page.setViewportSize({ width: 1440, height: 1100 });
    await firstRegularTab.click();
    await assertSelectedBoardTabMatchesPanel(page);
  }

  const consoleErrorsBeforeNavigation = consoleErrors.length;
  await page.goto(`${baseURL}/retrospectives`);
  await expect(page.locator(".retro-table")).toBeVisible();
  assert.deepEqual(consoleErrors.slice(consoleErrorsBeforeNavigation), [], "leaving a board should not log console errors");

  await mkdir(artifacts, { recursive: true });
  await page.goto(`${baseURL}/profile`);
  for (const [avatarTone, color] of [["light", "#f2f2f2"], ["dark", "#222222"]]) {
    const dataURL = await page.evaluate(colorValue => {
      const canvas = document.createElement("canvas");
      canvas.width = canvas.height = 256;
      const context = canvas.getContext("2d");
      context.fillStyle = colorValue;
      context.fillRect(0, 0, canvas.width, canvas.height);
      return canvas.toDataURL("image/png");
    }, color);
    await page.locator("#profile-avatar-file").setInputFiles({
      name: `${avatarTone}-avatar.png`,
      mimeType: "image/png",
      buffer: Buffer.from(dataURL.split(",")[1], "base64"),
    });
    await expect(page.locator("#avatar-crop-panel")).toBeVisible();
    await page.locator("#profile-avatar-save").click();
    const deletePhoto = page.getByRole("button", { name: "Удалить фото" });
    await expect(deletePhoto).toBeVisible();
    await expect(deletePhoto).toHaveClass(/settings-action-danger/);
    await expect(page.locator('.profile-avatar-delete')).toHaveAttribute("hx-confirm", "Удалить фото?");
    for (const theme of ["light", "dark"]) {
      await page.emulateMedia({ colorScheme: theme });
      await page.evaluate(selectedTheme => {
        localStorage.setItem("kudoretro-theme", selectedTheme);
        document.documentElement.dataset.theme = selectedTheme;
      }, theme);
      for (const width of [1024, 1400]) {
        await page.setViewportSize({ width, height: 900 });
        await page.locator(".profile-avatar-control").screenshot({
          path: path.join(artifacts, `profile-photo-${avatarTone}-avatar-${width}-${theme}.png`),
        });
        await page.locator(".profile-avatar-control").screenshot({
          path: path.join(artifacts, `profile-avatar-delete-${avatarTone}-${width}-${theme}.png`),
        });
      }
    }
  }
  await page.goto(`${baseURL}/privacy`);
  await expect(page.locator(".site-nav")).toHaveCount(0);
  await expect(page.locator(".site-user-name")).toBeVisible();
  await expect(page.getByRole("link", { name: "← Назад" })).toHaveAttribute("href", "/retrospectives");
  await expect(page.locator('.site-user-nav a.privacy-nav-link')).toHaveAttribute("aria-current", "page");
  await page.setViewportSize({ width: 1024, height: 900 });
  await assertNoHorizontalOverflow(page, "privacy page");
  await page.setViewportSize({ width: 1440, height: 1100 });
  for (const theme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: theme });
    await page.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    for (const width of [1400, 1024]) {
      await page.setViewportSize({ width, height: 1100 });
      await assertNoHorizontalOverflow(page, `privacy page at ${width}px`);
      await page.screenshot({ path: path.join(artifacts, `privacy-member-${width}-${theme}.png`), fullPage: true });
    }
  }

  const guestContext = await browser.newContext({ locale: "ru-RU", viewport: { width: 1440, height: 1100 } });
  guestContext.setDefaultTimeout(10000);
  guestContext.setDefaultNavigationTimeout(15000);
  await guestContext.tracing.start({ screenshots: true, snapshots: true, sources: true });
  const guestPage = await guestContext.newPage();
  sessions.push({ context: guestContext, page: guestPage });
  await guestPage.goto(`${baseURL}/privacy`);
  await expect(guestPage.locator('.site-brand a[href="/login"]')).toBeVisible();
  await expect(guestPage.locator(".site-nav")).toHaveCount(0);
  await expect(guestPage.getByRole("link", { name: "← Назад" })).toHaveAttribute("href", "/login");
  await expect(guestPage.locator('.site-user-nav a.privacy-nav-link')).toHaveAttribute("aria-current", "page");
  await guestPage.setViewportSize({ width: 1024, height: 900 });
  await assertNoHorizontalOverflow(guestPage, "guest privacy page");
  await guestPage.setViewportSize({ width: 1440, height: 1100 });
  for (const theme of ["light", "dark"]) {
    await guestPage.emulateMedia({ colorScheme: theme });
    await guestPage.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    for (const width of [1400, 1024]) {
      await guestPage.setViewportSize({ width, height: 1100 });
      await assertNoHorizontalOverflow(guestPage, `guest privacy page at ${width}px`);
      await guestPage.screenshot({ path: path.join(artifacts, `privacy-guest-${width}-${theme}.png`), fullPage: true });
    }
  }
  return page;
};

const brandPageScreenshotsScenario = async (memberPage, adminPage) => {
  const loginPage = await browser.newPage({ locale: "ru-RU", viewport: { width: 1400, height: 900 } });
  await loginPage.goto(`${baseURL}/login`);
  const assertBrandSurfaces = async (page, selectedTheme) => {
    const surfaces = await page.evaluate(() => ({
      page: getComputedStyle(document.documentElement).getPropertyValue("--pico-background-color").trim(),
      card: getComputedStyle(document.documentElement).getPropertyValue("--pico-card-background-color").trim(),
      field: getComputedStyle(document.documentElement).getPropertyValue("--pico-form-element-background-color").trim(),
      fieldBorder: getComputedStyle(document.documentElement).getPropertyValue("--pico-form-element-border-color").trim(),
      bodyBackgroundImage: getComputedStyle(document.body).backgroundImage,
      bodyBackgroundSize: getComputedStyle(document.body).backgroundSize,
      bodyBackgroundAttachment: getComputedStyle(document.body).backgroundAttachment,
      bodyBackgroundRepeat: getComputedStyle(document.body).backgroundRepeat,
      transparentSurfaces: Array.from(document.querySelectorAll(".site-header, table, article, .board-column, .board-card, .board-theme, .owned-item, input:not([type=hidden]), textarea, select, dialog[open], .retro-popover-surface, .control-hint"))
        .filter(element => {
          const bounds = element.getBoundingClientRect();
          return bounds.width > 0 && bounds.height > 0;
        })
        .filter(element => {
          const background = getComputedStyle(element).backgroundColor;
          return background === "transparent" || Number(background.match(/[\d.]+\)$/)?.[0] ?? 1) === 0;
        })
        .map(element => `${element.tagName.toLowerCase()}${element.className ? `.${String(element.className).trim().replaceAll(/\s+/g, ".")}` : ""}`),
    }));
    const expected = selectedTheme === "light"
      ? { page: "#f3f4f6", card: "#fff", field: "rgb(251, 251.5, 252.25)", fieldBorder: "#cfd5e2" }
      : { page: "#10141c", card: "#27313f", field: "rgb(21, 28, 39)", fieldBorder: "#8091a8" };
    assert.deepEqual({ page: surfaces.page, card: surfaces.card, field: surfaces.field, fieldBorder: surfaces.fieldBorder }, expected, `shared surfaces should match the ${selectedTheme} palette`);
    assert.ok(surfaces.bodyBackgroundImage.startsWith('url("data:image/svg+xml,'), `page background should be a local inline SVG: ${surfaces.bodyBackgroundImage.slice(0, 80)}`);
    assert.equal(surfaces.bodyBackgroundSize, "cover");
    assert.equal(surfaces.bodyBackgroundAttachment, "fixed");
    assert.equal(surfaces.bodyBackgroundRepeat, "no-repeat");
    assert.deepEqual(surfaces.transparentSurfaces, [], `visible panels, tables, fields, and overlays should have solid backgrounds: ${JSON.stringify(surfaces.transparentSurfaces)}`);
    if (selectedTheme === "dark") {
      const ratios = await page.evaluate(() => {
        const probe = document.createElement("span");
        const resolve = (property, destination) => {
          probe.style.cssText = "";
          if (destination === "border") probe.style.borderTopColor = `var(${property})`;
          else probe.style[destination] = `var(${property})`;
          document.body.append(probe);
          const value = destination === "border" ? getComputedStyle(probe).borderTopColor : getComputedStyle(probe)[destination];
          probe.remove();
          probe.style.cssText = "";
          return value;
        };
        const luminance = value => {
          const hex = value.match(/^#([0-9a-f]{3}|[0-9a-f]{6})$/i);
          const channels = hex
            ? hex[1].length === 3 ? hex[1].split("").map(channel => Number.parseInt(channel + channel, 16)) : [0, 2, 4].map(index => Number.parseInt(hex[1].slice(index, index + 2), 16))
            : value.match(/[\d.]+/g).slice(0, 3).map(Number);
          const [red, green, blue] = channels.map(channel => {
            channel /= 255;
            return channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4;
          });
          return 0.2126 * red + 0.7152 * green + 0.0722 * blue;
        };
        const page = resolve("--pico-background-color", "backgroundColor");
        const panel = resolve("--pico-card-background-color", "backgroundColor");
        const field = resolve("--pico-form-element-background-color", "backgroundColor");
        const border = resolve("--pico-form-element-border-color", "border");
        const text = resolve("--pico-color", "color");
        const fieldText = resolve("--pico-form-element-color", "color");
        const contrast = (first, second) => {
          const values = [luminance(first), luminance(second)].sort((left, right) => right - left);
          return (values[0] + 0.05) / (values[1] + 0.05);
        };
        return {
          pagePanel: contrast(page, panel),
          panelField: contrast(panel, field),
          borderField: contrast(border, field),
          textPage: contrast(text, page),
          textPanel: contrast(text, panel),
          textField: contrast(fieldText, field),
        };
      });
      assert.ok(ratios.pagePanel >= 1.35 && ratios.panelField >= 1.25, `dark page, panel, and field should have distinct surface layers: ${JSON.stringify(ratios)}`);
      assert.ok(ratios.borderField >= 3, `dark input border should reach 3:1 contrast: ${JSON.stringify(ratios)}`);
      assert.ok([ratios.textPage, ratios.textPanel, ratios.textField].every(ratio => ratio >= 4.5), `dark surface text should meet AA contrast: ${JSON.stringify(ratios)}`);
    }
  };
  const assetPaths = ["/static/favicon.svg", "/static/favicon-32.png", "/static/apple-touch-icon.png", "/static/site.webmanifest"];
  const responses = new Map();
  for (const assetPath of assetPaths) {
    const response = await memberPage.request.get(`${baseURL}${assetPath}`);
    assert.equal(response.status(), 200, `${assetPath} should be served successfully`);
    responses.set(assetPath, response);
  }
  for (const assetPath of assetPaths) {
    const localPath = path.join(root, "internal", "adapters", "web", assetPath.replace("/static/", "static/"));
    assert.deepEqual(Buffer.from(await responses.get(assetPath).body()), await readFile(localPath), `${assetPath} should match the checked-in asset`);
  }
  const manifest = await responses.get("/static/site.webmanifest").json();
  assert.deepEqual(manifest.icons.map(icon => icon.sizes).sort(), ["180x180", "32x32"]);
  await expect(loginPage.locator('link[rel="manifest"]')).toHaveAttribute("href", "/static/site.webmanifest");

  execFileSync("sqlite3", [databasePath, `UPDATE retrospectives SET phase='results', votes_per_column=COALESCE(votes_per_column, 1) WHERE team_id='${e2eTeamID}';`]);
  await adminPage.goto(`${baseURL}/retrospectives/new`);
  const brandRetroTitle = `E2E Brand Tour ${Date.now()}`;
  await adminPage.locator("#title").fill(brandRetroTitle);
  await adminPage.getByRole("button", { name: "Создать" }).click();
  await expect(adminPage.locator("#retro-phase-live")).toHaveAttribute("data-phase", "collect");
  const brandRetroPath = new URL(adminPage.url()).pathname;
  const regularColumnIDs = await adminPage.locator('#board-tab-list [role="tab"][data-column-id]').evaluateAll(tabs => tabs.map(tab => tab.dataset.columnId).filter(Boolean));
  assert.ok(regularColumnIDs.length >= 2, "brand tour needs two regular columns");
  const addCard = async (columnID, body) => {
    await adminPage.locator(`#tab-${columnID}`).click();
    const form = adminPage.locator(`#board-column-inputs-${columnID} form.column-entry`);
    await form.locator('textarea[name="body"]').fill(body);
    await form.locator('button[type="submit"]').click();
    await expect(adminPage.locator(`#panel-${columnID} .owned-item`).filter({ hasText: body })).toBeVisible();
  };
  await addCard(regularColumnIDs[0], "Release checklist is easy to follow");
  await adminPage.waitForTimeout(2100);
  await addCard(regularColumnIDs[0], "Rollback steps are clear");
  await adminPage.waitForTimeout(2100);
  await addCard(regularColumnIDs[0], "Support can find the right runbook");
  await adminPage.waitForTimeout(2100);
  await addCard(regularColumnIDs[1], "The test environment matches production");
  await adminPage.waitForTimeout(2100);
  await adminPage.locator("#tab-kudos").click();
  const brandKudosForm = adminPage.locator('#panel-kudos form.column-entry[aria-label="Отправить kudos"]');
  await brandKudosForm.locator("[data-recipient-trigger]").click();
  await brandKudosForm.locator("[data-recipient-listbox]").getByRole("option").first().click();
  await brandKudosForm.locator('textarea[name="message"]').fill("Thanks for catching the release issue");
  await brandKudosForm.getByRole("button", { name: "Отправить kudos" }).click();
  await expect(adminPage.locator(".owned-item").filter({ hasText: "Thanks for catching the release issue" })).toBeVisible();

  for (const theme of ["light", "dark"]) {
    for (const width of [1024, 1400]) {
      const setPageTheme = async page => {
        await page.setViewportSize({ width, height: 900 });
        await page.evaluate(selectedTheme => {
          localStorage.setItem("kudoretro-theme", selectedTheme);
          document.documentElement.dataset.theme = selectedTheme;
        }, theme);
      };
      await setPageTheme(loginPage);
      await loginPage.goto(`${baseURL}/login`);
      await assertBrandSurfaces(loginPage, theme);
      await expect(loginPage.locator('.site-brand a.brand[href="/login"]')).toContainText("KudoRetro");
      await loginPage.screenshot({ path: path.join(artifacts, `brand-login-${width}-${theme}.png`), fullPage: true });

      await setPageTheme(memberPage);
      await memberPage.goto(`${baseURL}/retrospectives`);
      await assertBrandSurfaces(memberPage, theme);
      await memberPage.screenshot({ path: path.join(artifacts, `brand-retrospectives-${width}-${theme}.png`), fullPage: true });
      if (width === 1400) {
        await memberPage.evaluate(() => {
          document.body.style.paddingBottom = "1000px";
          window.scrollTo({ top: document.documentElement.scrollHeight, behavior: "instant" });
        });
        const sample = await memberPage.screenshot({ clip: { x: 40, y: 100, width: 400, height: 300 } });
        await writeFile(path.join(artifacts, `page-background-sample-${theme}-1440.png`), sample);
        const brightness = await memberPage.evaluate(async encoded => {
          const image = new Image();
          image.src = `data:image/png;base64,${encoded}`;
          await image.decode();
          const canvas = document.createElement("canvas");
          canvas.width = image.width;
          canvas.height = image.height;
          const context = canvas.getContext("2d");
          context.drawImage(image, 0, 0);
          const pixels = context.getImageData(0, 0, canvas.width, canvas.height).data;
          const values = [];
          for (let index = 0; index < pixels.length; index += 4) {
            values.push(0.2126 * pixels[index] + 0.7152 * pixels[index + 1] + 0.0722 * pixels[index + 2]);
          }
          values.sort((left, right) => left - right);
          const percentile = rank => values[Math.floor((values.length - 1) * rank)];
          return { p05: percentile(0.05), p95: percentile(0.95), spread: percentile(0.95) - percentile(0.05) };
        }, sample.toString("base64"));
        console.log(`Page background brightness spread (${theme}, 1440px): ${brightness.spread.toFixed(2)}`);
        assert.ok(brightness.spread >= 5, `${theme} page background should remain visibly textured (5th to 95th percentile spread was ${brightness.spread.toFixed(2)})`);
      }
      for (const [label, pathname] of [["action-items", "/action-items"], ["profile", "/profile"]]) {
        await setPageTheme(memberPage);
        const response = await memberPage.goto(`${baseURL}${pathname}`);
        assert.equal(response?.status(), 200, `${pathname} should render for the signed-in member`);
        await assertBrandSurfaces(memberPage, theme);
        await memberPage.screenshot({ path: path.join(artifacts, `brand-${label}-${width}-${theme}.png`), fullPage: true });
        if (pathname === "/action-items" && theme === "dark" && width === 1400) {
          const scroll = await memberPage.evaluate(() => {
            window.scrollTo({ top: document.documentElement.scrollHeight, behavior: "instant" });
            return { y: window.scrollY, max: document.documentElement.scrollHeight - window.innerHeight };
          });
          assert.ok(Math.abs(scroll.y - scroll.max) <= 1, `action items page should scroll to its bottom: ${JSON.stringify(scroll)}`);
          await memberPage.screenshot({ path: path.join(artifacts, "action-items-bottom-dark-1440.png") });
        }
      }

      await setPageTheme(adminPage);
      const rosterResponse = await adminPage.goto(`${baseURL}/admin/members`);
      assert.equal(rosterResponse?.status(), 200, "the administrator roster should render");
      await assertBrandSurfaces(adminPage, theme);
      await adminPage.screenshot({ path: path.join(artifacts, `brand-roster-${width}-${theme}.png`), fullPage: true });
    }
  }
  const captureBoardPhase = async phase => {
    for (const theme of ["light", "dark"]) {
      for (const width of [1024, 1400]) {
        await memberPage.setViewportSize({ width, height: 900 });
        await memberPage.evaluate(selectedTheme => {
          localStorage.setItem("kudoretro-theme", selectedTheme);
          document.documentElement.dataset.theme = selectedTheme;
        }, theme);
        await memberPage.goto(`${baseURL}${brandRetroPath}`);
        await assertBrandSurfaces(memberPage, theme);
        await expect(memberPage.locator("#retro-phase-live")).toHaveAttribute("data-phase", phase);
        await expect(memberPage.locator('#board-tab-list [role="tab"][data-column-id]')).not.toHaveCount(0);
        await memberPage.screenshot({ path: path.join(artifacts, `brand-board-${phase}-${width}-${theme}.png`), fullPage: true });
      }
    }
  };
  await captureBoardPhase("collect");
  await adminPage.goto(`${baseURL}${brandRetroPath}`);
  adminPage.removeAllListeners("dialog");
  adminPage.once("dialog", dialog => dialog.accept());
  await adminPage.getByRole("button", { name: "Раскрыть карточки" }).click();
  await expect(adminPage.locator("#retro-phase-live")).toHaveAttribute("data-phase", "grouping");
  await adminPage.locator(`#tab-${regularColumnIDs[0]}`).click();
  const freeCards = adminPage.locator(`#panel-${regularColumnIDs[0]} .board-card[data-group-drop="card"]:not(.board-card--grouped)`);
  await freeCards.nth(0).dragTo(freeCards.nth(1));
  const themeTitle = adminPage.locator(`#panel-${regularColumnIDs[0]} .board-theme [data-group-title]`).first();
  await themeTitle.fill("Release quality");
  await themeTitle.press("Enter");
  await captureBoardPhase("grouping");
  await adminPage.locator("#voting-budget").selectOption("3");
  adminPage.removeAllListeners("dialog");
  adminPage.once("dialog", dialog => dialog.accept());
  await adminPage.getByRole("button", { name: "Начать голосование" }).click();
  await expect(adminPage.locator("#retro-phase-live")).toHaveAttribute("data-phase", "voting");
  await adminPage.locator(`#tab-${regularColumnIDs[0]}`).click();
  await adminPage.locator(`#panel-${regularColumnIDs[0]} .board-vote-controls button:not(:disabled)`).first().click();
  await captureBoardPhase("voting");
  adminPage.removeAllListeners("dialog");
  adminPage.once("dialog", dialog => dialog.accept());
  await adminPage.getByRole("button", { name: "Завершить голосование" }).click();
  await expect(adminPage.locator("#retro-phase-live")).toHaveAttribute("data-phase", "discussion");
  await adminPage.locator("#tab-action-items").click();
  await adminPage.locator("#action-item-new-body").fill("Review the release checklist before launch");
  await adminPage.locator("#action-item-new-body").press("Control+Enter");
  await adminPage.locator("#tab-kudos").click();
  const brandMessage = adminPage.locator(".kudos-messages li").first();
  await chooseKudosReaction(brandMessage, "👏");
  await captureBoardPhase("discussion");
  adminPage.removeAllListeners("dialog");
  adminPage.once("dialog", dialog => dialog.accept());
  await adminPage.getByRole("button", { name: "Завершить обсуждение" }).click();
  await expect(adminPage.locator("#retro-phase-live")).toHaveAttribute("data-phase", "results");
  await captureBoardPhase("results");
  await loginPage.context().close();
};

const switchLanguageAndReload = async (page, language) => {
  if (await page.locator("html").getAttribute("lang") !== language) {
    await page.locator(".language-toggle-segment:not(.is-current)").click();
  }
  await expect(page.locator("html")).toHaveAttribute("lang", language);
  await page.reload();
  await expect(page.locator("html")).toHaveAttribute("lang", language);
};

const assertLanguageToggle = async (page, language, label) => {
  const currentCode = language === "ru" ? "RU" : "EN";
  const otherCode = language === "ru" ? "EN" : "RU";
  const selected = page.locator(".language-toggle-segment.is-current");
  const other = page.locator(".language-toggle-segment:not(.is-current)");
  await expect(selected).toHaveText(currentCode);
  await expect(selected).toHaveAttribute("aria-current", "true");
  await expect(selected).not.toHaveRole("button");
  await expect(other).toHaveText(otherCode);
  await expect(other).toHaveRole("button");
  await expect(page.locator(".language-toggle-form")).not.toHaveAttribute("title");
  const contrast = await page.locator(".language-toggle-segment").evaluateAll(segments => {
    const rgb = value => {
      const parts = value.match(/[\d.]+/g)?.map(Number) ?? [];
      return parts.slice(0, 3);
    };
    const luminance = color => {
      const [red, green, blue] = rgb(color).map(channel => {
        const normalized = channel / 255;
        return normalized <= 0.04045 ? normalized / 12.92 : ((normalized + 0.055) / 1.055) ** 2.4;
      });
      return 0.2126 * red + 0.7152 * green + 0.0722 * blue;
    };
    const headerColor = getComputedStyle(document.querySelector(".site-header")).backgroundColor;
    return segments.map(segment => {
      const style = getComputedStyle(segment);
      const background = style.backgroundColor.endsWith(", 0)") ? headerColor : style.backgroundColor;
      const first = luminance(style.color);
      const second = luminance(background);
      return { text: segment.textContent.trim(), ratio: (Math.max(first, second) + 0.05) / (Math.min(first, second) + 0.05) };
    });
  });
  for (const segment of contrast) {
    assert.ok(segment.ratio >= 4.5, `${label}: ${segment.text} contrast is ${segment.ratio.toFixed(2)}:1`);
  }
};

const assertNoCyrillicInEnglishPage = async (page, label) => {
  const matches = await page.locator("html").evaluate(element => {
    const values = [];
    const walker = document.createTreeWalker(element, NodeFilter.SHOW_TEXT);
    while (walker.nextNode()) {
      const value = walker.currentNode.textContent?.trim() ?? "";
      if (/[А-Яа-яЁё]/.test(value)) values.push(value);
    }
    for (const node of element.querySelectorAll("*")) {
      for (const attribute of node.attributes) {
        if (!["title", "aria-label", "placeholder", "hx-confirm"].includes(attribute.name) && !attribute.name.startsWith("data-hint-")) continue;
        const value = attribute.value.trim();
        if (/[А-Яа-яЁё]/.test(value)) values.push(`${attribute.name}=${value}`);
      }
    }
    return values;
  });
  assert.deepEqual(matches, [], `${label} should contain no Russian UI text or fixture data: ${matches.join(" | ")}`);
};

const languageSwitchScenario = async () => {
  const englishTeam = "English Locale E2E";
  const previousBaseURL = baseURL;
  const englishDatabase = path.join(temporaryDirectory, "english-ui-e2e.db");
  const englishPort = await availablePort();
  const englishBaseURL = `http://127.0.0.1:${englishPort}`;
  const englishEnv = {
    ...applicationEnv,
    BASE_URL: englishBaseURL,
    BACKUP_DIR: path.join(temporaryDirectory, "english-backups"),
    COOKIE_SECRET: "english-ui-e2e-secret-with-at-least-32-bytes",
    DATABASE_PATH: englishDatabase,
    HTTP_ADDR: `127.0.0.1:${englishPort}`,
  };
  const englishSeed = execFileSync(binaryPath, ["team", "seed-demo", "--name", englishTeam, "--members", "3", "--language", "en"], { cwd: root, env: englishEnv, encoding: "utf8" });
  assert.match(englishSeed, /Anna Smith\tmember01@kudoretro\.test/);
  execFileSync(binaryPath, ["team", "seed-demo", "--name", "English Locale Secondary E2E", "--members", "3", "--language", "en"], { cwd: root, env: englishEnv, encoding: "utf8" });
  const teamMembershipCount = execFileSync("sqlite3", [englishDatabase, `SELECT count(*) FROM team_members member JOIN accounts account ON account.id=member.account_id WHERE account.email='member01@kudoretro.test' AND member.archived_at IS NULL;`], { encoding: "utf8" }).trim();
  assert.equal(teamMembershipCount, "2", "header switcher fixture should have two active memberships");
  const englishMemberNames = execFileSync("sqlite3", [englishDatabase, `SELECT group_concat(display_name, '|') FROM team_members WHERE team_id=(SELECT id FROM teams WHERE name='${englishTeam}');`], { encoding: "utf8" }).trim();
  assert.doesNotMatch(englishMemberNames, /[А-Яа-яЁё]/, "English demo fixture members should use Latin names");
  languageApplication = spawn(binaryPath, [], { cwd: root, env: englishEnv, stdio: ["ignore", "pipe", "pipe"] });
  languageApplication.stdout.setEncoding("utf8").on("data", chunk => { applicationOutput += chunk; });
  languageApplication.stderr.setEncoding("utf8").on("data", chunk => { applicationOutput += chunk; });
  await expect.poll(async () => fetch(`${englishBaseURL}/login`).then(response => response.status).catch(() => 0), { timeout: 20000, intervals: [20, 50, 100, 250] }).toBe(200);
  baseURL = englishBaseURL;
  const englishAccounts = new Map([...englishSeed.matchAll(/^(.+)\t(member\d+@kudoretro\.test)\t(.+)$/gm)].map(([, name, email, password]) => [name.trim(), { email: email.trim(), password: password.trim() }]));
  const loginEnglishAccount = async account => {
    const context = await browser.newContext({ locale: "ru-RU", viewport: { width: 1024, height: 900 } });
    await context.grantPermissions(["clipboard-read", "clipboard-write"], { origin: baseURL });
    context.setDefaultTimeout(10000);
    context.setDefaultNavigationTimeout(15000);
    await context.tracing.start({ screenshots: true, snapshots: true, sources: true });
    const page = await context.newPage();
    sessions.push({ context, page });
    await page.goto(`${baseURL}/login`);
    await page.locator("#email").fill(account.email);
    await page.locator("#password").fill(account.password);
    await page.locator('form[action="/login"] button[type="submit"]').click();
    await expect(page).toHaveURL(/\/teams(?:\?|$)|\/team(?:\?|$)/);
    if (new URL(page.url()).pathname === "/teams") {
      const teamForm = page.locator('form[action="/teams/select"]').first();
      const option = teamForm.locator("select[name='member_id'] option").filter({ hasText: englishTeam }).first();
      await teamForm.locator("select[name='member_id']").selectOption(await option.getAttribute("value"));
      await teamForm.locator("button[type='submit']").click();
    }
    await page.waitForURL(/\/(?:team|retrospectives)(?:\?|$)/);
    assert.equal(await page.locator("html").getAttribute("lang"), "en", "team language should be the default until the account chooses a language");
    return page;
  };
  const facilitator = await loginEnglishAccount(englishAccounts.get("Anna Smith"));
  const participant = await loginEnglishAccount(englishAccounts.get("Ivan Petrov"));
  await switchLanguageAndReload(facilitator, "ru");
  await facilitator.context().clearCookies({ name: "kudoretro_language" });
  await facilitator.goto(`${baseURL}/privacy`);
  await expect(facilitator.locator("html")).toHaveAttribute("lang", "ru");
  await switchLanguageAndReload(participant, "en");

  const retros = execFileSync("sqlite3", [englishDatabase, `SELECT title || '|' || id || '|' || phase
    FROM retrospectives WHERE team_id=(SELECT id FROM teams WHERE name='${englishTeam}') ORDER BY title;`], { encoding: "utf8" }).trim().split("\n").map(line => {
    const [title, id, phase] = line.split("|");
    return { title, id, phase, url: `${baseURL}/retrospectives/${id}` };
  });
  assert.equal(retros.length, 5, "English demo seed should create five retrospectives");
  const current = retros.find(retro => retro.title === "Sprint 5");
  assert.equal(current?.phase, "collect", "English demo should include a collection board for the live language check");
  execFileSync("sqlite3", [englishDatabase, `INSERT INTO action_items (id, team_id, retro_id, body, responsible_member_id, completed, created_at)
    SELECT '4a9ebca4-59d9-4a80-9f4f-4e31a0d4c120', team.id, '${current.id}', 'Review deployment recovery steps', NULL, 0, '2026-03-01T00:00:00Z'
    FROM teams team WHERE team.name='${englishTeam}';`], { encoding: "utf8" });
  const liveRetro = current;
  await mkdir(artifacts, { recursive: true });
  await facilitator.goto(liveRetro.url);
  await assertTeamBreadcrumbSpacing(facilitator, "multiple-team account", true, "header-team-multiple");
  const englishBoardFor = async phase => {
    const retro = retros.find(item => item.phase === phase);
    if (retro) return retro;
    return current;
  };
  await mkdir(artifacts, { recursive: true });
  const themes = ["light", "dark"];
  const widths = [1024, 1400];
  for (const theme of themes) {
    await facilitator.emulateMedia({ colorScheme: theme });
    await facilitator.evaluate(selectedTheme => {
      localStorage.setItem("kudoretro-theme", selectedTheme);
      document.documentElement.dataset.theme = selectedTheme;
    }, theme);
    for (const width of widths) {
      await facilitator.setViewportSize({ width, height: 900 });
      await facilitator.goto(`${baseURL}/retrospectives`);
      for (const language of ["en", "ru"]) {
        await switchLanguageAndReload(facilitator, language);
        await assertLanguageToggle(facilitator, language, `language toggle ${language} ${width}px ${theme}`);
        await mkdir(artifacts, { recursive: true });
        await facilitator.locator(".site-header").screenshot({ path: path.join(artifacts, `language-toggle-${language}-${width}-${theme}.png`) });
        if (language === "en") {
          await facilitator.locator(".language-toggle-segment:not(.is-current)").click();
          await expect(facilitator.locator("html")).toHaveAttribute("lang", "ru");
          await assertLanguageToggle(facilitator, "ru", `language toggle click to ru ${width}px ${theme}`);
        }
      }
      await facilitator.locator(".language-toggle-segment:not(.is-current)").click();
      await expect(facilitator.locator("html")).toHaveAttribute("lang", "en");
      await assertLanguageToggle(facilitator, "en", `language toggle click to en ${width}px ${theme}`);
      for (const route of ["/retrospectives", "/retrospectives/new", "/action-items", "/profile", "/privacy", "/admin/members"]) {
        const response = await facilitator.goto(`${baseURL}${route}`);
        assert.equal(response?.status(), 200, `${route} should render in English`);
        await switchLanguageAndReload(facilitator, "en");
        await expect(facilitator.locator("html")).toHaveAttribute("lang", "en");
        await assertNoCyrillicInEnglishPage(facilitator, `${route} ${width}px ${theme}`);
        await switchLanguageAndReload(facilitator, "ru");
        await switchLanguageAndReload(facilitator, "en");
        await assertNoHorizontalOverflow(facilitator, `${route} ${width}px ${theme} English`);
        if (width === 1024) await facilitator.screenshot({ path: path.join(artifacts, `english-${route.slice(1).replaceAll("/", "-")}-${theme}.png`), fullPage: true });
      }
      for (const [headerRoute, screenshotName] of [["/retrospectives", "retrospectives"], [liveRetro.url, "board"], ["/action-items", "action-items"]]) {
        await facilitator.goto(headerRoute.startsWith("http") ? headerRoute : `${baseURL}${headerRoute}`);
        for (const language of ["en", "ru"]) {
          await switchLanguageAndReload(facilitator, language);
          let originalHeaderText;
          if (screenshotName === "board" && width === 1024) {
            originalHeaderText = await facilitator.locator(".site-header").evaluate(header => {
              const team = header.querySelector(".team-name");
              const retro = header.querySelector(".site-retro-title");
              return { team: team.textContent, teamTitle: team.title, retro: retro.textContent, retroTitle: retro.title };
            });
            await facilitator.locator(".site-header").evaluate(header => {
              const team = header.querySelector(".team-name");
              const retro = header.querySelector(".site-retro-title");
              team.textContent = "A team name that is exactly forty chars!";
              team.title = team.textContent;
              retro.textContent = "Retrospective title long enough to test truncation";
              retro.title = retro.textContent;
            });
            assert.equal("A team name that is exactly forty chars!".length, 40);
          }
          await assertHeaderItemsShareCenterline(facilitator, `${screenshotName} ${language} ${width}px ${theme}`);
          const switcher = facilitator.locator(".team-switcher");
          await expect(switcher).toBeVisible();
          await facilitator.locator(".site-header").screenshot({ path: path.join(artifacts, `header-${screenshotName}-${language}-${width}-${theme}.png`) });
          await switcher.locator("summary").click();
          await expect(switcher.locator(".team-switcher-list [aria-current='true']")).toContainText(englishTeam);
          await expect(switcher.locator(".team-switcher-list form")).toHaveCount(1);
          await assertHeaderItemsShareCenterline(facilitator, `${screenshotName} open switcher ${language} ${width}px ${theme}`);
          const switcherGeometry = await switcher.evaluate(details => {
            const summary = details.querySelector("summary").getBoundingClientRect();
            const popover = details.querySelector(".team-switcher-list").getBoundingClientRect();
            return { summaryLeft: summary.left, summaryBottom: summary.bottom, popoverLeft: popover.left, popoverTop: popover.top };
          });
          assert.ok(Math.abs(switcherGeometry.popoverLeft - switcherGeometry.summaryLeft) <= 1, "team popover should align with the team name");
          assert.ok(switcherGeometry.popoverTop >= switcherGeometry.summaryBottom, "team popover should open below the team name");
          if (screenshotName === "board") {
            const popup = await switcher.locator(".team-switcher-list").boundingBox();
            const viewport = facilitator.viewportSize();
            assert.ok(popup && viewport, "team switcher popover should have visible bounds");
            await facilitator.screenshot({
              path: path.join(artifacts, `header-team-switcher-popover-${language}-${width}-${theme}.png`),
              clip: { x: 0, y: 0, width: viewport.width, height: Math.min(viewport.height, Math.ceil(popup.y + popup.height + 8)) },
            });
          }
          await switcher.locator("summary").click();
          if (originalHeaderText) {
            await facilitator.locator(".site-header").evaluate((header, original) => {
              const team = header.querySelector(".team-name");
              const retro = header.querySelector(".site-retro-title");
              team.textContent = original.team;
              team.title = original.teamTitle;
              retro.textContent = original.retro;
              retro.title = original.retroTitle;
            }, originalHeaderText);
          }
        }
      }
      if (width === 1024 && theme === "light") {
        const actionItemID = execFileSync("sqlite3", [englishDatabase, `SELECT item.id FROM action_items item JOIN retrospectives retro ON retro.id=item.retro_id WHERE retro.team_id=(SELECT id FROM teams WHERE name='${englishTeam}') AND item.retro_id<>'${current.id}' AND item.completed=0 ORDER BY retro.title DESC, item.id LIMIT 1;`], { encoding: "utf8" }).trim();
        const editableActionItemID = execFileSync("sqlite3", [englishDatabase, `SELECT id FROM action_items WHERE retro_id='${current.id}' ORDER BY id LIMIT 1;`], { encoding: "utf8" }).trim();
        assert.ok(actionItemID && editableActionItemID, "English demo fixture should include past and current action items");
        const itemCompleted = () => execFileSync("sqlite3", [englishDatabase, `SELECT completed FROM action_items WHERE id='${actionItemID}';`], { encoding: "utf8" }).trim();
        const editableItemCompleted = () => execFileSync("sqlite3", [englishDatabase, `SELECT completed FROM action_items WHERE id='${editableActionItemID}';`], { encoding: "utf8" }).trim();
        await facilitator.goto(`${baseURL}/action-items?status=open`);
        await switchLanguageAndReload(facilitator, "en");
        const listCheckbox = facilitator.locator(`.team-action-item-list input[name='action_item_id'][value='${actionItemID}']`).locator("xpath=..//input[@type='checkbox']");
        await expect(listCheckbox).toBeVisible();
        await listCheckbox.click();
        await expect.poll(itemCompleted).toBe("1");
        await facilitator.goto(`${baseURL}/action-items?status=done`);
        const completedListCheckbox = facilitator.locator(`.team-action-item-list input[name='action_item_id'][value='${actionItemID}']`).locator("xpath=..//input[@type='checkbox']");
        await expect(completedListCheckbox).toBeChecked();
        await completedListCheckbox.click();
        await expect.poll(itemCompleted).toBe("0");

        const editableRetro = current;
        assert.ok(editableRetro, "English demo fixture should include its results retro");
        execFileSync("sqlite3", [englishDatabase, `UPDATE retrospectives SET phase='discussion', votes_per_column=1 WHERE id='${editableRetro.id}';`], { encoding: "utf8" });
        await facilitator.goto(`${baseURL}/retrospectives/${editableRetro.id}#tab-action-items`);
        await switchLanguageAndReload(facilitator, "en");
        await facilitator.locator("#tab-action-items").click();
        const editableItem = facilitator.locator(`.retro-action-item-list input[name='action_item_id'][value='${editableActionItemID}']`).locator("xpath=ancestor::li");
        await expect(editableItem).toBeVisible();
        await editableItem.locator('form[action*="/action-items/edit"] button').click();
        const saveButton = editableItem.getByRole("button", { name: "Save" });
        await expect(saveButton).toBeVisible();
        const body = editableItem.locator("textarea[name='body']");
        const originalBody = await body.inputValue();
        const editedBody = `${originalBody} updated`;
        await body.fill(editedBody);
        await saveButton.click();
        await expect(facilitator.locator(".retro-action-item-body").filter({ hasText: editedBody })).toBeVisible();
        const boardCheckbox = () => facilitator.locator(`.retro-action-item-list input[name='action_item_id'][value='${editableActionItemID}']`).locator("xpath=..//input[@type='checkbox']");
        await boardCheckbox().click();
        await expect.poll(editableItemCompleted).toBe("1");
        await boardCheckbox().click();
        await expect.poll(editableItemCompleted).toBe("0");
        execFileSync("sqlite3", [englishDatabase, `UPDATE retrospectives SET phase='results', votes_per_column=1 WHERE id='${editableRetro.id}';`], { encoding: "utf8" });
      }
      for (const phase of ["collect", "grouping", "voting", "results"]) {
        execFileSync("sqlite3", [englishDatabase, `UPDATE retrospectives SET phase='${phase}', votes_per_column=${phase === "collect" || phase === "grouping" ? "NULL" : "1"} WHERE id='${current.id}';`], { encoding: "utf8" });
        const retro = { ...current, phase };
        await facilitator.goto(retro.url);
        await switchLanguageAndReload(facilitator, "en");
        await switchLanguageAndReload(facilitator, "ru");
        await switchLanguageAndReload(facilitator, "en");
        await expect(facilitator.locator("#retro-phase-live")).toHaveAttribute("data-phase", retro.phase);
        await assertNoCyrillicInEnglishPage(facilitator, `${retro.phase} board ${width}px ${theme}`);
        await assertNoHorizontalOverflow(facilitator, `English ${retro.phase} board ${width}px ${theme}`);
        if (width === 1024) await facilitator.screenshot({ path: path.join(artifacts, `english-board-${retro.phase}-${theme}.png`), fullPage: true });
      }
    }
  }

  await facilitator.goto(liveRetro.url);
  await participant.goto(liveRetro.url);
  execFileSync("sqlite3", [englishDatabase, `UPDATE retrospectives SET phase='voting' WHERE id='${liveRetro.id}';`], { encoding: "utf8" });
  await facilitator.reload();
  await participant.reload();
  await switchLanguageAndReload(facilitator, "ru");
  await switchLanguageAndReload(participant, "en");
  await expect(facilitator.locator("#board-tab-list")).toContainText("Что прошло хорошо?");
  await expect(participant.locator("#board-tab-list")).toContainText("What went well?");
  await expect(facilitator.locator("#board-tab-list")).toContainText("Что можно улучшить?");
  await expect(participant.locator("#board-tab-list")).toContainText("What could be improved?");
  facilitator.removeAllListeners("dialog");
  await facilitator.once("dialog", dialog => dialog.accept());
  await facilitator.getByRole("button", { name: "Завершить голосование" }).click();
  await expect(facilitator.locator("#retro-phase-live")).toHaveAttribute("data-phase", "discussion", { timeout: 20000 });
  await expect(participant.locator("#retro-phase-live")).toHaveAttribute("data-phase", "discussion", { timeout: 20000 });
  await facilitator.locator("#tab-action-items").click();
  await participant.locator("#tab-action-items").click();
  const liveActionItem = `English live update ${Date.now()}`;
  const liveActionForm = facilitator.locator(".action-item-create-form");
  await liveActionForm.locator('textarea[name="body"]').fill(liveActionItem);
  await liveActionForm.locator('textarea[name="body"]').press("Control+Enter");
  await expect(participant.locator(".retro-action-item-list").filter({ hasText: liveActionItem })).toBeVisible({ timeout: 20000 });
  await assertNoCyrillicInEnglishPage(participant, "English participant board after live update");
  assert.match(await facilitator.locator("html").evaluate(element => element.innerHTML), /[А-Яа-яЁё]/, "Russian facilitator should receive the same update in Russian");

  await facilitator.setViewportSize({ width: 1024, height: 900 });
  await facilitator.emulateMedia({ colorScheme: "light" });
  await facilitator.evaluate(() => {
    localStorage.setItem("kudoretro-theme", "light");
    document.documentElement.dataset.theme = "light";
  });
  execFileSync("sqlite3", [englishDatabase, `UPDATE retrospectives SET phase='collect', votes_per_column=NULL WHERE id='${current.id}';`], { encoding: "utf8" });
  await facilitator.goto(current.url);
  await switchLanguageAndReload(facilitator, "en");
  await expect(facilitator.locator("#retro-phase-live")).toHaveAttribute("data-phase", "collect");
  facilitator.once("dialog", dialog => dialog.accept());
  await facilitator.getByRole("button", { name: "Reveal cards" }).click();
  await expect(facilitator.locator("#retro-phase-live")).toHaveAttribute("data-phase", "grouping", { timeout: 20000 });
  await facilitator.screenshot({ path: path.join(artifacts, "english-board-grouping-live-demo.png"), fullPage: true });
  await facilitator.locator("#voting-budget").selectOption("3");
  facilitator.removeAllListeners("dialog");
  facilitator.once("dialog", dialog => dialog.accept());
  await facilitator.getByRole("button", { name: "Start voting" }).click();
  await expect(facilitator.locator("#retro-phase-live")).toHaveAttribute("data-phase", "voting", { timeout: 20000 });
  await facilitator.screenshot({ path: path.join(artifacts, "english-board-voting-live-demo.png"), fullPage: true });
  facilitator.once("dialog", dialog => dialog.accept());
  await facilitator.getByRole("button", { name: "Finish voting" }).click();
  await expect(facilitator.locator("#retro-phase-live")).toHaveAttribute("data-phase", "discussion", { timeout: 20000 });
  await facilitator.screenshot({ path: path.join(artifacts, "english-board-discussion-live-demo.png"), fullPage: true });
  facilitator.once("dialog", dialog => dialog.accept());
  await facilitator.getByRole("button", { name: "Finish discussion" }).click();
  await expect(facilitator.locator("#retro-phase-live")).toHaveAttribute("data-phase", "results", { timeout: 20000 });
  await facilitator.screenshot({ path: path.join(artifacts, "english-board-results-live-demo.png"), fullPage: true });

  const guestContext = await browser.newContext({ locale: "en-US", viewport: { width: 1024, height: 900 } });
  guestContext.setDefaultTimeout(10000);
  const guest = await guestContext.newPage();
  sessions.push({ context: guestContext, page: guest });
  for (const route of ["/login", "/activate", "/password/recover", "/privacy"]) {
    for (const theme of themes) {
      await guest.emulateMedia({ colorScheme: theme });
      for (const width of widths) {
        await guest.setViewportSize({ width, height: 900 });
        const response = await guest.goto(`${baseURL}${route}`);
        assert.equal(response?.status(), 200, `${route} should render for a guest`);
        if (route === "/activate") {
          await expect(guest.locator('#email[name="email"]')).toHaveAttribute("type", "email");
          await expect(guest.locator('#email[name="email"]')).toHaveAttribute("autocomplete", "username");
        }
        await guest.evaluate(selectedTheme => {
          localStorage.setItem("kudoretro-theme", selectedTheme);
          document.documentElement.dataset.theme = selectedTheme;
        }, theme);
        await switchLanguageAndReload(guest, "en");
        await expect(guest.locator("html")).toHaveAttribute("lang", "en");
        await assertNoCyrillicInEnglishPage(guest, `${route} guest ${width}px ${theme}`);
        if (width === 1024) await guest.screenshot({ path: path.join(artifacts, `english-guest-${route.slice(1).replaceAll("/", "-")}-${theme}.png`), fullPage: true });
        await switchLanguageAndReload(guest, "ru");
        await expect(guest.locator("html")).toHaveAttribute("lang", "ru");
      }
    }
  }
  baseURL = previousBaseURL;
};

try {
  mailpitID = runDocker(["run", "-d", "--name", `kudoretro-voting-mailpit-${process.pid}`, "-p", "127.0.0.1::1025", "-p", "127.0.0.1::8025", "axllent/mailpit"]);
  mailpitSMTPPort = dockerPort(1025);
  mailpitHTTPPort = dockerPort(8025);
  await expect.poll(async () => fetch(`http://127.0.0.1:${mailpitHTTPPort}/api/v1/messages`).then(response => response.status).catch(() => 0), { timeout: 20000, intervals: [20, 50, 100, 250] }).toBe(200);
  const port = await availablePort();
  baseURL = `http://127.0.0.1:${port}`;
  const env = {
    ...process.env,
    BASE_URL: baseURL,
    BACKUP_DIR: path.join(temporaryDirectory, "backups"),
    COOKIE_SECRET: "voting-e2e-secret-with-at-least-32-bytes",
    DATABASE_PATH: databasePath,
    HTTP_ADDR: `127.0.0.1:${port}`,
    SMTP_HOST: "127.0.0.1",
    SMTP_PORT: String(mailpitSMTPPort),
    SMTP_FROM: "no-reply@kudoretro.test",
    SMTP_USER: "",
    SMTP_PASSWORD: "",
  };
  applicationEnv = env;
  binaryPath = path.join(temporaryDirectory, "kudoretro");
  execFileSync("/usr/local/go/bin/go", ["build", "-o", binaryPath, "./cmd/kudoretro"], { cwd: root, env, stdio: "inherit" });
  const seedOutput = execFileSync(binaryPath, ["team", "seed-demo", "--name", "Voting E2E", "--members", "10"], { cwd: root, env, encoding: "utf8" });
  e2eTeamID = execFileSync("sqlite3", [databasePath, "SELECT id FROM teams WHERE name='Voting E2E' LIMIT 1;"], { encoding: "utf8" }).trim();
  const facilitatorName = "Анна Смирнова";
  const memberLogins = new Map([...seedOutput.matchAll(/^(.+)\t(member\d+@kudoretro\.test)\t(.+)$/gm)].map(([, name, email, password]) => [name.trim(), { email: email.trim(), password: password.trim() }]));
  assert.equal(memberLogins.size, 10, "seed-demo should create ten password accounts");
  summaryEmptyAccount = { email: "summary-empty@kudoretro.test", password: memberLogins.get(facilitatorName).password };
  execFileSync("sqlite3", [databasePath, `INSERT INTO accounts (id, email, language, key_salt, password_hash, email_confirmed_at, auth_version, created_at)
    SELECT '${summaryEmptyAccountID}', '${summaryEmptyAccount.email}', language, randomblob(32), password_hash, email_confirmed_at, auth_version, created_at
    FROM accounts WHERE email='${memberLogins.get(facilitatorName).email}';
    INSERT INTO teams (id, name, created_at) VALUES ('${summaryEmptyTeamID}', 'Summary Empty E2E', '2026-01-01T00:00:00Z');
    INSERT INTO team_members (id, team_id, account_id, display_name, position)
    VALUES ('${summaryEmptyMemberID}', '${summaryEmptyTeamID}', '${summaryEmptyAccountID}', 'Empty Summary Member', 0);`]);
  execFileSync("sqlite3", [databasePath, "UPDATE retrospectives SET phase='results', votes_per_column=COALESCE(votes_per_column, 1);"]);
  execFileSync("sqlite3", [databasePath, `INSERT INTO retrospectives (id, team_id, title, phase, votes_per_column, facilitator_member_id, created_at)
    SELECT '${emptyDiscussionID}', team_id, 'E2E Empty Discussion', 'results', 1, id, '2026-01-01T00:00:00Z'
    FROM team_members WHERE account_id = (SELECT id FROM accounts WHERE email = 'member01@kudoretro.test') AND archived_at IS NULL;
    INSERT INTO retrospectives (id, team_id, title, phase, votes_per_column, facilitator_member_id, created_at)
    SELECT '${teamActionItemsFixture.previousRetroID}', team_id, 'E2E Previous Actions', 'results', 1, id, '2026-02-01T00:00:00Z'
    FROM team_members WHERE account_id = (SELECT id FROM accounts WHERE email = 'member03@kudoretro.test') AND archived_at IS NULL;
    INSERT INTO retrospectives (id, team_id, title, phase, votes_per_column, facilitator_member_id, created_at)
    SELECT '${teamActionItemsFixture.currentRetroID}', team_id, 'E2E Next Actions', 'results', 1, id, '2026-03-01T00:00:00Z'
    FROM team_members WHERE account_id = (SELECT id FROM accounts WHERE email = 'member04@kudoretro.test') AND archived_at IS NULL;
    INSERT INTO retro_columns (id, retro_id, title, kind, position) VALUES
      ('${teamActionItemsFixture.columnIDs[0]}', '${teamActionItemsFixture.currentRetroID}', 'What went well?', 'regular', 0),
      ('${teamActionItemsFixture.columnIDs[1]}', '${teamActionItemsFixture.currentRetroID}', 'What could improve?', 'regular', 1),
      ('${teamActionItemsFixture.columnIDs[2]}', '${teamActionItemsFixture.currentRetroID}', 'Kudos', 'kudos', 2);
    INSERT INTO action_items (id, team_id, retro_id, body, responsible_member_id, completed, created_at)
    SELECT '${teamActionItemsFixture.itemIDs[0]}', team_id, '${teamActionItemsFixture.previousRetroID}', 'Review deployment checklist', id, 0, '2026-02-02T00:00:00Z'
    FROM team_members WHERE account_id = (SELECT id FROM accounts WHERE email = 'member05@kudoretro.test') AND archived_at IS NULL;
    INSERT INTO action_items (id, team_id, retro_id, body, responsible_member_id, completed, created_at)
    SELECT '${teamActionItemsFixture.itemIDs[1]}', team_id, '${teamActionItemsFixture.previousRetroID}', 'Document rollback steps', NULL, 0, '2026-02-03T00:00:00Z'
    FROM team_members WHERE account_id = (SELECT id FROM accounts WHERE email = 'member01@kudoretro.test') AND archived_at IS NULL;
    INSERT INTO action_items (id, team_id, retro_id, body, responsible_member_id, completed, created_at)
    SELECT '${teamActionItemsFixture.itemIDs[2]}', team_id, '${teamActionItemsFixture.previousRetroID}', 'Review alert thresholds', NULL, 0, '2026-02-04T00:00:00Z'
    FROM team_members WHERE account_id = (SELECT id FROM accounts WHERE email = 'member01@kudoretro.test') AND archived_at IS NULL;
    INSERT INTO action_items (id, team_id, retro_id, body, responsible_member_id, completed, created_at)
    SELECT '${teamActionItemsFixture.itemIDs[3]}', team_id, '${teamActionItemsFixture.previousRetroID}', 'Keep an incident log', NULL, 1, '2026-02-05T00:00:00Z'
    FROM team_members WHERE account_id = (SELECT id FROM accounts WHERE email = 'member01@kudoretro.test') AND archived_at IS NULL;
    INSERT INTO retrospectives (id, team_id, title, phase, votes_per_column, facilitator_member_id, created_at)
    SELECT '${retroListFixtures.collect}', team_id, 'E2E list collect', 'results', 1, id, '2030-01-01T10:00:00.000000000Z'
    FROM team_members WHERE account_id = (SELECT id FROM accounts WHERE email = 'member01@kudoretro.test') AND archived_at IS NULL;
    INSERT INTO retrospectives (id, team_id, title, phase, votes_per_column, facilitator_member_id, created_at)
    SELECT '${retroListFixtures.voting}', team_id, 'E2E list voting', 'results', 1, id, '2030-01-01T11:00:00.000000000Z'
    FROM team_members WHERE account_id = (SELECT id FROM accounts WHERE email = 'member01@kudoretro.test') AND archived_at IS NULL;
    INSERT INTO retrospectives (id, team_id, title, phase, votes_per_column, facilitator_member_id, created_at)
    SELECT '${retroListFixtures.results}', team_id, 'E2E list results', 'results', 1, id, '2030-01-01T12:00:00.000000000Z'
    FROM team_members WHERE account_id = (SELECT id FROM accounts WHERE email = 'member01@kudoretro.test') AND archived_at IS NULL;`]);
  execFileSync("sqlite3", [databasePath, `INSERT INTO kudos (id, team_id, retro_id, column_id, recipient_member_id, message, position)
    SELECT '${singleLineActionKudosID}', retro.team_id, retro.id, kudos_column.id, recipient.id, 'Ок!', 100
    FROM retrospectives retro
    JOIN retro_columns kudos_column ON kudos_column.retro_id = retro.id AND kudos_column.kind = 'kudos'
    JOIN team_members recipient ON recipient.team_id = retro.team_id AND recipient.account_id = (SELECT id FROM accounts WHERE email = 'member03@kudoretro.test') AND recipient.archived_at IS NULL
    WHERE retro.title = 'Спринт 2';`]);

  application = spawn(binaryPath, [], { cwd: root, env, stdio: ["ignore", "pipe", "pipe"] });
  application.stdout.setEncoding("utf8").on("data", chunk => { applicationOutput += chunk; });
  application.stderr.setEncoding("utf8").on("data", chunk => { applicationOutput += chunk; });
  const health = await fetch(baseURL).then(response => response.status).catch(() => 0);
  if (health !== 200) {
    await expect.poll(async () => {
      if (application.exitCode !== null) throw new Error(`application exited: ${applicationOutput}`);
      return fetch(baseURL).then(response => response.status).catch(() => 0);
    }, { timeout: 20000, intervals: [20, 50, 100, 250] }).toBe(200);
  }

  browser = await chromium.launch({ headless: true });
  const adminSessions = await adminParticipantScenario(memberLogins, facilitatorName);
  await teamActionItemsScenario(memberLogins, adminSessions.promotedAdminPage);
  const usedNames = await groupingScenario(memberLogins, facilitatorName);
  await facilitatorReassignmentScenario(memberLogins, adminSessions.promotedAdminPage);
  const screenshotUser = [...memberLogins.entries()].find(([name, account]) => !usedNames.includes(name) && name !== adminSessions.participantName &&
    execFileSync("sqlite3", [databasePath, `SELECT count(*) FROM team_members WHERE account_id=(SELECT id FROM accounts WHERE email='${account.email}') AND archived_at IS NULL;`], { encoding: "utf8" }).trim() === "1")?.[0];
  assert.ok(screenshotUser, "the fixture needs a free account for the screenshot scenario");
  const screenshotPage = await screenshotScenario(memberLogins.get(screenshotUser));
  await emptyDiscussionScenario(adminSessions.promotedAdminPage);
  await brandPageScreenshotsScenario(screenshotPage, adminSessions.promotedAdminPage);
  await emailChangeAndRosterNameScenario(memberLogins, adminSessions.promotedAdminPage, screenshotUser);
  await sharedFormValidationScenario(memberLogins, adminSessions.promotedAdminPage);
  await languageSwitchScenario();
  await stickyBoardScenario(memberLogins, facilitatorName);
  await retroTimerScenario(memberLogins, facilitatorName);
  for (const session of sessions) await session.context.tracing.stop();
  console.log(`Voting E2E passed in ${((performance.now() - startedAt) / 1000).toFixed(1)}s`);
  console.log(`Screenshots: ${path.relative(root, path.join(artifacts, "voting-light.png"))}, ${path.relative(root, path.join(artifacts, "voting-dark.png"))}`);
  console.log("Brand screenshots: e2e/artifacts/brand-{board-{collect,grouping,voting,discussion,results},retrospectives,action-items,roster,profile,login}-{1024,1400}-{light,dark}.png");
  console.log("Email/name screenshots: e2e/artifacts/roster-member-other-1024-{light,dark}.png, roster-member-self-1024-{light,dark}.png, e2e/artifacts/profile-email-change-{1024,1400}-{light,dark}.png, e2e/artifacts/profile-email-confirm-{1024,1400}-{light,dark}.png");
  console.log("English screenshots: e2e/artifacts/english-*.png");
} catch (error) {
  await mkdir(artifacts, { recursive: true });
  for (const [index, session] of sessions.entries()) {
    await session.context.tracing.stop({ path: path.join(artifacts, `failure-${index + 1}.zip`) }).catch(() => {});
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
  if (languageApplication && languageApplication.exitCode === null) {
    languageApplication.kill("SIGTERM");
    await new Promise(resolve => languageApplication.once("exit", resolve));
  }
  if (mailpitID) {
    try { runDocker(["rm", "-f", mailpitID]); } catch { /* Mailpit may be unavailable when Docker stops. */ }
  }
  await rm(temporaryDirectory, { recursive: true, force: true });
}
