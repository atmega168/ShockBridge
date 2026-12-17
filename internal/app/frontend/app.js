import { Call } from "/wails/runtime.js";

const SVC = "github.com/atmega168/ShockBridge/internal/app.Service.";
const call = (method, ...args) => Call.ByName(SVC + method, ...args);

let state = null;
let page = "dashboard";
let logs = [];
let editingCue = null; // id of the cue open in the editor, "" for new
let busy = false;      // true while a form is open, so refresh does not wipe it

const $ = (sel, el = document) => el.querySelector(sel);
const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
const TITLES = { dashboard: "Dashboard", slots: "Cue slots", cues: "Cue library", devices: "Devices", groups: "Device groups", accounts: "Accounts", settings: "Settings", activity: "Activity" };
const SERVICES = { openshock: "OpenShock", pishock: "PiShock" };
const COMMS = { http: "Cloud" };
const typeText = (d) => d.mock ? "Test device (logs only)" : `${SERVICES[d.service] || d.service} &middot; ${COMMS[d.comm] || d.comm}`;

function errText(e) {
  let m = e?.message ?? String(e);
  try { const j = JSON.parse(m); m = j.message ?? m; } catch { }
  return m;
}

function toast(msg, isErr = false) {
  const t = $("#toast");
  t.textContent = msg;
  t.className = "toast" + (isErr ? " error" : "");
  clearTimeout(toast.timer);
  toast.timer = setTimeout(() => t.classList.add("hidden"), isErr ? 6000 : 2500);
}

async function act(method, ...args) {
  try {
    const r = await call(method, ...args);
    await refresh(true);
    return r ?? true;
  } catch (e) {
    toast(errText(e), true);
    return false;
  }
}

async function refresh(force = false) {
  try {
    const st = await call("State", logs.length);
    for (const k of ["devices", "accounts", "groups", "library", "slots", "clients", "logs"]) st[k] = st[k] || [];
    for (const g of st.groups) g.devices = g.devices || [];
    logs = logs.concat(st.logs || []);
    if (logs.length > 1000) logs = logs.slice(-1000);
    state = st;
    $("#version").textContent = "Version " + st.version;
    $("#pause").textContent = st.paused ? "Resume all" : "Pause all";
    if (!busy || force) render();
  } catch (e) {
    console.error(e);
  }
}

function deviceName(num) {
  const d = state.devices.find((x) => x.num === num);
  return d ? d.name : "Device " + num;
}

function targetText(sl) {
  if (sl.group) return "Group: " + sl.group;
  if (sl.devices?.length) return sl.devices.map(deviceName).join(", ");
  return '<span class="muted">Not set</span>';
}

// ---------- pages ----------

function pageDashboard() {
  const devs = state.devices.map((d) => `
    <tr>
      <td>${esc(d.name)}</td>
      <td>${deviceStatus(d)}</td>
      <td>${doseBar(d)}</td>
      <td style="text-align:right">
        <button class="small ${d.armed ? "secondary" : ""}" data-arm="${d.num}" ${d.running ? "" : "disabled"}>${d.armed ? "Disarm" : "Arm"}</button>
      </td>
    </tr>`).join("") || `<tr><td colspan="4" class="muted">Add a device on the Devices page.</td></tr>`;

  const clients = (state.clients || []).map((c) => `
    <tr>
      <td>${esc(c.name || "Client " + c.id)}<div class="muted">${esc(c.description)}</div></td>
      <td class="muted">${esc(c.addr)}</td>
      <td class="muted">${esc(c.since)}</td>
      <td style="text-align:right"><button class="small secondary" data-kick="${c.id}">Disconnect</button></td>
    </tr>`).join("") || `<tr><td colspan="4" class="muted">Clients connect at ws://${esc(state.settings.listen)}</td></tr>`;

  const recent = logs.slice(-12).reverse().map(logLine).join("") || `<div class="muted">Activity shows here.</div>`;

  return `
  <div class="panel"><h2>Devices</h2>
    <table><tr><th>Name</th><th>Status</th><th title="Shock dose used against the device's limit. It recovers over time.">Dose</th><th></th></tr>${devs}</table>
  </div>
  <div class="grid2">
    <div class="panel"><h2>Connected clients <button class="small secondary" data-kick="0" ${state.clients?.length ? "" : "disabled"}>Disconnect all</button></h2>
      <table>${clients}</table>
    </div>
    <div class="panel"><h2>Recent activity</h2><div class="log">${recent}</div></div>
  </div>`;
}

