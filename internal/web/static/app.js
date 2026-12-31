// The page: the question, the run in progress, the list and the open report.
import { el, hideTip } from "./chart.js";
import { renderReport } from "./report.js";

const $ = (id) => document.getElementById(id);
const appName = document.title;
const retryDelay = 3000;
const expired = "Accès expiré. " + document.body.dataset.remedy;
const silent = "L'application ne répond plus. Si elle est arrêtée, relance mcp-fudo-web.";

let state = null; // the last one received
let received = 0; // local time of the last state, to run the clock
let sending = false;
let asked = false; // a run was accepted and its end was not seen yet
let runs = 0; // runs seen since the page was loaded
let missed = false; // the live events were cut: something may have ended meanwhile
let atHome = false; // the start screen was asked for during a run
let ready = null; // a finished report that waits for a click
let failure = null; // {text, detail, kind} of the last run without a report
let reports = [];
let shown = null; // the name of the report on screen
let infoMissing = false; // the report on screen came before the first state
let loading = 0; // number of the last report request

const busy = () => state !== null && state.phase !== "idle";
const narrow = matchMedia("(max-width: 820px)");
const say = (text) => { $("announce").textContent = text; };

function clock(ms) {
  const s = Math.floor(ms / 1000);
  return Math.floor(s / 60) + ":" + String(s % 60).padStart(2, "0");
}

// ---- Views

// The address holds the open report, so that reload and Back work.
const address = (name) => "#rapport=" + encodeURIComponent(name);
function openName() {
  if (!location.hash.startsWith("#rapport=")) return "";
  try {
    return decodeURIComponent(location.hash.slice("#rapport=".length));
  } catch {
    return "?"; // unreadable: the server answers that it does not exist
  }
}

function leaveReport() {
  if (location.hash) history.pushState(null, "", location.pathname);
}

function show() {
  const name = openName();
  const view = name ? "report" : busy() && !atHome ? "progress" : "home";
  for (const id of ["home", "progress", "report"]) $(id).hidden = id !== view;
  if (view !== "report") {
    shown = null;
    loading++;
    hideTip();
    $("report").replaceChildren();
    document.title = appName;
  }
  if (ready && ready.html === name) ready = null;

  $("question").disabled = $("model").disabled = busy();
  $("run").disabled = busy() || sending;
  for (const b of $("examples").querySelectorAll("button")) b.disabled = busy();
  $("stop").disabled = !busy() || state.phase !== "running";
  $("message").hidden = !failure;
  if (failure) {
    $("message").className = failure.kind;
    $("message-text").textContent = failure.text;
    $("message-detail").textContent = failure.detail;
  }
  if (busy()) showSteps();
  showNotice(view);
  markCurrent();
  tick();
  if (view === "report" && name !== shown) loadReport(name);
}

function showNotice(view) {
  let text = "";
  let button = "";
  if (busy() && view !== "progress") {
    [text, button] = ["Question en cours", "Voir les étapes"];
  } else if (ready) {
    [text, button] = ["Rapport prêt : " + ready.title, "Ouvrir"];
  } else if (failure && view === "report") {
    [text, button] = [failure.text, "Fermer"];
  }
  $("notice").hidden = !text;
  $("notice-text").textContent = text;
  $("notice-open").textContent = button;
}

$("notice-open").addEventListener("click", () => {
  if (busy()) {
    atHome = false;
    leaveReport();
    show();
    toTop();
  } else if (ready) {
    focusNext = true;
    location.hash = address(ready.html); // show follows
  } else {
    failure = null;
    show();
  }
});

$("brand").addEventListener("click", (event) => {
  event.preventDefault();
  atHome = true;
  leaveReport();
  show();
  if (!busy()) $("question").focus();
});

addEventListener("hashchange", show);
addEventListener("popstate", show);

// toTop shows the start of the right pane, which is under the left one on a
// narrow window.
function toTop() {
  if (narrow.matches) {
    document.querySelector("main").scrollIntoView();
  } else {
    scrollTo(0, 0);
  }
}

// ---- Run in progress

const activities = {
  stopping: "Arrêt en cours",
  saving: "Écriture du rapport et du PDF",
};

function showSteps() {
  const steps = [...state.steps];
  if (activities[state.phase]) steps.push({ title: activities[state.phase], detail: "" });
  if (!steps.length) steps.push({ title: "Démarrage de Claude", detail: "" });
  $("steps").replaceChildren(...steps.map((s) => {
    const what = el("span", "what", s.title);
    if (s.detail) what.append(el("small", "", s.detail));
    const item = el("li");
    item.append(what);
    if (s.at_ms !== undefined) item.append(el("span", "at", clock(s.at_ms)));
    return item;
  }));
}

