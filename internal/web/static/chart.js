// Charts: Go sends the values, the axis and every text; this file only places
// marks and answers the pointer and the keyboard.

const height = 260;
const top = 20;
const bottom = 30;
const rowsBelow = 520; // px, columns are too narrow under it

// Texts are measured to be placed: the font must be there first.
let fontLoaded = false;
const font = document.fonts.load("13px Inter").catch(() => {}).then(() => { fontLoaded = true; });
export const fontReady = Promise.race([
  font,
  new Promise((done) => setTimeout(done, 1000)), // a slow font must not hold a report
]);

export function el(tag, className, text) {
  const e = document.createElement(tag);
  if (className) e.className = className;
  if (text !== undefined) e.textContent = text;
  return e;
}

function mark(tag, className, attributes, text) {
  const e = document.createElementNS("http://www.w3.org/2000/svg", tag);
  if (className) e.setAttribute("class", className);
  for (const name in attributes) e.setAttribute(name, attributes[name]);
  if (text !== undefined) e.textContent = text;
  return e;
}

const pen = document.createElement("canvas").getContext("2d");
function textWidth(text) {
  pen.font = "13px " + getComputedStyle(document.body).fontFamily;
  return pen.measureText(text).width;
}
const widest = (texts) => Math.max(0, ...texts.map(textWidth));

function shorten(text, room) {
  if (textWidth(text) <= room) return text;
  let n = text.length;
  while (n > 1 && textWidth(text.slice(0, n) + "…") > room) n--;
  return text.slice(0, n) + "…";
}

const tip = el("div", "tip");
tip.hidden = true;
document.body.append(tip);
export function hideTip() { tip.hidden = true; }
// A scroll moves the chart away from its tooltip, except when an arrow key
// brought the next value into view.
let keepUntil = 0;
addEventListener("scroll", () => { if (performance.now() > keepUntil) hideTip(); }, { capture: true, passive: true });

function showTip(plot, i, x, y) {
  tip.replaceChildren(el("p", "", plot.labels[i]), ...plot.series.map((s, k) => {
    const row = el("div");
    row.append(el("span", "key k" + (k + 1)), el("b", "", s.texts[i]), el("span", "", s.name));
    return row;
  }));
  tip.hidden = false;
  const left = Math.max(8, Math.min(x + 14, innerWidth - tip.offsetWidth - 8));
  const above = y - tip.offsetHeight - 14;
  tip.style.left = left + "px";
  tip.style.top = Math.max(8, Math.min(above < 8 ? y + 18 : above, innerHeight - tip.offsetHeight - 8)) + "px";
}

// chart returns the drawing of plot. say tells a text to screen readers.
export function chart(plot, heading, say) {
  const box = el("div", plot.kind);
  if (plot.series.length > 1) {
    const legend = el("ul", "legend");
    plot.series.forEach((s, k) => {
      const item = el("li");
      item.append(el("span", "key k" + (k + 1)), s.name);
      legend.append(item);
    });
    box.append(legend);
  }
  const area = el("div", "plot");
  area.tabIndex = 0;
  area.setAttribute("role", "group");
  area.setAttribute("aria-label", "Graphique" + (heading ? " : " + heading : "") + ". Utilise les flèches pour lire les valeurs.");
  box.append(area);

  let drawing = null; // {svg, select(i), at(event), point(i)}
  let current = -1;
  const select = (i) => {
    current = i;
    drawing.select(i);
    if (i < 0) hideTip();
  };
  area.addEventListener("pointermove", (event) => {
    if (!drawing) return;
    select(drawing.at(event));
    showTip(plot, current, event.clientX, event.clientY);
  });
  area.addEventListener("pointerleave", () => drawing && select(-1));
  area.addEventListener("blur", () => drawing && select(-1));
  area.addEventListener("keydown", (event) => {
    if (!drawing) return;
    const move = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 }[event.key];
    if (event.key === "Escape") select(-1);
    if (!move || event.ctrlKey || event.altKey || event.metaKey) return;
    event.preventDefault();
    select(Math.max(0, Math.min(plot.labels.length - 1, current + move)));
    const [x, y] = drawing.point(current);
    let corner = drawing.svg.getBoundingClientRect();
    // The top bar and the question cover the ends of the window.
    const from = document.getElementById("top").getBoundingClientRect().bottom + 8;
    const to = Math.min(innerHeight - 60, document.getElementById("form").getBoundingClientRect().top - 24);
    if (corner.top + y < from || corner.top + y > to) {
      keepUntil = performance.now() + 200;
      scrollBy(0, corner.top + y - innerHeight / 2);
      corner = drawing.svg.getBoundingClientRect();
    }
    showTip(plot, current, corner.left + x, corner.top + y);
    say(plot.labels[current] + " : " + plot.series.map((s) => (plot.series.length > 1 ? s.name + " " : "") + s.texts[current]).join(", "));
  });

  let width = 0;
  const draw = () => {
    hideTip();
    current = -1;
    const rows = plot.kind === "rows" || (plot.kind === "columns" && width < rowsBelow);
    drawing = rows ? drawRows(plot, width) : drawUpright(plot, width);
    area.replaceChildren(drawing.svg);
  };
  new ResizeObserver(() => {
    const now = Math.floor(area.clientWidth);
    if (now === 0 || now === width) return;
    width = now;
    draw();
  }).observe(area);
  if (!fontLoaded) font.then(() => { if (width) draw(); });
  return box;
}

