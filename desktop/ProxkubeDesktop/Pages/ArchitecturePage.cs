using System.Text.RegularExpressions;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Shapes;
using ProxkubeDesktop.Core;
using Windows.Foundation;
using Path = Microsoft.UI.Xaml.Shapes.Path;

namespace ProxkubeDesktop.Pages
{
    /// <summary>
    /// Live-Architekturdiagramm mit drei Ansichten:
    ///  · Übersicht – dieser PC → Proxmox-Host → VMs/Nodes → Cluster-Plattform → Namespaces/Add-ons mit Pods
    ///  · Abhängigkeiten – wie die installierten Add-ons zusammenhängen (laut proxkube und live im Cluster beobachtet)
    ///  · Add-on im Detail – Ingress → Services → Workloads → Volumes → StorageClass eines Add-ons
    /// Daten: App-Snapshot (proxkube status) und eine eigene kubectl-Abfrage alle 15 Sekunden, solange die Seite sichtbar ist.
    /// </summary>
    public sealed class ArchitecturePage : Page, IShownPage
    {
        const double M = 36, Gap = 22, RowGap = 64;
        const double NsW = 232, NsH = 156, VmW = 258, VmH = 190;
        const double PveH = 140;
        const double DepW = 220, DepH = 96, DetW = 236, DetH = 104;
        /// <summary>Höchstens so weit vergrößern – kleine Diagramme sollen nicht riesig werden.</summary>
        const double MaxZoom = 1.35;

        enum Mode { Overview, Deps, Detail }

        readonly Canvas _canvas = new();
        readonly TextBlock _stamp = new() { Style = Ui.St("HintText"), VerticalAlignment = VerticalAlignment.Center };
        readonly Ellipse _live = new() { Width = 9, Height = 9, VerticalAlignment = VerticalAlignment.Center };
        readonly InfoBar _info = new() { IsClosable = false };
        readonly ProgressRing _ring = new() { Width = 18, Height = 18, IsActive = false };
        readonly SelectorBar _view = new();
        readonly SelectorBarItem _itemOverview = new() { Text = "Übersicht", IsSelected = true };
        readonly SelectorBarItem _itemDeps = new() { Text = "Abhängigkeiten" };
        readonly SelectorBarItem _itemDetail = new() { Text = "Add-on im Detail" };
        readonly ComboBox _pick = new() { MinWidth = 240, PlaceholderText = "Add-on / Namespace wählen" };
        readonly StackPanel _legend = new() { Orientation = Orientation.Horizontal, Spacing = 14, VerticalAlignment = VerticalAlignment.Center };
        readonly StackPanel _side = new() { Spacing = 16 };
        readonly ScrollViewer _sideScroll = new() { MaxHeight = 300, HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled };
        readonly Viewbox _box = new() { Stretch = Stretch.Uniform, StretchDirection = StretchDirection.Both };
        readonly Border _diagram = new();
        readonly StackPanel _head = new() { Spacing = 6 };
        readonly Button _fsBtn = new();
        readonly Button _fsExit = new();
        double _hostW = 1600, _hostH = 900;
        int _nsCols = 5;
        readonly DispatcherTimerLike _poll, _anim;
        readonly List<Path> _edges = new();
        readonly List<string> _pickKeys = new();
        Topology _topo;
        Dictionary<string, AddonGraph.Info> _deps;
        Mode _mode = Mode.Overview;
        string _detailNs;
        bool _fetching, _shown, _animate = true, _filling;
        double _dash, _phase;

        public ArchitecturePage()
        {
            Background = new SolidColorBrush(Microsoft.UI.Colors.Transparent);
            _live.Fill = Res.Ok;

            var refresh = Ui.Btn("Aktualisieren", "", (_, _) => { Fetch(); AppState.RefreshSnapshot(); }, true);
            var anim = new ToggleSwitch { OnContent = "Animation", OffContent = "Animation", IsOn = true, MinWidth = 0 };
            anim.Toggled += (_, _) =>
            {
                _animate = anim.IsOn;
                if (_animate && _shown) _anim.Start(); else _anim.Stop();
            };

            _view.Items.Add(_itemOverview);
            _view.Items.Add(_itemDeps);
            _view.Items.Add(_itemDetail);
            _view.SelectionChanged += (_, _) =>
            {
                _mode = _view.SelectedItem == _itemDeps ? Mode.Deps : _view.SelectedItem == _itemDetail ? Mode.Detail : Mode.Overview;
                Render();
            };
            _pick.SelectionChanged += (_, _) =>
            {
                if (_filling || _pick.SelectedIndex < 0 || _pick.SelectedIndex >= _pickKeys.Count) return;
                _detailNs = _pickKeys[_pick.SelectedIndex];
                Render();
            };

            _fsBtn.Content = Ui.Inline(new FontIcon { Glyph = "\uE740", FontSize = 14 }, new TextBlock { Text = "Vollbild" });
            ToolTipService.SetToolTip(_fsBtn, "Nur das Diagramm, bildschirmfüllend (F11, Esc beendet)");
            _fsBtn.Click += (_, _) => SetFullScreen(true);
            _fsExit.Content = Ui.Inline(new FontIcon { Glyph = "\uE73F", FontSize = 14 }, new TextBlock { Text = "Vollbild beenden (Esc)" });
            _fsExit.Click += (_, _) => SetFullScreen(false);
            _fsExit.HorizontalAlignment = HorizontalAlignment.Right;
            _fsExit.VerticalAlignment = VerticalAlignment.Top;
            _fsExit.Margin = new Thickness(0, 12, 12, 0);
            _fsExit.Visibility = Visibility.Collapsed;

            _head.Children.Add(Ui.Title("Architektur"));
            _head.Children.Add(Ui.Subtitle("Live-Diagramm der laufenden Umgebung – vom PC über Proxmox und die VMs bis zu den Pods, wie die Add-ons zusammenhängen und wie jedes einzelne aufgebaut ist."));
            _head.Children.Add(_view);
            _head.Children.Add(new StackPanel
            {
                Orientation = Orientation.Horizontal, Spacing = 10, Margin = new Thickness(0, 6, 0, 0),
                Children = { refresh, _fsBtn, Ui.Btn("Präsentation", "\uE768", (_, _) => StartPresentation(), tip: "Vollbild, wechselt alle 20 Sekunden zwischen Übersicht und Abhängigkeiten – z. B. für einen Monitor an der Wand"), Ui.Btn("Als Bild", "\uEB9F", (_, _) => ExportPng(), tip: "Diagramm als PNG speichern"), _pick, anim, _live, _stamp, _ring },
            });
            _head.Children.Add(_legend);

            // Diagramm füllt den restlichen Platz der Seite und wird passend skaliert
            _box.Child = _canvas;
            _diagram.Style = Ui.St("CardStyle");
            _diagram.Padding = new Thickness(12);
            _diagram.MinHeight = 320;
            _diagram.Child = _box;
            _diagram.SizeChanged += (_, e) =>
            {
                _hostW = Math.Max(200, e.NewSize.Width - 24);
                _hostH = Math.Max(200, e.NewSize.Height - 24);
                // Spaltenzahl der Add-on-Kästen an das Seitenverhältnis anpassen
                if (_mode == Mode.Overview && OverviewColumns(NsGroups().Count) != _nsCols) Render();
            };
            _sideScroll.Content = _side;

            var root = new Grid { Padding = new Thickness(36, 28, 36, 24), RowSpacing = 14 };
            root.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            root.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            root.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
            root.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            Grid.SetRow(_info, 1);
            Grid.SetRow(_diagram, 2);
            Grid.SetRow(_sideScroll, 3);
            Grid.SetRow(_fsExit, 0);
            Grid.SetRowSpan(_fsExit, 4);
            root.Children.Add(_head);
            root.Children.Add(_info);
            root.Children.Add(_diagram);
            root.Children.Add(_sideScroll);
            root.Children.Add(_fsExit);
            _root = root;
            Content = root;

            var esc = new Microsoft.UI.Xaml.Input.KeyboardAccelerator { Key = Windows.System.VirtualKey.Escape };
            esc.Invoked += (_, e) => { if (_fullScreen) { SetFullScreen(false); e.Handled = true; } };
            var f11 = new Microsoft.UI.Xaml.Input.KeyboardAccelerator { Key = Windows.System.VirtualKey.F11 };
            f11.Invoked += (_, e) => { SetFullScreen(!_fullScreen); e.Handled = true; };
            root.KeyboardAccelerators.Add(esc);
            root.KeyboardAccelerators.Add(f11);

            // Cluster-Daten kommen vom ClusterWatch (alle 15 s, solange die Seite sichtbar ist);
            // proxkube status (VMs, Host) seltener – das ist teurer (SSH)
            _poll = new DispatcherTimerLike(DispatcherQueue, TimeSpan.FromSeconds(60), () =>
            {
                if (Pk.EngineOk && !AppState.Main.Busy && DateTime.Now - AppState.SnapshotTime > TimeSpan.FromSeconds(55))
                    AppState.RefreshSnapshot();
            });
            ClusterWatch.Changed += () =>
            {
                _ring.IsActive = false;
                _topo = ClusterWatch.Latest;
                if (_shown) Render();
            };
            _anim = new DispatcherTimerLike(DispatcherQueue, TimeSpan.FromMilliseconds(40), Animate);

            AppState.SnapshotChanged += Render;
            AppState.ConfigChanged += () => { _topo = null; _deps = null; _detailNs = null; Render(); if (_shown) Fetch(); };
            Render();
        }