function tick() {
  const time = busy() ? clock(state.elapsed_ms + (performance.now() - received)) : "";
  $("notice-clock").textContent = time;
  if (busy()) {
    $("counters").textContent = state.calls + (state.calls > 1 ? " appels" : " appel") + " sur " + state.max_calls + " au plus, " + time;
  }
}
setInterval(tick, 1000);

function runInfo() {
  const parts = ["Durée " + clock(state.elapsed_ms)];
  if (state.cost_usd !== null) {
    const cost = state.cost_usd < 0.01 ? "moins de 0,01" :
      state.cost_usd.toLocaleString("fr-FR", { minimumFractionDigits: 2, maximumFractionDigits: 2 });
    parts.push("coût estimé : " + cost + " USD (équivalent au tarif API, pas une facture)");
  }
  return parts.join(", ");
}

const failed = (text, detail = "") => ({ text, detail, kind: "failed" });

// ended handles the end of a run that this page followed.
function ended() {
  asked = false;
  if (state.report) {
    say("Rapport prêt : " + state.report.title);
    if (openName()) {
      ready = state.report;
    } else {
      location.hash = address(state.report.html); // show follows
    }
  } else if (state.outcome) {
    noReport();
    say(failure.text);
  } else {
    failure = failed("La question a été interrompue par l'arrêt de l'application.");
    say(failure.text);
  }
  atHome = false;
}

function noReport() {
  const text = (state.outcome === "failed" ? "Échec. " : "") + state.message;
  failure = { text, detail: runInfo(), kind: state.outcome };
}

// lastRun tells one ended run from another.
const lastRun = (s) => [s.outcome, s.question, s.elapsed_ms, s.report?.html].join("\n");

function receive(next) {
  const first = state === null;
  const wasBusy = busy();
  const before = first ? "" : lastRun(state);
  state = next;
  received = performance.now();
  if (state.question && (busy() || first)) {
    $("question").value = state.question; // kept after a reload
    $("model").value = state.model;
  }
  if (busy()) {
    if (!wasBusy) {
      runs++;
      failure = ready = null;
      if (asked) atHome = false;
    }
  } else if (wasBusy || asked || (missed && !first && state.outcome && lastRun(state) !== before)) {
    ended();
  } else if (first && state.outcome && !state.report) {
    noReport();
  }
  // A page loaded during a run shows its steps, not the report of the address.
  if (first && busy() && location.hash) history.replaceState(null, "", location.pathname);
  if (first || missed || (wasBusy && !busy())) loadReports();
  missed = false;
  if (infoMissing && shown) {
    infoMissing = false;
    if (state.report?.html === shown) $("report").querySelector("header")?.prepend(el("p", "run-info", runInfo()));
  }
  show();
}

async function post(path, body) {
  try {
    const answer = await fetch(path, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body || {}),
    });
    if (answer.ok) return "";
    if (answer.status === 403) return expired;
    return (await answer.json()).error;
  } catch {
    return "L'application ne répond plus. Relance mcp-fudo-web.";
  }
}

$("form").addEventListener("submit", async (event) => {
  event.preventDefault();
  if (sending || busy()) return;
  sending = true;
  failure = ready = null;
  const before = runs;
  show();
  const error = await post("/api/run", { question: $("question").value, model: $("model").value });
  sending = false;
  if (error) {
    failure = failed(error);
    say(error);
  } else {
    asked = runs === before; // else the live events were faster
    if (asked || busy()) {
      atHome = false;
      leaveReport();
      toTop();
    }
  }
  show();
});

$("question").addEventListener("keydown", (event) => {
  if (event.key === "Enter" && !event.shiftKey && !event.isComposing) {
    event.preventDefault();
    $("form").requestSubmit();
  }
});

$("stop").addEventListener("click", async () => {
  $("stop").disabled = true;
  const error = await post("/api/stop");
  if (error) {
    $("offline").textContent = error;
    $("offline").hidden = false;
    $("stop").disabled = false;
  }
});

$("examples").addEventListener("click", (event) => {
  const example = event.target.closest("button");
  if (!example) return;
  $("question").value = example.textContent;
  $("question").focus();
});

// ---- Reports

async function loadReports() {
  try {
    const answer = await fetch("/api/reports");
    if (!answer.ok) return;
    reports = await answer.json();
    listReports();
  } catch {
    // The live events tell that the app is gone.
  }
}

const plain = (text) => text.normalize("NFD").replace(/\p{M}/gu, "").toLowerCase().replaceAll("œ", "oe").replaceAll("æ", "ae");

