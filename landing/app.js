// Playable copy of the Windows app with sample data. Nothing leaves the browser.
(() => {
  const demo = document.getElementById("demo");
  if (!demo) return;
  const calm = matchMedia("(prefers-reduced-motion: reduce)").matches;
  const icon = d => `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="${d}"/></svg>`;
  const I = {
    setup: "M5 4h14v6H5zM5 14h14v6H5zM8.5 7h.01M8.5 17h.01", home: "M4 11 12 4l8 7v9h-5v-6H9v6H4z", apps: "M4 4h6v6H4zM14 4h6v6h-6zM4 14h6v6H4zM14 14h6v6h-6z",
    health: "M3 12h4l2-5 4 10 2-5h6", backup: "M12 7v5l3 2M4.6 9A8 8 0 1 1 4 12M4 5v4h4", cart: "M3 5h2l2 10h10l2-7H6M9 19h.01M16 19h.01", ring: "M12 4a8 8 0 1 0 0 16 8 8 0 0 0 0-16M12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6",
    disk: "M4 8h16v8H4zM16 12h.01", vm: "M4 5h16v11H4zM9 20h6", kube: "M12 4l8 4-8 4-8-4zM4 12l8 4 8-4M4 16l8 4 8-4", add: "M12 5v14M5 12h14", check: "M5 12.5 10 17 19 7",
  };
  const apps = [
    ["traefik", "Traefik", "Addresses and certificates for your apps", 0], ["monitoring", "Grafana", "Charts and alerts", 1],
    ["jellyfin", "Jellyfin", "Stream your films, series and music", 1], ["immich", "Immich", "Back up the photos from your phone", 2],
    ["nextcloud", "Nextcloud", "Files, calendar and contacts", 0], ["paperless-ngx", "Paperless-ngx", "Scan and find your documents", 2],
    ["vaultwarden", "Vaultwarden", "Your own password manager", 1], ["adguard-home", "AdGuard Home", "Block ads in the whole network", 0],
  ];
  const label = id => apps.find(a => a[0] === id)[1];
  const installed = new Set(["traefik", "monitoring"]);
  const img = id => `<img src="img/apps/${id}.webp" alt="${label(id)}" width="96" height="96">`;
  const hosts = ["pve1", "pve2", "pve3"];
  const vms = [["lb-1", 0], ["lb-2", 1], ["cp-1", 0], ["cp-2", 1], ["cp-3", 2], ["worker-1", 0], ["worker-2", 1], ["worker-3", 2]];
  const server = on => `<div class="srv${on ? " on" : ""}">${"<i></i>".repeat(5)}</div><div class="plk"></div>`;

  demo.innerHTML = `<div class="app" role="group" aria-label="Playable demo of the Windows app">
    <div class="app-bar"><span>${icon("M12 3 20 7.5v9L12 21l-8-4.5v-9zM4 7.5l8 4.5 8-4.5M12 12v9")}proxkube</span><span class="conn"></span></div>
    <nav class="app-nav" aria-label="Demo pages">${[["setup", "Setup"], ["home", "Overview"], ["apps", "Apps"], ["health", "Health"], ["backup", "Backup"]].map(([k, t]) => `<button type="button" data-page="${k}">${icon(I[k])}${t}</button>`).join("")}</nav>
    <div class="app-page"></div></div>`;
  const page = demo.querySelector(".app-page"), conn = demo.querySelector(".conn");
  const $ = s => page.querySelector(s), $$ = s => [...page.querySelectorAll(s)];
  const text = (el, s) => { if (el.textContent !== s) el.textContent = s; };

  // Setup: everything on screen follows from the time t, so it can be paused and replayed.
  const END = 24;
  const steps = [ // from second, percent, phase, title, detail
    [0, 0, 0, "Waiting for the servers", "Ordered. proxkube asks every minute."], [2, 5, 1, "Rescue system starts", "Checking the hardware"],
    [4, 12, 2, "Installing Debian 13", "On all three servers at the same time"], [7, 24, 3, "Installing Proxmox VE", "Restarting into the Proxmox kernel"],
    [10, 42, 3, "Joining the servers", "One private network, one Proxmox cluster"], [12, 46, 4, "Creating the VMs", "Spread over all servers"],
    [16, 62, 5, "Starting Kubernetes", "The nodes join the cluster"], [20.5, 88, 6, "Installing the first apps", "Traefik, Grafana"], [END, 100, 7, "Your cluster is running", "All nodes are ready."],
  ];
  const phases = [["Delivery", I.cart], ["Rescue", I.ring], ["Debian", I.disk], ["Proxmox", I.setup], ["VMs", I.vm], ["Kubernetes", I.kube], ["Apps", I.add]];
  const vmAt = [["cloning", 12], ["starting", 14], ["online", 15.5], ["joining", 16.5], ["ready", 19]];
  let t = calm ? END : 0, seen = false, last = 0, current = "";

  function setupPage() {
    page.innerHTML = `<div class="app-head"><div><b>Setup</b><p>Three rented servers become one cluster.</p></div><button type="button" class="b" data-do="replay">Restart</button></div>
      <div class="rack">${hosts.map((h, i) => `<div class="bay"><div class="icons"></div>${["Kubernetes", "Proxmox VE 9", "Debian 13"].map(l => `<div class="lay">${l}</div>`).join("")}${server(false)}<div class="cap">${h}<small>${i + 1}</small></div></div>`).join("")}</div>
      <div class="now"><div><span class="big"></span><p></p></div><span class="big pct"></span></div>
      <div class="bar"><i></i></div>
      <ol class="steps">${phases.map(([l, d]) => `<li><span data-d="${d}">${icon(d)}</span>${l}</li>`).join("")}</ol>
      <div class="vms">${hosts.map((_, h) => `<div>${vms.map(([n, on], i) => on === h ? `<div class="vm" data-i="${i}">${n}<em></em><u></u></div>` : "").join("")}</div>`).join("")}</div>`;
    drawSetup();
  }

  function drawSetup() {
    const n = steps.findLastIndex(s => t >= s[0]), s = steps[n], next = steps[n + 1];
    const pct = next ? s[1] + (next[1] - s[1]) * (t - s[0]) / (next[0] - s[0]) : 100;
    text($(".now .big"), s[3]); text($(".now p"), s[4]); text($(".pct"), Math.round(pct) + " %");
    $(".bar i").style.transform = `scaleX(${pct / 100})`;
    $$(".steps li").forEach((li, i) => {
      const c = i < s[2] ? "ok" : i === s[2] ? "run" : "";
      if (li.className !== c) { li.className = c; const sp = li.firstElementChild; sp.innerHTML = icon(c === "ok" ? I.check : sp.dataset.d); }
    });
    $$(".bay").forEach((b, i) => {
      const at = t - i * .4;
      b.querySelector(".srv").classList.toggle("on", at >= 1.6);
      text(b.querySelector("small"), at >= 1.6 ? "203.0.113." + (21 + i) : "ordered");
      [[16, 20], [7, 10.4], [4, 6.6]].forEach(([from, to], k) => { // drawn from top to bottom
        const l = b.querySelectorAll(".lay")[k]; l.classList.toggle("in", at >= from); l.classList.toggle("done", at >= to);
      });
      const want = [["traefik", 0, 21], ["monitoring", 1, 22]].filter(a => a[1] === i && t >= a[2]).map(a => img(a[0])).join("");
      const ic = b.querySelector(".icons"); if (ic.dataset.v !== want) { ic.dataset.v = want; ic.innerHTML = want; }
    });
    $$(".vm").forEach(v => {
      const k = vmAt.findLastIndex(a => t - v.dataset.i * .2 >= a[1]);
      v.classList.toggle("in", k >= 0); v.classList.toggle("rdy", k === 4);
      text(v.querySelector("em"), k < 0 ? "" : k === 3 && v.dataset.i < 2 ? "online" : vmAt[k][0]); // load balancers are no nodes
      v.style.setProperty("--p", (k + 1) * 20 + "%");
    });
    const re = $("[data-do=replay], [data-do=open]"), done = t >= END;
    if ((re.dataset.do === "open") !== done) { re.dataset.do = done ? "open" : "replay"; re.textContent = done ? "Open the cluster" : "Restart"; re.classList.toggle("go", done); }
    status();
  }

  function status() {
    const ready = t >= END || current !== "setup";
    const h = `<span class="dot${ready ? "" : " wait"}"></span>${ready ? "Connected<b>· 3 servers</b>" : "Setting up …"}`;
    if (conn.dataset.v !== h) { conn.dataset.v = h; conn.innerHTML = h; }
  }

  function homePage() {
    page.innerHTML = `<div class="app-hero"><div class="app-head"><div><b>homelab</b><p>3 servers · 8 VMs · Kubernetes v1.38</p></div></div>
      <div class="rack">${hosts.map((h, i) => `<div class="bay"><div class="icons">${apps.filter(a => a[3] === i && installed.has(a[0])).map(a => img(a[0])).join("")}</div>${server(true)}<div class="cap">${h}<small>CPU ${[16, 24, 19][i]} %<s> · </s>RAM ${[39, 61, 46][i]} %</small></div></div>`).join("")}</div></div>
      <div class="tiles">${[["Servers online", "3/3"], ["VMs running", "8/8"], ["Nodes ready", "6/6"], ["Apps", installed.size]].map(([l, v]) => `<div class="card"><p>${l}</p><span class="big">${v}</span></div>`).join("")}</div>
      <div class="card"><h4>Everything is running</h4><p>If one server fails, the other two carry on.</p></div>`;
  }

  function appsPage() {
    page.innerHTML = `<div class="app-head"><div><b>Apps</b><p>One click, with storage, address and monitoring.</p></div></div>
      <div class="card">${apps.map(([id, name, what]) => `<div class="li">${img(id)}<div><strong>${name}</strong><p>${what}</p></div>${installed.has(id) ? `<span class="ok">✓ Installed</span>` : `<button type="button" class="b" data-app="${id}" aria-label="Install ${name}">Install</button>`}</div>`).join("")}</div>`;
  }

  const row = (state, title, more = "") => `<div class="li"><span class="dot${state ? "" : " wait"}"></span><div><strong>${title}</strong>${more ? `<p>${more}</p>` : ""}</div></div>`;
  function healthPage(checked) {
    page.innerHTML = `<div class="app-head"><div><b>Health</b><p>What runs, what needs attention and how to fix it.</p></div></div>
      <div class="grid2"><div class="card"><h4>Check cluster</h4><p>Nodes, pods, addresses, certificates and backups.</p><p style="margin:14px 0"><button type="button" class="b go" data-do="check">Check everything</button></p>
      <div aria-live="polite">${checked ? row(1, "All 6 nodes are ready") + row(1, "All pods are running") + row(1, "Certificates are valid", "The next one expires in 213 days.") + (schedule ? row(1, "Last backup: today") : row(0, "Nothing is backed up automatically", "Turn on the schedule under Backup.")) : ""}</div></div>
      <div class="card"><h4>If a server fails</h4>${hosts.map(h => row(1, h, "The cluster keeps running, apps move within minutes.")).join("")}</div></div>`;
  }

  let schedule = false;
  const backups = ["24.12.2026 03:00", "23.12.2026 03:00"];
  function backupPage(note = "") {
    page.innerHTML = `<div class="app-head"><div><b>Backup</b><p>What is backed up, and how to get back to it.</p></div></div>
      <div class="card"><h4>Back up automatically</h4><p>Every night at 3, the last 7 are kept. Runs on the server, even when your PC is off.</p><p style="margin-top:14px"><button type="button" class="b${schedule ? "" : " go"}" data-do="schedule" aria-pressed="${schedule}">${schedule ? "✓ On" : "Turn on"}</button></p></div>
      <div class="card"><div class="app-head"><h4>Cluster backups</h4><button type="button" class="b" data-do="backup">Back up now</button></div><p class="ok" aria-live="polite" style="min-height:26px;padding-top:6px">${note}</p>
      ${backups.map(b => `<div class="li"><div><strong>${b}</strong><p>46 MB</p></div><button type="button" class="b" data-test="${b}" aria-label="Test the backup of ${b}">Test</button></div>`).join("")}</div>`;
  }

  const pages = { setup: setupPage, home: homePage, apps: appsPage, health: healthPage, backup: backupPage };
  function open(p) {
    current = p;
    for (const b of demo.querySelectorAll(".app-nav button")) b.toggleAttribute("aria-current", b.dataset.page === p);
    page.scrollTop = 0;
    pages[p]();
    status();
  }
  // Runs f after a short wait, unless the visitor has left the page by then.
  const later = (b, busy, f) => { const p = current; b.disabled = true; b.textContent = busy; setTimeout(() => { if (current === p) f(); }, 1300); };

  demo.addEventListener("click", e => {
    const b = e.target.closest("button");
    if (!b) return;
    const d = b.dataset;
    if (d.page) open(d.page);
    else if (d.do === "open") open("home");
    else if (d.do === "replay") { t = 0; run(); }
    else if (d.app) later(b, "Installing …", () => { installed.add(d.app); const y = page.scrollTop; appsPage(); page.scrollTop = y; });
    else if (d.do === "check") later(b, "Checking …", () => healthPage(true));
    else if (d.do === "schedule") { schedule = !schedule; backupPage(); $("[data-do=schedule]").focus(); }
    else if (d.do === "backup") later(b, "Backing up …", () => { if (backups[0] !== "25.12.2026 18:33") backups.unshift("25.12.2026 18:33"); backupPage("✓ Saved"); });
    else if (d.test) later(b, "Testing …", () => backupPage(`✓ The backup of ${d.test} can be restored.`));
  });

  let raf = 0;
  function run() { cancelAnimationFrame(raf); last = performance.now(); raf = requestAnimationFrame(tick); }
  function tick(now) {
    if (current !== "setup" || !seen) return;
    t = Math.min(END, t + Math.min(.1, (now - last) / 1000)); last = now;
    drawSetup();
    if (t < END) raf = requestAnimationFrame(tick);
  }
  open("setup");
  new IntersectionObserver(([x]) => { seen = x.isIntersecting; if (seen && t < END) run(); }, { threshold: .35 }).observe(demo.firstElementChild);
  demo.querySelector(".app-nav").addEventListener("click", () => { if (current === "setup" && t < END) run(); });
})();
