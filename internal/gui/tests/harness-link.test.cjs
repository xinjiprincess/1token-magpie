const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = process.env.ASSET_DIR || path.resolve(__dirname, "../assets");
const engines = process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"];
const messages = {
  en: [/Install/, /Connected/, /Reconnect/],
  zh: [/请安装/, /已连接/, /重新接入/],
  "zh-TW": [/請安裝/, /已連線/, /重新接入/],
  ja: [/インストール/, /接続済み/, /再接続/],
  de: [/Installieren/, /Verbunden/, /Erneut verbinden/],
};

for (const engine of engines) for (const [lang, [unavailable, connected, reconnect]] of Object.entries(messages)) {
  test(`${engine} ${lang}: select two harnesses, retry one and revoke access`, async t => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    const page = await browser.newPage({ viewport: { width: 390, height: 720 } });
    const requests = [], errors = [];
    page.on("pageerror", error => errors.push(error.message));
    const state = { connections: [], requests: [] };
    await page.route("**/*", async route => {
      const req = route.request();
      const { pathname: url } = new URL(req.url());
      const json = value => route.fulfill({ json: value });
      if (url === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs={lang:${JSON.stringify(lang)},theme:"light",web:false};` });
      if (url === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export {};" });
      if (url === "/api/one-token/status") return json({ loggedIn: true, username: "fixture", models: [] });
      if (url === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" } });
      if (url === "/api/harness-link/status") return json(state);
      if (url === "/api/harness-link/models") return json([
        { id: "fixture/m1", label: "Fixture model", group: false },
        { id: "group/fixtures", label: "Fixture routes", group: true },
      ]);
      if (url === "/api/harness-link/connect") {
        const body = req.postDataJSON();
        requests.push(body);
        const failXfriend = requests.length === 1;
        const launches = body.targets.map(target => {
          if (target === "xfriend" && failXfriend) return { target, error: "HARNESS_APP_UNAVAILABLE" };
          state.connections.push({ target, id: target, models: body.models, active: true });
          return { target, operation_id: target };
        });
        state.requests = launches.map(({ target, error }) => ({ target, state: error ? "failed" : "connected", reason: error }));
        return json(launches);
      }
      if (url === "/api/harness-link/connections/xbots/disconnect") {
        state.connections.find(connection => connection.target === "xbots").active = false;
        return json({ disconnected: true });
      }
      if (url === "/api/gateway/trace") return new Promise(() => {});
      if (url.startsWith("/api/")) return json({});
      const file = path.join(assets, url === "/" ? "index.html" : url);
      const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml" }[path.extname(file)];
      try { return await route.fulfill({ body: await fs.readFile(file), contentType }); }
      catch { return route.fulfill({ status: 404, body: "" }); }
    });
    await page.goto("http://magpie.test/?view=agents");
    await page.locator("#harnessLink").click();
    const dialog = page.locator("#harnessLinkDialog");
    const connect = dialog.locator("button.primary");
    const route = dialog.getByLabel("Fixture routes");
    await route.waitFor();
    assert.equal(await route.isChecked(), false);
    assert.equal(await connect.isDisabled(), true);
    const box = await dialog.boundingBox();
    assert.ok(box && box.x >= 0 && box.x + box.width <= 390, "dialog fits a narrow panel");
    await dialog.getByLabel("Xbot", { exact: true }).check();
    await dialog.getByLabel("Xfriend", { exact: true }).check();
    await route.check();
    await connect.click();
    await dialog.getByText(new RegExp(`Xfriend · .*${unavailable.source}`)).waitFor();
    assert.deepEqual(requests[0], { targets: ["xbots", "xfriend"], models: ["group/fixtures"] });
    await dialog.getByLabel("Xbot", { exact: true }).uncheck();
    await connect.click();
    await dialog.getByText(new RegExp(`Xfriend · .*${connected.source}`)).waitFor();
    assert.deepEqual(requests[1], { targets: ["xfriend"], models: ["group/fixtures"] });
    await dialog.locator(".harness-connection").filter({ hasText: "Xbot" }).getByRole("button").click();
    await dialog.getByText(new RegExp(`Xbot · .*${reconnect.source}`)).waitFor();
    await page.keyboard.press("Escape");
    await dialog.waitFor({ state: "detached" });
    assert.deepEqual(errors, []);
  });
}
