/*
 * Builds the console and opens it on the made-up data of look/, under the
 * policy it is served with: every page in both languages and schemes, at three
 * widths, through axe; its other states; signing in and out; setting up an app;
 * what the pages say of releases that cannot be read; and a walk by the
 * keyboard, from the overview to a killed flag and a published draft.
 *
 *   pnpm exec playwright install chromium && pnpm test:browser
 */
import assert from "node:assert/strict";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import path from "node:path";
import { after, before, describe, test } from "node:test";
import { type Browser, type BrowserContextOptions, chromium, type Page } from "playwright";
import { build, preview, type PreviewServer } from "vite";

const axe = await readFile(createRequire(import.meta.url).resolve("axe-core/axe.min.js"), "utf8");
const app = "01a2a202-8d43-7a49-bd6d-8588e016ad4d";
const shop = "01a2a202-8d43-7a49-bd6d-8588e016ad4d/prod";
const notes = "01a2a202-8d51-76f5-a2d8-edf9261bb394/prod"; // turned off, with settings that cannot be read
const broken = "01a2a202-8d43-7a49-bd6d-8588e016ad4d/staging"; // whose latest release cannot be read
const kept = "01a2a202-8d43-7a49-bd6d-8588e016ad4d/dev"; // with a kill that is in no release, and a draft that cannot be read
const desk = "01a2a202-8d5f-7be0-8d1c-5f0e9a7b3c21/prod"; // whose events alone are taken
const pages = [shop, `${shop}/flags`, `${shop}/flags/checkout.one-page`, `${shop}/draft`, `${shop}/releases`, `${shop}/evaluate`, `${shop}/experiments`, `${shop}/events`, `${shop}/schemas`, `${shop}/rejected`, `${shop}/instances`, `${shop}/audit`, `${shop}/apps`, `${shop}/settings`, `${notes}/settings`, `${notes}/flags`, `${notes}/draft`, `${desk}/settings`, `${broken}/flags`, `${broken}/draft`, `${broken}/releases`, `${broken}/releases/41`, `${kept}/flags`, `${kept}/flags/checkout.one-page`, `${kept}/draft`, `${desk}/flags`, `${shop}/apps/01a2a202-0000-7000-8000-000000000001`, `${shop}/flags/search.semantic`, `${shop}/flags/gift-cards`, `${shop}/flags/reviews.photos`, `${shop}/flags/~new`, `${shop}/flags/nothing`, `${shop}/releases/41`, `${shop}/releases/37`, `${shop}/evaluate?flag=search.semantic`, `${shop}/experiments/exp_checkout`, `${shop}/experiments/exp_recommend`, `${shop}/experiments/exp_search`, `${shop}/experiments/exp_night`, `${shop}/events?name=order.paid`, `${shop}/nowhere`];
const looks = [
  { locale: "en-US", colorScheme: "light", viewport: { width: 1440, height: 900 } },
  { locale: "zh-CN", colorScheme: "light", viewport: { width: 1024, height: 768 } },
  { locale: "zh-CN", colorScheme: "dark", viewport: { width: 390, height: 844 } },
  { locale: "en-US", colorScheme: "dark", viewport: { width: 1440, height: 900 } },
] satisfies BrowserContextOptions[];

let browser: Browser;
let server: PreviewServer;
let base: string;
let dist: string;
before(async () => {
  const configFile = path.join(import.meta.dirname, "../look/vite.config.ts");
  dist = await mkdtemp(path.join(tmpdir(), "mast-look-"));
  const options = { configFile, logLevel: "error", build: { outDir: dist, emptyOutDir: true, reportCompressedSize: false } } as const;
  await build(options);
  [browser, server] = await Promise.all([chromium.launch(), preview({ ...options, preview: { port: 0 } })]);
  base = `http://127.0.0.1:${(server.httpServer.address() as { port: number }).port}`;
});
after(async () => {
  await browser.close();
  await server.close();
  await rm(dist, { recursive: true });
});

