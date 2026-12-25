using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Shapes;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>Übersicht: Cluster, Nodes, VMs, System-Pods, Add-ons, letzte Aktionen.</summary>
    public sealed class DashboardPage : Page, IShownPage
    {
        readonly TextBlock _cluster = new() { FontFamily = Res.Display, FontSize = 40, LineHeight = 46 };
        readonly ShelfView _shelf = new() { Margin = new Thickness(0, 18, 0, 0) };
        readonly TextBlock _sub = new() { TextWrapping = TextWrapping.Wrap, Foreground = Ui.Color(255, 0xE2, 0xDF, 0xFF) };
        readonly InfoBar _warn = new() { IsClosable = false };
        readonly Grid _tiles = new() { ColumnSpacing = 16 };
        readonly StackPanel _vms = new() { Spacing = 6 };
        readonly StackPanel _host = new() { Spacing = 6 };
        readonly StackPanel _clusters = new() { Spacing = 6 };
        readonly Border _clustersCard;
        readonly StackPanel _issues = new();
        Border _issuesCard;
        string _issuesKey = "";
        readonly DropDownButton _switch = new() { Content = "Cluster wechseln" };
        readonly Dictionary<string, (DateTime at, string state, string text)> _clusterState = new();
        readonly StackPanel _pods = new() { Spacing = 4 };
        readonly StackPanel _history = new() { Spacing = 4 };
        readonly ProgressRing _ring = new() { Width = 20, Height = 20 };
        readonly TextBlock _stamp = new() { FontSize = 12, Foreground = Ui.Color(255, 0xCF, 0xCA, 0xFF), VerticalAlignment = VerticalAlignment.Center };
        readonly DispatcherTimerLike _auto;
        readonly Border _costsCard;

        public DashboardPage()
        {
            Background = new SolidColorBrush(Microsoft.UI.Colors.Transparent);

            var refresh = Ui.Btn("Aktualisieren", "", (_, _) => AppState.RefreshSnapshot(), true);
            var tui = Ui.Btn("proxkube-Menü (Terminal)", "", (_, _) => { if (AppState.EnsureReady()) Pk.OpenTui(); },
                tip: "Das vollständige proxkube-TUI in einem eigenen Fenster");
            var shell = Ui.Btn("Shell auf dem Host", "", (_, _) => { if (AppState.EnsureHost()) Tools.OpenTerminal(AppState.Cfg, null, "Proxmox"); });

            // Kopf wie auf der Webseite: violett, darunter der Cluster als Regal. Die Fläche ist in beiden Designs dunkel.
            var hero = new Border
            {
                Background = Res.Frame,
                CornerRadius = new CornerRadius(20),
                RequestedTheme = ElementTheme.Dark,
                Child = new StackPanel
                {
                    Children =
                    {
                        new StackPanel
                        {
                            Spacing = 6, Padding = new Thickness(28, 24, 28, 0),
                            Children =
                            {
                                new StackPanel { Orientation = Orientation.Horizontal, Spacing = 14, Children = { _cluster, _ring } },
                                _sub,
                                new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8, Margin = new Thickness(0, 12, 0, 0), Children = { refresh, _switch, tui, shell, _stamp } },
                            },
                        },
                        _shelf,
                    },
                },
            };

            for (int i = 0; i < 4; i++) _tiles.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });

            var lists = new Grid { ColumnSpacing = 16 };
            lists.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1.2, GridUnitType.Star) });
            lists.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            _clustersCard = Ui.Card("Alle Cluster", "Jede Konfiguration unter Konfiguration – Klick wechselt den aktiven Cluster.", _clusters);
            var left = new StackPanel { Spacing = 16, Children = { _clustersCard, Ui.Card("System-Pods (kube-system)", null, _pods) } };
            var right = new StackPanel { Spacing = 16, Children = { Ui.Card("Proxmox-Host", "Auslastung und Gäste – bei mehreren Hosts je Host.", _host), Ui.Card("VMs auf Proxmox", null, _vms), Ui.Card("Letzte Aktionen", null, _history) } };
            Grid.SetColumn(right, 1);
            lists.Children.Add(left);
            lists.Children.Add(right);

            _issuesCard = Ui.Card("Probleme & Lösungen", "Was gerade nicht stimmt, die wahrscheinliche Ursache und was hilft.", _issues);
            _issuesCard.Visibility = Visibility.Collapsed;
            _costsCard = Ui.Card("Hetzner-Kosten", "Geschätzt, läuft live mit. Klick öffnet die Hetzner-Seite.", new HetznerCostView());
            _costsCard.Tapped += (_, _) => AppState.Window?.Navigate("hetzner");
            HetznerCosts.Changed += ShowCosts;
            ShowCosts();
            var page = new StackPanel { Spacing = 16, Padding = new Thickness(36, 28, 36, 28), Children = { hero, _warn, _issuesCard, _tiles, _costsCard, lists } };
            Content = new ScrollViewer { Content = Ui.Center(page), HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled };

            AppState.SnapshotChanged += Render;
            AppState.ConfigChanged += Render;
            AppState.HistoryChanged += RenderHistory;
            ClusterWatch.Changed += Render;
            _auto = new DispatcherTimerLike(DispatcherQueue, TimeSpan.FromSeconds(60), () => { if (Pk.EngineOk && !AppState.Main.Busy) AppState.RefreshSnapshot(); });
            Render();
            RenderHistory();
        }

        public void Shown()
        {
            if (!Demo.On && Pk.EngineOk && (AppState.Snapshot == null || DateTime.Now - AppState.SnapshotTime > TimeSpan.FromSeconds(30))) AppState.RefreshSnapshot();
            HetznerCosts.Refresh(TimeSpan.FromMinutes(15));
            _auto.Start();
        }

        void ShowCosts() => _costsCard.Visibility = HetznerCosts.Items.Any(i => !i.Ended) ? Visibility.Visible : Visibility.Collapsed;

        public void Hidden()
        {
            _auto.Stop();
        }

        void Render()
        {
            var c = AppState.Cfg;
            var s = AppState.Snapshot;
            _ring.IsActive = AppState.Refreshing;
            _cluster.Text = s?.ClusterName ?? (c.HasHost ? c.ConfigLabel : "proxkube Desktop");
            var parts = new List<string>();
            if (c.HasHost) parts.Add($"{c.Target}");
            if (s != null)
            {
                if (s.PveVersion.Length > 0) parts.Add(s.PveVersion.Split(' ')[0]);
                if (s.Env.TryGetValue("DEPLOY_TARGET", out var t) && t.Length > 0) parts.Add("Ziel: " + t);
                if (s.Env.TryGetValue("CNI_PLUGIN", out var cni) && cni.Length > 0) parts.Add("CNI: " + cni);
                if (s.Env.TryGetValue("CLOUDFLARE_DOMAIN", out var dom) && dom.Length > 0) parts.Add(dom);
                if (s.Version.Length > 0) parts.Add("proxkube " + s.Version);
            }
            parts.Add(System.IO.Path.GetFileName(c.ActiveConfig));
            _sub.Text = string.Join("  ·  ", parts);
            _stamp.Text = s == null ? "" : $"Stand {AppState.SnapshotTime:HH:mm:ss} · alle 60 s";

            // Hinweise
            _warn.IsOpen = true;
            _warn.ActionButton = null;
            if (!c.HasHost || !c.HasKey)
            {
                Warn(InfoBarSeverity.Informational, "Willkommen", "Bitte zuerst Proxmox-Host und SSH-Schlüssel einrichten.", "Einstellungen", "settings");
            }
            else if (!Pk.EngineOk)
            {
                Warn(InfoBarSeverity.Error, "proxkube.exe fehlt", "Der Ordner Engine neben der App ist unvollständig – bitte das Release-ZIP neu entpacken.", "Zu Updates", "update");
            }
            else if (!c.HasConfig)
            {
                Warn(InfoBarSeverity.Warning, "Keine Cluster-Konfiguration", "Unter Konfiguration einen Cluster anlegen (Vorlage mit allen Optionen).", "Zur Konfiguration", "config");
            }
            else if (s == null)
            {
                _warn.IsOpen = false;
            }
            else if (!s.HostOk)
            {
                Warn(InfoBarSeverity.Warning, "Proxmox-Host nicht erreichbar", $"SSH zu {c.Target} klappt nicht. Unter Einstellungen „Verbindung testen“.", "Einstellungen", "settings");
            }
            else if (!s.K8sReachable)
            {
                Warn(InfoBarSeverity.Warning, "Kubernetes nicht erreichbar",
                    (s.K8sError.Length > 0 ? s.K8sError + ". " : "") + "Noch nicht installiert? Dann unter Cluster → Cluster installieren.", "Zum Cluster", "cluster");
            }
            else
            {
                var bad = s.Nodes.Count(n => !n.IsReady);
                var host = ClusterWatch.Host;
                if (bad > 0) Warn(InfoBarSeverity.Error, $"{bad} Node(s) nicht bereit", "Details unter Diagnose → Health.", "Zur Diagnose", "diag");
                else if (host != null && host.Error.Length == 0 && host.MemPct >= 90)
                    Warn(InfoBarSeverity.Warning, $"Proxmox-Host: Arbeitsspeicher zu {host.MemPct:0} % belegt",
                        "Alle VMs und Container (auch Home Assistant) teilen sich diesen Speicher. Eine VM verkleinern oder ein Add-on entfernen.", "Zur Architektur", "arch");
                else _warn.IsOpen = false;
            }

            // Kacheln
            _tiles.Children.Clear();
            if (s != null)
            {
                var ready = s.Nodes.Count(n => n.IsReady);
                Tile(0, "Nodes bereit", s.K8sReachable ? $"{ready}/{s.Nodes.Count}" : "–", s.K8sReachable && ready == s.Nodes.Count && ready > 0);
                var running = s.Vms.Count(v => v.Status.StartsWith("running"));
                Tile(1, "VMs laufen", s.Vms.Count > 0 ? $"{running}/{s.Vms.Count}" : "–", running == s.Vms.Count && running > 0);
                var podsOk = s.Pods.Count(p => p.Phase == "Running" || p.Phase == "Succeeded");
                Tile(2, "System-Pods ok", s.K8sReachable ? $"{podsOk}/{s.Pods.Count}" : "–", podsOk == s.Pods.Count && podsOk > 0);
                var inst = s.Addons.Count(a => a.Installed);
                Tile(3, "Add-ons installiert", s.AddonsOk ? $"{inst}/{s.Addons.Count}" : "–", true, "addons");
            }

            // Listen
            _shelf.Update(s?.Nodes ?? new(), ShelfIcons(s));

            _vms.Children.Clear();
            if (s != null) foreach (var v in s.Vms.OrderBy(v => v.Vmid)) _vms.Children.Add(Line(v.StateBrush, v.Name.Length > 0 ? v.Name : "VM " + v.Vmid, v.Status, "VMID " + v.Vmid + (v.Node.Length > 0 ? " · " + v.Node : "")));
            if (_vms.Children.Count == 0) _vms.Children.Add(Ui.Hint(s == null ? "Noch nicht geladen." : s.VmHint.Length > 0 ? s.VmHint : "Keine VMs gefunden."));

            RenderHost();
            RenderClusters();
            RenderIssues();

            _pods.Children.Clear();
            if (s != null)
            {
                foreach (var p in s.Pods.OrderBy(p => p.Phase == "Running" ? 1 : 0).ThenBy(p => p.Name)) _pods.Children.Add(Line(p.StateBrush, p.Name, p.Phase, p.Sub, compact: true));
                if (s.PodsTrimmed > 0) _pods.Children.Add(Ui.Hint($"… und {s.PodsTrimmed} weitere"));
            }
            if (_pods.Children.Count == 0) _pods.Children.Add(Ui.Hint("–"));
        }

        /// <summary>Was auf den Servern steht: zuerst Apps, die man benutzt, dann Add-ons mit Oberfläche, dann der Unterbau.</summary>
        static List<string> ShelfIcons(ClusterSnapshot s)
        {
            if (s == null) return new();
            var addons = s.Addons.Where(a => a.Installed).ToList();
            var known = Pk.Catalog().Select(a => a.Name).ToHashSet();
            var apps = (ClusterWatch.Latest?.Pods ?? new()).Select(p => p.Ns).Distinct().Where(n => !known.Contains(n));
            return apps.OrderBy(n => n)
                .Concat(addons.OrderBy(a => a.Category == "Infrastruktur" ? 2 : WebUi.HasUi(a.Name) ? 0 : 1).ThenBy(a => a.Order).Select(a => a.Name))
                .Where(AppIcons.Has).Distinct().ToList();
        }

        /// <summary>Alle Cluster-Konfigurationen mit Kurzstatus (kubectl get nodes, alle 5 Minuten).</summary>
        void RenderClusters()
        {
            var configs = Pk.FindConfigs();
            var fly = new MenuFlyout();
            _clusters.Children.Clear();
            foreach (var path in configs)
            {
                var label = System.IO.Path.GetFileNameWithoutExtension(path);
                var active = string.Equals(path, AppState.Cfg.ActiveConfig, StringComparison.OrdinalIgnoreCase);
                var item = new ToggleMenuFlyoutItem { Text = label, IsChecked = active };
                item.Click += (_, _) => SwitchCluster(path);
                fly.Items.Add(item);

                var (state, text) = _clusterState.TryGetValue(path, out var st) ? (st.state, st.text) : ("", "wird geprüft …");
                var line = Line(Res.ForState(state), label + (active ? "  (aktiv)" : ""), state == "ok" ? "erreichbar" : state == "err" ? "nicht erreichbar" : "", text, compact: true);
                if (!active && line is FrameworkElement fe)
                {
                    ToolTipService.SetToolTip(fe, "Klicken: zu diesem Cluster wechseln");
                    fe.Tapped += (_, _) => SwitchCluster(path);
                }
                _clusters.Children.Add(line);
                if (!_clusterState.TryGetValue(path, out var c) || DateTime.Now - c.at > TimeSpan.FromMinutes(5)) CheckCluster(path);
            }
            if (configs.Count == 0) _clusters.Children.Add(Ui.Hint("Noch keine Cluster-Konfiguration."));
            _switch.Flyout = fly;
            _clustersCard.Visibility = configs.Count > 1 ? Visibility.Visible : Visibility.Collapsed;
            _switch.Visibility = configs.Count > 1 ? Visibility.Visible : Visibility.Collapsed;
        }

        async void CheckCluster(string path)
        {
            _clusterState[path] = (DateTime.Now, _clusterState.TryGetValue(path, out var old) ? old.state : "", "wird geprüft …");
            var result = await Task.Run(() =>
            {
                var kc = WebUi.KubeconfigPath(path);
                if (!File.Exists(kc)) return ("", "noch nicht installiert (keine kubeconfig)");
                var (code, outp) = Tools.RunQuick(System.IO.Path.Combine(Pk.EngineDir, "kubectl.exe"),
                    new[] { "--kubeconfig", kc, "get", "nodes", "--no-headers", "--request-timeout=6s" }, 12000);
                if (code != 0) return ("err", Remote.FirstLine(outp) ?? "keine Antwort");
                var lines = outp.Split('\n', StringSplitOptions.RemoveEmptyEntries);
                var ready = lines.Count(l => l.Split(' ', StringSplitOptions.RemoveEmptyEntries).ElementAtOrDefault(1) == "Ready");
                return (ready == lines.Length ? "ok" : "warn", $"{ready}/{lines.Length} Nodes bereit");
            });
            _clusterState[path] = (DateTime.Now, result.Item1, result.Item2);
            RenderClusters();
        }

        void SwitchCluster(string path)
        {
            if (string.Equals(path, AppState.Cfg.ActiveConfig, StringComparison.OrdinalIgnoreCase)) return;
            if (AppState.Main.Busy) { AppState.Toast("Erst die laufende Aktion abwarten.", InfoBarSeverity.Warning); return; }
            AppState.UseCluster(path);
            AppState.SaveConfig();
            AppState.Toast("Aktiver Cluster: " + System.IO.Path.GetFileNameWithoutExtension(path), InfoBarSeverity.Success);
            AppState.RefreshSnapshot();
        }

        void RenderIssues()
        {
            var issues = Advisor.Analyze(ClusterWatch.Latest);
            // nur neu aufbauen, wenn sich etwas geändert hat (sonst springt die Seite alle 30 s)
            var key = string.Join("|", issues.Select(i => i.Title));
            if (key == _issuesKey) return;
            _issuesKey = key;
            _issues.Children.Clear();
            _issuesCard.Visibility = issues.Count > 0 ? Visibility.Visible : Visibility.Collapsed;
            if (issues.Count > 0) _issues.Children.Add(AdvisorView.Build(() => XamlRoot, issues.Take(6)));
        }

        void RenderHost()
        {
            _host.Children.Clear();
            var h = ClusterWatch.Host;
            if (h == null) { _host.Children.Add(Ui.Hint(AppState.Cfg.Ready ? "Wird geladen …" : "Host nicht eingerichtet.")); return; }
            if (h.Error.Length > 0 || h.MaxMem == 0) { _host.Children.Add(Ui.Hint("Keine Daten: " + (h.Error.Length > 0 ? h.Error : "pvesh lieferte nichts"))); return; }
            if (h.Nodes.Count > 1)
            {
                // Proxmox-Cluster: je Host Auslastung und seine Gäste
                foreach (var n in h.Nodes)
                {
                    if (!n.Online)
                    {
                        _host.Children.Add(Line(Res.Err, $"{n.Name} · nicht erreichbar", "offline",
                            "Host ausgefallen oder vom Netz – seine VMs laufen nicht."));
                    }
                    else
                    {
                        var np = n.MemPct;
                        var nb = np >= 90 ? Res.Err : np >= 75 ? Res.Warn : Res.Ok;
                        _host.Children.Add(Line(nb, $"{n.Name} · Arbeitsspeicher", $"{np:0} %",
                            $"{Gib(n.Mem)} von {Gib(n.MaxMem)} belegt · CPU {n.Cpu * 100:0} % von {n.MaxCpu} Kernen"));
                        _host.Children.Add(new ProgressBar { Value = np, Maximum = 100, Foreground = nb, Margin = new Thickness(18, 0, 0, 4) });
                    }
                    foreach (var g in h.Guests.Where(g => g.Node == n.Name)) AddGuest(g, n.Online);
                }
                return;
            }
            var pct = h.MemPct;
            var brush = pct >= 90 ? Res.Err : pct >= 75 ? Res.Warn : Res.Ok;
            _host.Children.Add(Line(brush, $"{h.Node} · Arbeitsspeicher", $"{pct:0} %",
                $"{Gib(h.Mem)} von {Gib(h.MaxMem)} belegt · CPU {h.Cpu * 100:0} % von {h.MaxCpu} Kernen"));
            _host.Children.Add(new ProgressBar { Value = pct, Maximum = 100, Foreground = brush, Margin = new Thickness(18, 0, 0, 4) });
            foreach (var g in h.Guests) AddGuest(g);
        }

        void AddGuest(ClusterWatch.Guest g, bool hostOnline = true)
        {
            if (!hostOnline)
            {
                // Proxmox zeigt für VMs eines ausgefallenen Hosts noch den letzten bekannten Stand
                _host.Children.Add(Line(Res.Muted, $"{(g.Type == "lxc" ? "CT" : "VM")} {g.Vmid} · {g.Name}", "unbekannt", null, compact: true));
                return;
            }
            {
                var run = g.Status == "running";
                _host.Children.Add(Line(run ? Res.Ok : Res.Muted, $"{(g.Type == "lxc" ? "CT" : "VM")} {g.Vmid} · {g.Name}",
                    run ? $"{Gib(g.Mem)} / {Gib(g.MaxMem)}" : g.Status, null, compact: true));
            }
        }

        static string Gib(long b) => $"{b / 1073741824.0:0.0} GiB";

        async void ShowLog(HistoryEntry h)
        {
            string text;
            try { text = File.ReadAllText(h.Log); } catch (Exception ex) { text = ex.Message; }
            var box = new TextBox
            {
                Text = text, IsReadOnly = true, AcceptsReturn = true, TextWrapping = TextWrapping.NoWrap, Height = 480,
                FontFamily = new FontFamily("Cascadia Mono, Consolas"), FontSize = 12,
            };
            ScrollViewer.SetHorizontalScrollBarVisibility(box, ScrollBarVisibility.Auto);
            ScrollViewer.SetVerticalScrollBarVisibility(box, ScrollBarVisibility.Auto);
            var dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme,
                Title = $"{h.Name} · {h.Date} · {(h.Ok ? "ok" : "Fehler")}",
                Content = new StackPanel { Width = 900, Spacing = 8, Children = { box, Ui.Hint(h.Log) } },
                CloseButtonText = "Schließen",
                SecondaryButtonText = "Ordner öffnen",
                XamlRoot = XamlRoot,
            };
            dlg.Resources["ContentDialogMaxWidth"] = 1000.0;
            if (await dlg.ShowAsync() == ContentDialogResult.Secondary) Tools.OpenUrl(AppState.HistoryDir);
        }

        void Warn(InfoBarSeverity sev, string title, string msg, string button, string nav)
        {
            _warn.Severity = sev;
            _warn.Title = title;
            _warn.Message = msg;
            var b = new Button { Content = button };
            b.Click += (_, _) => AppState.Window?.Navigate(nav);
            _warn.ActionButton = b;
            _warn.IsOpen = true;
        }

        void Tile(int col, string label, string value, bool good, string nav = null)
        {
            var sp = new StackPanel { Spacing = 4 };
            sp.Children.Add(new TextBlock { Text = label, Style = Ui.St("HintText") });
            sp.Children.Add(new TextBlock { Text = value, FontFamily = Res.Display, FontSize = 32, Foreground = good ? Res.Text : Res.Warn });
            var b = new Border { Style = Ui.St("CardStyle"), Child = sp };
            if (nav != null) b.Tapped += (_, _) => AppState.Window?.Navigate(nav);
            Grid.SetColumn(b, col);
            _tiles.Children.Add(b);
        }

        static UIElement Line(Brush state, string title, string right, string sub, bool compact = false)
        {
            var g = new Grid { ColumnSpacing = 10 };
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            g.Children.Add(new Ellipse { Width = 8, Height = 8, Fill = state, VerticalAlignment = VerticalAlignment.Top, Margin = new Thickness(0, 6, 0, 0) });
            var sp = new StackPanel();
            sp.Children.Add(new TextBlock { Text = title, FontSize = compact ? 13 : 14, TextTrimming = TextTrimming.CharacterEllipsis });
            if (!string.IsNullOrEmpty(sub)) sp.Children.Add(new TextBlock { Text = sub, Style = Ui.St("HintText") });
            Grid.SetColumn(sp, 1);
            g.Children.Add(sp);
            var r = new TextBlock { Text = right, FontSize = 12, Foreground = state, VerticalAlignment = VerticalAlignment.Top, Margin = new Thickness(0, 2, 0, 0) };
            Grid.SetColumn(r, 2);
            g.Children.Add(r);
            return g;
        }

        void RenderHistory()
        {
            _history.Children.Clear();
            foreach (var h in AppState.Cfg.History.AsEnumerable().Reverse().Take(10))
            {
                var hasLog = h.Log.Length > 0 && File.Exists(h.Log);
                var line = Line(h.Ok ? Res.Ok : Res.Err, h.Name, h.Ok ? "ok" : "Fehler", h.Date + (hasLog ? " · Protokoll ansehen" : ""), compact: true);
                if (hasLog && line is FrameworkElement fe)
                {
                    ToolTipService.SetToolTip(fe, "Klicken: komplette Ausgabe dieser Aktion");
                    fe.Tapped += (_, _) => ShowLog(h);
                }
                _history.Children.Add(line);
            }
            if (_history.Children.Count == 0) _history.Children.Add(Ui.Hint("Noch keine Aktionen."));
        }
    }

    /// <summary>Kleiner Wiederhol-Timer auf dem UI-Thread.</summary>
    public sealed class DispatcherTimerLike
    {
        readonly Microsoft.UI.Dispatching.DispatcherQueueTimer _t;
        public DispatcherTimerLike(Microsoft.UI.Dispatching.DispatcherQueue dq, TimeSpan interval, Action tick)
        {
            _t = dq.CreateTimer();
            _t.Interval = interval;
            _t.Tick += (_, _) => tick();
        }
        public void Start() => _t.Start();
        public void Stop() => _t.Stop();
    }
}