        public void Shown()
        {
            _shown = true;
            if (Pk.EngineOk && (AppState.Snapshot == null || DateTime.Now - AppState.SnapshotTime > TimeSpan.FromSeconds(60))) AppState.RefreshSnapshot();
            ClusterWatch.Fast = true;
            _topo ??= ClusterWatch.Latest;
            Fetch();
            _poll.Start();
            if (_animate) _anim.Start();
        }

        public void Hidden()
        {
            if (_fullScreen) SetFullScreen(false);
            _shown = false;
            ClusterWatch.Fast = false;
            _poll.Stop();
            _anim.Stop();
        }

        Grid _root;
        bool _fullScreen;

        DispatcherTimerLike _present;

        /// <summary>Präsentation: Vollbild und automatischer Wechsel Übersicht ↔ Abhängigkeiten.</summary>
        void StartPresentation()
        {
            _view.SelectedItem = _itemOverview;
            SetFullScreen(true);
            _present ??= new DispatcherTimerLike(DispatcherQueue, TimeSpan.FromSeconds(20), () =>
            {
                if (!_fullScreen) { _present.Stop(); return; }
                _view.SelectedItem = _view.SelectedItem == _itemOverview ? _itemDeps : _itemOverview;
            });
            _present.Start();
        }

        /// <summary>Vollbild: Fenster bildschirmfüllend, Navigation und Kopf ausgeblendet, nur das Diagramm.</summary>
        void SetFullScreen(bool on)
        {
            _fullScreen = on;
            if (!on) _present?.Stop();
            AppState.Window?.SetFullScreen(on);
            var vis = on ? Visibility.Collapsed : Visibility.Visible;
            _head.Visibility = vis;
            _sideScroll.Visibility = on || _side.Children.Count == 0 ? Visibility.Collapsed : Visibility.Visible;
            _fsExit.Visibility = on ? Visibility.Visible : Visibility.Collapsed;
            _root.Padding = on ? new Thickness(8) : new Thickness(36, 28, 36, 24);
            _diagram.BorderThickness = new Thickness(on ? 0 : 1);
            if (on) _fsExit.Focus(FocusState.Programmatic);
        }

        /// <summary>Spaltenzahl für die Add-on-Kästen, damit das Diagramm etwa das Seitenverhältnis der Fläche hat.</summary>
        int OverviewColumns(int count)
        {
            if (count <= 3) return Math.Max(1, count);
            var target = Math.Log(_hostW / _hostH);
            int best = 5;
            double bestDiff = double.MaxValue;
            for (int c = 3; c <= Math.Min(9, count); c++)
            {
                var rowsN = (int)Math.Ceiling(count / (double)c);
                var w = Math.Max(640, c * (NsW + Gap) - Gap) + 2 * M;
                var h = 2 * M + 104 + PveH + VmH + 104 + 4 * RowGap + rowsN * (NsH + Gap) - Gap;
                var diff = Math.Abs(Math.Log(w / h) - target);
                if (diff < bestDiff) { bestDiff = diff; best = c; }
            }
            return best;
        }

        async void Fetch()
        {
            _ring.IsActive = Pk.EngineOk;
            ClusterWatch.RefreshNow();
            if (_fetching || _deps != null || !Pk.EngineOk) return;
            _fetching = true;
            try
            {
                _deps = await Task.Run(AddonGraph.Load);
            }
            finally
            {
                _fetching = false;
            }
            Render();
        }

        void Animate()
        {
            _dash -= 0.5;
            if (_dash < -1000) _dash = 0;
            foreach (var e in _edges) e.StrokeDashOffset = _dash;
            _phase += 0.08;
            _live.Opacity = 0.45 + 0.55 * (0.5 + 0.5 * Math.Sin(_phase));
        }

        void OpenDetail(string ns)
        {
            _detailNs = ns;
            if (_view.SelectedItem == _itemDetail) Render();
            else _view.SelectedItem = _itemDetail;   // löst Render aus
        }

        // ------------------------------------------------------------------ gemeinsame Daten

        static Dictionary<string, string> Env => AppState.Snapshot?.Env ?? new Dictionary<string, string>();
        static string E(string k) => Env.TryGetValue(k, out var v) ? v : "";
        static List<AddonRow> AllAddons => AppState.Snapshot?.Addons ?? new List<AddonRow>();
        static List<AddonRow> Installed => AllAddons.Where(a => a.Installed).ToList();

        static string AddonLabel(string name) =>
            AllAddons.FirstOrDefault(a => a.Name == name) is { } r && r.Label.Length > 0 ? r.Label : name;

        /// <summary>Alle Namespaces mit Pods plus die der installierten Add-ons.</summary>
        Dictionary<string, List<Topology.KPod>> NsGroups()
        {
            var g = (_topo?.Pods ?? new List<Topology.KPod>()).GroupBy(p => p.Ns).ToDictionary(x => x.Key, x => x.ToList());
            foreach (var a in Installed)
                if (a.Namespace.Length > 0 && !g.ContainsKey(a.Namespace)) g[a.Namespace] = new List<Topology.KPod>();
            return g;
        }

        static List<string> OrderNs(IEnumerable<string> keys) => keys
            .OrderBy(ns => Installed.Any(a => a.Namespace == ns && ns != "kube-system") ? 0 : ns == "kube-system" ? 1 : 2)
            .ThenBy(ns => ns)
            .ToList();

        static string NsTitle(string ns)
        {
            if (ns == "kube-system") return "Kubernetes-System";
            var ads = Installed.Where(a => a.Namespace == ns).ToList();
            var labels = ads.Select(a => a.Label.Length > 0 ? a.Label : a.Name).Distinct().ToList();
            return labels.Count switch
            {
                0 => ns,
                1 => labels[0],
                2 => labels[0] + " + " + labels[1],
                _ => $"{labels[0]} + {labels.Count - 1} weitere",
            };
        }

        static string PodsState(List<Topology.KPod> pods, bool expected) =>
            pods.Count == 0 ? (expected ? "warn" : "") : pods.Any(p => p.State == "err") ? "err" : pods.Any(p => p.State == "warn") ? "warn" : "ok";

        /// <summary>Welches Add-on stellt diese StorageClass bereit?</summary>
        string StorageProvider(string className)
        {
            var sc = _topo?.StorageClasses.FirstOrDefault(s => s.Name == className);
            var prov = sc?.Provisioner ?? "";
            if (className.Contains("longhorn") || prov.Contains("longhorn")) return "longhorn";
            if (className.Contains("local-path") || prov.Contains("local-path")) return "local-path";
            return "sc:" + className;
        }

        string DefaultStorageProvider()
        {
            var sc = _topo?.StorageClasses.OrderByDescending(s => s.Default).FirstOrDefault();
            return sc == null ? null : StorageProvider(sc.Name);
        }

        // ------------------------------------------------------------------ Zeichnen

        void Render()
        {
            var t = _topo;
            _canvas.Children.Clear();
            _edges.Clear();
            _side.Children.Clear();

            if (t == null) _stamp.Text = "Lade Live-Daten …";
            else if (t.Ok) _stamp.Text = $"Live · Stand {t.Time:HH:mm:ss} · alle 15 s";
            else _stamp.Text = $"Kubernetes nicht erreichbar · {t.Time:HH:mm:ss}";
            _live.Fill = t == null ? Res.Muted : t.Ok ? Res.Ok : Res.Err;
            _info.IsOpen = t != null && !t.Ok;
            if (_info.IsOpen)
            {
                _info.Severity = InfoBarSeverity.Warning;
                _info.Title = "Cluster-Daten nicht verfügbar";
                _info.Message = t.Error + " – angezeigt wird nur, was proxkube über Proxmox meldet.";
            }
            _pick.Visibility = _mode == Mode.Detail ? Visibility.Visible : Visibility.Collapsed;

            switch (_mode)
            {
                case Mode.Deps:
                    Legend(("ok", "genutzt (live gesehen)"), ("acc", "vorgesehen, Ziel installiert"), ("warn", "empfohlen, fehlt"), ("err", "Pflicht, fehlt"));
                    RenderDeps();
                    break;
                case Mode.Detail:
                    Legend(("ok", "läuft"), ("warn", "startet / unvollständig"), ("err", "Fehler"), ("", "ohne Verbindung"));
                    RenderDetail();
                    break;
                default:
                    Legend(("ok", "läuft"), ("warn", "startet / unvollständig"), ("err", "Fehler"), ("", "aus / unbekannt"));
                    RenderOverview();
                    break;
            }

            // passend einpassen: verkleinern beliebig, vergrößern höchstens um MaxZoom
            _box.MaxWidth = Math.Max(1, _canvas.Width) * MaxZoom;
            _box.MaxHeight = Math.Max(1, _canvas.Height) * MaxZoom;
            _sideScroll.Visibility = _fullScreen || _side.Children.Count == 0 ? Visibility.Collapsed : Visibility.Visible;
        }