// visit is a new browser at an address of the console, not signed in, with what
// went wrong.
async function visit(address: string, look: BrowserContextOptions = {}, state = "", session = false) {
  const context = await browser.newContext({ locale: "en-US", reducedMotion: "reduce", ...look });
  if (state) await context.addCookies([{ name: "look", value: state, url: base }]);
  const page = await context.newPage();
  const problems: string[] = [];
  page.on("console", (m) => m.type() === "error" && !/status of [45]/.test(m.text()) && problems.push(m.text()));
  page.on("pageerror", (e) => problems.push(e.message));
  if (session) await page.addInitScript(() => sessionStorage.setItem("mast.session", JSON.stringify({ access_token: "look", id_token: "a.b.c", expires_at: Date.now() + 8e7, issuer: location.origin, client_id: "look" })));
  await page.goto(`${base}/#/${address}`);
  // The heading of the page itself: what stands in for it while it loads is a status.
  await page.locator(state === "slow" ? "[data-slot=sidebar-wrapper] h1" : "h1:not([role=status] *)").first().waitFor({ state: "attached" });
  return { page, problems, close: () => context.close() };
}

// open is the same for somebody who is signed in.
const open = (address: string, look: BrowserContextOptions = {}, state = "") => visit(address, look, state, true);

async function audit(page: Page): Promise<string[]> {
  await page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== "running" || a.effect?.getTiming().iterations === Infinity));
  // Through the debugger, as the page's policy lets no other script in.
  await page.evaluate(axe);
  return page.evaluate(async () => {
    // @ts-expect-error axe is a global of the script above.
    const { violations } = await axe.run(document, {
      runOnly: ["wcag2a", "wcag2aa", "wcag21aa", "wcag22aa", "best-practice"],
      // The addresses of pages are in the hash, which axe takes for skip links.
      rules: { "target-size": { enabled: false }, "skip-link": { enabled: false }, region: { enabled: !document.querySelector("[role=menu],[role=listbox],[data-sonner-toast]") } },
    });
    // Scrolled out of sight in a dialog, a link to a page, whose address begins
    // with a hash, is taken for a skip link.
    const route = (v: { id: string }, n: { html: string }) => v.id === "skip-link" && /href="[^"]*#\//.test(n.html);
    return violations.flatMap((v: { id: string; nodes: { target: string[]; html: string; failureSummary: string }[] }) => v.nodes.filter((n) => !route(v, n)).map((n) => `${v.id} ${n.target}: ${n.failureSummary.split("\n")[1]}`));
  });
}

async function sound({ page, problems }: { page: Page; problems: string[] }) {
  // An address of a record opens it over its list.
  if (/#\/[^/]+\/[^/]+\/(flags|releases|experiments|apps)\/[^/?]/.test(page.url())) await page.locator("[data-slot=record]").waitFor();
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), "nothing runs off the side");
  assert.equal(await page.locator("h1").count(), 1, "one h1");
  assert.deepEqual(await audit(page), []);
  assert.deepEqual(problems, []);
}

for (const look of looks) {
  describe(`${look.locale} ${look.colorScheme} ${look.viewport.width}`, { concurrency: 3 }, () => {
    for (const address of pages) {
      test(`/${address}`, async () => {
        const opened = await open(address, look);
        await opened.page.waitForLoadState("networkidle");
        await sound(opened);
        await opened.close();
      });
    }
    for (const state of ["empty", "error", "slow", "fresh", "none", "viewer", "denied"]) {
      test(`when the look is ${state}`, async () => {
        const some = ["", "/flags", "/draft", "/experiments", "/instances", "/apps", "/settings"];
        const of = { none: [""], denied: [shop], viewer: [...some, "/flags/search.semantic"].map((p) => shop + p), fresh: [...some, "/releases", "/events", "/schemas", "/rejected", "/audit"].map((p) => shop + p) }[state] ?? [...some, "/releases", "/events", "/audit"].map((p) => shop + p);
        for (const address of of) {
          const opened = await open(address, look, state);
          if (state !== "slow") await opened.page.waitForLoadState("networkidle");
          await sound(opened);
          await opened.close();
        }
      });
    }
  });
}

