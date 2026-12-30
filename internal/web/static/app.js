"use strict";

const $ = (id) => document.getElementById(id);
let state = { phase: "idle" };
let received = 0; // local time of the last state, to run the clock
let sending = false;
let missed = false; // the live events were cut: something may have ended meanwhile

const retryDelay = 3000;
const expired = "Accès expiré. Appuie sur Entrée dans le terminal de mcp-fudo-web.";

const steps = {
  stopping: "Arrêt en cours…",
  saving: "Écriture du rapport et du PDF…",
};
const outcomes = {
  complete: "Rapport prêt.",
  partial: "Rapport partiel.",
  failed: "Échec.",
  stopped: "",
};

function clock(ms) {
  const s = Math.floor(ms / 1000);
  return Math.floor(s / 60) + ":" + String(s % 60).padStart(2, "0");
}

function show() {
  const busy = state.phase !== "idle";
  $("question").disabled = $("model").disabled = busy;
  $("run").disabled = busy || sending;
  $("progress").hidden = !busy;
  $("stop").disabled = state.phase !== "running";
  if (busy) {
    $("step").textContent = "En cours : " + (steps[state.phase] ||
      (state.tool ? state.tool + " " + state.args : "démarrage de Claude…"));
    tick();
  }
}

function tick() {
  if (state.phase === "idle") return;
  const elapsed = state.elapsed_ms + (performance.now() - received);
  $("counters").textContent = state.calls + "/" + state.max_calls + " appels · " + clock(elapsed);
}

function link(href, text) {
  const a = document.createElement("a");
  a.href = href;
  a.target = "_blank";
  a.rel = "noopener";
  a.textContent = text;
  return a;
}

function fileLinks(report) {
  const links = [link("/reports/" + encodeURIComponent(report.html), "HTML")];
  if (report.pdf) {
    links.push(link("/reports/" + encodeURIComponent(report.pdf), "PDF"));
  } else {
    const span = document.createElement("span");
    span.className = "nopdf";
    span.textContent = "PDF non créé";
    span.title = report.pdf_error;
    links.push(span);
  }
  return links;
}

function showOutcome(kind, message, detail) {
  document.querySelectorAll("#outcome .files").forEach((old) => old.remove());
  $("outcome").className = kind;
  $("message").textContent = message;
  $("detail").textContent = detail;
  $("outcome").hidden = false;
}

function finished() {
  const detail = ["Durée " + clock(state.elapsed_ms)];
  if (state.cost_usd !== null) {
    const cost = state.cost_usd < 0.01 ? "moins de 0,01" :
      state.cost_usd.toLocaleString("fr-FR", { minimumFractionDigits: 2, maximumFractionDigits: 2 });
    detail.push("coût estimé : " + cost + " USD (équivalent au tarif API, pas une facture)");
  }
  showOutcome(state.outcome, [outcomes[state.outcome], state.message].filter(Boolean).join(" "), detail.join(" · "));
  if (!state.report) return;
  const line = document.createElement("p");
  line.append("Ouvrir « " + state.report.title + " » : ");
  fileLinks(state.report).forEach((l, i) => line.append(i ? " · " : "", l));
  $("detail").before(line);
  line.className = "files";
  if (!state.report.pdf) {
    $("detail").textContent += " · PDF non créé : " + state.report.pdf_error +
      ". Ouvre le HTML et imprime-le depuis Firefox (Ctrl+P, « Enregistrer au format PDF »).";
  }
}

async function loadReports() {
  const answer = await fetch("/api/reports");
  if (!answer.ok) return;
  const reports = await answer.json();
  $("empty").hidden = reports.length > 0;
  $("reports").replaceChildren(...reports.map((r) => {
    const li = document.createElement("li");
    const date = document.createElement("span");
    date.className = "date";
    date.textContent = new Date(r.created_at).toLocaleString("fr-FR",
      { day: "2-digit", month: "2-digit", year: "2-digit", hour: "2-digit", minute: "2-digit" });
    const title = document.createElement("span");
    title.className = "title";
    title.textContent = r.title + (r.status === "partial" ? " (partiel)" : "");
    li.append(date, title, ...fileLinks(r));
    return li;
  }));
}

function receive(next) {
  const first = received === 0;
  const wasBusy = state.phase !== "idle";
  state = next;
  received = performance.now();
  const busy = state.phase !== "idle";
  if (state.question && (first || busy)) {
    $("question").value = state.question; // kept after a reload
    $("model").value = state.model;
  }
  if (busy) {
    $("outcome").hidden = true;
  } else if (state.outcome && (first || wasBusy || missed)) {
    finished();
  }
  show();
  if (first || missed || (wasBusy && !busy)) loadReports();
  missed = false;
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
  if (sending || state.phase !== "idle") return;
  sending = true;
  show();
  const error = await post("/api/run", { question: $("question").value, model: $("model").value });
  sending = false;
  show();
  if (error) showOutcome("failed", error, "");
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
  if (error) showOutcome("failed", error, "");
});

// offlineReason tells why the live events stopped: an EventSource does not say.
async function offlineReason() {
  try {
    const answer = await fetch("/api/reports");
    return answer.status === 403 ? expired : "Connexion interrompue, nouvel essai en cours…";
  } catch {
    return "L'application ne répond plus. Si elle est arrêtée, relance mcp-fudo-web.";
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
connect();

setInterval(tick, 1000);
