const apps = { xbots: "Xbot", xfriend: "Xfriend" };

function node(tag, text, className) {
  const element = document.createElement(tag);
  if (text) element.textContent = text;
  if (className) element.className = className;
  return element;
}

function checkbox(text, value) {
  const label = node("label");
  const input = node("input");
  input.type = "checkbox";
  input.value = value;
  label.append(input, node("span", text));
  return label;
}

function errorText(t, code) {
  switch (code) {
    case "HARNESS_APP_UNAVAILABLE":
      return t("Install or open the desktop app, then try again.");
    case "HARNESS_GATEWAY_UNAVAILABLE":
      return t("Start the local Magpie gateway, then try again.");
    case "HARNESS_MODELS_CHANGED":
      return t("The Magpie model list changed. Reopen this window and select again.");
    case "HARNESS_PAIRING_BUSY":
    case "HARNESS_TARGET_BUSY":
      return t("Wait for the active connection or conversation, then try again.");
    case "HARNESS_LOGIN_REQUIRED":
      return t("Sign in to the desktop app, then try again.");
    case "HARNESS_PAIRING_EXPIRED":
      return t("The connection timed out. Open or update the desktop app and try again.");
    default:
      return t("Could not save the Magpie connection. Try again.");
  }
}

export async function showHarnessLink(api, t) {
  if (document.getElementById("harnessLinkDialog")) return;
  const dialog = node("dialog", "", "action-confirm harness-link");
  dialog.id = "harnessLinkDialog";
  const title = node("h2", t("Connect Xbot or Xfriend…"));
  const targets = node("div", "", "harness-targets");
  const models = node("div", "", "harness-models");
  const messages = node("div", "", "harness-status");
  const error = node("p", "", "warnbox");
  error.setAttribute("role", "alert");
  error.hidden = true;
  messages.setAttribute("aria-live", "polite");
  for (const [id, name] of Object.entries(apps)) targets.append(checkbox(name, id));
  const bar = node("div", "", "bar");
  const close = node("button", t("Close"), "text");
  const connect = node("button", t("Connect"), "text primary");
  connect.disabled = true;
  bar.append(close, connect);
  dialog.append(title, node("p", t("Select the models and routing groups these apps may use.")), targets, models, messages, error, bar);
  document.body.append(dialog);

  let timer;
  let busy = false;
  let lastRequests = [];
  let savedConnections = [];
  let editedModels = false;
  const signal = new AbortController();
  const read = path => api(path, undefined, undefined, signal.signal);
  const chosen = section => [...section.querySelectorAll("input:checked")].map(input => input.value);
  const recount = () => {
    const selection = chosen(models).length;
    connect.disabled = busy || !chosen(targets).length || selection === 0 || selection > 500;
    if (selection > 500) {
      error.hidden = false;
      error.textContent = t("Select at most 500 models and routing groups.");
    } else if (error.textContent === t("Select at most 500 models and routing groups.")) {
      error.hidden = true;
    }
  };
  const showError = code => {
    error.textContent = errorText(t, code);
    error.hidden = false;
  };
  function restoreModels() {
    if (editedModels) return;
    const destinations = chosen(targets);
    const remembered = savedConnections.filter(connection => destinations.includes(connection.target));
    const sameScope = remembered.length && remembered.every(connection => connection.models.join("\n") === remembered[0].models.join("\n"));
    const scope = sameScope && destinations.every(id => remembered.some(connection => connection.target === id)) ? remembered[0].models : [];
    for (const input of models.querySelectorAll("input")) input.checked = scope.includes(input.value);
  }
  targets.addEventListener("change", restoreModels);
  models.addEventListener("change", () => { editedModels = true; });
  dialog.addEventListener("change", recount);
  dialog.addEventListener("close", () => {
    clearTimeout(timer);
    signal.abort();
    dialog.remove();
  }, { once: true });
  close.onclick = () => dialog.close();
  dialog.showModal();

  function renderStatus(state) {
    savedConnections = state.connections;
    messages.replaceChildren();
    const requests = new Map(state.requests.map(request => [request.target, request]));
    for (const connection of state.connections) {
      const name = apps[connection.target];
      const row = node("div", "", "harness-connection");
      const active = connection.active && !connection.needs_reconnect ? t("Connected") : t("Reconnect to use Magpie models");
      row.append(node("span", `${name} · ${active}`));
      if (connection.active) {
        const disconnect = node("button", t("Disconnect"), "text");
        disconnect.onclick = async () => {
          disconnect.disabled = true;
          try {
            await api(`harness-link/connections/${connection.id}/disconnect`, {});
            await refresh();
          } catch (err) {
            if (!signal.signal.aborted) showError(err.message);
          } finally {
            disconnect.disabled = false;
          }
        };
        row.append(disconnect);
      }
      messages.append(row);
    }
    for (const [id, name] of Object.entries(apps)) {
      const request = requests.get(id);
      const received = lastRequests.find(launch => launch.target === id);
      let message;
      if (received?.error) message = errorText(t, received.error);
      else if (request?.state === "waiting") message = t("Waiting for the desktop app…");
      else if (request?.state === "failed") message = errorText(t, request.reason);
      if (message) messages.append(node("p", `${name} · ${message}`));
    }
  }

  async function refresh() {
    clearTimeout(timer);
    const state = await read("harness-link/status");
    if (signal.signal.aborted) return;
    renderStatus(state);
    if (state.requests.some(request => request.state === "waiting")) {
      timer = setTimeout(() => refresh().catch(err => {
        if (!signal.signal.aborted) showError(err.message);
      }), 1500);
    }
    return state;
  }

  connect.onclick = async () => {
    busy = true;
    error.hidden = true;
    recount();
    try {
      lastRequests = await api("harness-link/connect", { targets: chosen(targets), models: chosen(models) });
      await refresh();
    } catch (err) {
      if (!signal.signal.aborted) showError(err.message);
    } finally {
      busy = false;
      recount();
    }
  };

  const [catalog, status] = await Promise.allSettled([read("harness-link/models"), refresh()]);
  if (signal.signal.aborted) return;
  if (catalog.status === "rejected") showError(catalog.reason.message);
  else if (catalog.value.length === 0) models.append(node("p", t("No local chat models are available.")));
  else {
    for (const [heading, isGroup] of [[t("Models"), false], [t("Routing groups"), true]]) {
      const options = catalog.value.filter(model => model.group === isGroup);
      if (options.length === 0) continue;
      const group = node("fieldset");
      group.append(node("legend", heading));
      for (const model of options) {
        const label = checkbox(model.label, model.id);
        label.title = model.id;
        group.append(label);
      }
      models.append(group);
    }
  }
  if (status.status === "rejected") showError(status.reason.message);
  else if (savedConnections.length && !chosen(targets).length &&
      savedConnections.every(connection => connection.models.join("\n") === savedConnections[0].models.join("\n"))) {
    for (const input of targets.querySelectorAll("input")) input.checked = savedConnections.some(connection => connection.target === input.value);
  }
  restoreModels();
  recount();
}