function deviceStatus(d) {
  if (!d.running) return `<span class="badge warn" title="${esc(d.error)}">Not connected</span>`;
  if (d.playing) return `<span class="badge on">Playing</span>`;
  if (d.armed) return `<span class="badge ok">Armed</span>`;
  return `<span class="badge">Disarmed</span>`;
}

function doseBar(d) {
  if (!d.dose_budget) return `<span class="muted">No limit</span>`;
  const pct = Math.min(100, (100 * d.doseUsed) / d.dose_budget);
  return `<span class="bar" title="${d.doseUsed.toFixed(1)} of ${d.dose_budget}"><i style="width:${pct}%"></i></span>`;
}

function logLine(l) {
  const t = new Date(l.at).toLocaleTimeString();
  return `<div><span class="muted">${esc(t)}</span> ${esc(l.text)}</div>`;
}

function pageSlots() {
  const rows = state.slots.map((s) => `
    <tr>
      <td>${s.num}</td>
      <td>${esc(s.name) || '<span class="muted">-</span>'}</td>
      <td>${esc(s.cue || "")}${s.source === "library" ? ` <span class="badge">Library</span>` : ` <span class="badge">Client</span>`}</td>
      <td>${targetText(s)}</td>
      <td>${s.max}%</td>
      <td>${s.loops === 0 ? "Repeat" : s.loops}</td>
      <td><input type="checkbox" data-enable="${s.num}" ${s.enabled ? "checked" : ""} ${s.locked ? "disabled" : ""} title="Enabled slots can be played"></td>
      <td><button class="lock" data-lock="${s.num}" title="${s.locked ? "Locked: only this app can change this slot. Clients can still play it." : "Unlocked: clients can change this slot."}">${s.locked ? "&#128274;" : "&#128275;"}</button></td>
      <td style="text-align:right; white-space:nowrap">
        ${s.playing ? `<button class="small danger" data-slotstop="${s.num}">Stop</button>` : `<button class="small" data-trigger="${s.num}" title="Play on the slot's device or group">Play</button>`}
        ${s.source === "library" ? `<button class="small secondary" data-refresh="${s.num}" title="Reload the cue from the library">Refresh</button>` : ""}
        <button class="small secondary" data-editslot="${s.num}">Edit</button>
        <button class="small secondary" data-clearslot="${s.num}">Clear</button>
      </td>
    </tr>`).join("") || `<tr><td colspan="9" class="muted">Load a cue from the library into a slot.</td></tr>`;
  return `
  <div class="panel"><h2>Slots
    <span class="actions">
      <button class="small secondary" data-allslots="1">Enable all</button>
      <button class="small secondary" data-allslots="0">Disable all</button>
      <button class="small" id="loadSlot">Load cue into slot</button>
    </span></h2>
    <table><tr><th>#</th><th>Name</th><th>Cue</th><th>Plays on</th><th title="Highest level this slot plays at">Max</th><th>Loops</th><th>Enabled</th><th></th><th></th></tr>${rows}</table>
  </div>`;
}