describe("signing in and out", { concurrency: 3 }, () => {
  test("somebody without a session goes through ward and comes back to the page asked for", async () => {
    const { page, problems, close } = await visit(`${shop}/instances`);
    await page.getByRole("heading", { name: "Instances", level: 1 }).waitFor();
    const at = new URL(page.url());
    assert.equal(at.hash, `#/${shop}/instances`);
    assert.equal(at.search, "", "the code is out of the address");
    assert.equal(await page.evaluate(() => JSON.parse(sessionStorage.getItem("mast.session")!).client_id), "look");
    assert.deepEqual(problems, []);
    await close();
  });

  test("signing out ends the session and stays on the console's own page, which leads back in", async () => {
    const { page, problems, close } = await visit(shop);
    await page.getByRole("button", { name: /林夏/ }).click();
    assert.deepEqual(await audit(page), []);
    await page.getByRole("menuitem", { name: "Sign out" }).click();
    const back = page.getByRole("button", { name: "Sign in with ward" });
    await back.waitFor();
    assert.equal(await page.evaluate(() => sessionStorage.getItem("mast.session")), null);
    await sound({ page, problems });
    await page.reload();
    await back.click();
    await page.getByRole("heading", { name: "Overview", level: 1 }).waitFor();
    assert.deepEqual(problems, []);
    await close();
  });

  test("a token that mast refuses ends the session, and does not go round in circles", async () => {
    const { page, close } = await open(shop);
    await page.getByRole("heading", { name: "Overview", level: 1 }).waitFor();
    let sent = 0;
    await page.route("**/oauth2/authorize*", (route) => (sent++, route.continue()));
    await page.route("**/v1/{me,apps/**}", (route) => route.fulfill({ status: 401, json: { title: "Unauthorized", status: 401, detail: "token expired" } }));
    await page.getByRole("link", { name: "Releases", exact: true }).click();
    await page.getByText("mast did not accept the sign-in.").waitFor();
    assert.equal(sent, 1);
    await close();
  });

  test("somebody without a role is told which ones count", async () => {
    const { page, close } = await visit(shop, {}, "denied");
    await page.getByText("mast.viewer").first().waitFor();
    await page.getByRole("button", { name: "Sign out of ward" }).waitFor();
    await close();
  });
});

describe("the app and the environment", { concurrency: 3 }, () => {
  test("an address without them leads to production of the first app, and to the last one after that", async () => {
    const { page, close } = await open("");
    await page.waitForURL((u) => u.hash === `#/${shop}`);
    await page.getByRole("group", { name: "Environment" }).getByRole("button", { name: "staging" }).click();
    await page.waitForURL((u) => u.hash === `#/${app}/staging`);
    await page.getByRole("heading", { name: "Overview", level: 1 }).waitFor();
    await page.goto(`${base}/#/`);
    await page.waitForURL((u) => u.hash === `#/${app}/staging`);
    await close();
  });

  test("the switcher opens the same page of another app, and is within reach once an item is closed", async () => {
    const { page, problems, close } = await open(`${shop}/flags/search.semantic`);
    await page.keyboard.press("Escape");
    await page.locator("[data-slot=record]").waitFor({ state: "detached" });
    await page.getByRole("button", { name: /switch app or environment/ }).click();
    await page.getByRole("menuitem", { name: "Fieldnotes" }).click();
    await page.waitForURL((u) => u.hash === `#/${notes}/flags`);
    await page.getByRole("heading", { name: "Flags", level: 1 }).waitFor();
    assert.deepEqual(problems, []);
    await close();
  });

  test("apps have the names and icons of ward, and their IDs without ward", async () => {
    const { page, close } = await open(shop);
    const at = page.getByRole("button", { name: /switch app or environment/ });
    await at.getByText("山隅书店").waitFor();
    await page.route("**/oauth2/apps?**", (r) => r.abort());
    await page.reload();
    await at.getByText(app).waitFor();
    assert.equal(await page.locator("[data-sonner-toast]").count(), 0);
    await close();
  });
});

test("somebody who may only read is offered no change", async () => {
  const { page, close } = await open(`${shop}/flags/search.semantic`, {}, "viewer");
  await page.getByRole("heading", { name: "search.semantic", level: 2 }).waitFor();
  for (const name of ["Kill", "Save to draft", "Delete flag"]) assert.equal(await page.getByRole("button", { name }).count(), 0, name);
  await page.goto(`${base}/#/${shop}/draft`);
  await page.getByText("mast.publisher").waitFor();
  assert.equal(await page.getByRole("button", { name: "Publish" }).count(), 0);
  await close();
});