        void Legend(params (string state, string text)[] items)
        {
            _legend.Children.Clear();
            foreach (var (k, txt) in items)
                _legend.Children.Add(new StackPanel
                {
                    Orientation = Orientation.Horizontal, Spacing = 6,
                    Children = { new Ellipse { Width = 9, Height = 9, Fill = Res.ForState(k), VerticalAlignment = VerticalAlignment.Center }, Ui.Hint(txt) },
                });
        }

        /// <summary>Zeilen zentriert anordnen, Canvas-Größe setzen; liefert die Rechtecke.</summary>
        Dictionary<FrameworkElement, Rect> Place(List<List<(FrameworkElement el, double w, double h)>> rows, Func<int, double> gapAfter)
        {
            rows = rows.Where(r => r.Count > 0).ToList();
            var rects = new Dictionary<FrameworkElement, Rect>();
            if (rows.Count == 0) { _canvas.Width = 400; _canvas.Height = 100; return rects; }
            var width = rows.Max(r => r.Sum(c => c.w) + Gap * (r.Count - 1)) + 2 * M;
            double y = M, last = 0;
            for (int i = 0; i < rows.Count; i++)
            {
                var row = rows[i];
                var x = (width - (row.Sum(c => c.w) + Gap * (row.Count - 1))) / 2;
                foreach (var (el, w, h) in row)
                {
                    rects[el] = new Rect(x, y, w, h);
                    x += w + Gap;
                }
                last = gapAfter(i);
                y += row.Max(c => c.h) + last;
            }
            _canvas.Width = width;
            _canvas.Height = y - last + M;
            return rects;
        }

        void AddBoxes(Dictionary<FrameworkElement, Rect> rects)
        {
            foreach (var (el, r) in rects)
            {
                Canvas.SetLeft(el, r.X);
                Canvas.SetTop(el, r.Y);
                _canvas.Children.Add(el);
            }
        }

        // ------------------------------------------------------------------ Ansicht 1: Übersicht

        void RenderOverview()
        {
            var s = AppState.Snapshot;
            var t = _topo;
            var rows = new List<List<(FrameworkElement el, double w, double h)>>();

            var pcBox = Box("", "Dieser PC", "proxkube Desktop " + AppState.Version, "acc", 270, 104,
                Line("Engine: proxkube · kubectl · helm", Pk.EngineOk ? null : Res.Err));
            var domain = E("CLOUDFLARE_DOMAIN");
            var hosts = t?.Ingresses.SelectMany(i => i.Hosts).Distinct().ToList() ?? new List<string>();
            FrameworkElement netBox = null;
            if (domain.Length > 0 || hosts.Count > 0)
                netBox = Box("", "Internet", domain.Length > 0 ? "Cloudflare · " + domain : "Ingress-Hosts", hosts.Count > 0 ? "ok" : "", 270, 104,
                    Line(hosts.Count == 0 ? "noch keine Ingress-Hosts" : string.Join(", ", hosts.Take(3)) + (hosts.Count > 3 ? $" +{hosts.Count - 3}" : "")));
            rows.Add(new() { (pcBox, 270, 104) });
            if (netBox != null) rows[0].Add((netBox, 270, 104));

            var hostName = s?.HostInfo.Length > 0 ? s.HostInfo : E("PROXMOX_NODE").Length > 0 ? E("PROXMOX_NODE") : "Proxmox VE";
            var storNet = string.Join(" · ", new[] { E("PROXMOX_STORAGE"), E("PROXMOX_BRIDGE") }.Where(x => x.Length > 0));
            var host = ClusterWatch.Host;
            var hostOk = host != null && host.Error.Length == 0 && host.MaxMem > 0;
            var pveState = s == null ? "" : !s.HostOk ? "err" : hostOk && host.MemPct >= 90 ? "warn" : "ok";
            var pveBox = Box("", hostName, PveText(s?.PveVersion ?? ""), pveState, 320, PveH,
                Line(E("PROXMOX_HOST").Length > 0 ? "Host " + E("PROXMOX_HOST") : "Host nicht konfiguriert"),
                Line(storNet.Length > 0 ? "Storage/Netz: " + storNet : ""),
                hostOk ? Bar("RAM", (int)Math.Round(host.MemPct)) : null,
                Line(hostOk ? $"{Gib(host.Mem)} von {Gib(host.MaxMem)} · {host.Guests.Count(g => g.Status == "running")} Gäste laufen" : ""));
            if (s?.PveVersion.Length > 0 || hostOk)
                ToolTipService.SetToolTip(pveBox, (s?.PveVersion ?? "") + (hostOk ? "\n\nGäste auf dem Host:\n" + string.Join("\n",
                    host.Guests.Select(g => $"{(g.Type == "lxc" ? "CT" : "VM")} {g.Vmid} {g.Name} · {g.Status} · {Gib(g.Mem)} / {Gib(g.MaxMem)}")) : ""));
            // Mehrere Proxmox-Hosts (HA-Cluster): je Host ein Kasten, die VMs hängen an ihrem echten Host
            var vmHosts = (s?.Vms ?? new List<VmRow>()).Select(v => v.Node).Where(x => x.Length > 0).Distinct().OrderBy(x => x).ToList();
            var hostBoxes = new Dictionary<string, FrameworkElement>();
            if (vmHosts.Count > 1)
            {
                var hostRow = new List<(FrameworkElement el, double w, double h)>();
                foreach (var hn in vmHosts)
                {
                    var on = s.Vms.Where(v => v.Node == hn).ToList();
                    var up = on.Count(v => v.Status.StartsWith("running"));
                    var here = hostOk && host.Node == hn;
                    var hb = Box("", hn, up == 0 ? "Host ausgefallen?" : "Proxmox-Host", up == 0 ? "err" : up < on.Count ? "warn" : "ok", 260, PveH,
                        Line($"{up}/{on.Count} Cluster-VMs laufen"),
                        Line(string.Join(", ", on.Select(v => ShortVm(v.Name)))),
                        here ? Bar("RAM", (int)Math.Round(host.MemPct)) : null,
                        Line(here ? "verbunden (" + E("PROXMOX_HOST") + ")" : ""));
                    hostBoxes[hn] = hb;
                    hostRow.Add((hb, 260, PveH));
                }
                rows.Add(hostRow);
            }
            else rows.Add(new() { (pveBox, 320, PveH) });

            var nodes = t?.Nodes ?? new List<Topology.KNode>();
            var used = new HashSet<string>();
            var vmRow = new List<(FrameworkElement el, double w, double h)>();
            var nodeBoxes = new List<FrameworkElement>();
            foreach (var vm in (s?.Vms ?? new List<VmRow>()).OrderBy(v => hostBoxes.Count > 0 ? v.Node : ""))
            {
                var n = nodes.FirstOrDefault(x => x.Name.Equals(vm.Name, StringComparison.OrdinalIgnoreCase))
                        ?? nodes.FirstOrDefault(x => !used.Contains(x.Name) && (x.Name.Contains(vm.Name, StringComparison.OrdinalIgnoreCase) || vm.Name.Contains(x.Name, StringComparison.OrdinalIgnoreCase)));
                if (n != null) used.Add(n.Name);
                var box = VmBox(vm, n, s);
                box.Tag ??= vm.Node;
                vmRow.Add((box, VmW, VmH));
                if (n != null || vm.Status.StartsWith("running")) nodeBoxes.Add(box);
            }
            foreach (var n in nodes.Where(x => !used.Contains(x.Name)))
            {
                var box = VmBox(null, n, s);
                vmRow.Add((box, VmW, VmH));
                nodeBoxes.Add(box);
            }
            if (vmRow.Count == 0)
                vmRow.Add((Box("", "Keine VMs", s == null ? "Noch kein Status geladen" : s.VmHint.Length > 0 ? s.VmHint : "Cluster noch nicht installiert", "", VmW, 90), VmW, 90));
            rows.Add(vmRow);

            var pods = t?.Pods ?? new List<Topology.KPod>();
            var nsGroups = NsGroups();
            var cni = E("CNI_PLUGIN").Length > 0 ? E("CNI_PLUGIN") : pods.Any(p => p.Ns == "kube-flannel") ? "flannel" : pods.Any(p => p.Name.StartsWith("cilium")) ? "cilium" : "?";
            var sc = t?.StorageClasses.OrderByDescending(x => x.Default).FirstOrDefault();
            var ingress = Installed.Any(a => a.Name == "traefik") || pods.Any(p => p.Name.StartsWith("traefik")) ? "Traefik" : pods.Any(p => p.Name.Contains("ingress-nginx")) ? "ingress-nginx" : "keiner";
            var bad = pods.Count(p => p.State == "err");
            var platState = t == null ? "" : !t.Ok ? "err" : PodsState(pods, false);
            var ver = nodes.Select(n => n.Version).FirstOrDefault(v => v.Length > 0) ?? "";
            _nsCols = OverviewColumns(nsGroups.Count);
            var platW = Math.Max(640, Math.Min(_nsCols, Math.Max(1, nsGroups.Count)) * (NsW + Gap) - Gap);
            var stats = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 26, Margin = new Thickness(0, 8, 0, 0) };
            stats.Children.Add(Stat("Kubernetes", ver.Length > 0 ? ver : "–"));
            stats.Children.Add(Stat("Netzwerk (CNI)", cni));
            stats.Children.Add(Stat("Speicher", sc == null ? "keine StorageClass" : sc.Name + (sc.Default ? " (Standard)" : "")));
            stats.Children.Add(Stat("Ingress", ingress));
            stats.Children.Add(Stat("Pods", t == null ? "–" : $"{pods.Count(p => p.State == "ok")}/{pods.Count}" + (bad > 0 ? $" · {bad} Fehler" : "")));
            stats.Children.Add(Stat("Services", t == null ? "–" : t.Services.Count.ToString()));
            stats.Children.Add(Stat("Volumes", t == null ? "–" : $"{t.Pvcs.Count(p => p.Status == "Bound")}/{t.Pvcs.Count}"));
            var plat = Box("", "Cluster " + (s?.ClusterName ?? AppState.Cfg.ConfigLabel), E("DEPLOY_TARGET").Length > 0 ? "Ziel: " + E("DEPLOY_TARGET") : "Kubernetes-Plattform", platState, platW, 104, stats);
            rows.Add(new() { (plat, platW, 104) });

