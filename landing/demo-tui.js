// Interaktive TUI-Demo für proxkube.dev – Menüstruktur wie cmd/proxkube/menu_ui.go.
// Bedienung: Klick, oder bei fokussiertem Terminal ↑ ↓ ⏎ esc. Nichts davon spricht mit einem echten Cluster.
(function () {
  const LOGO = "<span style=\"color:#4F46E5\">  ██████╗  ██████╗   ██████╗  ██╗  ██╗ ██╗  ██╗ ██╗   ██╗ ██████╗  ███████╗</span>\n<span style=\"color:#818cf8\">  ██╔══██╗ ██╔══██╗ ██╔═══██╗ ╚██╗██╔╝ ██║ ██╔╝ ██║   ██║ ██╔══██╗ ██╔════╝</span>\n<span style=\"color:#A78BFA\">  ██████╔╝ ██████╔╝ ██║   ██║  ╚███╔╝  █████╔╝  ██║   ██║ ██████╔╝ █████╗  </span>\n<span style=\"color:#6366f1\">  ██╔═══╝  ██╔══██╗ ██║   ██║  ██╔██╗  ██╔═██╗  ██║   ██║ ██╔══██╗ ██╔══╝  </span>\n<span style=\"color:#818cf8\">  ██║      ██║  ██║ ╚██████╔╝ ██╔╝ ██╗ ██║  ██╗ ╚██████╔╝ ██████╔╝ ███████╗</span>\n<span style=\"color:#4F46E5\">                                   ╚═╝  ╚═╝                                  </span>";
  const CATS = [
    ['Cluster Management', 'Install, rebuild, scale and upgrade clusters', [
      ['Install Cluster', 'install', 'Create a new Kubernetes cluster on Proxmox'],
      ['Reinstall Cluster', 'reinstall', 'Tear down and recreate the cluster from scratch'],
      ['Scale Nodes', 'scale', 'Add or remove worker nodes'],
      ['Rolling OS Upgrade', 'os-upgrade', 'Drain → snapshot → apt dist-upgrade → reboot, node-by-node'],
      ['VM Resize', 'vm-resize', 'Change CPU / RAM for any cluster VM without replacing it'],
      ['Upgrade Kubernetes', 'upgrade', 'Guided kubeadm upgrade pipeline'],
      ['Upgrade Preflight', 'upgrade-preflight', 'Scan for deprecated APIs, node readiness, kubelet skew'],
      ['Destroy Cluster', 'destroy', 'Permanently delete all VMs and configuration'],
      ['HomeLab Installer', 'homelab', 'Install a curated HomeLab stack in one shot'],
      ['Pre-flight Doctor', 'doctor', 'Check Proxmox, template, storage, VMID/IP collisions, DNS'],
    ]],
    ['Monitoring', 'Inspect cluster state, health and resource usage', [
      ['Cluster Diagram', 'diagram', 'Visual topology — nodes, namespaces, ingresses, PVCs'],
      ['Cluster Status', 'status', 'Show nodes and running workloads'],
      ['Cluster Health', 'health', 'Run health checks'],
      ['Cluster Cost', 'cost', 'Proxmox CPU / memory / disk usage per VM'],
      ['Pod Health', 'pod-health', 'CrashLoop / Pending / OOMKilled pods, restart actions'],
      ['Ingress Overview', 'ingress', 'Ingress rules with TLS cert expiry'],
      ['PVC Overview', 'pvc', 'PersistentVolumeClaims — capacity, class, status'],
      ['Secrets', 'secrets', 'Show addon credentials, URLs and tokens'],
      ['Import to Nautik', 'nautik-qr', 'QR code deeplink to import the cluster into Nautik (iOS / macOS)'],
    ]],
    ['Maintenance', 'Backups, snapshots and recovery', [
      ['VM Snapshots', 'vm-snap', 'Create, rollback or delete Proxmox VM snapshots'],
      ['etcd Snapshots', 'etcd-snap', 'Backup and manage etcd cluster state'],
      ['Cert Rotation', 'cert-rotate', 'Renew kubeadm certificates on all control planes'],
      ['Backup Scheduler', 'backup-schedule', 'Schedule etcd + VM snapshots via cron with retention'],
    ]],
    ['Security', 'Baseline, hardening checks and post-install posture', [
      ['Security Overview', 'security', 'PSA, TLS, Kyverno, Falco, backups — see SECURITY.md'],
      ['OIDC Integration', 'oidc', 'Configure Authentik as kube-apiserver OIDC provider'],
    ]],
    ['Applications', 'Manage Kubernetes addons and applications', [
      ['Addon Manager', 'addon', 'Install, upgrade and remove addons interactively'],
    ]],
    ['GitOps', 'Manage cluster state via Git — Gitea + ArgoCD', [
      ['GitOps Status', 'gitops-status', 'ArgoCD sync/health — managed vs bootstrap vs unmanaged'],
      ['GitOps Setup', 'gitops-setup', 'Bootstrap Gitea repo + ArgoCD app-of-apps'],
    ]],
    ['Settings', 'Edit configuration and environment variables', [
      ['Config Editor', 'config', 'Edit .env settings with toggles and text fields'],
    ]],
  ];
  // Aktionen mit fertigem Bildschirm; HomeLab ist eine Folge von drei Schritten
  const SCREENS = { install: ['homelab-1'], homelab: ['homelab-plan', 'homelab-1', 'homelab-2'], addon: ['addon-manager'], 'gitops-status': ['gitops-status'] };
  const g = c => `<span style="color:#22c55e">${c}</span>`, y = c => `<span style="color:#f59e0b">${c}</span>`,
        m = c => `<span style="color:#64748b">${c}</span>`, b = c => `<span style="color:#818cf8">${c}</span>`, w = c => `<span style="color:#e2e8f0">${c}</span>`;
  const OUT = {
    status: ['Cluster Status · homelab', [
      w('NAME        ROLE           STATUS   VERSION   IP'),
      `cp-1        control-plane  ${g('Ready')}    v1.34.2   10.0.0.11`,
      `worker-1    worker         ${g('Ready')}    v1.34.2   10.0.0.21`,
      `worker-2    worker         ${g('Ready')}    v1.34.2   10.0.0.22`,
      '', w('NAMESPACE        PODS   RUNNING'),
      'traefik          2      2', 'monitoring       9      9', 'longhorn-system  14     14', 'authentik        4      4']],
    health: ['Cluster Health', [
      `${g('✓')} API server reachable (12 ms)`, `${g('✓')} 3/3 nodes Ready`, `${g('✓')} etcd healthy (1 member)`,
      `${g('✓')} CoreDNS resolves kubernetes.default`, `${g('✓')} 0 pods in CrashLoopBackOff`,
      `${y('!')} certificate apiserver expires in 41 days  ${m('→ Maintenance › Cert Rotation')}`]],
    doctor: ['Pre-flight Doctor', [
      `${g('✓')} Proxmox API 8.4 reachable, token has required privileges`, `${g('✓')} template 9000 (ubuntu-24.04-cloudinit) present`,
      `${g('✓')} storage local-lvm: 412 GB free`, `${g('✓')} VMIDs 4101–4103 free`, `${g('✓')} IPs 10.0.0.11, .21, .22 not in use`,
      `${g('✓')} DNS: *.lab.example.org → 10.0.0.240`, '', g('All checks passed – ready to install.')]],
    diagram: ['Cluster Diagram', [
      b('homelab') + m('  (Proxmox pve1)'), '├── cp-1      control-plane   2 vCPU · 4 GB', '├── worker-1  worker          4 vCPU · 8 GB',
      '└── worker-2  worker          4 vCPU · 8 GB', '', b('ingress'), '├── grafana.lab.example.org   → monitoring/grafana   ' + g('TLS ✓'),
      '├── auth.lab.example.org      → authentik/server     ' + g('TLS ✓'), '└── harbor.lab.example.org    → harbor/core          ' + g('TLS ✓'),
      '', b('volumes') + '  12 PVCs · 86 GB on longhorn (2 replicas)']],
    cost: ['Cluster Cost', [w('VM         vCPU  RAM     DISK    CPU%  RAM%'),
      'cp-1       2     4 GB    40 GB   18%   61%', 'worker-1   4     8 GB    80 GB   34%   72%', 'worker-2   4     8 GB    80 GB   29%   66%',
      m('──────────────────────────────────────────'), w('total      10    20 GB   200 GB')]],
    'pod-health': ['Pod Health', [g('No unhealthy pods.'), '', m('Checked 63 pods in 14 namespaces: CrashLoopBackOff, Pending, OOMKilled, ImagePullBackOff.')]],
    ingress: ['Ingress Overview', [w('HOST                       SERVICE              TLS EXPIRES'),
      'grafana.lab.example.org    monitoring/grafana   ' + g('in 74 days'), 'auth.lab.example.org       authentik/server     ' + g('in 74 days'),
      'harbor.lab.example.org     harbor/core          ' + g('in 61 days'), 'longhorn.lab.example.org   longhorn/frontend    ' + g('in 61 days')]],
    pvc: ['PVC Overview', [w('NAMESPACE    NAME                        SIZE   CLASS     STATUS'),
      'monitoring   prometheus-db               20Gi   longhorn  ' + g('Bound'), 'harbor       harbor-registry             10Gi   longhorn  ' + g('Bound'),
      'authentik    data-authentik-postgresql   8Gi    longhorn  ' + g('Bound')]],
    secrets: ['Secrets', [w('ADDON       URL                               USER    PASSWORD'),
      'grafana     https://grafana.lab.example.org   admin   ••••••••  ' + m('(c = copy)'),
      'authentik   https://auth.lab.example.org      akadmin ••••••••', 'harbor      https://harbor.lab.example.org    admin   ••••••••',
      '', m('Passwords are masked in the demo – the real TUI copies them to the clipboard.')]],
    'nautik-qr': ['Import to Nautik', [b('█▀▀▀▀▀█ ▄▀▄ █▀▀▀▀▀█'), b('█ ███ █ ▀█▀ █ ███ █'), b('█ ▀▀▀ █ ▄▀▄ █ ▀▀▀ █'), b('▀▀▀▀▀▀▀ ▀ ▀ ▀▀▀▀▀▀▀'),
      '', 'Scan with your iPhone / iPad – the cluster is imported with its Tailscale MagicDNS endpoint.']],
    'vm-snap': ['VM Snapshots', [w('VM         SNAPSHOT                    CREATED'),
      'cp-1       pk-before-harbor-upgrade    2026-11-02 21:14', 'worker-1   pk-before-harbor-upgrade    2026-11-02 21:14',
      'worker-2   pk-before-harbor-upgrade    2026-11-02 21:14', '', m('n new   r rollback   d delete   esc back')]],
    'etcd-snap': ['etcd Snapshots', [w('SNAPSHOT                          SIZE     AGE'),
      'etcd-2026-11-04T03-00.db          38 MB    6h', 'etcd-2026-11-03T03-00.db          37 MB    1d', 'etcd-2026-11-02T03-00.db          37 MB    2d',
      '', m('Kept: 7 daily · restore rolls the whole cluster back')]],
    'cert-rotate': ['Cert Rotation', [w('CERTIFICATE              EXPIRES       '),
      'apiserver                in 41 days', 'apiserver-kubelet-client in 41 days', 'front-proxy-client       in 41 days', '',
      y('enter') + ' renew all certificates on cp-1 (static pods are bounced one by one, /healthz awaited)']],
    'backup-schedule': ['Backup Scheduler', [`etcd snapshots   ${g('daily 03:00')}   keep 7`, `VM snapshots     ${g('weekly Sun 04:00')} keep 4`, '', m('Runs as a cron job on the Proxmox host.')]],
    'upgrade-preflight': ['Upgrade Preflight · v1.34 → v1.35', [`${g('✓')} no removed APIs in use`, `${g('✓')} all nodes Ready`, `${g('✓')} kubelet skew within policy`,
      `${g('✓')} etcd snapshot younger than 24 h`, '', g('Ready for Upgrade Kubernetes.')]],
    security: ['Security Overview', [`${g('✓')} Pod Security Standards: baseline enforced, restricted audited`, `${g('✓')} secrets encrypted at rest (aescbc)`,
      `${g('✓')} API audit logging enabled`, `${g('✓')} kubelet serving certificates signed`, `${g('✓')} Kyverno: 6 policies (audit)`, `${y('!')} Falco not installed  ${m('→ Applications › Addon Manager')}`]],
    config: ['Config Editor · homelab.env', [w('CLUSTER_NAME        ') + 'homelab', w('WORKER_COUNT        ') + '2', w('CNI_PLUGIN          ') + 'cilium',
      w('DOMAIN              ') + 'lab.example.org', w('ADDON_MONITORING    ') + g('[x]'), w('ADDON_HARBOR        ') + g('[x]'), w('ADDON_FALCO         ') + m('[ ]'),
      '', m('space toggle   enter edit   s save   esc back')]],
  };

  const term = document.getElementById('tuiTerm');
  const menuEl = document.getElementById('tuiMenu');
  const outEl = document.getElementById('tuiOut');
  const labelEl = document.getElementById('slideLabel');
  const titleEl = document.getElementById('termTitle');
  const backBtn = document.getElementById('tuiBack');
  const screens = {};
  document.querySelectorAll('[data-screen]').forEach(el => { screens[el.dataset.screen] = el; });

  let level = 'top', cat = 0, sub = 0, seq = null, seqIdx = 0;

  const esc = t => t.replace(/&/g, '&amp;').replace(/</g, '&lt;');
  function row(sel, label, desc, arrow, onClick) {
    const c1 = sel ? '#A78BFA' : '#94a3b8', c2 = sel ? '#818cf8' : '#475569';
    const r = document.createElement('div');
    r.className = 'menu-row';
    r.innerHTML = `<span class="m-cur" style="color:#A78BFA">${sel ? '▶' : ''}</span><span class="m-lbl" style="color:${c1}">${esc(label)}</span>` +
      `<span class="m-sep"></span><span class="m-desc" style="color:${c2}">${esc(desc)}</span>` + (arrow ? `<span class="m-arr" style="color:${c1}">→</span>` : '');
    r.addEventListener('click', e => { e.stopPropagation(); onClick(); });
    return r;
  }
  function show(el) {
    document.querySelectorAll('#slidesTrack .slide').forEach(s => s.classList.toggle('on', s === el));
  }
  function setLabel(t) { labelEl.textContent = t; titleEl.textContent = 'proxkube — ' + t; backBtn.disabled = level === 'top'; }

  function renderMenu() {
    const items = level === 'top' ? CATS.length + 1 : CATS[cat][2].length;
    menuEl.innerHTML = `<pre style="margin:0;padding:1.25rem 1.5rem 0.25rem;line-height:1.7">${LOGO}</pre>`;
    const cfg = document.createElement('div');
    cfg.className = 'menu-cfg';
    cfg.innerHTML = level === 'top' ? '<span style="color:#6366f1">config: ~/.proxkube.env</span>'
      : `<span style="color:#3730a3">← </span><span style="color:#6D28D9">${esc(CATS[cat][0])}</span>`;
    menuEl.appendChild(cfg);
    const rows = document.createElement('div');
    rows.className = 'menu-rows';
    if (level === 'top') {
      CATS.forEach((c, i) => rows.appendChild(row(i === cat, c[0], c[1], true, () => { cat = i; enter(); })));
      menuEl.appendChild(rows);
      const div = document.createElement('div');
      div.className = 'menu-divider';
      div.textContent = '─'.repeat(76);
      menuEl.appendChild(div);
      const r2 = document.createElement('div');
      r2.className = 'menu-rows';
      r2.appendChild(row(cat === CATS.length, 'Exit', 'Quit proxkube', false, () => { cat = CATS.length; enter(); }));
      menuEl.appendChild(r2);
    } else {
      CATS[cat][2].forEach((e, i) => rows.appendChild(row(i === sub, e[0], e[2], false, () => { sub = i; enter(); })));
      menuEl.appendChild(rows);
    }
    const hint = document.createElement('div');
    hint.className = 'menu-hint';
    hint.innerHTML = `<span style="color:#4F46E5">↑ ↓  navigate    enter  ${level === 'top' ? 'open    q  quit' : 'select    esc  back'}</span>`;
    menuEl.appendChild(hint);
    show(menuEl);
    setLabel(level === 'top' ? 'Main Menu' : CATS[cat][0]);
    return items;
  }

  function runAction(label, action) {
    level = 'screen';
    if (SCREENS[action]) { seq = SCREENS[action]; seqIdx = 0; showSeq(label); return; }
    seq = null;
    const o = OUT[action] || [label, [`${m('$')} proxkube --config homelab.env ${action}`, '',
      'This screen talks to a real cluster, so the demo stops here.', '',
      m('Full demo screens: Install Cluster, HomeLab Installer, Addon Manager, GitOps Status, Cluster Status, Doctor …')]];
    outEl.innerHTML = `<div class="tui-out-title">${esc(o[0])}</div><pre style="margin:0;white-space:pre">${o[1].join('\n')}</pre>` +
      `<div class="menu-hint" style="padding-top:0.8rem"><span style="color:#4F46E5">esc  back</span></div>`;
    show(outEl);
    setLabel(o[0]);
  }
  function showSeq(label) {
    const el = screens[seq[seqIdx]];
    show(el);
    let next = el.querySelector('.tui-next');
    if (seq.length > 1 && seqIdx < seq.length - 1 && !next) {
      next = document.createElement('div');
      next.className = 'tui-next';
      next.textContent = 'enter ▸ next step';
      next.addEventListener('click', e => { e.stopPropagation(); tuiKey('Enter'); });
      el.appendChild(next);
    }
    setLabel(label + (seq.length > 1 ? ` (${seqIdx + 1}/${seq.length})` : ''));
  }

  function enter() {
    if (level === 'top') {
      if (cat === CATS.length) { runAction('Exit', 'exit-demo'); outEl.querySelector('pre').innerHTML = m('Bye! (Press esc to start again.)'); setLabel('Exit'); return; }
      level = 'sub'; sub = 0; renderMenu();
    } else if (level === 'sub') {
      const e = CATS[cat][2][sub];
      runAction(e[0], e[1]);
    } else if (seq && seqIdx < seq.length - 1) {
      seqIdx++; showSeq(CATS[cat][2][sub][0]);
    }
  }
  function back() {
    if (level === 'screen') { level = 'sub'; renderMenu(); }
    else if (level === 'sub') { level = 'top'; renderMenu(); }
  }
  window.tuiKey = function (k) {
    if (k === 'Escape' || k === 'Backspace' || k === 'ArrowLeft') return back();
    if (k === 'Enter' || k === ' ' || k === 'ArrowRight') return enter();
    if (level === 'screen') return;
    const n = level === 'top' ? CATS.length + 1 : CATS[cat][2].length;
    if (k === 'ArrowDown' || k === 'j') { if (level === 'top') cat = (cat + 1) % n; else sub = (sub + 1) % n; renderMenu(); }
    if (k === 'ArrowUp' || k === 'k') { if (level === 'top') cat = (cat - 1 + n) % n; else sub = (sub - 1 + n) % n; renderMenu(); }
  };
  term.addEventListener('keydown', e => {
    if (['ArrowDown', 'ArrowUp', 'ArrowLeft', 'ArrowRight', 'Enter', 'Escape', 'Backspace', ' ', 'j', 'k'].includes(e.key)) {
      e.preventDefault();
      tuiKey(e.key);
    }
  });
  term.addEventListener('click', () => term.focus({ preventScroll: true }));
  renderMenu();
})();