function pageCues() {
  const lib = state.library;
  if (editingCue === null && lib.length) editingCue = lib[0].id;
  const list = lib.map((c) => `<a data-cue="${esc(c.id)}" class="${c.id === editingCue ? "sel" : ""}">${esc(c.name || c.id)}<div class="muted">${esc(c.id)}</div></a>`).join("");
  const c = lib.find((x) => x.id === editingCue) || { id: "", name: "", description: "", body: "", cycle_ms: 1000, loops: 1 };
  const isNew = !lib.some((x) => x.id === editingCue);
  return `
  <div class="split">
    <div class="panel">
      <h2>Cues <button class="small" id="newCue">New</button></h2>
      <div class="list">${list || '<div class="muted">Create a cue or import a file.</div>'}</div>
      <div class="form-actions" style="justify-content:flex-start">
        <button class="small secondary" id="importCues">Import</button>
        <button class="small secondary" id="exportCues" ${lib.length ? "" : "disabled"}>Export</button>
      </div>
    </div>
    <div class="panel" id="cueForm">
      <h2>${isNew ? "New cue" : esc(c.name || c.id)}</h2>
      <div class="row">
        <div><label>ID</label><input name="id" value="${esc(c.id)}" ${isNew ? "" : "readonly"} title="Short name clients use to load this cue"></div>
        <div><label>Name</label><input name="name" value="${esc(c.name)}"></div>
      </div>
      <label>Description</label><input name="description" value="${esc(c.description)}">
      <label>Pattern</label><textarea name="body" rows="4" spellcheck="false" title="Steps: S shock, V vibrate, B beep, then level 0-100. Example: V30 ~ S20 ~">${esc(c.body)}</textarea>
      <div class="err" id="cueErr"></div>
      <div class="row">
        <div><label>Cycle length (ms)</label><input name="cycle_ms" type="number" min="50" step="50" value="${c.cycle_ms}"></div>
        <div><label title="0 repeats until stopped">Loops</label><input name="loops" type="number" min="0" value="${c.loops}"></div>
      </div>
      <div class="form-actions">
        ${isNew ? "" : `<button class="secondary" id="dupCue">Duplicate</button><button class="secondary danger" id="delCue">Delete</button><button class="secondary" id="cueToSlot">Load into slot</button>`}
        <button id="saveCue">Save</button>
      </div>
    </div>
  </div>`;
}

function pageDevices() {
  const rows = state.devices.map((d) => `
    <tr>
      <td>${d.num}</td>
      <td>${esc(d.name)}</td>
      <td>${typeText(d)}</td>
      <td>${deviceStatus(d)}${d.error ? `<div class="err">${esc(d.error)}</div>` : ""}</td>
      <td>Shock ${d.cap_shock}% &middot; Vibrate ${d.cap_vibrate}%</td>
      <td style="text-align:right; white-space:nowrap">
        <button class="small ${d.armed ? "secondary" : ""}" data-arm="${d.num}" ${d.running ? "" : "disabled"}>${d.armed ? "Disarm" : "Arm"}</button>
        <button class="small secondary" data-test="${d.num}" ${d.running ? "" : "disabled"} title="Short vibrate at low level">Test</button>
        <button class="small secondary" data-beep="${d.num}" ${d.running ? "" : "disabled"}>Beep</button>
        ${d.mock ? "" : `<button class="small secondary" data-editdev="${d.num}">Edit</button>`}
      </td>
    </tr>`).join("") || `<tr><td colspan="6" class="muted">Add an account first, then add a device.</td></tr>`;
  return `<div class="panel"><h2>Devices <button class="small" id="addDevice">Add device</button></h2>
    <table><tr><th>#</th><th>Name</th><th>Type</th><th>Status</th><th title="Highest output, as a percent of the device's range">Limits</th><th></th></tr>${rows}</table></div>`;
}

function pageGroups() {
  const rows = state.groups.map((g) => `
    <tr><td>${esc(g.name)}</td><td>${g.devices.map(deviceName).map(esc).join(", ")}</td>
    <td style="text-align:right"><button class="small secondary" data-editgroup="${esc(g.name)}">Edit</button>
    <button class="small secondary" data-delgroup="${esc(g.name)}">Delete</button></td></tr>`).join("")
    || `<tr><td colspan="3" class="muted">Groups play a cue on several devices at once.</td></tr>`;
  return `<div class="panel"><h2>Device groups <button class="small" id="addGroup">Add group</button></h2>
    <table><tr><th>Name</th><th>Devices</th><th></th></tr>${rows}</table></div>`;
}