            var nsBoxes = new List<FrameworkElement>();
            var order = OrderNs(nsGroups.Keys);
            for (int i = 0; i < order.Count; i += _nsCols)
            {
                var row = new List<(FrameworkElement el, double w, double h)>();
                foreach (var ns in order.Skip(i).Take(_nsCols))
                {
                    var b = NsBox(ns, nsGroups[ns]);
                    row.Add((b, NsW, NsH));
                    nsBoxes.Add(b);
                }
                rows.Add(row);
            }

            var rects = Place(rows, i => i >= 3 ? Gap : RowGap);

            if (hostBoxes.Count > 0)
            {
                foreach (var hb in hostBoxes.Values) Edge(rects[pcBox], rects[hb], Res.Accent, null);
                foreach (var (el, _, _) in vmRow)
                    if (el.Tag is string hn && hostBoxes.TryGetValue(hn, out var hb)) Edge(rects[hb], rects[el], Res.Muted, null);
            }
            else
            {
                Edge(rects[pcBox], rects[pveBox], Res.Accent, "SSH · API");
                foreach (var (el, _, _) in vmRow) Edge(rects[pveBox], rects[el], Res.Muted, null);
            }
            foreach (var nb in nodeBoxes) Edge(rects[nb], rects[plat], Res.Accent, null);
            if (netBox != null) Edge(rects[netBox], rects[plat], hosts.Count > 0 ? Res.Ok : Res.Muted, ingress != "keiner" ? ingress : null, side: true);
            var firstNsY = rects[plat].Y + rects[plat].Height + RowGap;
            foreach (var nb in nsBoxes)
                if (rects[nb].Y <= firstNsY + 1)   // nur die erste Reihe direkt; weitere hängen optisch darunter
                    Edge(rects[plat], rects[nb], (Brush)nb.Tag ?? Res.Muted, null);
            AddBoxes(rects);
        }

        static string Gib(long b) => $"{b / 1073741824.0:0.0} GiB";

        /// <summary>"pve-manager/9.2.21/4f6e0ac8 (running kernel: …)" → "Proxmox VE 9.2.21".</summary>
        static string PveText(string v)
        {
            if (v.Length == 0) return "Proxmox VE";
            var parts = v.Split('/');
            return parts.Length >= 2 && parts[0].StartsWith("pve-manager") ? "Proxmox VE " + parts[1] : v;
        }

        // ------------------------------------------------------------------ Ansicht 2: Abhängigkeiten

        class DepEdge
        {
            public string From = "", To = "";
            public bool Declared, Live, Hard;
            public HashSet<string> Kinds = new();
            public List<string> Reasons = new();
        }

        void RenderDeps()
        {
            var installed = Installed.Where(a => a.Name.Length > 0).ToList();
            var names = installed.Select(a => a.Name).ToHashSet();
            var deps = _deps ?? AddonGraph.Cached ?? new Dictionary<string, AddonGraph.Info>();
            var edges = new Dictionary<(string, string), DepEdge>();
            var defStorage = DefaultStorageProvider();

            DepEdge EdgeFor(string from, string to)
            {
                if (!edges.TryGetValue((from, to), out var e)) edges[(from, to)] = e = new DepEdge { From = from, To = to };
                return e;
            }

            foreach (var a in installed)
            {
                // laut proxkube
                if (deps.TryGetValue(a.Name, out var info))
                    foreach (var d in info.Deps.Where(d => d.Addon.Length > 0))
                    {
                        var target = d.Addon;
                        // "longhorn" steht für persistenten Speicher – local-path erfüllt das auch
                        if (d.Kind == "Speicher" && !names.Contains(target) && defStorage != null) target = defStorage;
                        if (target == a.Name) continue;
                        var e = EdgeFor(a.Name, target);
                        e.Declared = true;
                        e.Hard |= d.Hard;
                        e.Kinds.Add(d.Kind);
                        e.Reasons.Add(d.Reason);
                    }

                // live im Cluster beobachtet
                if (_topo == null || a.Namespace.Length == 0) continue;
                var ns = a.Namespace;
                if (ns == "kube-system") continue;   // gemeinsamer Namespace – Zuordnung wäre geraten
                foreach (var pvc in _topo.Pvcs.Where(p => p.Ns == ns && p.Class.Length > 0))
                {
                    var prov = StorageProvider(pvc.Class);
                    if (prov == a.Name) continue;
                    var e = EdgeFor(a.Name, prov);
                    e.Live = true;
                    e.Kinds.Add("Speicher");
                }
                foreach (var ing in _topo.Ingresses.Where(i => i.Ns == ns))
                {
                    var ctrl = names.Contains("traefik") || ing.Class.Contains("traefik") ? "traefik" : ing.Class.Length > 0 ? "ic:" + ing.Class : "traefik";
                    if (ctrl != a.Name) { var e = EdgeFor(a.Name, ctrl); e.Live = true; e.Kinds.Add("Ingress"); }
                    if (ing.CertManager && a.Name != "cert-manager") { var e = EdgeFor(a.Name, "cert-manager"); e.Live = true; e.Kinds.Add("TLS-Zertifikat"); }
                }
                if (names.Contains("metallb") && a.Name != "metallb" && _topo.Services.Any(x => x.Ns == ns && x.Type == "LoadBalancer"))
                {
                    var e = EdgeFor(a.Name, "metallb");
                    e.Live = true;
                    e.Kinds.Add("LoadBalancer");
                }
            }

            // Knoten: installierte Add-ons + Ziele, die fehlen oder keine Add-ons sind
            var keys = names.Union(edges.Values.Select(e => e.To)).ToList();
            if (keys.Count == 0)
            {
                _canvas.Width = 600; _canvas.Height = 140;
                var empty = Ui.Hint(AppState.Snapshot == null ? "Noch kein Status geladen." : "Keine Add-ons installiert.");
                Canvas.SetLeft(empty, M); Canvas.SetTop(empty, M);
                _canvas.Children.Add(empty);
                return;
            }

            // Ebenen: Grundlagen (keine Abhängigkeiten) unten, Anwendungen oben
            var outgoing = keys.ToDictionary(k => k, k => edges.Values.Where(e => e.From == k).Select(e => e.To).ToList());
            var depth = new Dictionary<string, int>();
            int Depth(string k, HashSet<string> seen)
            {
                if (depth.TryGetValue(k, out var d)) return d;
                if (!seen.Add(k)) return 0;   // Zyklus
                d = outgoing.TryGetValue(k, out var outs) && outs.Count > 0 ? 1 + outs.Max(o => Depth(o, seen)) : 0;
                seen.Remove(k);
                return depth[k] = d;
            }
            foreach (var k in keys) Depth(k, new HashSet<string>());
            var maxD = depth.Values.Max();

            // von unten nach oben anordnen, jede Reihe nach der Lage ihrer Abhängigkeiten sortiert
            var xPos = new Dictionary<string, double>();
            var layers = new List<List<string>>();
            for (int d = 0; d <= maxD; d++)
            {
                var layer = keys.Where(k => depth[k] == d).ToList();
                if (d == 0) layer = layer.OrderBy(k => k).ToList();
                else layer = layer.OrderBy(k => outgoing[k].Where(xPos.ContainsKey).Select(o => xPos[o]).DefaultIfEmpty(0).Average()).ThenBy(k => k).ToList();
                for (int i = 0; i < layer.Count; i++) xPos[layer[i]] = i - (layer.Count - 1) / 2.0;
                layers.Add(layer);
            }
            layers.Reverse();

            var boxes = new Dictionary<string, FrameworkElement>();
            var rows = new List<List<(FrameworkElement el, double w, double h)>>();
            var groups = NsGroups();
            foreach (var layer in layers)
            {
                var row = new List<(FrameworkElement el, double w, double h)>();
                foreach (var k in layer)
                {
                    var b = DepBox(k, names.Contains(k), installed.FirstOrDefault(a => a.Name == k), groups, edges.Values.Count(e => e.To == k));
                    boxes[k] = b;
                    row.Add((b, DepW, DepH));
                }
                rows.Add(row);
            }
            var rects = Place(rows, _ => RowGap + 26);

            foreach (var e in edges.Values)
            {
                var missing = !names.Contains(e.To);
                var brush = e.Live ? Res.Ok : missing ? (e.Hard ? Res.Err : Res.Warn) : Res.Accent;
                var label = string.Join(" · ", e.Kinds.Take(2));
                var path = Edge(rects[boxes[e.From]], rects[boxes[e.To]], brush, label, flow: e.Live, labelT: 0.3);
                var tip = $"{AddonLabel(e.From)} → {NodeLabel(e.To)}\n"
                          + (e.Live ? "Live genutzt (Ingress/Volumes/LoadBalancer im Cluster gesehen)\n" : "")
                          + (e.Declared ? (e.Hard ? "Pflicht laut proxkube" : "Empfohlen laut proxkube") + (missing ? " – nicht installiert" : "") + "\n" : "")
                          + string.Join("\n", e.Reasons.Distinct().Select(r => "· " + r));
                ToolTipService.SetToolTip(path, tip.TrimEnd());
            }
            AddBoxes(rects);

            var note = AddonGraph.Error.Length > 0 && _deps != null && _deps.Count == 0
                ? AddonGraph.Error
                : "Pfeile zeigen vom Add-on zu dem, was es braucht. Grün und animiert: im Cluster tatsächlich genutzt (Ingress, Volumes, LoadBalancer). Lila: laut proxkube vorgesehen. Gelb/rot: empfohlen bzw. Pflicht, aber nicht installiert. Mit der Maus über einer Linie stehen die Gründe; Klick auf ein Add-on zeigt seinen Aufbau.";
            _side.Children.Add(Ui.Hint(note));
        }