function scale(ticks, from, to) {
  const lo = ticks[0].value;
  const hi = ticks[ticks.length - 1].value;
  return (v) => from + (v - lo) / (hi - lo) * (to - from);
}

// A single series has its values written on it when they fit.
const written = (plot) => (plot.series.length === 1 && plot.labels.length <= 14 ? plot.series[0].short : []);

// drawUpright draws lines and columns.
function drawUpright(plot, width) {
  const svg = mark("svg", "", { width, height, "aria-hidden": "true" });
  const left = widest(plot.ticks.map((t) => t.text)) + 10;
  const y = scale(plot.ticks, height - bottom, top);
  const lines = plot.kind === "line";
  const names = lines ? endNames(plot, y) : [];
  const right = width - (names.length ? widest(names.map((n) => n.text)) : 2);
  // Lines go from one side to the other, columns have a band each.
  const last = plot.labels.length - 1;
  const side = lines && last > 0 ? Math.min(widest(plot.labels) / 2 + 4, (right - left) / 6) : 0;
  const band = side ? (right - left - 2 * side) / last : (right - left) / plot.labels.length;
  const first = side ? left + side : left + band / 2;
  const x = (i) => first + band * i;

  for (const t of plot.ticks) {
    svg.append(mark("line", t.value === 0 ? "axis" : "grid", { x1: left, x2: right, y1: y(t.value), y2: y(t.value) }),
      mark("text", "", { x: left - 7, y: y(t.value) + 4, "text-anchor": "end" }, t.text));
  }
  const every = Math.max(1, Math.ceil((widest(plot.labels) + 8) / band));
  plot.labels.forEach((text, i) => {
    if (i % every) return;
    const shown = shorten(text, width / 2);
    const half = textWidth(shown) / 2;
    svg.append(mark("text", "", { x: Math.max(half, Math.min(width - half, x(i))), y: height - 8, "text-anchor": "middle" }, shown));
  });

  let texts = written(plot);
  if (widest(texts) + 4 > band) texts = [];
  const marks = plot.labels.map(() => []); // of each label
  const guide = mark("line", "guide", { y1: top, y2: height - bottom, visibility: "hidden" });
  if (lines) {
    svg.append(guide);
    plot.series.forEach((s, k) => {
      let path = "";
      s.values.forEach((v, i) => {
        if (v !== null) path += (i === 0 || s.values[i - 1] === null ? "M" : "L") + x(i).toFixed(1) + " " + y(v).toFixed(1);
      });
      svg.append(mark("path", "path p" + (k + 1), { d: path }));
      s.values.forEach((v, i) => {
        if (v === null) return;
        const alone = (s.values[i - 1] ?? null) === null && (s.values[i + 1] ?? null) === null;
        const dot = mark("circle", "dot k" + (k + 1), { cx: x(i), cy: y(v), r: 4 });
        dot.always = alone || plot.labels.length <= 31;
        dot.setAttribute("visibility", dot.always ? "visible" : "hidden");
        marks[i].push(dot);
        svg.append(dot);
      });
    });
    for (const n of names) svg.append(mark("text", "strong", { x: x(last) + 10, y: n.y + 4 }, n.text));
  } else {
    const n = plot.series.length;
    const gap = band * 0.75 / n > 5 ? 2 : 0;
    const thick = Math.min(28, (band * 0.75 - gap * (n - 1)) / n);
    const group = thick * n + gap * (n - 1);
    plot.series.forEach((s, k) => s.values.forEach((v, i) => {
      if (v === null) return;
      const from = x(i) - group / 2 + k * (thick + gap);
      const bar = mark("path", "bar k" + (k + 1), { d: column(from, thick, y(0), y(v)) });
      marks[i].push(bar);
      svg.append(bar);
    }));
  }
  texts.forEach((text, i) => {
    const v = plot.series[0].values[i];
    if (v !== null) svg.append(mark("text", "strong", { x: x(i), y: v < 0 && !lines ? y(v) + 15 : y(v) - 9, "text-anchor": "middle" }, text));
  });

  return {
    svg,
    at: (event) => {
      const i = Math.round((event.clientX - svg.getBoundingClientRect().left - first) / band);
      return Math.max(0, Math.min(last, i));
    },
    point: (i) => [x(i), Math.min(height - bottom, ...plot.series.filter((s) => s.values[i] !== null).map((s) => y(s.values[i])))],
    select: (i) => {
      highlight(marks, i);
      guide.setAttribute("visibility", i < 0 ? "hidden" : "visible");
      if (i >= 0) {
        guide.setAttribute("x1", x(i));
        guide.setAttribute("x2", x(i));
      }
    },
  };
}