function listReports() {
  const wanted = plain($("search").value.trim());
  const items = [];
  let month = "";
  for (const r of reports) {
    if (!plain(r.title + "\n" + r.question).includes(wanted)) continue;
    const date = new Date(r.created_at);
    const name = date.toLocaleDateString("fr-FR", { month: "long", year: "numeric" });
    if (name !== month) {
      month = name;
      items.push(el("li", "month", name[0].toUpperCase() + name.slice(1)));
    }
    const a = el("a", "", r.title);
    a.href = address(r.html);
    const info = el("small", "", date.toLocaleDateString("fr-FR", { day: "2-digit", month: "2-digit" }) + " à " +
      date.toLocaleTimeString("fr-FR", { hour: "2-digit", minute: "2-digit" }));
    if (r.status === "partial") info.append(el("em", "", "partiel"));
    a.append(info);
    const item = el("li");
    item.append(a);
    items.push(item);
  }
  const focused = $("reports").contains(document.activeElement) ? document.activeElement.getAttribute("href") : null;
  $("reports").replaceChildren(...items);
  if (focused) {
    [...$("reports").querySelectorAll("a")].find((a) => a.getAttribute("href") === focused)?.focus({ preventScroll: true });
  }
  $("reports").hidden = items.length === 0;
  $("empty").hidden = items.length > 0;
  $("empty").textContent = reports.length ? "Aucun rapport ne contient ce texte." : "Aucun rapport pour l'instant.";
  markCurrent();
}
$("search").addEventListener("input", listReports);

function markCurrent() {
  const current = openName() ? address(openName()) : "";
  for (const a of $("reports").querySelectorAll("a")) {
    if (a.getAttribute("href") === current) {
      a.setAttribute("aria-current", "true");
    } else {
      a.removeAttribute("aria-current");
    }
  }
}

let focusNext = false; // the reader opened the report: the keyboard follows
$("reports").addEventListener("click", (event) => {
  const a = event.target.closest("a");
  const newTab = event.ctrlKey || event.metaKey || event.shiftKey;
  if (a && !newTab && a.getAttribute("href") !== address(openName())) focusNext = true;
});

async function loadReport(name) {
  const request = ++loading;
  const focus = focusNext;
  focusNext = false;
  shown = name;
  hideTip();
  let nodes;
  let title = appName;
  try {
    const answer = await fetch("/api/reports/" + encodeURIComponent(name));
    if (request !== loading) return;
    if (answer.status === 403) shown = null;
    // tailscale serve answers in place of the app when the app is stopped.
    if (answer.status > 500) throw new Error("no answer from the app");
    // A name such as ".." leads to another address, which answers without JSON.
    const body = answer.status === 403 ? { error: expired } :
      answer.headers.get("Content-Type")?.startsWith("application/json") ? await answer.json() : { error: "Ce rapport n'existe pas ou plus." };
    if (request !== loading) return;
    if (answer.ok) {
      const info = state?.report?.html === name ? runInfo() : "";
      nodes = renderReport(body.entry, body.report, info, say);
      infoMissing = state === null;
      title = body.report.title + " - " + appName;
    } else {
      nodes = problem(body.error, answer.status === 500 ? name : "");
      if (answer.status === 404) loadReports();
    }
  } catch {
    if (request !== loading) return;
    nodes = problem(silent, "");
    shown = null; // asked again once the app answers
  }
  document.title = title;
  $("report").replaceChildren(...nodes);
  $("report").classList.remove("opening");
  void $("report").offsetWidth; // so that the animation starts again
  $("report").classList.add("opening");
  toTop();
  if (focus) $("report").querySelector("h1")?.focus({ preventScroll: true });
}

function problem(text, file) {
  const title = el("h1", "", "Rapport indisponible");
  title.tabIndex = -1;
  const banner = el("p", "banner failed", text);
  if (file) {
    const a = el("a", "", "Fichier HTML");
    a.href = "/reports/" + encodeURIComponent(file);
    a.target = "_blank";
    a.rel = "noopener";
    banner.append(" ", a);
  }
  return [title, banner];
}

// ---- Live events

// offlineReason tells why the live events stopped: an EventSource does not say.
async function offlineReason() {
  try {
    const answer = await fetch("/api/reports");
    return answer.status === 403 ? expired : "Connexion interrompue, nouvel essai en cours…";
  } catch {
    return silent;
  }
}

// connect follows the live events. A refused EventSource never tries again on
// its own, so this does: a tab left open works again once a new link is used.
function connect() {
  const events = new EventSource("/api/events");
  events.onmessage = (event) => receive(JSON.parse(event.data));
  events.onopen = () => { $("offline").hidden = true; };
  events.onerror = async () => {
    events.close();
    missed = true;
    $("offline").textContent = await offlineReason();
    $("offline").hidden = false;
    setTimeout(connect, retryDelay);
  };
}

show();
connect();