        string NodeLabel(string key) =>
            key.StartsWith("sc:") ? "StorageClass " + key[3..]
            : key.StartsWith("ic:") ? "Ingress-Controller " + key[3..]
            : AddonLabel(key);

        Border DepBox(string key, bool installed, AddonRow row, Dictionary<string, List<Topology.KPod>> groups, int usedBy)
        {
            if (!installed)
            {
                var pseudo = key.StartsWith("sc:") || key.StartsWith("ic:");
                var bx = Box(pseudo ? "" : "", NodeLabel(key), pseudo ? "im Cluster vorhanden" : "nicht installiert", pseudo ? "" : "warn", DepW, DepH,
                    Line(usedBy > 0 ? $"gebraucht von {usedBy} Add-on{(usedBy == 1 ? "" : "s")}" : ""));
                if (!pseudo) bx.Opacity = 0.75;
                return bx;
            }
            var ns = row?.Namespace ?? "";
            var pods = ns.Length > 0 && ns != "kube-system" && groups.TryGetValue(ns, out var p) ? p : new List<Topology.KPod>();
            var state = ns == "kube-system" ? "ok" : PodsState(pods, true);
            var cat = _deps != null && _deps.TryGetValue(key, out var info) && info.Category.Length > 0 ? info.Category : row?.Category ?? "";
            var b = Box("", AddonLabel(key), string.Join(" · ", new[] { cat, ns }.Where(x => x.Length > 0)), state, DepW, DepH,
                Line(ns == "kube-system" ? "läuft in kube-system" : $"{pods.Count(x => x.State == "ok")}/{pods.Count} Pods"),
                Line(usedBy > 0 ? $"gebraucht von {usedBy} Add-on{(usedBy == 1 ? "" : "s")}" : "Endanwendung", usedBy > 0 ? Res.Accent : null));
            if (ns.Length > 0) Clickable(b, () => OpenDetail(ns));
            return b;
        }

        // ------------------------------------------------------------------ Ansicht 3: Add-on im Detail

        void FillPick(List<string> order)
        {
            _filling = true;
            try
            {
                _pickKeys.Clear();
                _pick.Items.Clear();
                foreach (var ns in order)
                {
                    _pickKeys.Add(ns);
                    var title = NsTitle(ns);
                    _pick.Items.Add(title == ns ? ns : $"{title}  ({ns})");
                }
                _pick.SelectedIndex = _detailNs == null ? -1 : _pickKeys.IndexOf(_detailNs);
            }
            finally { _filling = false; }
        }

        void RenderDetail()
        {
            var groups = NsGroups();
            var order = OrderNs(groups.Keys);
            if (_detailNs == null || !groups.ContainsKey(_detailNs)) _detailNs = order.FirstOrDefault();
            FillPick(order);
            if (_detailNs == null || _topo == null)
            {
                _canvas.Width = 600; _canvas.Height = 140;
                var empty = Ui.Hint(_topo == null ? "Lade Live-Daten …" : "Keine Namespaces gefunden.");
                Canvas.SetLeft(empty, M); Canvas.SetTop(empty, M);
                _canvas.Children.Add(empty);
                return;
            }

            var ns = _detailNs;
            var t = _topo;
            var pods = groups[ns];
            var ings = t.Ingresses.Where(i => i.Ns == ns).ToList();
            var svcs = t.Services.Where(x => x.Ns == ns).OrderBy(x => x.Name).ToList();
            var pvcs = t.Pvcs.Where(x => x.Ns == ns).OrderBy(x => x.Name).ToList();
            var workloads = pods.GroupBy(p => (p.OwnerKind, p.Owner)).OrderBy(g => g.Key.Owner).ToList();
            var addons = Installed.Where(a => a.Namespace == ns).ToList();
            var webAddon = addons.FirstOrDefault(a => WebUi.HasUi(a.Name));

            // Zeile 0: Einstiege
            var entries = new List<(FrameworkElement el, double w, double h)>();
            var entryOf = new Dictionary<FrameworkElement, List<string>>();
            foreach (var ing in ings)
            {
                var b = Box("", "Ingress " + ing.Name, ing.Hosts.Count > 0 ? string.Join(", ", ing.Hosts) : "ohne Host", "ok", DetW, DetH,
                    Line("Klasse: " + (ing.Class.Length > 0 ? ing.Class : "Standard") + (ing.Tls ? " · TLS" : "") + (ing.CertManager ? " · cert-manager" : "")));
                entries.Add((b, DetW, DetH));
                entryOf[b] = ing.Backends;
            }
            if (webAddon != null)
            {
                var b = Box("", "Port-Forward", "proxkube Desktop → 127.0.0.1", "acc", DetW, DetH, Line("Knopf „Öffnen“ unten"));
                entries.Add((b, DetW, DetH));
                var hint = svcs.FirstOrDefault(x => x.Name == webAddon.Name) ?? svcs.FirstOrDefault(x => x.Name.Contains(webAddon.Name)) ?? svcs.FirstOrDefault(x => x.Selector.Count > 0);
                entryOf[b] = hint == null ? new List<string>() : new List<string> { hint.Name };
            }

            // Zeile 1: Services (max. 10)
            var svcBoxes = new Dictionary<string, FrameworkElement>();
            var svcRow = new List<(FrameworkElement el, double w, double h)>();
            foreach (var x in svcs.Take(10))
            {
                var targets = pods.Where(x.Selects).ToList();
                var state = targets.Count == 0 ? "" : PodsState(targets, false);
                var b = Box("", x.Name, (x.Type.Length > 0 ? x.Type : "Service") + (x.Ports.Length > 0 ? " · :" + x.Ports : ""), state, DetW, DetH,
                    Line(x.External.Length > 0 ? "extern " + x.External : targets.Count == 0 ? "keine passenden Pods" : $"→ {targets.Count} Pod{(targets.Count == 1 ? "" : "s")}"));
                svcBoxes[x.Name] = b;
                svcRow.Add((b, DetW, DetH));
            }

            // Zeile 2: Workloads
            var wlBoxes = new Dictionary<(string, string), FrameworkElement>();
            var wlRow = new List<(FrameworkElement el, double w, double h)>();
            foreach (var g in workloads)
            {
                var list = g.ToList();
                var dots = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 4, Margin = new Thickness(0, 6, 0, 0) };
                foreach (var p in list.Take(14))
                {
                    var e = new Ellipse { Width = 9, Height = 9, Fill = Res.ForState(p.State) };
                    ToolTipService.SetToolTip(e, PodText(p));
                    dots.Children.Add(e);
                }
                var restarts = list.Sum(p => p.Restarts);
                var term = list.Where(p => p.LastTerm.Length > 0).OrderByDescending(p => p.LastTermAt).FirstOrDefault();
                var info = term != null ? Line($"zuletzt {term.LastTerm}{(term.LastTermAt is { } at ? " um " + at.ToString("HH:mm") : "")} · {restarts} Neustarts", Res.Err)
                    : Line(restarts > 0 ? $"{restarts} Neustarts" : list.Select(p => p.Node).FirstOrDefault(n => n.Length > 0) is { } node ? "auf " + node : "");
                var b = Box("", g.Key.Owner, $"{KindDe(g.Key.OwnerKind)} · {list.Count(p => p.State == "ok")}/{list.Count} bereit", PodsState(list, false), DetW, DetH,
                    dots, info, Line("Klicken für Logs", Res.Accent));
                ToolTipService.SetToolTip(b, string.Join("\n", list.Take(20).Select(PodText)));
                Clickable(b, () => ShowLogs(ns, list.Select(p => p.Name).ToList()));
                wlBoxes[g.Key] = b;
                wlRow.Add((b, DetW, DetH));
            }