function pageAccounts() {
  const rows = state.accounts.map((a) => `
    <tr><td>${esc(a.name)}</td><td>${esc(SERVICES[a.service] || a.service)}</td>
    <td>${a.hasKey ? `<span class="badge ok">Key saved</span> <span class="muted">${esc(a.keyHint)}</span>` : `<span class="badge warn">Needs key</span>`}</td>
    <td>${(a.usedBy || []).map(esc).join(", ") || '<span class="muted">-</span>'}</td>
    <td style="text-align:right"><button class="small secondary" data-editacct="${esc(a.id)}">Edit</button>
    <button class="small secondary" data-delacct="${esc(a.id)}" ${a.usedBy?.length ? "disabled title=\"Remove the devices that use it first\"" : ""}>Delete</button></td></tr>`).join("")
    || `<tr><td colspan="5" class="muted">Add your OpenShock or PiShock account.</td></tr>`;
  return `<div class="panel"><h2>Accounts <button class="small" id="addAccount">Add account</button></h2>
    <table><tr><th>Name</th><th>Service</th><th>Key</th><th>Used by</th><th></th></tr>${rows}</table></div>`;
}

function pageSettings() {
  const s = state.settings;
  return `
  <div class="panel"><h2>General</h2>
    <label class="checks"><label><input type="checkbox" id="startLogin" ${s.startAtLogin ? "checked" : ""}> Start at sign-in (opens in the tray)</label></label>
  </div>
  <div class="panel"><h2>Stop all shortcut</h2>
    <div class="muted">Works from any app.</div>
    <div class="row" style="align-items:end">
      <div><label>Shortcut</label><input id="hotkey" readonly value="${esc(s.hotkey)}" placeholder="Click, then press keys"></div>
      <div style="flex:0 0 auto"><button class="secondary" id="clearHotkey">Clear</button> <button id="saveHotkey">Save</button></div>
    </div>
  </div>
  <div class="panel"><h2>Connection</h2>
    <table>
      <tr><td>Client address</td><td><code>ws://${esc(s.listen)}</code></td></tr>
      <tr><td>Settings file</td><td><code>${esc(s.settingsPath)}</code></td></tr>
    </table>
  </div>`;
}

function pageActivity() {
  return `<div class="panel"><h2>Activity</h2><div class="log">${logs.slice().reverse().map(logLine).join("") || '<div class="muted">Nothing yet.</div>'}</div></div>`;
}

const PAGES = { dashboard: pageDashboard, slots: pageSlots, cues: pageCues, devices: pageDevices, groups: pageGroups, accounts: pageAccounts, settings: pageSettings, activity: pageActivity };

function render() {
  if (!state) return;
  $("#title").textContent = TITLES[page];
  $("#page").innerHTML = PAGES[page]();
  if (page === "cues") wireCueForm();
  if (page === "settings") wireHotkey();
}

// ---------- modals ----------

function openModal(html, onSubmit) {
  busy = true;
  $("#modalBody").innerHTML = html + `<div class="err" id="modalErr"></div>
    <div class="form-actions"><button class="secondary" id="mCancel">Cancel</button><button id="mOk">Save</button></div>`;
  $("#modal").classList.remove("hidden");
  $("#mCancel").onclick = closeModal;
  $("#mOk").onclick = async () => {
    try {
      await onSubmit($("#modalBody"));
      closeModal();
      await refresh(true);
    } catch (e) {
      $("#modalErr").textContent = errText(e);
    }
  };
}

function closeModal() {
  $("#modal").classList.add("hidden");
  busy = false;
  render();
}

const val = (root, name) => $(`[name="${name}"]`, root).value.trim();
const num = (root, name) => Number($(`[name="${name}"]`, root).value);

