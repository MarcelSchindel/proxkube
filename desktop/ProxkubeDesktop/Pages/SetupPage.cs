using System.Text;
using System.Text.Json;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>
    /// Einrichtungsassistent: vom leeren Proxmox bis zum laufenden Cluster – Host verbinden, Host analysieren, Größe
    /// vorschlagen (passend zu dem, was neben den anderen Gästen frei ist), Konfiguration schreiben, installieren und ein
    /// Paket aus dem App-Katalog dazu. Außerdem die Spielwiese: ein zweiter, kleiner Test-Cluster zum gefahrlosen Ausprobieren.
    /// </summary>
    public sealed class SetupPage : ActionPage
    {
        protected override bool TwoColumns => false;

        public const string PlaygroundName = "spielwiese";
        static string PlaygroundEnv => Path.Combine(Config.ClustersDir, PlaygroundName + ".env");

        HostProbe.Facts _facts;
        HostProbe.Plan _plan;
        List<(string name, string label, List<string> items)> _bundles = new();
        Dictionary<string, (string label, long mem)> _catalog = new();

        // 1 · verbinden
        readonly TextBox _host = Ui.Input("Proxmox-Host", "", "IP oder Name, z. B. 192.168.1.10", 240);
        readonly TextBox _user = Ui.Input("Benutzer", "root", "", 120);
        readonly TextBlock _connState = new() { TextWrapping = TextWrapping.Wrap };
        // 2 · Host
        readonly StackPanel _hostInfo = new() { Spacing = 4 };
        // 3 · Cluster
        readonly TextBox _name = Ui.Input("Name", "homelab", "", 160);
        readonly NumberBox _cpMem = Ui.Number("RAM Node (MB)", 4096, 2048, 65536, 150);
        readonly NumberBox _cpCores = Ui.Number("vCPU", 2, 1, 32, 110);
        readonly NumberBox _workers = Ui.Number("Worker", 0, 0, 5, 110);
        readonly NumberBox _wMem = Ui.Number("RAM Worker (MB)", 4096, 2048, 65536, 150);
        readonly ComboBox _storage = Ui.Combo("Speicher", Array.Empty<string>(), 0, 200);
        readonly TextBox _ip = Ui.Input("IP des ersten Nodes", "", "leer = automatisch (.200)", 180);
        readonly ComboBox _bundle = Ui.Combo("Apps dazu", new[] { "Nur die Basis (Traefik, Speicher, Homepage)" }, 0, 330);
        readonly TextBlock _fit = new() { TextWrapping = TextWrapping.Wrap };
        // Spielwiese
        readonly TextBlock _pgState = new() { TextWrapping = TextWrapping.Wrap };
        readonly StackPanel _pgButtons = new() { Orientation = Orientation.Horizontal, Spacing = 8 };

        public SetupPage() : base("Einrichtung", "In vier Schritten vom leeren Proxmox zum laufenden Cluster – mit Größen, die zu deinem Host passen.")
        {
            Add(Ui.Card("1 · Proxmox verbinden",
                "Die App meldet sich per SSH-Schlüssel am Host an. Der Schlüssel wird einmal mit dem root-Passwort hinterlegt.",
                Ui.Inline(_host, _user),
                Ui.Row(
                    Act("Schlüssel erzeugen", "", CreateKey),
                    Ui.Btn("Schlüssel hinterlegen (Passwort)", "", (_, _) => CopyKey(), tip: "Öffnet ein Terminal und fragt einmal nach dem root-Passwort"),
                    Act("Verbindung testen", "", TestConnection, accent: true)),
                _connState,
                Ui.Btn("Noch keinen eigenen Server? Einen bei Hetzner nutzen", "\uE753", (_, _) => AppState.Window?.Navigate("hetzner"))));

            Add(Ui.Card("2 · Host prüfen", "Liest RAM, Kerne, Speicher, Netz und die vorhandenen VMs/Container – daraus kommt der Größenvorschlag.",
                Act("Host analysieren", "", Analyze, accent: true), _hostInfo));

            foreach (var nb in new[] { _cpMem, _cpCores, _workers, _wMem }) nb.ValueChanged += (_, _) => UpdateFit();
            _bundle.SelectionChanged += (_, _) => UpdateFit();
            Add(Ui.Card("3 · Cluster festlegen", "Vorschlag aus Schritt 2 – anpassen geht jederzeit, später auch unter Konfiguration.",
                Ui.Inline(_name, _storage, _ip),
                Ui.Inline(_cpMem, _cpCores, _workers, _wMem),
                _bundle, _fit,
                Ui.Btn("Mehrere Proxmox-Hosts? Zum Hochverfügbarkeits-Assistenten", "\uE8F1", (_, _) => AppState.Window?.Navigate("ha"))));

            Add(Ui.Card("4 · Einrichten",
                "Schreibt die Konfiguration, legt die VMs an, installiert Kubernetes (ca. 15–25 Minuten) und danach die gewählten Apps. " +
                "Läuft im Hintergrund weiter, auch wenn die App geschlossen wird.",
                Act("Cluster einrichten", "", Create, accent: true)));

            Add(Ui.Card("Spielwiese",
                "Ein zweiter, kleiner Test-Cluster (1 Node, 2 vCPU, 3 GB) neben dem echten – zum gefahrlosen Ausprobieren neuer Add-ons und Apps. " +
                "Ohne Domain und DNS-Einträge. Ein Klick baut ihn wieder ab. Vorher wird geprüft, ob der Host genug RAM frei hat.",
                _pgState, _pgButtons));
        }

        public override void Shown()
        {
            base.Shown();
            var c = AppState.Cfg;
            if (_host.Text.Length == 0) _host.Text = c.Host;
            if (c.User.Length > 0) _user.Text = c.User;
            UpdateConnState();
            UpdatePlayground();
            if (_catalog.Count == 0) LoadCatalog();
        }

        // ── 1 · verbinden ───────────────────────────────────────────────────────

        bool SaveHost()
        {
            var c = AppState.Cfg;
            var host = _host.Text.Trim();
            var user = _user.Text.Trim();
            if (host.Length == 0 || host.Contains(' ') || host.Contains('@')) { AppState.Toast("Host bitte ohne Benutzer und Leerzeichen eintragen.", InfoBarSeverity.Warning); return false; }
            if (!Pk.SafeName(user)) { AppState.Toast("Ungültiger Benutzername.", InfoBarSeverity.Warning); return false; }
            if (c.Host != host || c.User != user)
            {
                c.Host = host;
                c.User = user;
                AppState.SaveConfig();
            }
            return true;
        }

        void UpdateConnState()
        {
            var c = AppState.Cfg;
            (_connState.Text, _connState.Foreground) =
                !c.HasKey ? ("Noch kein SSH-Schlüssel – „Schlüssel erzeugen“.", Res.Warn) :
                !c.HasHost ? ("Host eintragen, dann „Schlüssel hinterlegen“ und „Verbindung testen“.", Res.Warn) :
                c.SetupDone ? ($"✓ Verbunden mit {c.Target}.", Res.Ok) :
                ("Schlüssel vorhanden. Jetzt „Schlüssel hinterlegen“ (einmalig) und „Verbindung testen“.", Res.TextSecondary);
        }

        void CreateKey()
        {
            var c = AppState.Cfg;
            if (c.HasKey) { AppState.Toast("Es gibt schon einen Schlüssel: " + c.Key, InfoBarSeverity.Informational); UpdateConnState(); return; }
            try { Directory.CreateDirectory(Path.GetDirectoryName(c.Key)!); }
            catch (Exception ex) { AppState.Toast("Ordner konnte nicht angelegt werden: " + ex.Message, InfoBarSeverity.Error); return; }
            var step = new Step("SSH-Schlüssel erzeugen", Tools.SshExe("ssh-keygen"),
                new List<string> { "-t", "ed25519", "-N", "", "-C", "proxkube-desktop", "-f", c.Key }) { Utf8 = false };
            step.OnDone = _ => { AppState.SaveConfig(); UpdateConnState(); return File.Exists(c.Key); };
            if (AppState.Main.Busy) { AppState.Toast("Es läuft gerade noch eine andere Aktion.", InfoBarSeverity.Warning); return; }
            Output.Clear();
            AppState.Main.Console = Output.AppendLine;
            AppState.Main.Start(new List<Step> { step }, (ok, _) => AppState.Toast(ok ? "Schlüssel erzeugt." : "Schlüssel konnte nicht erzeugt werden.",
                ok ? InfoBarSeverity.Success : InfoBarSeverity.Error));
        }

        void CopyKey()
        {
            if (!SaveHost()) return;
            var c = AppState.Cfg;
            var pub = Tools.PublicKey(c);
            if (pub == null) { AppState.Toast("Erst den Schlüssel erzeugen.", InfoBarSeverity.Warning); return; }
            Tools.OpenTerminal(c, Tools.SetupCommand(pub) + " && echo Schluessel hinterlegt - Fenster kann geschlossen werden && sleep 5", "Schlüssel übertragen");
            AppState.Toast("Im Terminal das root-Passwort eingeben, danach „Verbindung testen“.", InfoBarSeverity.Informational);
        }

        async void TestConnection()
        {
            if (!SaveHost()) return;
            Output.Clear();
            Output.AppendLine(">>> Verbindung testen: " + AppState.Cfg.Target);
            if (await AppState.TestConnection(Output.AppendLine))
            {
                AppState.Cfg.SetupDone = true;
                AppState.SaveConfig();
                Output.AppendLine("[OK] Verbunden – weiter mit „Host analysieren“.");
            }
            UpdateConnState();
        }

        // ── 2 · Host ────────────────────────────────────────────────────────────

        async void Analyze()
        {
            if (!AppState.Cfg.Ready) { AppState.Toast("Erst Schritt 1: Host und Schlüssel.", InfoBarSeverity.Warning); return; }
            _hostInfo.Children.Clear();
            _hostInfo.Children.Add(Ui.Hint("Frage den Host ab …"));
            try
            {
                _facts = await Task.Run(HostProbe.Probe);
            }
            catch (Exception ex)
            {
                _hostInfo.Children.Clear();
                _hostInfo.Children.Add(new TextBlock { Text = "Fehler: " + ex.Message, Foreground = Res.Err, TextWrapping = TextWrapping.Wrap });
                return;
            }
            _plan = HostProbe.Recommend(_facts);
            RenderHost();
            ApplyPlan();
            UpdatePlayground();
        }

        void RenderHost()
        {
            var f = _facts;
            _hostInfo.Children.Clear();
            _hostInfo.Children.Add(Ui.Strong($"{f.Node}: {f.TotalMiB / 1024.0:0.0} GB RAM, davon {f.AvailMiB / 1024.0:0.0} GB frei · {f.Cores} Kerne"));
            var running = f.Guests.Where(g => g.Status == "running").ToList();
            if (f.Guests.Count > 0)
                _hostInfo.Children.Add(Ui.Hint("Gäste: " + string.Join(", ", f.Guests.Select(g =>
                    $"{g.Name} ({g.Kind} {g.Id}{(g.MemMiB > 0 ? $", {g.MemMiB / 1024.0:0.#} GB" : "")}{(g.Status == "running" ? "" : ", aus")})"))));
            if (f.Storages.Count > 0)
                _hostInfo.Children.Add(Ui.Hint("Speicher: " + string.Join(", ", f.Storages.Select(s => $"{s.Name} ({s.Type}, {s.AvailBytes / 1073741824.0:0} GB frei)"))));
            _hostInfo.Children.Add(Ui.Hint($"Netz: vmbr0 {(f.BridgeCidr.Length > 0 ? f.BridgeCidr : "nicht gefunden")}, Gateway {f.Gateway}"));
            _hostInfo.Children.Add(new TextBlock
            {
                Text = "Vorschlag: " + _plan.Note, TextWrapping = TextWrapping.Wrap, Margin = new Thickness(0, 6, 0, 0),
                Foreground = f.UsableMiB < 3072 ? Res.Err : Res.Ok,
            });
            if (running.Count > 0 && f.UsableMiB < 6144)
                _hostInfo.Children.Add(Ui.Hint("Tipp: Jede laufende VM belegt RAM fest. Was nicht immer laufen muss, kann in Proxmox gestoppt oder verkleinert werden."));
        }

        void ApplyPlan()
        {
            if (_facts == null || _plan == null) return;
            _cpMem.Value = _plan.CpMemory;
            _cpCores.Value = _plan.CpCores;
            _workers.Value = _plan.Workers;
            _wMem.Value = _plan.Workers > 0 ? _plan.WorkerMemory : 4096;
            _storage.Items.Clear();
            foreach (var s in _facts.Storages.OrderByDescending(s => s == _facts.BestStorage)) _storage.Items.Add(s.Name);
            if (_storage.Items.Count > 0) _storage.SelectedIndex = 0;
            var vmid = _facts.FreeVmid(200, 1);
            _ip.Text = _facts.FreeIp(200, 239, 1 + _plan.Workers);
            if (_ip.Text.Length == 0) _ip.PlaceholderText = "leer = automatisch";
            ToolTipService.SetToolTip(_ip, $"Freie Adresse laut Host (ARP). Die VMs bekommen VMID ab {vmid}.");
            var existing = Pk.FindConfigs().Select(p => Path.GetFileNameWithoutExtension(p)).ToHashSet();
            if (existing.Contains(_name.Text.Trim()))
            {
                var n = 2;
                while (existing.Contains("homelab" + n)) n++;
                _name.Text = "homelab" + n;
            }
            UpdateFit();
        }

        // ── 3 · Pakete / Passt es? ──────────────────────────────────────────────

        async void LoadCatalog()
        {
            if (!Pk.EngineOk) return;
            var (code, json) = await Task.Run(() => Pk.RunQuick("app-catalog", 30000, withConfig: false));
            var start = json.IndexOf('{');
            if (code != 0 || start < 0) return;
            try
            {
                using var doc = JsonDocument.Parse(json.Substring(start));
                foreach (var a in doc.RootElement.GetProperty("apps").EnumerateArray())
                    _catalog[a.GetProperty("name").GetString() ?? ""] = (a.GetProperty("label").GetString() ?? "", a.GetProperty("memMiB").GetInt64());
                _bundles = doc.RootElement.GetProperty("bundles").EnumerateArray().Select(b => (
                    b.GetProperty("name").GetString() ?? "", b.GetProperty("label").GetString() ?? "",
                    b.GetProperty("items").EnumerateArray().Select(i => i.GetString() ?? "").ToList())).ToList();
            }
            catch (JsonException) { return; }
            _bundle.Items.Clear();
            _bundle.Items.Add("Nur die Basis (Traefik, Speicher, Homepage)");
            foreach (var b in _bundles) _bundle.Items.Add($"Paket {b.label}: {string.Join(", ", b.items.Select(Label))}");
            _bundle.SelectedIndex = _bundles.FindIndex(b => b.name == "homelab-basis") + 1;
            UpdateFit();
        }

        string Label(string item) => _catalog.TryGetValue(item, out var c) ? c.label : AddonOf(item)?.Label ?? item;

        static AddonRow AddonOf(string name) => Pk.Catalog().FirstOrDefault(a => a.Name == name);

        long MemOf(string item) =>
            _catalog.TryGetValue(item, out var c) && c.mem > 0 ? c.mem :
            AddonGraph.Cached != null && AddonGraph.Cached.TryGetValue(item, out var i) ? i.MemMiB :
            item switch { "homepage" => 150, "uptime-kuma" => 200, "gitea" => 600, "woodpecker" => 300, "harbor" => 1100, _ => 250 };

        List<string> BundleItems => _bundle.SelectedIndex > 0 && _bundle.SelectedIndex - 1 < _bundles.Count
            ? _bundles[_bundle.SelectedIndex - 1].items.Where(i => i != "homepage").ToList()   // Homepage kommt mit der Basis
            : new List<string>();

        int Workers => (int)(double.IsNaN(_workers.Value) ? 0 : _workers.Value);

        void UpdateFit()
        {
            var cp = (int)(double.IsNaN(_cpMem.Value) ? 0 : _cpMem.Value);
            var wm = (int)(double.IsNaN(_wMem.Value) ? 0 : _wMem.Value);
            _wMem.IsEnabled = Workers > 0;
            var plan = new HostProbe.Plan(cp, 0, Workers, wm, 0, "");
            var need = BundleItems.Sum(MemOf);
            var lines = new List<string>();
            var ok = true;
            if (_facts != null)
            {
                var usable = _facts.UsableMiB;
                var host = $"VMs zusammen {plan.TotalMiB / 1024.0:0.0} GB, auf dem Host frei {usable / 1024.0:0.0} GB";
                if (plan.TotalMiB > usable) { lines.Add("✗ " + host + " – zu groß, der Host würde auslagern oder VMs beenden."); ok = false; }
                else lines.Add("✓ " + host + ".");
            }
            var apps = $"für Apps bleiben ca. {plan.AppsMiB / 1024.0:0.0} GB" + (need > 0 ? $", das Paket braucht ca. {need / 1024.0:0.0} GB" : "");
            if (need + 300 > plan.AppsMiB) { lines.Add("✗ Im Cluster " + apps + " – lieber ein kleineres Paket oder mehr RAM."); ok = false; }
            else lines.Add("✓ Im Cluster " + apps + ".");
            _fit.Text = string.Join("\n", lines);
            _fit.Foreground = ok ? Res.Ok : Res.Warn;
        }

        // ── 4 · Einrichten ──────────────────────────────────────────────────────

        /// <summary>Konfiguration aus der Vorlage mit den Werten des Assistenten.</summary>
        string WriteEnv(string name, int cpMem, int cpCores, int workers, int wMem, int wCores, string ip, string disk, int vmidFrom,
                        (string id, string secret)? token = null)
        {
            var c = AppState.Cfg;
            var tplFile = Path.Combine(AppContext.BaseDirectory, "Assets", "proxkube.env.example");
            if (!File.Exists(tplFile)) throw new InvalidOperationException("Vorlage fehlt in der Installation.");
            var vmid = _facts?.FreeVmid(vmidFrom, 1) ?? vmidFrom;
            var wVmid = _facts?.FreeVmid(vmid + 10, Math.Max(1, workers)) ?? vmid + 10;
            var values = new Dictionary<string, string>
            {
                ["CLUSTER_NAME"] = name,
                ["KUBECONFIG_LOCAL"] = "$HOME/.kube/config-" + name,
                ["PROXMOX_HOST"] = c.Host, ["PROXMOX_USER"] = c.User,
                ["PROXMOX_SSH_KEY"] = c.Key, ["TEMPLATE_SSH_KEY_FILE"] = c.Key + ".pub",
                ["CP_COUNT"] = "1", ["CP_VMID_START"] = vmid.ToString(), ["CP_CORES"] = cpCores.ToString(), ["CP_MEMORY"] = cpMem.ToString(), ["CP_DISK"] = disk,
                ["WORKER_COUNT"] = workers.ToString(), ["WORKER_VMID_START"] = wVmid.ToString(),
                ["WORKER_CORES"] = Math.Max(1, wCores).ToString(), ["WORKER_MEMORY"] = Math.Max(2048, wMem).ToString(), ["WORKER_DISK"] = disk,
                ["ADDON_LOCAL_PATH"] = "true", ["ADDON_METRICS_SERVER"] = "true", ["ADDON_HOMEPAGE"] = "true", ["ADDON_TRAEFIK"] = "true",
            };
            if (_facts != null)
            {
                if (_facts.Node.Length > 0) values["PROXMOX_NODE"] = _facts.Node;
                if (_storage.SelectedItem is string st) values["PROXMOX_STORAGE"] = st;
                else if (_facts.BestStorage is { } bs) values["PROXMOX_STORAGE"] = bs.Name;
            }
            if (token is { } t)
            {
                values["PROXMOX_API_TOKEN_ID"] = t.id;
                values["PROXMOX_API_TOKEN_SECRET"] = t.secret;
                values["PROXMOX_API_INSECURE_TLS"] = "true";   // selbstsigniertes Proxmox-Zertifikat
            }
            if (ip.Length > 0)
            {
                values["CP_IP_START"] = ip;
                if (workers > 0 && _facts != null && int.TryParse(ip.Split('.').Last(), out var last)) values["WORKER_IP_START"] = _facts.Ip(last + 1);
            }
            var path = Path.Combine(Config.ClustersDir, name + ".env");
            Directory.CreateDirectory(Config.ClustersDir);
            EnvFile.Write(path, Pk.SetEnvValues(File.ReadAllText(tplFile), values));
            return path;
        }

        async void Create()
        {
            if (!AppState.Cfg.Ready || !AppState.Cfg.SetupDone) { AppState.Toast("Erst Schritt 1: Verbindung zum Host.", InfoBarSeverity.Warning); return; }
            if (_facts == null) { AppState.Toast("Erst Schritt 2: Host analysieren.", InfoBarSeverity.Warning); return; }
            if (_facts.BridgeCidr.Length == 0) { AppState.Toast("Auf diesem Host fehlt die Netzwerkbrücke vmbr0. Für einen Hetzner-Server die Seite „Hetzner“ verwenden.", InfoBarSeverity.Warning); return; }
            var name = _name.Text.Trim().ToLowerInvariant();
            if (!Pk.SafeName(name) || name.Contains('.') || name == PlaygroundName) { AppState.Toast("Name nur aus Kleinbuchstaben, Ziffern und - (nicht „spielwiese“).", InfoBarSeverity.Warning); return; }
            var path = Path.Combine(Config.ClustersDir, name + ".env");
            if (File.Exists(path)) { AppState.Toast($"Eine Konfiguration „{name}“ gibt es schon – anderen Namen wählen.", InfoBarSeverity.Warning); return; }
            var ip = _ip.Text.Trim();
            if (ip.Length > 0 && !System.Net.IPAddress.TryParse(ip, out _)) { AppState.Toast("IP-Adresse ungültig.", InfoBarSeverity.Warning); return; }
            var items = BundleItems;
            var summary = $"Cluster „{name}“ auf {_facts.Node}: 1 Node mit {_cpMem.Value / 1024:0.#} GB / {_cpCores.Value} vCPU" +
                          (Workers > 0 ? $" + {Workers} Worker mit je {_wMem.Value / 1024:0.#} GB" : "") +
                          $", Speicher {_storage.SelectedItem}, IP {(ip.Length > 0 ? ip : "automatisch")}." +
                          (items.Count > 0 ? "\n\nDanach: " + string.Join(", ", items.Select(Label)) + "." : "") +
                          "\n\nDauer ca. 15–25 Minuten; die Ausgabe erscheint rechts.";
            if (!await Confirm("Cluster einrichten", summary, "Einrichten")) return;
            var token = await CreateToken(name);
            try
            {
                path = WriteEnv(name, (int)_cpMem.Value, (int)_cpCores.Value, Workers, (int)_wMem.Value, (int)_cpCores.Value, ip, "50G", 200, token);
            }
            catch (Exception ex) { AppState.Toast("Konfiguration konnte nicht geschrieben werden: " + ex.Message, InfoBarSeverity.Error); return; }
            AppState.Cfg.ActiveConfig = path;
            AppState.SaveConfig();
            var steps = new List<Step> { Pk.JobStep("Cluster installieren", "install", "install") };
            steps.AddRange(AddonSteps(new[] { "local-path", "metrics-server", "traefik", "homepage" }));
            steps.AddRange(items.Select(i => Pk.JobStep($"{Label(i)} installieren", "app", $"app install {i}")));
            UseInstallView();
            RunSteps("Einrichtung " + name, steps, ok =>
            {
                AppState.RefreshSnapshot();
                AppState.Toast(ok ? $"Cluster „{name}“ läuft – die Übersicht zeigt alles Weitere." : "Die Einrichtung ist nicht durchgelaufen – Details in der Ausgabe.",
                    ok ? InfoBarSeverity.Success : InfoBarSeverity.Error);
                if (ok) AppState.Window?.Navigate("dash");
            });
        }

        async Task<(string id, string secret)?> CreateToken(string cluster)
        {
            Output.Clear();
            Output.AppendLine(">>> Proxmox-API-Token für proxkube anlegen …");
            try
            {
                var t = await Task.Run(() => HostProbe.CreateApiToken(cluster));
                Output.AppendLine(t is { } x ? "[OK] " + x.id : "Hinweis: Token nicht angelegt – unter Konfiguration → Proxmox-API-Token nachholen, sonst kann proxkube keine VMs anlegen.");
                return t;
            }
            catch (Exception ex)
            {
                Output.AppendLine("Hinweis: Token nicht angelegt (" + ex.Message + ").");
                return null;
            }
        }

        // ── Spielwiese ──────────────────────────────────────────────────────────

        const int PgMemory = 3072;

        static string RealCluster =>
            Pk.FindConfigs().FirstOrDefault(p => !string.Equals(Path.GetFileNameWithoutExtension(p), PlaygroundName, StringComparison.OrdinalIgnoreCase)) ?? "";

        void UpdatePlayground()
        {
            _pgButtons.Children.Clear();
            var exists = File.Exists(PlaygroundEnv);
            var active = string.Equals(AppState.Cfg.ActiveConfig, PlaygroundEnv, StringComparison.OrdinalIgnoreCase);
            if (!exists)
            {
                if (_facts == null)
                {
                    _pgState.Text = "Für die Prüfung erst oben „Host analysieren“.";
                    _pgState.Foreground = Res.TextSecondary;
                }
                else if (_facts.UsableMiB < PgMemory)
                {
                    _pgState.Text = $"Passt gerade nicht: die Spielwiese braucht {PgMemory / 1024} GB, auf dem Host sind nur {_facts.UsableMiB / 1024.0:0.0} GB frei. " +
                                    "Eine andere VM stoppen oder den echten Cluster verkleinern (Betrieb → VM-Größe) – dann erneut analysieren.";
                    _pgState.Foreground = Res.Warn;
                }
                else
                {
                    _pgState.Text = $"Passt: {PgMemory / 1024} GB von {_facts.UsableMiB / 1024.0:0.0} GB freiem RAM.";
                    _pgState.Foreground = Res.Ok;
                }
                var b = Ui.Btn("Spielwiese anlegen", "", (_, _) => CreatePlayground());
                b.IsEnabled = _facts != null && _facts.UsableMiB >= PgMemory;
                _pgButtons.Children.Add(b);
                return;
            }
            _pgState.Text = active ? "Die Spielwiese ist gerade der aktive Cluster – alle Seiten (Add-ons, Apps …) arbeiten mit ihr."
                                   : "Die Spielwiese ist angelegt. Zum Ausprobieren auf sie wechseln; der echte Cluster bleibt unberührt.";
            _pgState.Foreground = active ? Res.Warn : Res.TextSecondary;
            if (active)
            {
                var real = RealCluster;
                if (real.Length > 0) _pgButtons.Children.Add(Ui.Btn("Zurück zu „" + Path.GetFileNameWithoutExtension(real) + "“", "", (_, _) => Switch(real)));
            }
            else _pgButtons.Children.Add(Ui.Btn("Zur Spielwiese wechseln", "", (_, _) => Switch(PlaygroundEnv)));
            _pgButtons.Children.Add(Ui.Btn("Spielwiese abbauen", "", (_, _) => DestroyPlayground()));
        }

        void Switch(string path)
        {
            if (AppState.Main.Busy) { AppState.Toast("Erst die laufende Aktion abwarten.", InfoBarSeverity.Warning); return; }
            AppState.UseCluster(path);
            AppState.SaveConfig();
            AppState.RefreshSnapshot();
            AppState.Toast("Aktiver Cluster: " + Path.GetFileNameWithoutExtension(path), InfoBarSeverity.Success);
            UpdatePlayground();
        }

        async void CreatePlayground()
        {
            if (_facts == null || _facts.UsableMiB < PgMemory) { UpdatePlayground(); return; }
            if (_facts.BridgeCidr.Length == 0) { AppState.Toast("Auf diesem Host fehlt die Netzwerkbrücke vmbr0. Für einen Hetzner-Server die Seite „Hetzner“ verwenden.", InfoBarSeverity.Warning); return; }
            var ip = _facts.FreeIp(220, 239);
            if (!await Confirm("Spielwiese anlegen",
                    $"Ein Test-Cluster mit 1 Node (2 vCPU, {PgMemory / 1024} GB RAM, 30 GB Platte){(ip.Length > 0 ? ", IP " + ip : "")} – ohne Domain, ohne DNS-Einträge.\n\n" +
                    "Danach ist die Spielwiese der aktive Cluster; „Zurück zu …“ wechselt wieder. Dauer ca. 15 Minuten.", "Anlegen")) return;
            var token = await CreateToken(PlaygroundName);
            string path;
            try { path = WriteEnv(PlaygroundName, PgMemory, 2, 0, 0, 0, ip, "30G", 250, token); }
            catch (Exception ex) { AppState.Toast("Konfiguration konnte nicht geschrieben werden: " + ex.Message, InfoBarSeverity.Error); return; }
            UseInstallView();
            var pgSteps = new List<Step> { Pk.JobStep("Spielwiese installieren", "playground", "install", config: path) };
            pgSteps.AddRange(AddonSteps(new[] { "local-path", "metrics-server", "traefik", "homepage" }, path, "pg-addon"));
            RunSteps("Spielwiese anlegen", pgSteps, ok =>
            {
                if (ok) Switch(path);
                else UpdatePlayground();
            });
            UpdatePlayground();
        }

        async void DestroyPlayground()
        {
            if (!await Confirm("Spielwiese abbauen", "Alle VMs der Spielwiese löschen? Der echte Cluster bleibt unberührt.", "Abbauen")) return;
            var real = RealCluster;
            if (string.Equals(AppState.Cfg.ActiveConfig, PlaygroundEnv, StringComparison.OrdinalIgnoreCase) && real.Length > 0)
            {
                AppState.UseCluster(real);
                AppState.SaveConfig();
            }
            // proxkube destroy fragt den Clusternamen auf stdin ab
            RunSteps("Spielwiese abbauen", new List<Step> { Pk.JobStep("Spielwiese abbauen", "playground", "destroy", PlaygroundName, PlaygroundEnv) }, ok =>
            {
                if (ok)
                {
                    try
                    {
                        ConfigHistory.Backup(PlaygroundEnv);
                        File.Delete(PlaygroundEnv);
                    }
                    catch (Exception ex) { App.Log("Spielwiese", ex); }
                }
                AppState.RefreshSnapshot();
                UpdatePlayground();
            });
        }
    }
}