// endNames places the names of the lines at their ends, if they stay apart.
function endNames(plot, y) {
  if (plot.series.length < 2 || plot.series.length > 4) return [];
  const names = plot.series.map((s) => ({ text: s.name, value: s.values[s.values.length - 1] }));
  if (names.some((n) => n.value === null || textWidth(n.text) > 90)) return [];
  for (const n of names) n.y = y(n.value);
  const sorted = names.map((n) => n.y).sort((a, b) => a - b);
  return sorted.every((v, i) => i === 0 || v - sorted[i - 1] >= 15) ? names : [];
}

// drawRows draws horizontal bars.
function drawRows(plot, width) {
  const n = plot.series.length;
  const thick = n > 1 ? 11 : 20;
  const group = thick * n + 2 * (n - 1);
  const narrow = width < rowsBelow; // the label goes above its bars
  const band = group + (narrow ? 32 : 12);
  const total = band * plot.labels.length + bottom;
  const svg = mark("svg", "", { width, height: total, "aria-hidden": "true" });
  const texts = written(plot);
  const room = texts.length ? widest(texts) + 8 : 0;
  const names = plot.labels.map((text) => shorten(text, narrow ? width : width * 0.34));
  const ends = plot.ticks.map((t) => textWidth(t.text) / 2);
  const negative = plot.ticks[0].value < 0;
  const left = Math.max(narrow ? 0 : widest(names) + 12, ends[0]) + (negative ? room : 0);
  const x = scale(plot.ticks, left, width - Math.max(room, ends[ends.length - 1]) - 1);

  // On a narrow chart only the ends and zero have room for their text.
  const spaced = (x(plot.ticks[1].value) - x(plot.ticks[0].value)) > 2 * Math.max(...ends) + 8;
  const start = (i) => band * i + (narrow ? 24 : 6);
  plot.ticks.forEach((t, i) => {
    // The labels above the bars must stay clear of the lines.
    const parts = narrow ? plot.labels.map((_, k) => `M${x(t.value)} ${start(k) - 2}v${group + 4}`) : [`M${x(t.value)} 0V${total - bottom}`];
    svg.append(mark("path", t.value === 0 ? "axis" : "grid", { d: parts.join("") }));
    if (spaced || i === 0 || i === plot.ticks.length - 1) {
      svg.append(mark("text", "", { x: x(t.value), y: total - 8, "text-anchor": "middle" }, t.text));
    }
  });
  const marks = plot.labels.map(() => []);
  names.forEach((text, i) => {
    svg.append(mark("text", "strong", { x: 2, y: narrow ? band * i + 17 : start(i) + group / 2 + 5 }, text));
    plot.series.forEach((s, k) => {
      const v = s.values[i];
      if (v === null) return;
      const bar = mark("path", "bar k" + (k + 1), { d: row(start(i) + k * (thick + 2), thick, x(0), x(v)) });
      marks[i].push(bar);
      svg.append(bar);
      if (texts.length) {
        svg.append(mark("text", "strong", { x: x(v) + (v < 0 ? -6 : 6), y: start(i) + group / 2 + 5, "text-anchor": v < 0 ? "end" : "start" }, texts[i]));
      }
    });
  });
  return {
    svg,
    at: (event) => Math.max(0, Math.min(plot.labels.length - 1, Math.floor((event.clientY - svg.getBoundingClientRect().top) / band))),
    point: (i) => [Math.max(x(0), ...plot.series.filter((s) => s.values[i] !== null).map((s) => x(s.values[i]))), start(i)],
    select: (i) => highlight(marks, i),
  };
}

function highlight(marks, chosen) {
  marks.forEach((group, i) => {
    for (const m of group) {
      if (m.tagName === "circle") {
        m.setAttribute("r", i === chosen ? 6 : 4);
        m.setAttribute("visibility", m.always || i === chosen ? "visible" : "hidden");
      } else {
        m.classList.toggle("off", chosen >= 0 && i !== chosen);
      }
    }
  });
}

// column and row are bars with a rounded free end.
function column(x, w, y0, y1) {
  const r = Math.min(4, w / 2, Math.abs(y1 - y0));
  const d = y1 > y0 ? -r : r;
  return `M${x} ${y0}V${y1 + d}Q${x} ${y1} ${x + r} ${y1}H${x + w - r}Q${x + w} ${y1} ${x + w} ${y1 + d}V${y0}Z`;
}

function row(y, h, x0, x1) {
  const r = Math.min(4, h / 2, Math.abs(x1 - x0));
  const d = x1 < x0 ? r : -r;
  return `M${x0} ${y}H${x1 + d}Q${x1} ${y} ${x1} ${y + r}V${y + h - r}Q${x1} ${y + h} ${x1 + d} ${y + h}H${x0}Z`;
}