            // Zeile 3: Volumes, Zeile 4: StorageClasses
            var pvcBoxes = new Dictionary<string, FrameworkElement>();
            var pvcRow = new List<(FrameworkElement el, double w, double h)>();
            foreach (var v in pvcs)
            {
                var b = Box("", v.Name, $"{(v.Size.Length > 0 ? v.Size : "?")} · {v.Status}", v.Status == "Bound" ? "ok" : "warn", DetW, DetH - 20,
                    Line(v.Class.Length > 0 ? "StorageClass " + v.Class : "ohne StorageClass"));
                pvcBoxes[v.Name] = b;
                pvcRow.Add((b, DetW, DetH - 20));
            }
            var scBoxes = new Dictionary<string, FrameworkElement>();
            var scRow = new List<(FrameworkElement el, double w, double h)>();
            foreach (var cls in pvcs.Select(v => v.Class).Where(c => c.Length > 0).Distinct())
            {
                var sc = t.StorageClasses.FirstOrDefault(x => x.Name == cls);
                var prov = StorageProvider(cls);
                var b = Box("", cls + (sc?.Default == true ? " (Standard)" : ""), sc?.Provisioner ?? "StorageClass fehlt", sc == null ? "err" : "ok", DetW, DetH - 20,
                    Line(prov.StartsWith("sc:") ? "" : "Add-on: " + AddonLabel(prov), Res.Accent));
                if (!prov.StartsWith("sc:")) { var pns = Installed.FirstOrDefault(a => a.Name == prov)?.Namespace; if (!string.IsNullOrEmpty(pns)) Clickable(b, () => OpenDetail(pns)); }
                scBoxes[cls] = b;
                scRow.Add((b, DetW, DetH - 20));
            }

            if (entries.Count + svcRow.Count + wlRow.Count + pvcRow.Count == 0)
            {
                _canvas.Width = 600; _canvas.Height = 140;
                var empty = Ui.Hint($"In {ns} laufen keine Pods und es gibt keine Services oder Volumes.");
                Canvas.SetLeft(empty, M); Canvas.SetTop(empty, M);
                _canvas.Children.Add(empty);
            }
            else
            {
                var rects = Place(new() { entries, svcRow, wlRow, pvcRow, scRow }, _ => RowGap);

                foreach (var (el, backends) in entryOf)
                    foreach (var name in backends)
                        if (svcBoxes.TryGetValue(name, out var sb)) Edge(rects[el], rects[sb], Res.Accent, null);
                foreach (var x in svcs.Where(sv => svcBoxes.ContainsKey(sv.Name)))
                    foreach (var g in workloads.Where(g => g.Any(x.Selects)))
                        Edge(rects[svcBoxes[x.Name]], rects[wlBoxes[g.Key]], Res.ForState(PodsState(g.ToList(), false)), null);
                foreach (var g in workloads)
                    foreach (var claim in g.SelectMany(p => p.Claims).Distinct())
                        if (pvcBoxes.TryGetValue(claim, out var pb)) Edge(rects[wlBoxes[g.Key]], rects[pb], Res.Muted, null);
                foreach (var v in pvcs.Where(v => v.Class.Length > 0))
                    Edge(rects[pvcBoxes[v.Name]], rects[scBoxes[v.Class]], Res.Muted, null);
                AddBoxes(rects);
            }

