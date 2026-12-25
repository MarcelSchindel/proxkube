using System.Text;
using System.Text.Json;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>
    /// Assistent für einen hochverfügbaren Cluster über mehrere Proxmox-Hosts: Proxmox-Cluster erkennen, optionale
    /// dritte Stimme (Raspberry Pi / Mini-PC als QDevice und dritte Control-Plane), Verteilung planen, für jeden Host
    /// zeigen, was sein Ausfall bedeutet, einrichten – und für den laufenden Cluster die Ausfallanalyse und eine Ausfallprobe.
    /// Die Planung und Analyse rechnet proxkube (proxkube ha …), die Seite zeigt sie an und schreibt die Konfiguration.
    /// </summary>
    public sealed class HaPage : ActionPage
    {
        protected override bool TwoColumns => false;

        // ── Daten aus proxkube ha … ─────────────────────────────────────────
        class Node { public string Name = "", Ip = ""; public bool Online, Local; public long MemTotal, MemUsed; public int Cpus; public long FreeMiB => (MemTotal - MemUsed) / 1048576; }
        class Guest { public int Vmid; public string Name = "", Node = ""; }
        class Impact { public string Host = "", Verdict = ""; public List<string> Lost = new(), Notes = new(); public int EtcdLeft, EtcdTotal; public bool ApiOk, AppsOk, PveQuorumOk; }
        class Report { public bool Tolerates; public string Summary = ""; public List<string> Advice = new(); public List<Impact> Impacts = new(); }

        List<Node> _nodes = new();
        List<Guest> _guests = new();
        string _pveCluster = "";
        bool _quorate, _qdevice;
        int _votes, _expected;
        List<(string name, string type, bool shared)> _storages = new();
        HostProbe.Facts _net;

        List<string> _cpNodes = new(), _lbNodes = new(), _workerNodes = new();
        Report _planReport;

        // 1 · Proxmox-Cluster
        readonly StackPanel _discover = new() { Spacing = 6 };
        // 2 · dritte Stimme
        readonly TextBox _devIp = Ui.Input("IP des Geräts", "", "z. B. 192.168.1.50", 170);
        readonly TextBox _devUser = Ui.Input("SSH-Benutzer", "", "z. B. pi", 130);
        readonly CheckBox _devQ = new() { Content = "Als QDevice: dritte Stimme für Proxmox", IsChecked = true };
        readonly CheckBox _devCp = new() { Content = "Als dritte Control-Plane für Kubernetes (braucht ≥ 2 GB RAM)", IsChecked = true };
        readonly TextBox _devCmd = new() { IsReadOnly = true, TextWrapping = TextWrapping.Wrap, FontFamily = new FontFamily("Cascadia Mono, Consolas"), FontSize = 12 };
        // 3 · Planung
        readonly TextBox _name = Ui.Input("Clustername", "homelab-ha", "", 160);
        readonly NumberBox _workers = Ui.Number("Worker", 2, 1, 9, 110);
        readonly NumberBox _cpMem = Ui.Number("RAM Control-Plane (MB)", 3072, 2048, 16384, 190);
        readonly NumberBox _wMem = Ui.Number("RAM Worker (MB)", 4096, 2048, 65536, 170);
        readonly CheckBox _longhorn = new() { Content = "Longhorn: Volumes auf mehrere Hosts spiegeln (Apps mit Daten ziehen bei Ausfall um, ~0,7 GB RAM)", IsChecked = true };
        readonly CheckBox _metallb = new() { Content = "MetalLB: eine feste Adresse für Traefik, die bei Ausfall auf einen anderen Node wandert", IsChecked = true };
        readonly TextBox _vip = Ui.Input("API-Adresse (VIP)", "", "", 140);
        readonly TextBox _cpIp = Ui.Input("Erste Control-Plane-IP", "", "", 150);
        readonly TextBox _wIp = Ui.Input("Erste Worker-IP", "", "", 140);
        readonly TextBox _lbRange = Ui.Input("MetalLB-Bereich", "", "", 220);
        readonly StackPanel _plan = new() { Spacing = 6 };
        // 5 · laufender Cluster
        readonly StackPanel _status = new() { Spacing = 6 };

        public HaPage() : base("Hochverfügbarkeit",
            "Ein Cluster über mehrere Proxmox-Hosts, der den Ausfall eines Rechners übersteht – geplant, geprüft und eingerichtet.")
        {
            Add(Ui.Card("1 · Proxmox-Cluster erkennen",
                "Alle Hosts müssen in einem Proxmox-Cluster sein (Rechenzentrum → Cluster) und im selben Netz hängen. Gemeinsamer Speicher ist nicht nötig: " +
                "VMs für andere Hosts werden auf dem ersten geklont und einmal hinüber migriert.",
                Act("Hosts erkennen", "", Discover, accent: true), _discover));

            _devIp.TextChanged += (_, _) => UpdateDevCmd();
            _devUser.TextChanged += (_, _) => UpdateDevCmd();
            Add(Ui.Card("2 · Dritte Stimme (empfohlen bei zwei Hosts)",
                "Echte Ausfallsicherheit braucht drei Stimmen: bei zwei Proxmox-Hosts übernimmt ein kleines Gerät (Raspberry Pi 4/5, Mini-PC, Ubuntu/Debian) " +
                "die dritte – als QDevice für Proxmox und als dritte Control-Plane für Kubernetes. Bei drei oder mehr Hosts leer lassen.",
                Ui.Inline(_devIp, _devUser), _devQ, _devCp,
                Ui.Hint("Einmal auf dem Gerät ausführen (Schlüssel von proxkube erlauben, sudo ohne Passwort):"), _devCmd,
                Ui.Row(3, Ui.Btn("Befehle kopieren", "", (_, _) => Copy(_devCmd.Text)))));

            foreach (var nb in new[] { _workers, _cpMem, _wMem }) nb.ValueChanged += (_, _) => _planReport = null;
            Add(Ui.Card("3 · Planen",
                "proxkube verteilt die Control-Planes so, dass kein Host die Mehrheit hat, legt zwei Load-Balancer auf verschiedene Hosts " +
                "und die Worker gleichmäßig – und zeigt für jeden Host, was sein Ausfall bedeuten würde.",
                Ui.Inline(_name, _workers), Ui.Inline(_cpMem, _wMem), _longhorn, _metallb,
                Ui.Inline(_vip, _cpIp), Ui.Inline(_wIp, _lbRange),
                Act("Plan berechnen", "", Plan, accent: true), _plan));

            Add(Ui.Card("4 · Einrichten",
                "Legt den Proxmox-API-Token an, richtet das QDevice ein, schreibt die Konfiguration, installiert den Cluster (30–60 Minuten) " +
                "und nimmt die dritte Control-Plane auf. Läuft im Hintergrund weiter, auch wenn die App geschlossen wird.",
                Act("Hochverfügbaren Cluster einrichten", "", Create, accent: true)));

            Add(Ui.Card("Laufender Cluster: Ausfallsicherheit",
                "Prüft den aktiven Cluster dort, wo seine VMs wirklich laufen. Die Ausfallprobe schaltet die Cluster-VMs eines Hosts hart ab " +
                "(wie ein Stromausfall), prüft ob die Kubernetes-API weiter antwortet, und startet sie danach wieder.",
                Act("Jetzt prüfen", "", Status), _status));

            Add(Ui.Card("Zurücksetzen",
                "Löscht alle VMs dieses Clusters auf allen Proxmox-Hosts – auch Reste abgebrochener Versuche mit anderen VM-Nummern – " +
                "sowie Konfiguration, kubeconfig und Installationsstand auf diesem PC. Die VM-Vorlage (9000) bleibt für den nächsten Versuch.",
                Act("Cluster vollständig löschen …", "\uE74D", Reset)));
        }

        public override void Shown()
        {
            base.Shown();
            UpdateDevCmd();
        }

        void UpdateDevCmd()
        {
            var pub = Tools.PublicKey(AppState.Cfg) ?? "<öffentlicher Schlüssel – erst unter Einrichtung erzeugen>";
            _devCmd.Text = $"mkdir -p ~/.ssh && echo '{pub}' >> ~/.ssh/authorized_keys\n" +
                           "echo \"$USER ALL=(ALL) NOPASSWD:ALL\" | sudo tee /etc/sudoers.d/proxkube";
        }

        static void Copy(string text)
        {
            var dp = new Windows.ApplicationModel.DataTransfer.DataPackage();
            dp.SetText(text);
            Windows.ApplicationModel.DataTransfer.Clipboard.SetContent(dp);
            AppState.Toast("Kopiert – auf dem Gerät in ein Terminal einfügen.", InfoBarSeverity.Success);
        }

        // ── proxkube aufrufen ───────────────────────────────────────────────

        static string DraftDir => Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "ProxkubeDesktop");

        /// <summary>Entwurfs-Konfiguration für proxkube ha … (vor dem Anlegen des echten Clusters).</summary>
        string WriteDraft(Dictionary<string, string> extra = null)
        {
            Directory.CreateDirectory(DraftDir);
            var c = AppState.Cfg;
            var v = new Dictionary<string, string>
            {
                ["CLUSTER_NAME"] = ClusterName,
                ["PROXMOX_HOST"] = c.Host, ["PROXMOX_USER"] = c.User, ["PROXMOX_SSH_KEY"] = c.Key,
            };
            if (extra != null) foreach (var kv in extra) v[kv.Key] = kv.Value;
            var path = Path.Combine(DraftDir, "ha-entwurf.env");
            EnvFile.Write(path, Pk.SetEnvValues("", v));
            return path;
        }

        static async Task<JsonDocument> RunJson(string args, string config, int timeoutMs = 120000)
        {
            var (code, outp) = await Task.Run(() => Pk.RunQuick(args, timeoutMs, config: config));
            var start = outp.IndexOf('{');
            if (code != 0 || start < 0) throw new InvalidOperationException(Remote.FirstLine(outp) ?? "proxkube " + args + " fehlgeschlagen");
            return JsonDocument.Parse(outp.Substring(start));
        }

        static string S(JsonElement e, string n) => e.TryGetProperty(n, out var x) && x.ValueKind == JsonValueKind.String ? x.GetString() ?? "" : "";
        static bool B(JsonElement e, string n) => e.TryGetProperty(n, out var x) && x.ValueKind == JsonValueKind.True;
        static long L(JsonElement e, string n) => e.TryGetProperty(n, out var x) && x.ValueKind == JsonValueKind.Number ? x.GetInt64() : 0;
        static List<string> Strs(JsonElement e, string n) =>
            e.TryGetProperty(n, out var x) && x.ValueKind == JsonValueKind.Array ? x.EnumerateArray().Select(i => i.GetString() ?? "").ToList() : new List<string>();

        void ReadDiscovery(JsonElement d)
        {
            _pveCluster = S(d, "cluster");
            _nodes = d.GetProperty("nodes").EnumerateArray().Select(n => new Node
            {
                Name = S(n, "name"), Ip = S(n, "ip"), Online = B(n, "online"), Local = B(n, "local"),
                MemTotal = L(n, "memTotal"), MemUsed = L(n, "memUsed"), Cpus = (int)L(n, "cpus"),
            }).ToList();
            var q = d.GetProperty("quorum");
            (_quorate, _qdevice, _votes, _expected) = (B(q, "quorate"), B(q, "qdevice"), (int)L(q, "total"), (int)L(q, "expected"));
            _storages = d.TryGetProperty("storages", out var st) && st.ValueKind == JsonValueKind.Array
                ? st.EnumerateArray().Select(s => (S(s, "name"), S(s, "type"), B(s, "shared"))).ToList() : new();
            _guests = d.TryGetProperty("guests", out var g) && g.ValueKind == JsonValueKind.Array
                ? g.EnumerateArray().Select(x => new Guest { Vmid = (int)L(x, "vmid"), Name = S(x, "name"), Node = S(x, "node") }).ToList() : new();
        }

        static Report ReadReport(JsonElement r) => new()
        {
            Tolerates = B(r, "tolerates"), Summary = Lang.FromEngine(S(r, "summary")), Advice = Strs(r, "advice").Select(Lang.FromEngine).ToList(),
            Impacts = r.TryGetProperty("impacts", out var im) && im.ValueKind == JsonValueKind.Array
                ? im.EnumerateArray().Select(i => new Impact
                {
                    Host = S(i, "host"), Verdict = Lang.FromEngine(S(i, "verdict")), Lost = Strs(i, "lost").Select(Lang.FromEngine).ToList(),
                    Notes = Strs(i, "notes").Select(Lang.FromEngine).ToList(),
                    EtcdLeft = (int)L(i, "etcdLeft"), EtcdTotal = (int)L(i, "etcdTotal"),
                    ApiOk = B(i, "apiOk"), AppsOk = B(i, "appsOk"), PveQuorumOk = B(i, "pveQuorumOk"),
                }).ToList() : new(),
        };

        // ── 1 · erkennen ────────────────────────────────────────────────────

        async void Discover()
        {
            if (!AppState.Cfg.Ready) { AppState.Toast("Erst unter Einrichtung die Verbindung zum Proxmox-Host herstellen.", InfoBarSeverity.Warning); return; }
            _discover.Children.Clear();
            _discover.Children.Add(Ui.Hint("Frage den Proxmox-Cluster ab …"));
            try
            {
                using var doc = await RunJson("ha discover --json", WriteDraft());
                ReadDiscovery(doc.RootElement);
                _net = await Task.Run(HostProbe.Probe);   // Netz und belegte Adressen (ARP) des ersten Hosts
            }
            catch (Exception ex)
            {
                _discover.Children.Clear();
                _discover.Children.Add(new TextBlock { Text = "Fehler: " + ex.Message, Foreground = Res.Err, TextWrapping = TextWrapping.Wrap });
                return;
            }
            RenderDiscovery();
            SuggestAddresses();
        }

        void RenderDiscovery()
        {
            _discover.Children.Clear();
            if (_pveCluster.Length == 0)
            {
                _discover.Children.Add(new TextBlock
                {
                    Text = "Dieser Host ist in keinem Proxmox-Cluster. In der Proxmox-Oberfläche unter Rechenzentrum → Cluster → „Cluster erstellen“, " +
                           "dann auf dem zweiten Host „Cluster beitreten“ (mit der Beitritts-Information des ersten). Danach erneut „Hosts erkennen“.",
                    Foreground = Res.Warn, TextWrapping = TextWrapping.Wrap,
                });
            }
            else
            {
                var q = _quorate ? $"Quorum ok ({_votes}/{_expected} Stimmen{(_qdevice ? ", mit QDevice" : "")})" : "kein Quorum!";
                _discover.Children.Add(Ui.Strong($"Proxmox-Cluster „{_pveCluster}“ · {_nodes.Count} Hosts · {q}"));
            }
            foreach (var n in _nodes)
            {
                var row = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 10 };
                row.Children.Add(new FontIcon { Glyph = "", FontSize = 14, Foreground = n.Online ? Res.Ok : Res.Err });
                row.Children.Add(new TextBlock { Text = n.Name + (n.Local ? " (verbunden)" : ""), FontWeight = FontWeights.SemiBold, Width = 170 });
                row.Children.Add(new TextBlock { Text = n.Ip, Width = 120, Foreground = Res.TextSecondary });
                row.Children.Add(new TextBlock { Text = $"{n.FreeMiB / 1024.0:0.0} GB frei von {n.MemTotal / 1073741824.0:0.#} GB · {n.Cpus} Kerne", Foreground = n.Online ? Res.TextSecondary : Res.Err });
                _discover.Children.Add(row);
            }
            if (_storages.Count > 0)
                _discover.Children.Add(Ui.Hint("Speicher: " + string.Join(", ", _storages.Select(s => $"{s.name} ({s.type}{(s.shared ? ", gemeinsam" : "")})"))));
            if (_nodes.Count == 2 && !_qdevice)
                _discover.Children.Add(new TextBlock { Text = "Zwei Hosts ohne QDevice: fällt einer aus, verliert Proxmox das Quorum – Schritt 2 behebt das.", Foreground = Res.Warn, TextWrapping = TextWrapping.Wrap });
            var subnets = _nodes.Where(n => n.Ip.Length > 0).Select(n => string.Join(".", n.Ip.Split('.').Take(3))).Distinct().ToList();
            if (subnets.Count > 1)
                _discover.Children.Add(new TextBlock { Text = "Die Hosts liegen in verschiedenen Netzen (" + string.Join(", ", subnets) + ") – die VMs brauchen ein gemeinsames Netz (vmbr0 im selben LAN).", Foreground = Res.Err, TextWrapping = TextWrapping.Wrap });
        }

        /// <summary>Freie Adressen für VIP, Load-Balancer, Nodes und MetalLB im Netz des ersten Hosts vorschlagen.</summary>
        void SuggestAddresses()
        {
            if (_net == null || _net.BridgeCidr.Length == 0) return;
            // Vorschläge aus einem anderen Netz (z. B. vorher mit einem anderen Host verbunden) verwerfen
            var prefix = _net.Ip(0)[..^1];
            foreach (var box in new[] { _vip, _cpIp, _wIp, _lbRange })
                if (box.Text.Trim().Length > 0 && !box.Text.Trim().StartsWith(prefix)) box.Text = "";
            if (_vip.Text.Length == 0)
            {
                // VIP und die zwei Load-Balancer direkt darunter: drei freie Adressen am Stück
                var first = _net.FreeIp(190, 199, 3);
                if (first.Length > 0 && int.TryParse(first.Split('.').Last(), out var f)) _vip.Text = _net.Ip(f + 2);
            }
            if (_cpIp.Text.Length == 0) _cpIp.Text = _net.FreeIp(200, 209, 3);
            if (_wIp.Text.Length == 0) _wIp.Text = _net.FreeIp(210, 229, (int)_workers.Value);
            if (_lbRange.Text.Length == 0)
            {
                var first = _net.FreeIp(240, 250, 4);
                if (first.Length > 0 && int.TryParse(first.Split('.').Last(), out var l)) _lbRange.Text = $"{first}-{_net.Ip(l + 3)}";
            }
        }

        // ── 3 · planen ──────────────────────────────────────────────────────

        string ClusterName => _name.Text.Trim().ToLowerInvariant();
        bool HasDevice => _devIp.Text.Trim().Length > 0 && _devUser.Text.Trim().Length > 0;
        bool DeviceIsCp => HasDevice && _devCp.IsChecked == true;
        bool DeviceIsQ => HasDevice && _devQ.IsChecked == true && _nodes.Count == 2 && !_qdevice;
        int Workers => (int)(double.IsNaN(_workers.Value) ? 2 : _workers.Value);

        async void Plan()
        {
            if (_nodes.Count == 0) { AppState.Toast("Erst Schritt 1: Hosts erkennen.", InfoBarSeverity.Warning); return; }
            if (!Pk.SafeName(ClusterName) || ClusterName.Contains('.')) { AppState.Toast("Clustername nur aus Kleinbuchstaben, Ziffern und -.", InfoBarSeverity.Warning); return; }
            _plan.Children.Clear();
            _plan.Children.Add(Ui.Hint("Rechne …"));
            try
            {
                var args = $"ha suggest --json --workers {Workers} --external {(DeviceIsCp ? 1 : 0)} --cp-mem {(int)_cpMem.Value} --worker-mem {(int)_wMem.Value} --lb-mem 512 --lb-count 2" +
                           (_longhorn.IsChecked == true ? " --longhorn" : "");
                using var doc = await RunJson(args, WriteDraft());
                var p = doc.RootElement.GetProperty("placement");
                _cpNodes = Strs(p, "cpNodes");
                _lbNodes = Strs(p, "lbNodes");
                _workerNodes = Strs(p, "workerNodes");
                var problems = Strs(p, "problems").Select(Lang.FromEngine).ToList();
                var perHost = p.GetProperty("perHostMiB").EnumerateObject().ToDictionary(x => x.Name, x => x.Value.GetInt64());
                var free = p.GetProperty("freeMiB").EnumerateObject().ToDictionary(x => x.Name, x => x.Value.GetInt64());
                _planReport = ReadReport(doc.RootElement.GetProperty("report"));
                RenderPlan(perHost, free, problems);
            }
            catch (Exception ex)
            {
                _plan.Children.Clear();
                _plan.Children.Add(new TextBlock { Text = "Fehler: " + ex.Message, Foreground = Res.Err, TextWrapping = TextWrapping.Wrap });
            }
        }

        void RenderPlan(Dictionary<string, long> perHost, Dictionary<string, long> free, List<string> problems)
        {
            _plan.Children.Clear();
            foreach (var h in perHost.Keys.Union(free.Keys).OrderBy(x => x))
            {
                var vms = new List<string>();
                vms.AddRange(_lbNodes.Select((n, i) => (n, i)).Where(x => x.n == h).Select(x => x.i == 0 ? "LB" : "LB-2"));
                vms.AddRange(_cpNodes.Select((n, i) => (n, i)).Where(x => x.n == h).Select(x => $"CP-{x.i + 1}"));
                vms.AddRange(_workerNodes.Select((n, i) => (n, i)).Where(x => x.n == h).Select(x => $"Worker-{x.i + 1}"));
                var need = perHost.GetValueOrDefault(h);
                var fr = free.GetValueOrDefault(h);
                _plan.Children.Add(HostBar(h, string.Join(" · ", vms), need, fr));
            }
            if (DeviceIsCp) _plan.Children.Add(HostBar(_devIp.Text.Trim() + " (Gerät)", "CP-3 (extern)" + (DeviceIsQ ? " · QDevice" : ""), 0, 0));
            foreach (var pr in problems)
                _plan.Children.Add(new TextBlock { Text = "⚠ " + pr, Foreground = Res.Warn, TextWrapping = TextWrapping.Wrap });
            _plan.Children.Add(ImpactView(_planReport));
        }

        static UIElement HostBar(string host, string vms, long needMiB, long freeMiB)
        {
            var g = new Grid { ColumnSpacing = 10 };
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(190) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            g.Children.Add(new TextBlock { Text = host, FontWeight = FontWeights.SemiBold, VerticalAlignment = VerticalAlignment.Center });
            var bar = new StackPanel { Spacing = 2 };
            bar.Children.Add(new TextBlock { Text = vms.Length > 0 ? vms : "–", FontSize = 12 });
            if (freeMiB > 0)
                bar.Children.Add(new ProgressBar
                {
                    Maximum = Math.Max(freeMiB, needMiB), Value = needMiB, Height = 6,
                    Foreground = needMiB > freeMiB ? Res.Err : needMiB > freeMiB * 0.85 ? Res.Warn : Res.Ok,
                });
            Grid.SetColumn(bar, 1);
            g.Children.Add(bar);
            var t = new TextBlock
            {
                Text = freeMiB > 0 ? $"{needMiB / 1024.0:0.0} von {freeMiB / 1024.0:0.0} GB" : "", FontSize = 12,
                Foreground = needMiB > freeMiB && freeMiB > 0 ? Res.Err : Res.TextSecondary, VerticalAlignment = VerticalAlignment.Center,
            };
            Grid.SetColumn(t, 2);
            g.Children.Add(t);
            return g;
        }

        /// <summary>„Was passiert, wenn Host X ausfällt?“ – je Host eine Zeile mit Ampel und Erklärung.</summary>
        UIElement ImpactView(Report r, bool withDrill = false)
        {
            var sp = new StackPanel { Spacing = 6, Margin = new Thickness(0, 8, 0, 0) };
            if (r == null) return sp;
            sp.Children.Add(new TextBlock
            {
                Text = (r.Tolerates ? "✓ " : "✗ ") + r.Summary, FontWeight = FontWeights.SemiBold, TextWrapping = TextWrapping.Wrap,
                Foreground = r.Tolerates ? Res.Ok : Res.Err,
            });
            foreach (var i in r.Impacts)
            {
                var brush = i.Verdict == "ok" ? Res.Ok : i.Verdict == "degraded" ? Res.Warn : Res.Err;
                var word = i.Verdict == "ok" ? "läuft weiter" : i.Verdict == "degraded" ? "läuft eingeschränkt" : "fällt aus";
                var row = new Grid { ColumnSpacing = 10 };
                row.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
                row.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
                row.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
                row.Children.Add(new Microsoft.UI.Xaml.Shapes.Ellipse { Width = 10, Height = 10, Fill = brush, VerticalAlignment = VerticalAlignment.Top, Margin = new Thickness(0, 5, 0, 0) });
                var text = new StackPanel();
                text.Children.Add(new TextBlock
                {
                    Text = $"Fällt {i.Host} aus → Cluster {word}" + (i.EtcdTotal > 0 ? $" · etcd {i.EtcdLeft}/{i.EtcdTotal}" : ""),
                    FontWeight = FontWeights.SemiBold, TextWrapping = TextWrapping.Wrap,
                });
                if (i.Lost.Count > 0) text.Children.Add(Ui.Hint("betroffen: " + string.Join(", ", i.Lost)));
                foreach (var n in i.Notes) text.Children.Add(new TextBlock { Text = "• " + n, FontSize = 12, TextWrapping = TextWrapping.Wrap, Foreground = Res.TextSecondary });
                Grid.SetColumn(text, 1);
                row.Children.Add(text);
                if (withDrill && i.Lost.Count > 0 && !i.Host.StartsWith("extern"))
                {
                    var host = i.Host;
                    var b = Ui.Btn("Ausfallprobe", "", (_, _) => Drill(host, i.Verdict == "down"), tip: $"Cluster-VMs auf {host} hart abschalten, Ergebnis prüfen, wieder starten");
                    b.VerticalAlignment = VerticalAlignment.Top;
                    Grid.SetColumn(b, 2);
                    row.Children.Add(b);
                }
                sp.Children.Add(row);
            }
            foreach (var a in r.Advice)
                sp.Children.Add(new TextBlock { Text = "→ " + a, TextWrapping = TextWrapping.Wrap, Foreground = Res.Accent });
            return sp;
        }

        // ── 4 · einrichten ──────────────────────────────────────────────────

        /// <summary>
        /// Erste freie VMID ab start (Zehnerschritte), so dass count IDs am Stück frei sind – weder in Proxmox noch
        /// schon für eine andere Rolle dieses Plans vergeben (sonst landen z. B. Control-Planes und Load-Balancer beide bei 220).
        /// </summary>
        int FreeVmid(int start, int count, HashSet<int> reserved)
        {
            var used = _guests.Select(g => g.Vmid).ToHashSet();
            used.UnionWith(reserved);
            var n = Math.Max(1, count);
            for (var b = start; b < 9000; b += 10)
                if (Enumerable.Range(b, n).All(id => !used.Contains(id)))
                {
                    reserved.UnionWith(Enumerable.Range(b, n));
                    return b;
                }
            throw new InvalidOperationException($"Keine {n} freien VM-Nummern ab {start} gefunden.");
        }

        // ── Zurücksetzen ────────────────────────────────────────────────────

        record PveVm(int Vmid, string Name, string Node, string Status);

        /// <summary>VMs, die zu diesem Cluster gehören: exakt die Namen, die proxkube vergibt (nicht nur das Präfix –
        /// „homelab“ darf nicht die VMs von „homelab-ha“ erwischen).</summary>
        static List<PveVm> ClusterVms(string json, string cluster)
        {
            var re = new System.Text.RegularExpressions.Regex("^" + System.Text.RegularExpressions.Regex.Escape(cluster) + "-(cp-\\d+|worker-\\d+|lb(-\\d+)?|ext-cp-\\d+)$");
            using var doc = JsonDocument.Parse(json);
            var list = new List<PveVm>();
            foreach (var x in doc.RootElement.EnumerateArray())
            {
                if (S(x, "type") != "qemu" || L(x, "template") == 1) continue;
                var name = S(x, "name");
                var node = S(x, "node");
                if (!re.IsMatch(name) || !System.Text.RegularExpressions.Regex.IsMatch(node, "^[A-Za-z0-9.-]+$")) continue;
                list.Add(new PveVm((int)L(x, "vmid"), name, node, S(x, "status")));
            }
            return list.OrderBy(v => v.Node).ThenBy(v => v.Vmid).ToList();
        }

        async void Reset()
        {
            var cluster = ClusterName;
            if (!Pk.SafeName(cluster)) { AppState.Toast("Erst oben den Clusternamen eintragen.", InfoBarSeverity.Warning); return; }
            List<PveVm> vms;
            try
            {
                var json = await Task.Run(() => Remote.Text("pvesh get /cluster/resources --type vm --output-format json", 30000));
                vms = ClusterVms(json, cluster);
            }
            catch (Exception ex) { AppState.Toast("VMs ließen sich nicht abfragen: " + ex.Message, InfoBarSeverity.Error); return; }

            var home = Environment.GetFolderPath(Environment.SpecialFolder.UserProfile);
            var env = Path.Combine(Config.ClustersDir, cluster + ".env");
            var files = new[]
            {
                env,
                Path.Combine(Config.ClustersDir, "." + cluster + ".env.pkgo-install-state.json"),
                Path.Combine(home, ".kube", "config-" + cluster),
                Path.Combine(home, ".k8s-cluster-logs", cluster + "-inventory.yaml"),
            }.Where(File.Exists).ToList();
            if (vms.Count == 0 && files.Count == 0) { AppState.Toast($"Zu „{cluster}“ gibt es nichts zu löschen.", InfoBarSeverity.Informational); return; }

            var msg = new StringBuilder();
            msg.Append(vms.Count > 0
                ? $"Diese {vms.Count} VMs werden gestoppt und mit ihren Platten gelöscht:\n" + string.Join("\n", vms.Select(v => $"• {v.Vmid} {v.Name} auf {v.Node}"))
                : "Keine VMs gefunden.");
            if (files.Count > 0) msg.Append("\n\nDazu auf diesem PC:\n" + string.Join("\n", files.Select(f => "• " + Path.GetFileName(f))));
            msg.Append("\n\nDas lässt sich nicht rückgängig machen.");
            if (!await Confirm($"„{cluster}“ vollständig löschen", msg.ToString(), "Löschen", cluster)) return;

            var step = new Step($"VMs von {cluster} löschen", async (log, ct) =>
            {
                var failed = new List<string>();
                foreach (var v in vms)
                {
                    ct.ThrowIfCancellationRequested();
                    log($"- {v.Name} ({v.Vmid}) auf {v.Node}: stoppen und löschen …");
                    try
                    {
                        await Task.Run(() => Remote.Text(
                            $"pvesh create /nodes/{v.Node}/qemu/{v.Vmid}/status/stop --timeout 60 >/dev/null 2>&1; " +
                            $"pvesh delete /nodes/{v.Node}/qemu/{v.Vmid} --purge 1 --destroy-unreferenced-disks 1", 300000), ct);
                        log($"  ✓ {v.Name} gelöscht");
                    }
                    catch (Exception ex)
                    {
                        log($"  ✗ {v.Name}: {ex.Message}");
                        failed.Add(v.Name);
                    }
                }
                if (failed.Count > 0) throw new InvalidOperationException("Nicht gelöscht: " + string.Join(", ", failed));
            });
            RunSteps($"„{cluster}“ löschen", new List<Step> { step }, ok =>
            {
                foreach (var f in files)
                {
                    try { File.Delete(f); Output.AppendLine("- entfernt: " + f); }
                    catch (Exception ex) { Output.AppendLine($"- {f} nicht entfernt: {ex.Message}"); }
                }
                if (string.Equals(AppState.Cfg.ActiveConfig, env, StringComparison.OrdinalIgnoreCase))
                {
                    var other = Directory.Exists(Config.ClustersDir) ? Directory.GetFiles(Config.ClustersDir, "*.env").FirstOrDefault() : null;
                    if (other != null) AppState.Cfg.ActiveConfig = other;
                    AppState.SaveConfig();
                }
                _status.Children.Clear();
                AppState.RefreshSnapshot();
                AppState.Toast(ok ? $"„{cluster}“ ist gelöscht – du kannst neu einrichten." : "Nicht alles ließ sich löschen – Details in der Ausgabe.",
                    ok ? InfoBarSeverity.Success : InfoBarSeverity.Warning);
            });
        }

        static bool ValidIp(string s) => System.Net.IPAddress.TryParse(s.Trim(), out var a) && a.AddressFamily == System.Net.Sockets.AddressFamily.InterNetwork;

        async void Create()
        {
            if (_planReport == null || _cpNodes.Count == 0) { AppState.Toast("Erst Schritt 3: Plan berechnen.", InfoBarSeverity.Warning); return; }
            foreach (var (box, what) in new[] { (_vip, "API-Adresse"), (_cpIp, "Control-Plane-IP"), (_wIp, "Worker-IP") })
                if (!ValidIp(box.Text)) { AppState.Toast(what + " fehlt oder ist ungültig.", InfoBarSeverity.Warning); return; }
            if (HasDevice && !ValidIp(_devIp.Text)) { AppState.Toast("IP des Geräts ist ungültig.", InfoBarSeverity.Warning); return; }
            var path = Path.Combine(Config.ClustersDir, ClusterName + ".env");
            // Nach einem abgebrochenen Versuch neu starten dürfen (der Installer räumt seine VMs beim Abbruch selbst weg)
            if (File.Exists(path) && !await Confirm("Konfiguration ersetzen",
                    $"Eine Konfiguration „{ClusterName}“ gibt es schon (z. B. von einem abgebrochenen Versuch). Ersetzen und neu einrichten?", "Ersetzen"))
                return;

            var msg = new StringBuilder($"Cluster „{ClusterName}“ über {string.Join(", ", _cpNodes.Union(_workerNodes).Distinct())}:\n" +
                                        $"• {_cpNodes.Count} Control-Planes{(DeviceIsCp ? " + 1 auf dem Gerät" : "")}, {Workers} Worker, 2 Load-Balancer mit VIP {_vip.Text.Trim()}\n");
            if (DeviceIsQ) msg.Append($"• QDevice auf {_devIp.Text.Trim()} (dritte Stimme für Proxmox)\n");
            if (_longhorn.IsChecked == true) msg.Append("• Longhorn mit gespiegelten Volumes\n");
            msg.Append("\n" + (_planReport.Tolerates ? "✓ " : "⚠ ") + _planReport.Summary + "\n\nDauer ca. 30–60 Minuten.");
            if (!await Confirm("Hochverfügbaren Cluster einrichten", msg.ToString(), "Einrichten")) return;

            Output.Clear();
            Output.AppendLine(">>> Proxmox-API-Token für proxkube anlegen …");
            (string id, string secret)? token = null;
            var cluster = ClusterName;   // Textfeld nur im UI-Thread lesen – im Task.Run gäbe es eine COMException
            try { token = await Task.Run(() => HostProbe.CreateApiToken(cluster)); }
            catch (Exception ex) { Output.AppendLine($"Hinweis: {ex.GetType().Name}: {ex.Message}"); }
            if (token == null) { AppState.Toast("Der Proxmox-API-Token ließ sich nicht anlegen – ohne ihn kann proxkube keine VMs anlegen.", InfoBarSeverity.Error); return; }

            try { path = WriteEnv(path, token.Value); }
            catch (Exception ex) { AppState.Toast("Konfiguration konnte nicht geschrieben werden: " + ex.Message, InfoBarSeverity.Error); return; }
            AppState.Cfg.ActiveConfig = path;
            AppState.SaveConfig();

            var steps = new List<Step>();
            if (DeviceIsQ)
                steps.Add(Pk.JobStep("QDevice einrichten", "ha", $"ha qdevice --host {_devIp.Text.Trim()} --user {_devUser.Text.Trim()}"));
            steps.Add(Pk.JobStep("Cluster installieren", "install", "install"));
            if (DeviceIsCp)
                steps.Add(Pk.JobStep("Dritte Control-Plane aufnehmen", "ha",
                    $"node-join --host {_devIp.Text.Trim()} --user {_devUser.Text.Trim()} --name {ClusterName}-ext-cp-1 --control-plane"));
            var addons = new List<string> { "metrics-server", "traefik", "homepage", _longhorn.IsChecked == true ? "longhorn" : "local-path" };
            if (_metallb.IsChecked == true && _lbRange.Text.Trim().Length > 0) addons.Add("metallb");
            steps.AddRange(AddonSteps(addons));
            steps.Add(Pk.JobStep("Ausfallsicherheit prüfen", "ha", "ha check"));
            UseInstallView();
            RunSteps("Hochverfügbarer Cluster " + ClusterName, steps, ok =>
            {
                AppState.RefreshSnapshot();
                AppState.Toast(ok ? $"Cluster „{ClusterName}“ läuft – unten „Jetzt prüfen“ zeigt die Ausfallsicherheit." : "Die Einrichtung ist nicht durchgelaufen – Details in der Ausgabe.",
                    ok ? InfoBarSeverity.Success : InfoBarSeverity.Error);
                if (ok) Status();
            });
        }

        string WriteEnv(string path, (string id, string secret) token)
        {
            var c = AppState.Cfg;
            var tpl = Path.Combine(AppContext.BaseDirectory, "Assets", "proxkube.env.example");
            if (!File.Exists(tpl)) throw new InvalidOperationException("Vorlage fehlt in der Installation.");
            var local = _nodes.FirstOrDefault(n => n.Local) ?? _nodes.First();
            var cps = _cpNodes.Count;
            var reserved = new HashSet<int>();
            var cpVmid = FreeVmid(200, cps, reserved);
            var wVmid = FreeVmid(cpVmid + 10, Workers, reserved);
            var lbVmid = FreeVmid(190, 2, reserved);
            var vip = _vip.Text.Trim();
            var lb1 = OffsetIp(vip, 1);
            var lb2 = OffsetIp(vip, 2);
            var storage = _storages.FirstOrDefault(s => s.type is "lvmthin" or "zfspool").name ?? _storages.FirstOrDefault().name ?? "local-lvm";
            var v = new Dictionary<string, string>
            {
                ["CLUSTER_NAME"] = ClusterName,
                ["KUBECONFIG_LOCAL"] = "$HOME/.kube/config-" + ClusterName,
                ["PROXMOX_HOST"] = c.Host, ["PROXMOX_USER"] = c.User,
                ["PROXMOX_SSH_KEY"] = c.Key, ["TEMPLATE_SSH_KEY_FILE"] = c.Key + ".pub",
                ["PROXMOX_API_TOKEN_ID"] = token.id, ["PROXMOX_API_TOKEN_SECRET"] = token.secret, ["PROXMOX_API_INSECURE_TLS"] = "true",   // Proxmox nutzt ein selbstsigniertes Zertifikat
                ["PROXMOX_NODE"] = local.Name,
                ["PROXMOX_NODES"] = string.Join(",", _nodes.Where(n => n.Online).Select(n => n.Name)),
                ["PROXMOX_STORAGE"] = storage,
                ["CP_COUNT"] = cps.ToString(), ["CP_VMID_START"] = cpVmid.ToString(), ["CP_MEMORY"] = ((int)_cpMem.Value).ToString(), ["CP_CORES"] = "2",
                ["CP_IP_START"] = _cpIp.Text.Trim(), ["CP_PVE_NODES"] = string.Join(",", _cpNodes),
                ["WORKER_COUNT"] = Workers.ToString(), ["WORKER_VMID_START"] = wVmid.ToString(), ["WORKER_MEMORY"] = ((int)_wMem.Value).ToString(),
                ["WORKER_IP_START"] = _wIp.Text.Trim(), ["WORKER_PVE_NODES"] = string.Join(",", _workerNodes),
                ["LB_ENABLED"] = "true", ["LB_COUNT"] = "2", ["LB_VIP"] = vip, ["LB_IP"] = lb1, ["LB2_IP"] = lb2,
                ["LB_VMID"] = (lbVmid + 1).ToString(), ["LB2_VMID"] = lbVmid.ToString(), ["LB_MEMORY"] = "512", ["LB_CORES"] = "1",
                ["LB_PVE_NODES"] = string.Join(",", _lbNodes),
                ["TRAEFIK_REPLICAS"] = "2",
                ["ADDON_METRICS_SERVER"] = "true", ["ADDON_HOMEPAGE"] = "true", ["ADDON_TRAEFIK"] = "true",
            };
            if (DeviceIsCp) v["CP_EXTERNAL_IPS"] = _devIp.Text.Trim();
            if (_longhorn.IsChecked == true)
            {
                v["ADDON_LONGHORN"] = "true";
                v["LONGHORN_REPLICA_COUNT"] = Math.Min(3, Math.Max(2, _workerNodes.Distinct().Count())).ToString();
                v["ADDON_LOCAL_PATH"] = "false";
            }
            else v["ADDON_LOCAL_PATH"] = "true";
            if (_metallb.IsChecked == true && _lbRange.Text.Trim().Length > 0)
            {
                v["ADDON_METALLB"] = "true";
                v["METALLB_IP_RANGE"] = _lbRange.Text.Trim();
            }
            Directory.CreateDirectory(Config.ClustersDir);
            EnvFile.Write(path, Pk.SetEnvValues(File.ReadAllText(tpl), v));
            return path;
        }

        /// <summary>Adresse n Stellen unter ip (VIP .198 → LBs .197/.196).</summary>
        static string OffsetIp(string ip, int below)
        {
            var p = ip.Split('.');
            return p.Length == 4 && int.TryParse(p[3], out var l) && l - below > 0 ? $"{p[0]}.{p[1]}.{p[2]}.{l - below}" : ip;
        }

        // ── laufender Cluster ───────────────────────────────────────────────

        async void Status()
        {
            if (!AppState.Cfg.HasConfig) { AppState.Toast("Kein aktiver Cluster.", InfoBarSeverity.Warning); return; }
            _status.Children.Clear();
            _status.Children.Add(Ui.Hint("Prüfe, wo die VMs laufen und was ein Ausfall bedeuten würde …"));
            try
            {
                using var doc = await RunJson("ha status --json", AppState.Cfg.ActiveConfig);
                _status.Children.Clear();
                _status.Children.Add(Ui.Hint("Cluster: " + Path.GetFileNameWithoutExtension(AppState.Cfg.ActiveConfig)));
                _status.Children.Add(ImpactView(ReadReport(doc.RootElement), withDrill: true));
            }
            catch (Exception ex)
            {
                _status.Children.Clear();
                _status.Children.Add(new TextBlock { Text = "Fehler: " + ex.Message, Foreground = Res.Err, TextWrapping = TextWrapping.Wrap });
            }
        }

        async void Drill(string host, bool fatal)
        {
            var msg = $"Alle Cluster-VMs auf {host} werden hart abgeschaltet (wie ein Stromausfall). proxkube prüft, ob die Kubernetes-API weiter antwortet, " +
                      "und startet die VMs danach wieder.\n\nApps auf diesem Host sind für einige Minuten weg, bis Kubernetes sie umzieht.";
            if (fatal) msg += "\n\nAchtung: Laut Analyse übersteht der Cluster diesen Ausfall NICHT – die Steuerung steht dann, bis die VMs wieder laufen.";
            if (!await Confirm("Ausfallprobe " + host, msg, "Ausfallprobe starten", fatal ? host : null)) return;
            RunSteps("Ausfallprobe " + host, new List<Step> { Pk.JobStep("Ausfallprobe " + host, "ha", $"ha test --node {host}" + (fatal ? " --yes" : "")) },
                _ => Status());
        }
    }
}
