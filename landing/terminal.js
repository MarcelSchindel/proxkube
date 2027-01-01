// The terminal interface of proxkube, to try out. Every picture comes from the real
// program with a demo cluster (scripts/terminal-demo.sh); here they are only played.
(() => {
  const root = document.getElementById("terminal");
  if (!root) return;
  root.innerHTML = `<div class="tty" tabindex="0" role="application" aria-label="Playable demo of the terminal interface. Arrow keys select, Enter opens, Escape goes back."><canvas></canvas></div>
    <div class="tty-keys">${["Overview", "Cluster", "Apps", "Health", "Backups", "Logs", "Settings"].map((n, i) => `<button type="button" data-key="${i + 1}">${n}</button>`).join("")}<span><button type="button" data-key="up" aria-label="Up">↑</button><button type="button" data-key="down" aria-label="Down">↓</button><button type="button" data-key="enter">Open</button><button type="button" data-key="esc">Back</button></span></div>
    <p class="sr" aria-live="polite"></p>`;
  const box = root.querySelector(".tty"), canvas = root.querySelector("canvas"), c = canvas.getContext("2d"), live = root.querySelector(".sr");
  const back = "#0d0a1f", fore = "#cfc9ee";
  let d, size, now = 0, timer, cw, ch, typed = "", wanted = false;

  const text = (f, y) => { const l = d.lines[d.frames[f][y]]; let s = ""; for (let i = 1; i < l.length; i += 2) s += l[i]; return s; };
  const marked = f => d.frames[f].findIndex((_, y) => text(f, y).includes("▌"));
  const plain = s => s.replace("▌", " ").trimEnd();

  // Lines and blocks are drawn, so that they meet whatever font the browser has.
  function shape(g, x, y, color) {
    const mx = x + cw / 2, my = y + ch / 2, t = Math.max(1, cw / 9);
    c.strokeStyle = c.fillStyle = color; c.lineWidth = t;
    const line = (...p) => { c.beginPath(); c.moveTo(p[0], p[1]); for (let i = 2; i < p.length; i += 2) c.lineTo(p[i], p[i + 1]); c.stroke(); };
    const r = cw / 2, arc = (sx, sy) => { c.beginPath(); c.moveTo(mx, my + sy * ch / 2); c.lineTo(mx, my + sy * r); c.quadraticCurveTo(mx, my, mx + sx * r, my); c.stroke(); };
    switch (g) {
      case "─": line(x, my, x + cw, my); return true;
      case "━": c.lineWidth = t * 2.2; line(x, my, x + cw, my); return true;
      case "╌": line(x + cw * .15, my, x + cw * .85, my); return true;
      case "│": line(mx, y, mx, y + ch); return true;
      case "┃": c.lineWidth = t * 2.2; line(mx, y, mx, y + ch); return true;
      case "╭": arc(1, 1); return true;
      case "╮": arc(-1, 1); return true;
      case "╰": arc(1, -1); return true;
      case "╯": arc(-1, -1); return true;
      case "▌": c.fillRect(x, y, cw / 2, ch); return true;
      case "▀": c.fillRect(x, y, cw + .5, ch / 2); return true;
      case "▄": c.fillRect(x, y + ch / 2, cw + .5, ch / 2 + .5); return true;
      case "▮": c.fillRect(x + cw * .3, y + ch * .28, cw * .4, ch * .44); return true;
      case "●": case "○": c.beginPath(); c.arc(mx, my, cw * .36, 0, 7); g === "●" ? c.fill() : c.stroke(); return true;
      case "▲": c.beginPath(); c.moveTo(mx, my - cw * .45); c.lineTo(mx + cw * .48, my + cw * .4); c.lineTo(mx - cw * .48, my + cw * .4); c.fill(); return true;
      case "⏎": line(x + cw * .9, my - ch * .18, x + cw * .9, my + ch * .08, x + cw * .1, my + ch * .08); line(x + cw * .35, my - ch * .04, x + cw * .1, my + ch * .08, x + cw * .35, my + ch * .2); return true;
    }
    return false;
  }

  function draw() {
    if (!d) return;
    const w = box.clientWidth, dpr = Math.min(devicePixelRatio || 1, 3);
    cw = w / d.w; ch = cw * 2.05;
    canvas.width = Math.round(w * dpr); canvas.height = Math.round(ch * d.h * dpr);
    c.setTransform(dpr, 0, 0, dpr, 0, 0);
    c.fillStyle = back; c.fillRect(0, 0, w, ch * d.h);
    c.textBaseline = "middle"; c.textAlign = "center";
    const font = ` ${cw / .6}px "Geist Mono", ui-monospace, Menlo, Consolas, monospace`;
    d.frames[now].forEach((n, y) => {
      const l = d.lines[n];
      let x = 0;
      for (let i = 0; i < l.length; i += 2) { // first all backgrounds: a letter may reach into the next cell
        const bg = d.styles[l[i]][1], n = [...l[i + 1]].length;
        if (bg) { c.fillStyle = bg; c.fillRect(x * cw, y * ch, n * cw + .6, ch + .6); }
        x += n;
      }
      x = 0;
      for (let i = 0; i < l.length; i += 2) {
        const [fg, , bold] = d.styles[l[i]], color = fg || fore;
        c.font = (bold ? 700 : 450) + font;
        for (const g of l[i + 1]) {
          if (g !== " " && !shape(g, x * cw, y * ch, color)) { c.fillStyle = color; c.fillText(g, (x + .5) * cw, (y + .54) * ch); }
          x++;
        }
      }
    });
  }

  function go(f) {
    clearTimeout(timer);
    now = f;
    draw();
    const next = d.keys[now]["~"];
    if (next !== undefined) timer = setTimeout(() => go(next), 380);
    const y = marked(now);
    live.textContent = y < 0 ? "" : text(now, y).replace(/[^\x20-\x7e]+/g, " ").trim();
  }

  // The list of the search has no pictures for what is typed: go to the first match.
  function find(key) {
    typed = key === "backspace" ? typed.slice(0, -1) : typed + key.toLowerCase();
    let f = now;
    while (d.keys[f].up !== undefined && d.keys[f].up !== f) f = d.keys[f].up;
    for (let n = 0; n < 80; n++) {
      const y = marked(f);
      if (y >= 0 && text(f, y).slice(text(f, y).indexOf("▌") + 1).trim().toLowerCase().includes(typed)) return go(f);
      if (d.keys[f].down === undefined) return;
      f = d.keys[f].down;
    }
  }

  function press(key) {
    if (!d) return false;
    const k = d.keys[now];
    const search = text(now, 0) !== undefined && d.frames[now].some((_, y) => text(now, y).includes("What do you want to do?"));
    if (search && (key.length === 1 || key === "backspace")) { find(key); return true; }
    typed = "";
    if (key in k) { go(k[key]); return true; }
    if ("*" in k && key.length === 1) { go(k["*"]); return true; }
    if (key === "ctrl+k" || key === "?") { go(d.keys[0][key]); return true; }
    if (/^[1-7]$/.test(key)) { go(key === "1" ? 0 : d.keys[0][key]); return true; }
    return ["up", "down", "enter", "esc", "tab"].includes(key) && key !== "tab";
  }

  const names = { ArrowUp: "up", ArrowDown: "down", Enter: "enter", Escape: "esc", Backspace: "backspace", " ": "enter" };
  box.addEventListener("keydown", e => {
    if (e.altKey || e.metaKey || e.ctrlKey && e.key !== "k") return;
    let key = e.ctrlKey ? "ctrl+k" : names[e.key] || e.key;
    if (key === "backspace" && typed === "") key = "esc";
    if (key.length > 1 && !(e.key in names) && key !== "ctrl+k") return;
    if (press(key)) e.preventDefault();
  });
  root.querySelector(".tty-keys").addEventListener("click", e => { const b = e.target.closest("button"); if (b) press(b.dataset.key); });

  // A key that is named at this place, such as "esc back".
  function named(y, x) {
    for (const m of text(now, y).matchAll(/(↑↓|⏎|esc|tab|ctrl\+k|[a-z?])(?: [^\s│]+)+/g)) {
      const at = [...text(now, y).slice(0, m.index)].length;
      if (x < at || x >= at + [...m[0]].length || at > 1 && !/[\s│]/.test(text(now, y)[m.index - 1])) continue;
      const key = { "⏎": "enter", "↑↓": "down" }[m[1]] || m[1];
      if (key in d.keys[now] || key === "ctrl+k" || key === "?") return key;
    }
  }

  // Go to the row with the cursor keys, then open it.
  function choose(y) {
    const want = plain(text(now, y));
    if (!want.trim()) return;
    for (const dir of ["down", "up"]) {
      for (let f = now, n = 0; n < 80 && f !== undefined; n++, f = d.keys[f][dir]) {
        const m = marked(f);
        if (m < 0 || plain(text(f, m)) !== want) continue;
        go(f);
        if ("enter" in d.keys[f]) timer = setTimeout(() => go(d.keys[f].enter), 110);
        return;
      }
    }
  }

  canvas.addEventListener("click", e => {
    if (!d) return;
    const r = canvas.getBoundingClientRect(), x = Math.floor((e.clientX - r.left) / cw), y = Math.min(Math.floor((e.clientY - r.top) / ch), d.h - 1);
    const bar = size === "wide" && x < 18 && text(now, y).match(/^\s+([1-7])\s+[A-Z]/);
    const key = bar ? bar[1] : named(y, x);
    if (key) press(key);
    else if ("*" in d.keys[now]) press("x");
    else choose(y);
  });

  async function load() {
    const want = box.clientWidth < 640 ? "narrow" : "wide";
    if (size === want) return draw();
    size = want;
    clearTimeout(timer);
    const r = await fetch(`terminal-${want}.json`);
    if (!r.ok || size !== want) return;
    const got = await r.json();
    await document.fonts.load('700 16px "Geist Mono"').catch(() => {});
    if (size !== want) return;
    d = got;
    go(0);
  }
  new ResizeObserver(() => { if (wanted) load(); }).observe(box);
  new IntersectionObserver((x, o) => { if (x[0].isIntersecting) { o.disconnect(); wanted = true; load(); } }, { rootMargin: "600px" }).observe(box);
})();