function accountModal(a) {
  const isNew = !a;
  a = a || { id: "", name: "", service: "openshock", base_url: "" };
  openModal(`
    <h3>${isNew ? "Add account" : "Edit account"}</h3>
    <label>Name</label><input name="name" value="${esc(a.name)}" placeholder="Home">
    <label>Service</label><select name="service" ${isNew ? "" : "disabled"}>
      ${Object.entries(SERVICES).map(([k, v]) => `<option value="${k}" ${a.service === k ? "selected" : ""}>${v}</option>`).join("")}
    </select>
    <label>${isNew ? "API key" : "API key (leave empty to keep the saved key)"}</label><input name="key" type="password" autocomplete="off">
    <div data-only="openshock"><label>Server address (self-hosted only)</label><input name="base_url" value="${esc(a.base_url)}" placeholder="https://api.openshock.app"></div>
  `, async (root) => {
    const name = val(root, "name");
    if (!name) throw new Error("Enter a name");
    const id = a.id || slug(name, state.accounts.map((x) => x.id));
    const acct = { id, name, service: val(root, "service"), base_url: val(root, "base_url") };
    await call("SaveAccount", acct, val(root, "key"));
  });
  const sel = $("[name=service]");
  const sync = () => $("[data-only=openshock]").classList.toggle("hidden", sel.value !== "openshock");
  sel.onchange = sync; sync();
}

function slug(name, taken) {
  let base = name.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "") || "account";
  let id = base, i = 2;
  while (taken.includes(id)) id = base + "-" + i++;
  return id;
}

function deviceModal(d) {
  const isNew = !d;
  const nextNum = Math.max(0, ...state.devices.map((x) => x.num)) + 1;
  d = d || { num: nextNum, name: "", service: "openshock", comm: "http", account: "", shocker_id: "", share_code: "", cap_shock: 30, cap_vibrate: 60, dose_budget: 60, cooldown_rate: 1, min_interval_ms: 0, max_cue_ms: 0 };
  openModal(`
    <h3>${isNew ? "Add device" : "Edit device"}</h3>
    <div class="row">
      <div><label>Name</label><input name="name" value="${esc(d.name)}" placeholder="Thigh"></div>
      <div style="flex:0 0 90px"><label>Number</label><input name="num" type="number" min="1" value="${d.num}" ${isNew ? "" : "readonly"}></div>
    </div>
    <div class="row">
      <div><label>Device type</label><select name="service">${Object.entries(SERVICES).map(([k, v]) => `<option value="${k}" ${d.service === k ? "selected" : ""}>${v}</option>`).join("")}</select></div>
      <div><label>Connection</label><select name="comm">${Object.entries(COMMS).map(([k, v]) => `<option value="${k}" ${d.comm === k ? "selected" : ""}>${v}</option>`).join("")}</select></div>
    </div>
    <div data-needs="account"><label>Account</label><select name="account"></select></div>
    <div class="row">
      <div><label title="The shocker's ID from the service">Shocker ID</label><input name="shocker_id" value="${esc(d.shocker_id)}"></div>
      <div data-only="pishock"><label title="Use a share code instead of a shocker you own">Share code</label><input name="share_code" value="${esc(d.share_code)}"></div>
    </div>
    <div class="row">
      <div><label title="Highest shock output, as a percent of the device's range. Cue levels are scaled to this.">Shock limit (%)</label><input name="cap_shock" type="number" min="0" max="100" value="${d.cap_shock}"></div>
      <div><label title="Highest vibrate output, as a percent of the device's range">Vibrate limit (%)</label><input name="cap_vibrate" type="number" min="0" max="100" value="${d.cap_vibrate}"></div>
    </div>
    <div class="row">
      <div><label title="Total shock allowed before it must recover: level x seconds. 0 = no limit.">Dose limit</label><input name="dose_budget" type="number" min="0" value="${d.dose_budget}"></div>
      <div><label title="How much dose recovers each second">Recovery per second</label><input name="cooldown_rate" type="number" min="0" step="0.1" value="${d.cooldown_rate}"></div>
    </div>
    <div class="row">
      <div><label title="Shortest gap between commands. 0 = the service default.">Minimum gap (ms)</label><input name="min_interval_ms" type="number" min="0" value="${d.min_interval_ms || 0}"></div>
      <div><label title="Longest time one cue may shock. 0 = no limit.">Longest shock per cue (ms)</label><input name="max_cue_ms" type="number" min="0" value="${d.max_cue_ms || 0}"></div>
    </div>
    ${isNew ? "" : `<div class="form-actions" style="justify-content:flex-start"><button class="secondary danger" id="delDevice">Delete device</button></div>`}
  `, async (root) => {
    const dev = {
      num: num(root, "num"), name: val(root, "name"), service: val(root, "service"), comm: val(root, "comm"),
      account: val(root, "account"), shocker_id: val(root, "shocker_id"), share_code: val(root, "service") === "pishock" ? val(root, "share_code") : "",
      cap_shock: num(root, "cap_shock"), cap_vibrate: num(root, "cap_vibrate"), dose_budget: num(root, "dose_budget"),
      cooldown_rate: num(root, "cooldown_rate"), min_interval_ms: num(root, "min_interval_ms"), max_cue_ms: num(root, "max_cue_ms"),
    };
    if (!dev.name) throw new Error("Enter a name");
    await call("SaveDevice", dev);
  });
  const svc = $("[name=service]"), comm = $("[name=comm]"), acct = $("[name=account]");
  const sync = () => {
    const accts = state.accounts.filter((a) => a.service === svc.value);
    acct.innerHTML = accts.map((a) => `<option value="${esc(a.id)}" ${a.id === d.account ? "selected" : ""}>${esc(a.name)}</option>`).join("")
      || `<option value="">Add a ${SERVICES[svc.value]} account first</option>`;
    $("[data-needs=account]").classList.toggle("hidden", comm.value === "serial");
    $("[data-only=pishock]").classList.toggle("hidden", svc.value !== "pishock");
  };
  svc.onchange = sync; comm.onchange = sync; sync();
  const del = $("#delDevice");
  if (del) del.onclick = async () => {
    if (await act("DeleteDevice", d.num)) closeModal();
  };
}