test("a failure says why in the console's language, with mast's own words at hand", async () => {
  for (const [locale, words, raw] of [["zh-CN", "mast 出了内部问题", "查看原始报错"], ["en-US", "mast ran into a problem of its own.", "Original message"]] as const) {
    const { page, close } = await open(`${shop}/draft`, { locale }, "error");
    const alert = page.getByRole("alert").first();
    await alert.getByText(words).waitFor();
    await alert.getByText(raw).click();
    await alert.getByText("database: connection refused").waitFor();
    await close();
  }
});

describe("by the keyboard", { concurrency: 3 }, () => {
  test("every control of the overview is reached in turn, and shows that it has the focus", async () => {
    const { page, close } = await open(shop);
    await page.getByRole("link", { name: "Open the flag" }).waitFor();
    const reached: string[] = [];
    for (let i = 0; i < 80; i++) {
      await page.keyboard.press("Tab");
      const at = await page.evaluate(() => {
        const e = document.activeElement as HTMLElement;
        if (!e || e === document.body) return null;
        const s = getComputedStyle(e);
        const seen = (s.outlineStyle !== "none" && s.outlineWidth !== "0px") || s.boxShadow.replace(/rgba\(0, 0, 0, 0\)[^,]*,?/g, "").trim() !== "" || !!e.closest("[class*=focus-within],[class*=has-]");
        return { name: (e.getAttribute("aria-label") ?? e.textContent ?? "").trim() || e.tagName, seen };
      });
      if (!at) break;
      assert.ok(at.seen, `${at.name} shows the focus`);
      reached.push(at.name);
    }
    for (const name of ["dev", "Flags", "Audit log", "Review the draft", "Open the flag", "All releases", "All experiments"]) assert.ok(reached.includes(name), `${name} is reached, of ${reached}`);
    await close();
  });

  test("the search finds a flag, which is killed once confirmed, and the focus goes back", async () => {
    const { page, problems, close } = await open(shop);
    await page.keyboard.press("ControlOrMeta+k");
    await page.getByRole("dialog").getByRole("combobox").fill("search.sem");
    await page.getByRole("option", { name: /search\.semantic/ }).first().waitFor();
    assert.deepEqual(await audit(page), []);
    await page.keyboard.press("Enter");
    await page.waitForURL(/flags\/search\.semantic$/);
    const kill = page.getByRole("button", { name: "Kill", exact: true });
    await kill.focus();
    await page.keyboard.press("Enter");
    const dialog = page.getByRole("dialog", { name: "Kill search.semantic?" });
    await dialog.waitFor();
    assert.deepEqual(await audit(page), []);
    await page.keyboard.press("Escape");
    await dialog.waitFor({ state: "hidden" });
    await page.waitForFunction(() => document.activeElement?.textContent?.trim() === "Kill");
    assert.deepEqual(problems, []);
    await close();
  });

  test("a draft is published with a comment", async () => {
    const { page, problems, close } = await open(`${shop}/draft`);
    const publish = page.getByRole("button", { name: "Publish", exact: true });
    await publish.focus();
    await page.keyboard.press("Enter");
    const dialog = page.getByRole("dialog", { name: "Publish v42 to prod" });
    await dialog.getByRole("textbox").first().fill("A test");
    assert.deepEqual(await audit(page), []);
    const [sent] = await Promise.all([page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith("/envs/prod/releases")), page.keyboard.press("Enter")]);
    assert.equal(sent.postDataJSON().comment, "A test");
    await page.getByText("Published", { exact: true }).first().waitFor();
    assert.deepEqual(problems, []);
    await close();
  });
});