            DetailSide(ns, addons, webAddon);
        }

        static string KindDe(string kind) => kind switch
        {
            "Deployment" => "Deployment",
            "StatefulSet" => "StatefulSet (mit festem Speicher)",
            "DaemonSet" => "DaemonSet (auf jedem Node)",
            "Job" => "Job",
            "Pod" => "einzelner Pod",
            "Node" => "statischer Pod",
            _ => kind,
        };

        void DetailSide(string ns, List<AddonRow> addons, AddonRow webAddon)
        {
            var title = NsTitle(ns);
            var buttons = new List<UIElement>();
            if (webAddon != null)
                buttons.Add(Ui.Btn("Öffnen", "", async (_, _) =>
                {
                    AppState.Toast($"{webAddon.Label}: Verbindung wird aufgebaut …", InfoBarSeverity.Informational);
                    try { Tools.OpenUrl(await Task.Run(() => WebUi.Start(webAddon.Name, webAddon.Namespace))); }
                    catch (Exception ex) { AppState.Toast($"{webAddon.Label}: {ex.Message}", InfoBarSeverity.Error); }
                }, true));
            if (addons.Count > 0) buttons.Add(Ui.Btn("Zu den Add-ons", "", (_, _) => AppState.Window?.Navigate("addons")));
            buttons.Add(Ui.Btn("Abhängigkeiten", "", (_, _) => _view.SelectedItem = _itemDeps));

            var deps = _deps ?? AddonGraph.Cached ?? new Dictionary<string, AddonGraph.Info>();
            var names = Installed.Select(a => a.Name).ToHashSet();
            var defStorage = DefaultStorageProvider();
            var needs = new StackPanel { Spacing = 6 };
            var usedBy = new StackPanel { Spacing = 6 };
            foreach (var a in addons)
                if (deps.TryGetValue(a.Name, out var info))
                    foreach (var d in info.Deps)
                    {
                        string what, state;
                        if (d.Addon.Length > 0)
                        {
                            var ok = names.Contains(d.Addon) || (d.Kind == "Speicher" && defStorage != null);
                            var via = !names.Contains(d.Addon) && ok ? " (erfüllt durch " + NodeLabel(defStorage) + ")" : "";
                            what = AddonLabel(d.Addon) + via;
                            state = ok ? "ok" : d.Hard ? "err" : "warn";
                        }
                        else
                        {
                            what = "Einstellung " + d.Env;
                            state = E(d.Env).Length > 0 ? "ok" : d.Hard ? "err" : "warn";
                        }
                        needs.Children.Add(DepLine(state, what, (d.Hard ? "Pflicht · " : "empfohlen · ") + d.Reason));
                    }
            foreach (var (name, other) in deps)
                if (names.Contains(name) && !addons.Any(a => a.Name == name))
                    foreach (var od in other.Deps.Where(x => addons.Any(a => a.Name == x.Addon) || (x.Kind == "Speicher" && addons.Any(a => a.Name == defStorage))))
                        usedBy.Children.Add(DepLine("acc", AddonLabel(name), od.Reason));
            if (needs.Children.Count == 0) needs.Children.Add(Ui.Hint(addons.Count == 0 ? "Kein proxkube-Add-on in diesem Namespace." : "Keine Abhängigkeiten."));
            if (usedBy.Children.Count == 0) usedBy.Children.Add(Ui.Hint("Kein anderes installiertes Add-on hängt davon ab."));

            var grid = new Grid { ColumnSpacing = 16 };
            grid.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            grid.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            var left = Ui.Card("Benötigt", null, needs);
            var right = Ui.Card("Wird gebraucht von", null, usedBy);
            Grid.SetColumn(right, 1);
            grid.Children.Add(left);
            grid.Children.Add(right);

            var headRow = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8 };
            headRow.Children.Add(new TextBlock { Text = title + (title != ns ? $"  ·  {ns}" : ""), FontSize = 18, FontWeight = FontWeights.SemiBold, VerticalAlignment = VerticalAlignment.Center, Margin = new Thickness(0, 0, 12, 0) });
            foreach (var b in buttons) headRow.Children.Add(b);
            _side.Children.Add(headRow);
            _side.Children.Add(grid);
            var nsIssues = Advisor.Analyze(_topo, ns);
            if (nsIssues.Count > 0)
                _side.Children.Add(Ui.Card("Probleme & Lösungen", null, AdvisorView.Build(() => XamlRoot, nsIssues)));
            _side.Children.Add(EventsCard(ns));
        }

        readonly Dictionary<string, (DateTime at, List<Topology.KEvent> list)> _events = new();
        readonly HashSet<string> _eventsLoading = new();

        /// <summary>Letzte Kubernetes-Ereignisse des Namespace (Warnungen zuerst sichtbar), 20 s zwischengespeichert.</summary>
        UIElement EventsCard(string ns)
        {
            var body = new StackPanel { Spacing = 6 };
            if (_events.TryGetValue(ns, out var cached))
            {
                var shown = cached.list.Take(12).ToList();
                foreach (var e in shown)
                    body.Children.Add(DepLine(e.Warning ? "warn" : "ok",
                        $"{e.Time:HH:mm} · {e.Reason}{(e.Count > 1 ? $" ({e.Count}×)" : "")} · {e.Object}", e.Message));
                if (shown.Count == 0) body.Children.Add(Ui.Hint("Keine Ereignisse in der letzten Stunde (Kubernetes hebt sie ca. 1 h auf)."));
            }
            else body.Children.Add(Ui.Hint("Lade Ereignisse …"));

            if ((!_events.TryGetValue(ns, out var c) || DateTime.Now - c.at > TimeSpan.FromSeconds(20)) && _eventsLoading.Add(ns))
                LoadEvents(ns);
            return Ui.Card("Letzte Ereignisse", "Was Kubernetes in diesem Namespace gemeldet hat – z. B. Neustarts, OOMKilled, fehlende Volumes.", body);
        }

        async void LoadEvents(string ns)
        {
            try
            {
                var list = await Task.Run(() => Topology.LoadEvents(ns));
                _events[ns] = (DateTime.Now, list);
            }
            catch (Exception ex)
            {
                App.Log("Events", ex);
                _events[ns] = (DateTime.Now, new List<Topology.KEvent>());
            }
            finally
            {
                _eventsLoading.Remove(ns);
            }
            if (_shown && _mode == Mode.Detail && _detailNs == ns) Render();
        }

        /// <summary>Logs der Pods eines Workloads in einem Dialog (kubectl logs, alle Container, letzte 300 Zeilen).</summary>
        void ShowLogs(string ns, List<string> pods) => LogDialog.Show(XamlRoot, ns, pods);

        /// <summary>Diagramm als PNG speichern (doppelte Auflösung, dunkler Hintergrund).</summary>
        async void ExportPng()
        {
            try
            {
                var picker = new Windows.Storage.Pickers.FileSavePicker { SuggestedFileName = $"proxkube-architektur-{DateTime.Now:yyyyMMdd-HHmm}" };
                picker.FileTypeChoices.Add("PNG-Bild", new List<string> { ".png" });
                WinRT.Interop.InitializeWithWindow.Initialize(picker, WinRT.Interop.WindowNative.GetWindowHandle(AppState.Window));
                var file = await picker.PickSaveFileAsync();
                if (file == null) return;

                var old = _canvas.Background;
                _canvas.Background = Res.Brush("SolidBackgroundFillColorBaseBrush", Windows.UI.Color.FromArgb(255, 0x1C, 0x1C, 0x1C));
                var rtb = new Microsoft.UI.Xaml.Media.Imaging.RenderTargetBitmap();
                try
                {
                    await rtb.RenderAsync(_canvas, (int)(_canvas.Width * 2), (int)(_canvas.Height * 2));
                }
                finally
                {
                    _canvas.Background = old;
                }
                var pixels = await rtb.GetPixelsAsync();
                using (var stream = await file.OpenAsync(Windows.Storage.FileAccessMode.ReadWrite))
                {
                    stream.Size = 0;
                    var enc = await Windows.Graphics.Imaging.BitmapEncoder.CreateAsync(Windows.Graphics.Imaging.BitmapEncoder.PngEncoderId, stream);
                    enc.SetPixelData(Windows.Graphics.Imaging.BitmapPixelFormat.Bgra8, Windows.Graphics.Imaging.BitmapAlphaMode.Premultiplied,
                        (uint)rtb.PixelWidth, (uint)rtb.PixelHeight, 192, 192,
                        System.Runtime.InteropServices.WindowsRuntime.WindowsRuntimeBufferExtensions.ToArray(pixels));
                    await enc.FlushAsync();
                }
                AppState.Toast("Diagramm gespeichert: " + file.Path, InfoBarSeverity.Success);
            }
            catch (Exception ex)
            {
                AppState.Toast("Bild konnte nicht gespeichert werden: " + ex.Message, InfoBarSeverity.Error);
            }
        }

        static UIElement DepLine(string state, string title, string sub)
        {
            var g = new Grid { ColumnSpacing = 10 };
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            var dot = new Ellipse { Width = 9, Height = 9, Fill = Res.ForState(state), VerticalAlignment = VerticalAlignment.Top, Margin = new Thickness(0, 6, 0, 0) };
            var txt = new StackPanel
            {
                Children =
                {
                    new TextBlock { Text = title, FontWeight = FontWeights.SemiBold, TextWrapping = TextWrapping.Wrap },
                    new TextBlock { Text = sub, FontSize = 12, Foreground = Res.TextSecondary, TextWrapping = TextWrapping.Wrap },
                },
            };
            Grid.SetColumn(txt, 1);
            g.Children.Add(dot);
            g.Children.Add(txt);
            return g;
        }

        // ------------------------------------------------------------------ Linien

        Path Edge(Rect a, Rect b, Brush brush, string label, bool flow = true, bool side = false, double labelT = 0.5)
        {
            var start = new Point(a.X + a.Width / 2, a.Y + a.Height);
            var end = side ? new Point(Math.Min(b.X + b.Width - 60, Math.Max(b.X + 60, start.X)), b.Y) : new Point(b.X + b.Width / 2, b.Y);
            // Linie nach oben (Abhängigkeit in höherer Reihe): von oben an der Quelle zum unteren Rand des Ziels
            if (end.Y < start.Y)
            {
                start = new Point(a.X + a.Width / 2, a.Y);
                end = new Point(b.X + b.Width / 2, b.Y + b.Height);
            }
            var dy = (end.Y - start.Y) / 2;
            if (Math.Abs(dy) < 30) dy = dy < 0 ? -30 : 30;
            var p1 = new Point(start.X, start.Y + dy);
            var p2 = new Point(end.X, end.Y - dy);
            var fig = new PathFigure { StartPoint = start, IsClosed = false, IsFilled = false };
            fig.Segments.Add(new BezierSegment { Point1 = p1, Point2 = p2, Point3 = end });
            var geo = new PathGeometry();
            geo.Figures.Add(fig);
            var path = new Path
            {
                Data = geo, Stroke = brush, StrokeThickness = flow ? 2 : 1.6, Opacity = flow ? 0.8 : 0.6,
                StrokeDashArray = flow ? new DoubleCollection { 5, 4 } : new DoubleCollection { 1.5, 3.5 },
                StrokeDashCap = PenLineCap.Round,
            };
            _canvas.Children.Add(path);
            if (flow) _edges.Add(path);
            var dot = new Ellipse { Width = 8, Height = 8, Fill = brush };
            Canvas.SetLeft(dot, end.X - 4);
            Canvas.SetTop(dot, end.Y - 4);
            _canvas.Children.Add(dot);

            if (string.IsNullOrEmpty(label)) return path;
            var u = 1 - labelT;
            var lx = u * u * u * start.X + 3 * u * u * labelT * p1.X + 3 * u * labelT * labelT * p2.X + labelT * labelT * labelT * end.X;
            var ly = u * u * u * start.Y + 3 * u * u * labelT * p1.Y + 3 * u * labelT * labelT * p2.Y + labelT * labelT * labelT * end.Y;
            var tag = new Border
            {
                Background = Res.Brush("SolidBackgroundFillColorBaseBrush", Windows.UI.Color.FromArgb(255, 0x1C, 0x1C, 0x1C)),
                BorderBrush = brush, BorderThickness = new Thickness(1), CornerRadius = new CornerRadius(8),
                Padding = new Thickness(8, 2, 8, 3),
                Child = new TextBlock { Text = label, FontSize = 11, Foreground = Res.TextSecondary },
            };
            Canvas.SetLeft(tag, lx + 8);
            Canvas.SetTop(tag, ly - 11);
            _canvas.Children.Add(tag);
            return path;
        }

        // ------------------------------------------------------------------ Kästen

        static Border Box(string glyph, string title, string sub, string state, double w, double h, params UIElement[] extra)
        {
            var stateBrush = Res.ForState(state);
            var head = new Grid { ColumnSpacing = 10 };
            head.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            head.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            head.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            var icon = new Border
            {
                Width = 34, Height = 34, CornerRadius = new CornerRadius(8),
                Background = Res.Brush("SubtleFillColorSecondaryBrush", Windows.UI.Color.FromArgb(20, 255, 255, 255)),
                Child = new FontIcon { Glyph = glyph, FontSize = 17, Foreground = state == "" ? Res.Muted : state == "acc" ? Res.Accent : stateBrush },
            };
            var text = new StackPanel
            {
                VerticalAlignment = VerticalAlignment.Center,
                Children =
                {
                    new TextBlock { Text = title, FontWeight = FontWeights.SemiBold, FontSize = 14, TextTrimming = TextTrimming.CharacterEllipsis },
                    new TextBlock { Text = sub, FontSize = 11.5, Foreground = Res.TextSecondary, TextTrimming = TextTrimming.CharacterEllipsis },
                },
            };
            var dot = new Ellipse { Width = 10, Height = 10, Fill = stateBrush, VerticalAlignment = VerticalAlignment.Top, Margin = new Thickness(0, 4, 0, 0) };
            Grid.SetColumn(text, 1);
            Grid.SetColumn(dot, 2);
            head.Children.Add(icon);
            head.Children.Add(text);
            head.Children.Add(dot);

            var body = new StackPanel { Spacing = 3, Children = { head } };
            foreach (var e in extra)
                if (e != null && !(e is TextBlock tb && tb.Text.Length == 0)) body.Children.Add(e);

            return new Border
            {
                Width = w, Height = h,
                Background = Res.Brush("SolidBackgroundFillColorTertiaryBrush", Windows.UI.Color.FromArgb(255, 0x28, 0x28, 0x28)),
                BorderBrush = state == "" ? Res.CardStroke : stateBrush,
                BorderThickness = new Thickness(1, 3, 1, 1),
                CornerRadius = new CornerRadius(10),
                Padding = new Thickness(14, 11, 14, 11),
                Child = body,
                Tag = state == "" ? Res.Muted : stateBrush,
            };
        }

        static void Clickable(Border b, Action click)
        {
            b.PointerPressed += (_, _) => click();
            b.PointerEntered += (_, _) => b.Opacity = 0.85;
            b.PointerExited += (_, _) => b.Opacity = 1;
        }

        static TextBlock Line(string text, Brush fg = null) => new()
        {
            Text = text, FontSize = 11.5, Foreground = fg ?? Res.TextSecondary,
            TextTrimming = TextTrimming.CharacterEllipsis, Margin = new Thickness(0, 2, 0, 0),
        };

        static StackPanel Stat(string label, string value) => new()
        {
            Children =
            {
                new TextBlock { Text = label, FontSize = 11, Foreground = Res.TextSecondary },
                new TextBlock { Text = value, FontSize = 13, FontWeight = FontWeights.SemiBold },
            },
        };

        static FrameworkElement Bar(string label, int pct)
        {
            var brush = pct >= 90 ? Res.Err : pct >= 75 ? Res.Warn : Res.Ok;
            var track = new Grid { Height = 5, CornerRadius = new CornerRadius(3), Background = Res.Brush("SubtleFillColorSecondaryBrush", Windows.UI.Color.FromArgb(25, 255, 255, 255)) };
            track.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(Math.Max(0.01, pct), GridUnitType.Star) });
            track.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(Math.Max(0.01, 100 - pct), GridUnitType.Star) });
            track.Children.Add(new Border { Background = brush, CornerRadius = new CornerRadius(3) });
            var g = new Grid { ColumnSpacing = 8, Margin = new Thickness(0, 3, 0, 0) };
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(34) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(36) });
            var l = new TextBlock { Text = label, FontSize = 11, Foreground = Res.TextSecondary };
            var v = new TextBlock { Text = pct + " %", FontSize = 11, HorizontalAlignment = HorizontalAlignment.Right };
            track.VerticalAlignment = VerticalAlignment.Center;
            Grid.SetColumn(track, 1);
            Grid.SetColumn(v, 2);
            g.Children.Add(l);
            g.Children.Add(track);
            g.Children.Add(v);
            return g;
        }

        /// <summary>„homelab-ha-cp-1“ → „cp-1“ für kurze Listen.</summary>
        static string ShortVm(string name)
        {
            var m = Regex.Match(name, @"-(cp-\d+|worker-\d+|lb(-\d+)?|ext-cp-\d+)$");
            return m.Success ? m.Groups[1].Value : name;
        }

        static Border VmBox(VmRow vm, Topology.KNode n, ClusterSnapshot s)
        {
            var sn = n == null ? null : s?.Nodes.FirstOrDefault(x => x.Name == n.Name);
            var running = vm != null && vm.Status.StartsWith("running");
            // Load-Balancer sind keine Kubernetes-Nodes – laufen sie, ist alles in Ordnung
            var isLb = n == null && vm != null && Regex.IsMatch(vm.Name, @"-lb(-\d+)?$");
            var state = n != null ? (n.Ready ? "ok" : "err")
                      : vm == null ? "" : running ? (isLb ? "ok" : "warn") : vm.Status.StartsWith("stopped") ? "err" : "";
            var title = vm?.Name ?? n?.Name ?? "?";
            var sub = vm != null ? $"VM {vm.Vmid} · {vm.Status}" + (vm.Node.Length > 0 ? " · " + vm.Node : "") : "Node ohne Proxmox-VM";
            var lines = new List<UIElement>();
            if (n != null)
            {
                lines.Add(Line($"{n.Roles} · {(n.Ready ? "Ready" : "NotReady")} · {n.Version}"));
                lines.Add(Line($"{n.Ip} · {n.CpuCap} vCPU · {n.MemCap}"));
                if (n.CpuPct >= 0) lines.Add(Bar("CPU", n.CpuPct));
                if (n.MemPct >= 0) lines.Add(Bar("RAM", n.MemPct));
                if (Spark(n.Name) is { } sp) lines.Add(sp);
                if (n.CpuPct < 0 && sn != null && sn.ResText.Length > 0) lines.Add(Line(sn.ResText));
            }
            else if (sn != null)
            {
                lines.Add(Line(sn.Sub));
                if (sn.ResText.Length > 0) lines.Add(Line(sn.ResText));
            }
            else if (isLb)
            {
                lines.Add(Line("Load-Balancer · HAProxy + keepalived"));
                var vip = s?.Env.GetValueOrDefault("LB_VIP") ?? "";
                lines.Add(Line(running ? (vip.Length > 0 ? $"teilt sich die API-Adresse {vip}" : "leitet zur Kubernetes-API") : "ausgefallen – der zweite Load-Balancer übernimmt"));
            }
            else lines.Add(Line(running ? "Kubernetes-Node nicht erreichbar" : "kein Kubernetes-Node"));
            var b = Box("", title, sub, state, VmW, VmH, lines.ToArray());
            if (n != null) ToolTipService.SetToolTip(b, $"{n.Name}\n{n.Os}\nRollen: {n.Roles}\nIP: {n.Ip}\nKubelet: {n.Version}");
            return b;
        }

        /// <summary>CPU- (lila) und RAM-Verlauf (grün) der letzten zwei Stunden aus dem ClusterWatch.</summary>
        static FrameworkElement Spark(string node)
        {
            if (!ClusterWatch.History.TryGetValue(node, out var hist) || hist.Count < 2) return null;
            const double w = VmW - 30, h = 26;
            var t0 = hist[0].T;
            var span = Math.Max(1, (hist[^1].T - t0).TotalSeconds);
            Polyline Curve(Func<ClusterWatch.Sample, int> v, Brush b)
            {
                var pl = new Polyline { Stroke = b, StrokeThickness = 1.4, Opacity = 0.9 };
                foreach (var x in hist)
                    pl.Points.Add(new Point((x.T - t0).TotalSeconds / span * w, h - Math.Clamp(v(x), 0, 100) / 100.0 * h));
                return pl;
            }
            var c = new Canvas { Width = w, Height = h, Margin = new Thickness(0, 4, 0, 0) };
            c.Children.Add(new Rectangle { Width = w, Height = h, RadiusX = 3, RadiusY = 3, Fill = Res.Brush("SubtleFillColorSecondaryBrush", Windows.UI.Color.FromArgb(14, 255, 255, 255)) });
            c.Children.Add(Curve(x => x.Cpu, Res.Accent));
            c.Children.Add(Curve(x => x.Mem, Res.Ok));
            var mins = (int)Math.Round(span / 60);
            ToolTipService.SetToolTip(c, $"Verlauf der letzten {(mins < 1 ? "Minute" : mins + " Minuten")} – lila: CPU, grün: RAM");
            return c;
        }

        Border NsBox(string ns, List<Topology.KPod> pods)
        {
            var t = _topo;
            var ads = Installed.Where(a => a.Namespace == ns).ToList();
            var state = PodsState(pods, ads.Count > 0);
            var title = NsTitle(ns);
            var running = pods.Count(p => p.State == "ok");
            var sub = ns == "kube-system" && ads.Count > 0
                ? string.Join(", ", ads.Select(a => a.Label.Length > 0 ? a.Label : a.Name)) + $" · {running}/{pods.Count}"
                : (ads.Count > 0 ? "Add-on · " : "") + ns + $" · {running}/{pods.Count} Pods";

            var dots = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 4, Margin = new Thickness(0, 6, 0, 2) };
            foreach (var p in pods.OrderBy(p => p.State == "ok" ? 1 : 0).Take(18))
            {
                var e = new Ellipse { Width = 9, Height = 9, Fill = Res.ForState(p.State) };
                ToolTipService.SetToolTip(e, PodText(p));
                dots.Children.Add(e);
            }
            if (pods.Count > 18) dots.Children.Add(new TextBlock { Text = $"+{pods.Count - 18}", FontSize = 11, Foreground = Res.TextSecondary });
            if (pods.Count == 0) dots.Children.Add(new TextBlock { Text = "keine Pods", FontSize = 11, Foreground = Res.TextSecondary });

            var extra = new List<UIElement> { dots };
            var ing = t?.Ingresses.Where(i => i.Ns == ns).SelectMany(i => i.Hosts).Distinct().ToList() ?? new();
            if (ing.Count > 0) extra.Add(Line("↗ " + string.Join(", ", ing), Res.Accent));
            var svcs = t?.Services.Where(x => x.Ns == ns).ToList() ?? new();
            if (svcs.Count > 0)
            {
                var main = svcs.FirstOrDefault(x => x.Type == "LoadBalancer") ?? svcs.First();
                extra.Add(Line($"Service {main.Name}" + (main.Ports.Length > 0 ? " :" + main.Ports : "") + (main.External.Length > 0 ? " → " + main.External : "") + (svcs.Count > 1 ? $" +{svcs.Count - 1}" : "")));
            }
            var pvcs = t?.Pvcs.Where(x => x.Ns == ns).ToList() ?? new();
            if (pvcs.Count > 0)
            {
                var pending = pvcs.Count(p => p.Status != "Bound");
                extra.Add(Line($"Volumes: {pvcs.Count}" + (pvcs[0].Class.Length > 0 ? " · " + pvcs[0].Class : "") + (pending > 0 ? $" · {pending} offen" : ""),
                    pending > 0 ? Res.Warn : null));
            }
            extra.Add(Line("Klicken für Aufbau & Abhängigkeiten", Res.Accent));

            var b = Box("", title, sub, state, NsW, NsH, extra.ToArray());
            ToolTipService.SetToolTip(b, pods.Count == 0 ? ns : string.Join("\n", pods.Take(25).Select(PodText)) + (pods.Count > 25 ? $"\n… +{pods.Count - 25}" : ""));
            Clickable(b, () => OpenDetail(ns));
            return b;
        }

        static string PodText(Topology.KPod p) =>
            $"{p.Name} · {p.Phase}{(p.Reason.Length > 0 ? " (" + p.Reason + ")" : "")} · {p.ReadyC}/{p.TotalC} bereit · {p.Restarts} Neustarts{(p.Node.Length > 0 ? " · " + p.Node : "")}";
    }
}