function groupModal(g) {
  const isNew = !g;
  g = g || { name: "", devices: [] };
  openModal(`
    <h3>${isNew ? "Add group" : "Edit group"}</h3>
    <label>Name</label><input name="name" value="${esc(g.name)}" ${isNew ? "" : "readonly"} placeholder="Both">
    <label>Devices</label>
    <div class="checks">${state.devices.map((d) => `<label><input type="checkbox" value="${d.num}" ${g.devices.includes(d.num) ? "checked" : ""}> ${esc(d.name)}</label>`).join("") || '<span class="muted">Add devices first.</span>'}</div>
  `, async (root) => {
    const devices = [...root.querySelectorAll(".checks input:checked")].map((x) => Number(x.value));
    await call("SaveGroup", val(root, "name"), devices);
  });
}

function slotTargetFields(sl) {
  return `
    <label>Plays on</label>
    <select name="target">
      <option value="">Choose a device or group</option>
      <optgroup label="Devices">${state.devices.map((d) => `<option value="d${d.num}" ${!sl.group && sl.devices?.length === 1 && sl.devices[0] === d.num ? "selected" : ""}>${esc(d.name)}</option>`).join("")}</optgroup>
      <optgroup label="Groups">${state.groups.map((g) => `<option value="g${esc(g.name)}" ${sl.group === g.name ? "selected" : ""}>${esc(g.name)}</option>`).join("")}</optgroup>
    </select>`;
}

function readTarget(root) {
  const t = val(root, "target");
  if (t.startsWith("d")) return { devices: [Number(t.slice(1))], group: "" };
  if (t.startsWith("g")) return { devices: [], group: t.slice(1) };
  return { devices: [], group: "" };
}