describe("setting up an app", { concurrency: 3 }, () => {
  const sent = async (page: Page, method: string, act: () => Promise<unknown>) => (await Promise.all([page.waitForRequest((r) => r.method() === method && r.url().includes("/v1/admin/")), act()]))[0];

  test("an app is added, and its settings open", async () => {
    const { page, close } = await open("", {}, "none");
    await page.getByRole("button", { name: "Set up app" }).click();
    const dialog = page.getByRole("dialog");
    await dialog.getByLabel("App ID").fill(" 01a2a202-8d43-7a49-bd6d-8588e016ad4d ");
    assert.deepEqual(await audit(page), []);
    // From here on mast serves it.
    await page.route("**/v1/me", async (r) => r.fulfill({ json: { ...(await (await r.fetch()).json()), apps: ["01a2a202-8d43-7a49-bd6d-8588e016ad4d"] } }));
    const made = await sent(page, "POST", () => dialog.getByRole("button", { name: "Set up app" }).click());
    assert.deepEqual(made.postDataJSON(), { appId: "01a2a202-8d43-7a49-bd6d-8588e016ad4d" });
    await page.waitForURL(`**/#/${shop}/settings`);
    await page.getByRole("heading", { name: "App settings" }).waitFor();
    await close();
  });

  test("a new key is shown once", async () => {
    const { page, close } = await open(`${shop}/settings`);
    await page.getByRole("button", { name: "New key" }).click();
    const dialog = page.getByRole("dialog");
    await dialog.getByRole("button", { name: "Make key" }).click();
    assert.equal(await dialog.getByLabel("Name").getAttribute("aria-invalid"), "true");
    await dialog.getByLabel("Name").fill("search");
    const made = await sent(page, "POST", () => dialog.getByRole("button", { name: "Make key" }).click());
    assert.deepEqual(made.postDataJSON(), { name: "search", kind: "APP_KEY_KIND_READ", env: "prod" });
    await page.getByText("mr_look").waitFor();
    assert.deepEqual(await audit(page), []);
    await page.getByRole("button", { name: "I've saved it" }).click();
    await page.getByText("mr_look").waitFor({ state: "detached" });
    await page.getByRole("button", { name: "New key" }).click();
    await dialog.getByLabel("Name").fill("release tool");
    await dialog.getByRole("button", { name: "Can publish" }).click();
    await dialog.getByText("publish, kill and roll back").waitFor();
    assert.deepEqual(await audit(page), []);
    const tool = await sent(page, "POST", () => dialog.getByRole("button", { name: "Make key" }).click());
    assert.deepEqual(tool.postDataJSON(), { name: "release tool", kind: "APP_KEY_KIND_PUBLISH", env: "" });
    await close();
  });

  test("revoking a key and turning the app off say what follows first", async () => {
    const { page, close } = await open(`${shop}/settings`);
    await page.getByRole("button", { name: "Revoke checkout" }).click();
    const dialog = page.getByRole("alertdialog");
    await dialog.getByText("go on with the flags they have").waitFor();
    assert.deepEqual(await audit(page), []);
    const gone = await sent(page, "DELETE", () => dialog.getByRole("button", { name: "Revoke" }).click());
    assert.match(gone.url(), /\/keys\/k1$/);
    await dialog.waitFor({ state: "detached" });
    await page.getByRole("button", { name: "Turn off" }).click();
    await dialog.getByText("kill its flag first and turn the app off after that").waitFor();
    const off = await sent(page, "POST", () => dialog.getByRole("button", { name: "Turn off" }).click());
    assert.match(off.url(), /:disable$/);
    await close();
  });

  test("a webhook keeps its secret unless its address changes", async () => {
    const { page, close } = await open(`${shop}/settings`);
    const dialog = page.getByRole("dialog");
    await page.getByRole("button", { name: "Edit webhook" }).click();
    await dialog.getByText("Every event taken in").click();
    assert.equal(await dialog.getByText("Saving makes a new signing secret").count(), 0);
    const same = await sent(page, "PUT", () => dialog.getByRole("button", { name: "Save" }).click());
    assert.deepEqual(same.postDataJSON(), { enabled: true, url: "", eventTypes: ["flag.release.published", "flag.killed", "event.ingested"], revision: "31" });
    await dialog.waitFor({ state: "detached" });
    await page.getByRole("button", { name: "Edit webhook" }).click();
    await dialog.getByLabel("Address").fill("https://elsewhere.example.com");
    await dialog.getByText("Saving makes a new signing secret").waitFor();
    assert.deepEqual(await audit(page), []);
    await sent(page, "PUT", () => dialog.getByRole("button", { name: "Save" }).click());
    await page.getByText("whsec_look").waitFor();
    await page.getByRole("button", { name: "I've saved it" }).click();
    await page.getByRole("button", { name: "New signing secret" }).click();
    assert.deepEqual(await audit(page), []);
    const rotated = await sent(page, "POST", () => page.getByRole("alertdialog").getByRole("button", { name: "New signing secret" }).click());
    assert.deepEqual(rotated.postDataJSON(), { overlapHours: 24 });
    await close();
  });

  test("a flag killed in an app that is off is not said to be off everywhere", async () => {
    const { page, close } = await open(`${notes}/flags/checkout.one-page`);
    await page.getByRole("alert").getByText("Backends keep the flags they have").waitFor();
    await page.getByRole("button", { name: "Kill", exact: true }).click();
    const dialog = page.locator("[role=dialog][data-nested]");
    await dialog.getByText("browsers and apps go on as before until the app is on again").waitFor();
    assert.equal(await dialog.getByText("Every app falls back").count(), 0);
    assert.deepEqual(await audit(page), []);
    await dialog.getByRole("button", { name: "Kill it now" }).click();
    await page.getByText("Browsers and apps get it once the app is on again").waitFor();
    assert.equal(await page.getByText("The flag is killed", { exact: true }).count(), 0);
    await close();
  });

  test("a flag is killed and a release rolled back past one that cannot be read", async () => {
    const { page, close } = await open(`${broken}/flags/checkout.one-page`);
    await page.getByRole("alert").getByText("Release v41 cannot be read by this mast").waitFor();
    await page.getByRole("button", { name: "Kill", exact: true }).click();
    const dialog = page.locator("[role=dialog][data-nested]");
    await dialog.getByText("so this makes no release").waitFor();
    assert.deepEqual(await audit(page), []);
    await dialog.getByRole("button", { name: "Kill it now" }).click();
    await dialog.waitFor({ state: "detached" });
    assert.equal(await page.getByRole("button", { name: /^save|restore/i }).count(), 0);
    let posts = 0;
    page.on("request", (r) => r.url().endsWith(":rollback") && posts++);
    await page.getByRole("button", { name: "Roll back to v40" }).click();
    await dialog.getByText("What v41 changed will not be in the new release").waitFor();
    await dialog.getByRole("button", { name: "Roll back to this" }).click();
    await dialog.getByText("Confirm that these changes may go").waitFor();
    assert.equal(posts, 0);
    assert.deepEqual(await audit(page), []);
    await dialog.getByRole("switch", { name: "Drop the changes of v41" }).click();
    const [sent] = await Promise.all([page.waitForRequest((r) => r.url().endsWith(":rollback")), dialog.getByRole("button", { name: "Roll back to this" }).click()]);
    assert.deepEqual(sent.postDataJSON(), { targetVersion: "40", comment: "", overUnreadableVersion: "41" });
    await close();
  });

  test("a flag that only an unreadable release has is killed on its page", async () => {
    const { page, close } = await open(`${broken}/flags`);
    await page.getByRole("link", { name: "See and kill the flags of v41" }).click();
    const row = page.getByRole("listitem").filter({ hasText: "checkout.wallet" });
    await row.getByRole("button", { name: "Kill" }).click();
    const dialog = page.getByRole("dialog");
    await dialog.getByText("Backends with an older SDK do not").waitFor();
    const [sent] = await Promise.all([page.waitForRequest((r) => r.url().endsWith(":kill")), dialog.getByRole("button", { name: "Kill it now" }).click()]);
    assert.match(sent.url(), /flags\/checkout\.wallet:kill$/);
    await page.getByText("but not for backends with an older SDK").waitFor();
    assert.equal(await page.getByRole("listitem").filter({ hasText: "gift-card" }).getByRole("button").count(), 0);
    await close();
  });

  test("a kill that is in no release is written into one", async () => {
    const { page, close } = await open(`${kept}/flags/checkout.one-page`);
    await page.getByRole("alert").getByText("This kill is not in v41").waitFor();
    await page.getByRole("button", { name: "Write into a new release" }).click();
    const dialog = page.getByRole("alertdialog");
    await dialog.getByText("Every backend gets it").waitFor();
    assert.deepEqual(await audit(page), []);
    const [sent] = await Promise.all([page.waitForRequest((r) => r.url().endsWith(":kill")), dialog.getByRole("button", { name: "Write into a new release" }).click()]);
    assert.match(sent.url(), /envs\/dev\/flags\/checkout\.one-page:kill$/);
    assert.equal(sent.postDataJSON().killed, true);
    await close();
  });

  test("a draft that cannot be read is discarded, and stops no kill", async () => {
    const { page, close } = await open(`${kept}/flags`);
    await page.getByRole("alert").getByText("The saved draft cannot be read").waitFor();
    await page.getByRole("button", { name: /table/i }).click();
    assert.ok((await page.getByRole("button", { name: "Kill", exact: true }).count()) > 0);
    assert.equal(await page.getByRole("button", { name: "New flag" }).count(), 0);
    await page.getByRole("button", { name: "Go to the draft" }).click();
    assert.equal(await page.getByText("The draft matches what is live").count(), 0);
    await page.getByRole("button", { name: "Discard draft" }).click();
    const dialog = page.getByRole("alertdialog");
    await dialog.getByText("mast cannot show what is in it").waitFor();
    assert.deepEqual(await audit(page), []);
    const [sent] = await Promise.all([page.waitForRequest((r) => r.method() === "DELETE"), dialog.getByRole("button", { name: "Discard draft" }).click()]);
    assert.match(sent.url(), /envs\/dev\/draft\?expectedRevision=9$/);
    await close();
  });

  test("a draft made from a release that cannot be read says that it cannot be compared", async () => {
    const { page, close } = await open(`${shop}/overview`);
    await page.route("**/envs/prod/draft", async (r) => r.fulfill({ json: { ...(await (await r.fetch()).json()), baseVersion: "39" } }));
    await page.route("**/envs/prod/releases/39", async (r) => r.fulfill({ json: { ...(await (await r.fetch()).json()), documentJson: "", unreadable: true } }));
    await page.goto(`${base}/#/${shop}/draft`);
    await page.reload();
    await page.getByRole("alert").getByText("made from v39, which cannot be read").waitFor();
    assert.equal(await page.getByText("changed the same settings").count(), 0);
    await page.getByRole("button", { name: "Publish", exact: true }).click();
    await page.getByRole("dialog").getByText("brings back what v39 changed").waitFor();
    assert.deepEqual(await audit(page), []);
    await close();
  });

  test("instances with an older SDK are told apart", async () => {
    const { page, close } = await open(`${shop}/instances`);
    await page.getByRole("note").getByText("1 instance has an older SDK").waitFor();
    await close();
  });

  test("a draft published in an app that is off is not said to be live", async () => {
    const { page, close } = await open(`${notes}/draft`);
    await page.getByRole("button", { name: "Publish", exact: true }).click();
    await page.getByRole("dialog").getByText("nobody gets this release until the app is on again").waitFor();
    await close();
  });

  test("an app whose events alone are taken is looked at, not changed", async () => {
    const { page, close } = await open(`${desk}/flags/checkout.one-page`);
    const record = page.locator("[data-slot=record]");
    await record.getByText("can be looked at, not changed").waitFor();
    assert.equal(await record.getByRole("button", { name: /^(kill|restore|save|edit|delete|new)/i }).count(), 0);
    await page.goto(`${base}/#/${desk}/settings`);
    await page.getByRole("button", { name: "Lift the limit" }).waitFor();
    assert.equal(await page.getByRole("button", { name: /new key|webhook/i }).count(), 0);
    await close();
  });

  test("who deleted an app can still be looked up", async () => {
    const { page, close } = await open(`${shop}/apps`);
    await page.getByRole("region", { name: "Deleted apps" }).getByRole("link", { name: "Audit log" }).click();
    await page.getByText("What was done to the deleted app").waitFor();
    await close();
  });

  test("someone who may not set up apps is offered no change", async () => {
    for (const address of [`${shop}/apps`, `${shop}/settings`]) {
      const { page, close } = await open(address, {}, "viewer");
      await page.waitForLoadState("networkidle");
      assert.equal(await page.getByRole("main").getByRole("button", { name: /add|turn|revoke|new key|webhook|secret|delete|remove|enter|replace/i }).count(), 0, address);
      await close();
    }
  });
});
