"use strict";
// Exercise the shipped settings handlers with a local owner stub. No browser
// session, station process, model or platform account is required.
const fs = require("node:fs");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const source = name => fs.readFileSync("internal/stationui/static/" + name + ".js", "utf8");
function section(text, start, end) {
  const i = text.indexOf(start);
  const j = text.indexOf(end, i);
  assert(i >= 0 && j > i, "missing " + start);
  return text.slice(i, j);
}
async function checkCreator(app) {
  const js = source("creator-workbench");
  const appURL = "/api/local/apps/" + app;
  const state = {};
  let profile = { revision: 1, persona: "application", include_workstation: true };
  const context = vm.createContext({
    appURL, state, run: async (_, action) => action(),
    request: async path => {
      assert.equal(path, appURL + "/model");
      return { profile, workstation_persona: "synthetic preview", model: "synthetic model", key_configured: true };
    },
    sendJSON: async (path, body, method) => {
      assert.equal(path, appURL + "/persona");
      assert.equal(method, "PUT");
      assert.equal(body.revision, profile.revision);
      profile = { ...body, revision: profile.revision + 1 };
      return profile;
    }
  });
  vm.runInContext(section(js, "let settingsVersion", "async function loadAutomationSettings") +
    section(js, "async function saveSettings()", "function field("), context);
  await context.loadSettings();
  assert.equal(state.global, "synthetic preview");
  state.includeWorkstationDraft = false;
  await context.saveSettings();
  assert.equal(profile.include_workstation, false);
  assert.equal(state.global, "");
  state.settingsDraft = "unsaved";
  await context.loadSettings();
  assert.equal(state.settingsDraft, "unsaved");
  state.includeWorkstationDraft = true;
  await context.saveSettings();
  assert.equal(state.global, "synthetic preview");
  assert.equal(profile.persona, "unsaved");
}

function element(tag, text) {
  return { tag, text, children: [], events: {}, setAttribute() {},
    addEventListener(name, fn) { this.events[name] = fn; },
    append(...items) { this.children.push(...items); } };
}
function nodes(el) { return [el, ...(el.children || []).flatMap(nodes)]; }
async function checkApp(id) {
  const apps = { personas: new Map() };
  let value = { revision: 7, persona: "role", include_workstation: true };
  let form;
  const context = vm.createContext({
    apps, appElement: element, document: { createElement: element }, appFeedback() {},
    renderApps() { form = context.appPersonaRow({ id }); },
    request: async (path, options) => {
      assert.equal(path, "/api/local/apps/" + id + "/persona");
      if (!options) return value;
      const body = JSON.parse(options.body);
      assert.equal(body.include_workstation, id === "wechat" ? false : undefined);
      assert.equal(body.revision, value.revision);
      return value = { ...value, ...body, revision: value.revision + 1 };
    }
  });
  vm.runInContext(section(source("local-home"), "function appPersonaRow(", "async function loadApps()"), context);
  context.renderApps();
  await nodes(form).find(n => n.text === "编辑").events.click();
  const checkbox = nodes(form).find(n => n.type === "checkbox");
  assert.equal(!!checkbox, id === "wechat");
  if (checkbox) {
    assert.equal(checkbox.checked, true);
    checkbox.checked = false;
    checkbox.events.change();
  }
  await form.events.submit({ preventDefault() {} });
  assert.equal(value.revision, 8);
  assert.equal(value.include_workstation, id !== "wechat");
}

(async () => {
  for (const app of ["bilibili", "douyin"]) await checkCreator(app);
  for (const app of ["wechat", "bilibili", "douyin"]) await checkApp(app);
  console.log("Connected app role settings passed");
})().catch(err => { console.error(err); process.exitCode = 1; });
