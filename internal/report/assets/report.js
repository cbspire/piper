"use strict";
(() => {
  // Strings of the compared pages only ever become text nodes or property
  // values. Nothing in this file parses markup.
  const report = JSON.parse(document.getElementById("data").textContent);
  const $ = (id) => document.getElementById(id);
  // Direction overrides would let a page show its strings in another order.
  const plain = (c) => (typeof c === "string" ? c.replace(/[\u200e\u200f\u202a-\u202e\u2066-\u2069]/g, "") : c);
  const el = (tag, props, ...children) => {
    const e = document.createElement(tag);
    Object.assign(e, props);
    e.append(...children.filter((c) => c !== null && c !== undefined && c !== "").map(plain));
    return e;
  };
  const list = (v) => v || [];
  const images = {};
  for (const img of $("images").querySelectorAll("img")) images[img.dataset.name] = img;
  const dpr = report.options.viewport.dpr || 1;

  // Header
  const s = report.summary;
  const pct = (n) => (n < 1 ? Math.min(n * 100, 99.99) : 100).toFixed(2) + "%";
  $("headline").textContent = s.identical ? "No visible differences" : `${pct(s.similarity)} similar`;
  const row = (k, v) => el("div", {}, el("dt", {}, k), el("dd", {}, v));
  const v = report.options.viewport;
  $("sides").append(
    row("Reference", report.reference.url),
    row("Target", report.target.url),
    row("Viewport", `${v.width}×${v.height}${v.dpr === 1 ? "" : ` @${v.dpr}x`}`),
    row("Date", new Date(report.createdAt).toLocaleString()),
  );

  // Colour scheme: the system decides until the button says otherwise.
  const meta = document.querySelector('meta[name="color-scheme"]');
  const system = matchMedia("(prefers-color-scheme: dark)");
  const current = () => (meta.content === "light dark" ? (system.matches ? "dark" : "light") : meta.content);
  const label = () => { $("scheme").textContent = current() === "dark" ? "Light" : "Dark"; };
  const toggleScheme = () => {
    const want = current() === "dark" ? "light" : "dark";
    meta.content = want === (system.matches ? "dark" : "light") ? "light dark" : want;
    label();
  };
  $("scheme").onclick = toggleScheme;
  system.addEventListener("change", label);
  label();

  // Findings
  const findings = list(report.findings);
  const regions = new Map(list(report.regions).map((r) => [r.id, r]));
  const share = (f) => (f.impact && s.changedPixels ? `${Math.min(100, Math.round((100 * f.impact) / s.changedPixels))}% of the changes` : "");
  let shown = findings;
  let selected = null;
  for (const id of ["severity", "category"]) {
    for (const value of new Set(findings.map((f) => f[id]))) $(id).append(new Option(value, value));
    $(id).onchange = renderList;
  }
  $("search").oninput = renderList;

  const haystack = (f) => [f.id, f.title, f.cause.summary, f.cause.declaration,
    ...[f.reference, f.target].flatMap((e) => (e ? [e.selector, e.text, e.name] : [])),
    ...list(f.styles).map((d) => d.property)].join("\n").toLowerCase();

  function renderList() {
    const q = $("search").value.trim().toLowerCase();
    shown = findings.filter((f) => (!$("severity").value || f.severity === $("severity").value) &&
      (!$("category").value || f.category === $("category").value) && (!q || haystack(f).includes(q)));
    const total = `${findings.length} ${findings.length === 1 ? "finding" : "findings"}`;
    $("count").textContent = shown.length === findings.length ? total : `${shown.length} of ${total}`;
    $("findings").replaceChildren(...shown.map((f) => {
      const b = el("button", { type: "button", onclick: () => select(f) }, el("b", {}, f.title), el("span", {}, `${f.severity}, ${f.category}, ${f.cause.status}${share(f) ? `, ${share(f)}` : ""}`));
      b.dataset.id = f.id;
      return el("li", {}, b);
    }));
    mark();
  }

  function mark() {
    for (const b of $("findings").querySelectorAll("button")) {
      const on = selected !== null && b.dataset.id === selected.id;
      b.setAttribute("aria-current", on);
      if (on) b.scrollIntoView({ block: "nearest" });
    }
  }

  function select(f) {
    selected = f;
    mark();
    inspect();
    drawBoxes();
    reveal();
  }

  const patch = report.combinedFix;
  if (patch) {
    $("notes").append(el("h3", {}, "Verified fixes together"), el("p", {}, `${list(patch.findings).join(", ")}: ${patch.beforePixels} → ${patch.afterPixels} changed pixels in the page`), el("pre", {}, patch.css));
  }
  const warnings = list(report.warnings);
  if (warnings.length) $("notes").append(el("h3", {}, "Warnings"), el("ul", {}, ...warnings.map((w) => el("li", {}, w))));
  const suppressed = list(report.suppressed);
  const hidden = Math.max(report.suppressedTotal || 0, suppressed.length);
  if (hidden) {
    $("notes").append(el("details", {}, el("summary", {}, `${hidden} more differences not listed`), el("ul", {}, ...suppressed.map((x) =>
      el("li", {}, x.element ? el("code", {}, x.element.selector) : null, ` ${x.reason}${x.by ? ` (${x.by})` : ""}`)))));
  }
  if (!s.identical) {
    $("notes").append(el("h3", {}, "Elements in the changed areas"), el("ul", {},
      el("li", {}, `${s.matchedElements} matched`),
      el("li", {}, `${s.unmatchedReference} only in the reference`),
      el("li", {}, `${s.unmatchedTarget} only in the target`),
      el("li", {}, `${s.implementationOnly} differ in code but not in pixels`)));
  }

  // Inspector
  const px = (n) => `${Math.round(n * 10) / 10}`;
  const rect = (r) => `${px(r.x)}, ${px(r.y)}, ${px(r.w)} × ${px(r.h)}`;
  function element(name, e) {
    if (!e) return [];
    return [el("h3", {}, name), el("p", {}, el("code", {}, e.selector)), el("pre", {}, e.html), el("p", {}, `Box ${rect(e.rect)}`)];
  }
  function rules(name, rs) {
    if (!list(rs).length) return [];
    return [el("h3", {}, name), el("pre", {}, rs.map((r) => {
      const where = r.source ? `${r.source}${r.line ? `:${r.line}` : ""}\n` : "";
      return `${where}${r.media ? `@media ${r.media} ` : ""}${r.selector} { ${r.property}: ${r.value}${r.important ? " !important" : ""} }${r.active ? "" : "  (overridden)"}`;
    }).join("\n"))];
  }
  function verification(x) {
    if (!x) return "Not verified.";
    return `Verified: ${x.status}, ${x.beforePixels} → ${x.afterPixels} changed pixels.${x.error ? ` ${x.error}` : ""}${x.restored ? "" : " The page did not go back to its original state."}`;
  }
  function inspect() {
    const f = selected;
    if (!f) {
      $("inspector").replaceChildren(el("p", { className: "empty" }, findings.length ? "Select a finding." : "Nothing to report."));
      return;
    }
    const c = f.cause;
    const out = [el("h2", {}, f.title), el("p", {}, `${f.severity}, ${f.category}${share(f) ? `, ${share(f)}` : ""}`),
      el("h3", {}, `Cause, ${c.status}`), el("p", {}, c.summary),
      list(c.evidence).length ? el("ul", {}, ...c.evidence.map((e) => el("li", {}, e))) : null,
      c.declaration ? el("pre", {}, c.declaration) : null];
    const scope = f.fix && f.fix.scope;
    const reach = scope ? `The selector matches ${scope.matches} ${scope.matches === 1 ? "element" : "elements"}, ${scope.affected} with the difference.${scope.note ? ` ${scope.note}` : ""}` : "";
    if (scope && !scope.safe) {
      out.push(el("h3", {}, "No fix proposed"), el("p", {}, `It would also change elements that are right. ${reach}`));
    } else if (f.fix && f.fix.css) {
      const copy = el("button", { type: "button" }, "Copy");
      const css = el("pre", {}, f.fix.css);
      copy.onclick = async () => {
        try {
          await navigator.clipboard.writeText(f.fix.css);
          copy.textContent = "Copied";
        } catch { // no clipboard on file:// in some browsers
          getSelection().selectAllChildren(css);
          copy.textContent = "Selected";
        }
      };
      out.push(el("h3", {}, "Fix"), css, copy, el("p", {}, verification(f.fix.verification)), reach ? el("p", {}, reach) : null, f.fix.note ? el("p", {}, f.fix.note) : null);
    }
    if (list(f.styles).length) {
      out.push(el("h3", {}, "Computed styles"), el("table", {},
        el("thead", {}, el("tr", {}, ...["Property", "Reference", "Target"].map((t) => el("th", { scope: "col" }, t)))),
        el("tbody", {}, ...f.styles.map((d) => el("tr", {}, el("td", {}, d.property), el("td", {}, d.reference), el("td", {}, d.target))))));
    }
    out.push(...rules("Target rules", c.rules), ...rules("Reference rules", c.referenceRules),
      ...element("Reference element", f.reference), ...element("Target element", f.target));
    if (list(f.occurrences).length) {
      out.push(el("h3", {}, "Also at"), el("ul", {}, ...f.occurrences.map((o) => el("li", {}, el("code", {}, (o.target || o.reference || {}).selector || "")))));
    }
    $("inspector").replaceChildren(...out.filter(Boolean));
    $("inspector").scrollTop = 0;
  }

  // Viewer
  const R = "reference.png", T = "target.png", D = "diff.png", H = "heatmap.png";
  const modes = [["Side by side", [R, T]], ["Slider", [R, T]], ["Overlay", [R, T]], ["Difference", [D]], ["Heatmap", [H]]]
    .filter(([, need]) => need.every((n) => images[n]));
  let mode = 0;
  let panes = [];
  modes.forEach(([name], i) => $("modes").append(el("button", { type: "button", onclick: () => setMode(i) }, name)));

  const clone = (name) => {
    const i = images[name].cloneNode();
    i.alt = { [R]: "Reference", [T]: "Target", [D]: "Difference", [H]: "Heatmap" }[name];
    return i;
  };
  function pane(side, ...names) {
    const canvas = el("div", { className: "canvas" }, ...names.map(clone));
    const p = el("div", { className: "pane", tabIndex: 0 }, canvas);
    p.setAttribute("role", "region");
    p.setAttribute("aria-label", side === "target" ? "Target" : "Reference");
    return { el: p, canvas, side, cssWidth: (images[names[0]].naturalWidth || report[side].width) / dpr };
  }
  const scale = (p) => p.canvas.clientWidth / p.cssWidth;

  function setMode(i) {
    mode = i;
    [...$("modes").children].forEach((b, n) => b.setAttribute("aria-pressed", n === i));
    const m = modes[i];
    if (!m) {
      $("stage").replaceChildren(el("p", { className: "empty" }, "The report has no screenshots."));
      return;
    }
    const mixing = m[0] === "Slider" || m[0] === "Overlay";
    $("mixlabel").hidden = !mixing;
    $("mixname").textContent = m[0] === "Slider" ? "Position" : "Target opacity";
    panes = m[0] === "Side by side" ? [pane("reference", R), pane("target", T)] : [pane("reference", ...m[1])];
    $("stage").replaceChildren(...panes.map((p) => p.el));
    if (panes.length === 2) syncScroll(panes[0], panes[1]);
    size();
    mix();
    reveal();
  }

  function mix() {
    const top = panes.length === 1 && panes[0].canvas.querySelector("img + img");
    if (!top) return;
    const n = Number($("mix").value);
    if (modes[mode][0] === "Slider") top.style.clipPath = `inset(0 0 0 ${n}%)`;
    else top.style.opacity = n / 100;
  }
  $("mix").oninput = mix;

  function size() {
    for (const p of panes) p.canvas.style.width = $("actual").checked ? `${p.cssWidth}px` : "";
    drawBoxes();
  }
  $("actual").onchange = size;
  addEventListener("resize", drawBoxes);

  // The bands of the alignment keep the same content at the same height.
  const bands = list(report.bands).filter((b) => b.referenceY >= 0 && b.targetY >= 0);
  function mapY(y, from, to) {
    let best = null;
    for (const b of bands) if (b[from] <= y) best = b;
    return best ? best[to] + Math.min(y - best[from], best.h) : y;
  }
  function syncScroll(a, b) {
    let driver = null;
    let timer = 0;
    const follow = (p, q, from, to) => p.el.addEventListener("scroll", () => {
      if (driver !== null && driver !== p) return;
      driver = p;
      clearTimeout(timer);
      timer = setTimeout(() => { driver = null; }, 120);
      q.el.scrollTop = mapY(p.el.scrollTop / scale(p), from, to) * scale(q);
      q.el.scrollLeft = p.el.scrollLeft;
    }, { passive: true });
    follow(a, b, "referenceY", "targetY");
    follow(b, a, "targetY", "referenceY");
  }

  function boxesOf(side) {
    const own = new Set(selected ? list(selected.regions) : []);
    const out = [...regions.values()].filter((r) => r[side]).map((r) => ({ r: r[side], on: own.has(r.id) }))
      .filter((b) => $("raw").checked || (b.on && $("boxes").checked));
    if ($("boxes").checked && selected && selected[side] && !out.some((b) => b.on)) out.push({ r: selected[side].rect, on: true });
    return out;
  }
  function drawBoxes() {
    for (const p of panes) {
      p.canvas.querySelectorAll(".box").forEach((b) => b.remove());
      const k = scale(p);
      for (const { r, on } of boxesOf(p.side)) {
        const b = el("div", { className: on ? "box on" : "box" });
        b.style.left = `${r.x * k - 2}px`;
        b.style.top = `${r.y * k - 2}px`;
        b.style.width = `${r.w * k + 4}px`;
        b.style.height = `${r.h * k + 4}px`;
        p.canvas.append(b);
      }
    }
  }
  $("boxes").onchange = $("raw").onchange = drawBoxes;

  function reveal() {
    if (!selected) return;
    for (const p of panes) {
      const b = boxesOf(p.side).find((x) => x.on);
      if (!b) continue;
      const k = scale(p);
      p.el.scrollTop = b.r.y * k - p.el.clientHeight / 3;
      p.el.scrollLeft = b.r.x * k - p.el.clientWidth / 3;
      break; // the other pane follows
    }
  }

  // Keyboard: j and k or n and p for the findings, 1 to 5 for the views, / to
  // search, d for the colour scheme.
  const move = (d) => {
    if (!shown.length) return;
    const i = shown.indexOf(selected);
    select(shown[i < 0 ? 0 : Math.max(0, Math.min(shown.length - 1, i + d))]);
  };
  addEventListener("keydown", (e) => {
    if (e.metaKey || e.ctrlKey || e.altKey) return;
    if (/^(INPUT|SELECT|TEXTAREA)$/.test(e.target.tagName) && e.target.type !== "checkbox") {
      if (e.key === "Escape") e.target.blur();
      return;
    }
    const n = Number(e.key);
    if (e.key === "j" || e.key === "n") move(1);
    else if (e.key === "k" || e.key === "p") move(-1);
    else if (e.key === "d") toggleScheme();
    else if (e.key === "/") { e.preventDefault(); $("search").focus(); }
    else if (n >= 1 && n <= modes.length) setMode(n - 1);
  });

  renderList();
  inspect();
  // Decoded images have a natural size, which the boxes need.
  Promise.allSettled(Object.values(images).map((i) => i.decode())).then(() => {
    setMode(0);
    if (findings.length) select(findings[0]);
  });
})();