function loadSlotModal(cueID) {
  const used = state.slots.map((s) => s.num);
  let free = 1;
  while (used.includes(free)) free++;
  openModal(`
    <h3>Load cue into slot</h3>
    <div class="row">
      <div style="flex:0 0 100px"><label>Slot</label><input name="slot" type="number" min="1" value="${free}"></div>
      <div><label>Cue</label><select name="cue">${state.library.map((c) => `<option value="${esc(c.id)}" ${c.id === cueID ? "selected" : ""}>${esc(c.name || c.id)}</option>`).join("")}</select></div>
    </div>
    ${slotTargetFields({})}
  `, async (root) => {
    const slot = num(root, "slot");
    await call("LoadIntoSlot", slot, val(root, "cue"));
    const t = readTarget(root);
    if (t.devices.length || t.group) {
      await refresh(true);
      const sl = state.slots.find((s) => s.num === slot);
      if (sl) await call("SaveSlot", { ...sl, devices: t.devices, group: t.group });
    }
  });
}

function editSlotModal(sl) {
  openModal(`
    <h3>Slot ${sl.num}</h3>
    <label>Name</label><input name="name" value="${esc(sl.name)}" placeholder="Optional">
    ${slotTargetFields(sl)}
    <div class="row">
      <div><label title="Highest level this slot plays at, in percent">Max level (%)</label><input name="max" type="number" min="0" max="100" value="${sl.max}"></div>
      <div><label>Above max</label><select name="handling">
        <option value="0" ${sl.handling === 0 ? "selected" : ""}>Clamp to max</option>
        <option value="1" ${sl.handling === 1 ? "selected" : ""}>Scale whole cue</option></select></div>
      <div><label title="0 repeats until stopped">Loops</label><input name="loops" type="number" min="0" value="${sl.loops}"></div>
    </div>
    <label class="checks"><label><input type="checkbox" name="enabled" ${sl.enabled ? "checked" : ""}> Enabled</label></label>
  `, async (root) => {
    const t = readTarget(root);
    await call("SaveSlot", {
      ...sl, name: val(root, "name"), max: num(root, "max"), handling: num(root, "handling"), loops: num(root, "loops"),
      enabled: $("[name=enabled]", root).checked, devices: t.devices, group: t.group,
    });
  });
}

// ---------- cue editor ----------

function readCue() {
  const f = $("#cueForm");
  return { id: val(f, "id"), name: val(f, "name"), description: val(f, "description"), body: $("[name=body]", f).value, cycle_ms: num(f, "cycle_ms"), loops: num(f, "loops") };
}

function wireCueForm() {
  const body = $("#cueForm [name=body]");
  let timer;
  const check = async () => {
    if (!body.value.trim()) { $("#cueErr").textContent = ""; return; }
    try { $("#cueErr").textContent = await call("CheckCue", body.value); } catch { }
  };
  body.oninput = () => { busy = true; clearTimeout(timer); timer = setTimeout(check, 300); };
  $("#cueForm").addEventListener("input", () => { busy = true; });
  check();
}

// ---------- settings ----------

function wireHotkey() {
  const input = $("#hotkey");
  input.onkeydown = (e) => {
    e.preventDefault();
    busy = true;
    const mods = [];
    if (e.ctrlKey) mods.push("Ctrl");
    if (e.metaKey) mods.push(navigator.platform.startsWith("Mac") ? "Cmd" : "Super");
    if (e.altKey) mods.push("Alt");
    if (e.shiftKey) mods.push("Shift");
    let k = e.key;
    if (["Control", "Meta", "Alt", "Shift"].includes(k)) return;
    if (k === " ") k = "Space";
    else if (k.length === 1) k = e.code.startsWith("Key") ? e.code.slice(3) : e.code.startsWith("Digit") ? e.code.slice(5) : k.toUpperCase();
    if (!mods.length) { toast("Use at least one of Ctrl, Alt, Shift or Cmd", true); return; }
    input.value = [...mods, k].join("+");
  };
  $("#saveHotkey").onclick = async () => { busy = false; if (await act("SetHotkey", input.value)) toast("Shortcut saved"); };
  $("#clearHotkey").onclick = async () => { input.value = ""; busy = false; await act("SetHotkey", ""); };
  $("#startLogin").onchange = (e) => act("SetStartAtLogin", e.target.checked);
}

