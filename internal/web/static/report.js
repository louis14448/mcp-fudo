// The content of a report. Every text comes from Go and is inserted as text.
import { chart, el } from "./chart.js";

function fileLink(name, text, label) {
  const a = el("a", "", text);
  a.setAttribute("aria-label", label);
  a.href = "/reports/" + encodeURIComponent(name);
  a.target = "_blank";
  a.rel = "noopener";
  return a;
}

const printHint = ". Ouvre le HTML et imprime-le depuis Firefox (Ctrl+P, « Enregistrer au format PDF »).";

// fileLinks returns the links of the files of a report, for the top bar.
export function fileLinks(entry) {
  const links = [fileLink(entry.html, "HTML", "Fichier HTML")];
  if (entry.pdf) links.push(fileLink(entry.pdf, "PDF", "Fichier PDF"));
  return links;
}

// renderReport returns the nodes of a report. info is a text about its run.
export function renderReport(entry, report, info, say) {
  const header = el("header");
  if (info) header.append(el("p", "run-info", info));
  const title = el("h1", "", report.title);
  title.tabIndex = -1;
  header.append(title);
  if (report.period) header.append(el("p", "period", report.period));
  if (report.partial_reason) {
    const banner = el("p", "banner");
    banner.append(el("strong", "", "Rapport partiel."), " " + report.partial_reason);
    header.append(banner);
  }
  if (report.summary) header.append(el("p", "summary", report.summary));
  if (!entry.pdf) {
    header.append(el("p", "no-pdf", "PDF non créé" + (entry.pdf_error ? " : " + entry.pdf_error : "") + printHint));
  }

  const footer = el("footer");
  footer.append(el("p", "question", "Question : " + report.question),
    el("p", "", "Généré le " + report.generated + ", modèle " + report.model), el("p", "", report.calls_line));
  return [header, ...(report.sections || []).map((s) => section(s, say)), footer];
}

function section(s, say) {
  const box = el("section");
  if (s.heading) {
    const heading = el("h2", "", s.heading);
    if (s.unit) heading.append(" ", el("small", "", "(" + s.unit + ")"));
    box.append(heading);
  }
  if (s.problem) box.append(el("p", "problem", s.problem));
  for (const text of s.paragraphs || []) box.append(el("p", "", text));
  if (s.bullets) {
    const list = el("ul");
    list.append(...s.bullets.map((text) => el("li", "", text)));
    box.append(list);
  }
  if (s.kpis) box.append(figures(s.kpis));
  if (s.plot) {
    const values = el("details", "values");
    values.append(el("summary", "", "Voir les valeurs"), table(s.plot.table));
    box.append(chart(s.plot, s.heading, say), values);
  } else if (s.table) {
    box.append(table(s.table));
  }
  return box;
}

function figures(kpis) {
  const list = el("dl", "kpis");
  for (const k of kpis) {
    const item = el("div");
    // Go puts a no-break space between a figure and its unit.
    const [figure, ...unit] = k.value.split("\u00a0");
    const value = el("dd", "figure", figure);
    if (unit.length) value.append(" ", el("small", "", unit.join("\u00a0")));
    item.append(el("dt", "", k.label), value);
    if (k.reference) item.append(el("dd", "reference", k.reference));
    list.append(item);
  }
  return list;
}

const cells = (row) => row.map((c) => el("td", c.number ? "number" : "", c.text));

function line(row) {
  const tr = el("tr");
  tr.append(...cells(row));
  return tr;
}

// compare orders two cells of a column; unknown values are always last.
function compare(a, b, number, direction) {
  const missing = (c) => (number ? c.value === null : c.text === "");
  if (missing(a) || missing(b)) return missing(a) - missing(b);
  return direction * (number ? a.value - b.value : a.text.localeCompare(b.text, "fr", { numeric: true }));
}

function table(t) {
  const rows = (t.rows || []).map((row) => ({ row, tr: line(row) }));
  const body = el("tbody");
  body.append(...rows.map((r) => r.tr));
  const head = el("tr");
  let sorted = -1;
  let direction = 1;
  t.head.forEach((column, i) => {
    const th = el("th", column.number ? "number" : "");
    th.scope = "col";
    const button = el("button", "", column.text || "Libellé");
    button.type = "button";
    button.addEventListener("click", () => {
      direction = sorted === i ? -direction : column.number ? -1 : 1;
      sorted = i;
      for (const other of head.children) other.removeAttribute("aria-sort");
      th.setAttribute("aria-sort", direction > 0 ? "ascending" : "descending");
      body.append(...[...rows].sort((a, b) => compare(a.row[i], b.row[i], column.number, direction)).map((r) => r.tr));
    });
    th.append(button);
    head.append(th);
  });
  const whole = el("table");
  const thead = el("thead");
  thead.append(head);
  whole.append(thead, body);
  if (t.total) {
    const foot = el("tfoot");
    foot.append(line(t.total));
    whole.append(foot);
  }
  const box = el("div", "scroll");
  box.append(whole);
  return box;
}