// ---------- events ----------

document.addEventListener("click", async (e) => {
  const t = e.target.closest("button, a, input[type=checkbox]");
  if (!t) return;
  const d = t.dataset;

  if (d.page) {
    page = d.page; busy = false;
    document.querySelectorAll("#nav a").forEach((a) => a.classList.toggle("active", a === t));
    render();
    return;
  }
  if (t.id === "stopall") { await act("StopAll"); toast("Stopped"); return; }
  if (t.id === "pause") { await act("PauseAll", !state.paused); return; }
  if (d.arm) { const dev = state.devices.find((x) => x.num === +d.arm); await act("ArmDevice", +d.arm, !dev.armed); return; }
  if (d.test) { if (await act("TestDevice", +d.test, false)) toast("Test sent"); return; }
  if (d.beep) { if (await act("TestDevice", +d.beep, true)) toast("Beep sent"); return; }
  if (d.kick) { await act("Disconnect", +d.kick); return; }
  if (d.editdev) { deviceModal(state.devices.find((x) => x.num === +d.editdev)); return; }
  if (t.id === "addDevice") { deviceModal(null); return; }
  if (t.id === "addAccount") { accountModal(null); return; }
  if (d.editacct) { accountModal(state.accounts.find((x) => x.id === d.editacct)); return; }
  if (d.delacct) { await act("DeleteAccount", d.delacct); return; }
  if (t.id === "addGroup") { groupModal(null); return; }
  if (d.editgroup) { groupModal(state.groups.find((x) => x.name === d.editgroup)); return; }
  if (d.delgroup) { await act("DeleteGroup", d.delgroup); return; }

  if (t.id === "loadSlot") { if (!state.library.length) { toast("Create a cue in the library first", true); return; } loadSlotModal(); return; }
  if (d.trigger) { await act("TriggerSlot", +d.trigger); return; }
  if (d.slotstop) { await act("StopSlot", +d.slotstop); return; }
  if (d.refresh) { if (await act("RefreshSlot", +d.refresh)) toast("Slot reloaded"); return; }
  if (d.clearslot) { await act("ClearSlot", +d.clearslot); return; }
  if (d.editslot) { editSlotModal(state.slots.find((x) => x.num === +d.editslot)); return; }
  if (d.lock) { const sl = state.slots.find((x) => x.num === +d.lock); await act("SetSlotLocked", sl.num, !sl.locked); return; }
  if (d.enable) { const sl = state.slots.find((x) => x.num === +d.enable); await act("SaveSlot", { ...sl, enabled: t.checked }); return; }
  if (d.allslots) { await act("SetAllSlotsEnabled", d.allslots === "1"); return; }

  if (d.cue !== undefined) { editingCue = d.cue; busy = false; render(); return; }
  if (t.id === "newCue") { editingCue = ""; busy = true; render(); return; }
  if (t.id === "saveCue") {
    const c = readCue();
    if (await act("SaveCue", c)) { editingCue = c.id; busy = false; render(); toast("Cue saved"); }
    return;
  }
  if (t.id === "dupCue") {
    const c = readCue();
    c.id = slug(c.id + "-copy", state.library.map((x) => x.id));
    c.name = (c.name || c.id) + " copy";
    if (await act("SaveCue", c)) { editingCue = c.id; busy = false; render(); }
    return;
  }
  if (t.id === "delCue") { if (await act("DeleteCue", editingCue)) { editingCue = null; busy = false; render(); } return; }
  if (t.id === "cueToSlot") { loadSlotModal(editingCue); return; }
  if (t.id === "importCues") { const n = await act("ImportCues"); if (typeof n === "number" && n > 0) toast(`Imported ${n} cue${n === 1 ? "" : "s"}`); return; }
  if (t.id === "exportCues") { await act("ExportCues"); return; }
});

document.addEventListener("keydown", (e) => {
  if (e.key === "Escape" && !$("#modal").classList.contains("hidden")) closeModal();
});

refresh(true);
setInterval(refresh, 1000);
