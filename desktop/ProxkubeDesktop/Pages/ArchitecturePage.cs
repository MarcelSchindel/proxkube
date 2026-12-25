using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Shapes;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>
    /// Was läuft wo? Drei Ansichten:
    ///  · Aufbau – Proxmox-Hosts mit ihren VMs und den Apps darauf, darunter alle Apps (ArchitecturePage.Cluster.cs)
    ///  · Abhängigkeiten – welches Add-on welches andere braucht (ArchitecturePage.Deps.cs)
    ///  · App im Detail – Adresse → Pods → Daten einer App (ArchitecturePage.Detail.cs)
    /// Die Daten kommen vom ClusterWatch und aus dem Snapshot (proxkube status).
    /// </summary>
    public sealed partial class ArchitecturePage : Page, IShownPage
    {
        const double MaxWidthBody = 1500;

        enum Mode { Cluster, Deps, Detail }

        readonly StackPanel _body = new() { Spacing = 16 };
        readonly Border _sheet = new();
        readonly ScrollViewer _scroll = new() { HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled, Padding = new Thickness(36, 0, 36, 24) };
        /// <summary>Im Vollbild wird die Seite als Ganzes eingepasst.</summary>
        readonly Viewbox _fit = new() { Stretch = Stretch.Uniform, Visibility = Visibility.Collapsed, Margin = new Thickness(24) };
        readonly TextBlock _stamp = new() { Style = Ui.St("HintText"), VerticalAlignment = VerticalAlignment.Center };
        readonly Ellipse _live = new() { Width = 9, Height = 9, VerticalAlignment = VerticalAlignment.Center };
        readonly InfoBar _info = new() { IsClosable = false, Severity = InfoBarSeverity.Warning, Title = "Cluster-Daten nicht verfügbar" };
        readonly SelectorBar _view = new();
        readonly SelectorBarItem _itemCluster = new() { Text = "Aufbau", IsSelected = true }, _itemDeps = new() { Text = "Abhängigkeiten" }, _itemDetail = new() { Text = "App im Detail" };
        readonly ComboBox _pick = new() { MinWidth = 240, PlaceholderText = "App wählen" };
        readonly List<string> _pickKeys = new();
        readonly StackPanel _head = new() { Spacing = 6 };
        readonly Grid _top;
        readonly Button _fsExit;
        readonly DispatcherTimerLike _poll;
        DispatcherTimerLike _present;
        Topology _topo;
        Dictionary<string, AddonGraph.Info> _deps;
        Mode _mode = Mode.Cluster;
        string _detailNs;
        double _width = 1100;
        bool _fetching, _shown, _filling, _fullScreen;

        public ArchitecturePage()
        {
            Background = new SolidColorBrush(Microsoft.UI.Colors.Transparent);
            foreach (var i in new[] { _itemCluster, _itemDeps, _itemDetail }) _view.Items.Add(i);
            _view.SelectionChanged += (_, _) =>
            {
                _mode = _view.SelectedItem == _itemDeps ? Mode.Deps : _view.SelectedItem == _itemDetail ? Mode.Detail : Mode.Cluster;
                Render();
                _scroll.ChangeView(null, 0, null, true);
            };
            _pick.SelectionChanged += (_, _) =>
            {
                if (_filling || _pick.SelectedIndex < 0 || _pick.SelectedIndex >= _pickKeys.Count) return;
                _detailNs = _pickKeys[_pick.SelectedIndex];
                Render();
            };

            _head.Children.Add(Ui.Title("Architektur"));
            _head.Children.Add(Ui.Subtitle("Was auf welchem Server läuft, was voneinander abhängt und wie jede App aufgebaut ist."));
            _head.Children.Add(_view);
            _head.Children.Add(Ui.Inline(
                _pick,
                Ui.Btn("Aktualisieren", "\uE72C", (_, _) => { Fetch(); AppState.RefreshSnapshot(); }),
                Ui.Btn("Vollbild", "\uE740", (_, _) => SetFullScreen(true), tip: "Bildschirmfüllend (F11, Esc beendet)"),
                Ui.Btn("Präsentation", "\uE768", (_, _) => StartPresentation(), tip: "Vollbild, wechselt alle 20 Sekunden zwischen Aufbau und Abhängigkeiten, zum Beispiel für einen Monitor an der Wand"),
                Ui.Btn("Als Bild", "\uEB9F", (_, _) => ExportPng(), tip: "Als PNG speichern"),
                new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8, VerticalAlignment = VerticalAlignment.Center, Children = { _live, _stamp } }));
            _head.Children.Add(_info);

            _fsExit = Ui.Btn("Vollbild beenden (Esc)", "\uE73F", (_, _) => SetFullScreen(false));
            _fsExit.HorizontalAlignment = HorizontalAlignment.Right;
            _fsExit.VerticalAlignment = VerticalAlignment.Top;
            _fsExit.Margin = new Thickness(0, 12, 12, 0);
            _fsExit.Visibility = Visibility.Collapsed;

            _sheet.Child = _body;
            _scroll.Content = Ui.Center(_sheet, MaxWidthBody);
            _top = Ui.Center(_head, MaxWidthBody);   // auf breiten Fenstern bündig mit den Karten
            _top.Padding = new Thickness(36, 28, 36, 14);
            _scroll.SizeChanged += (_, e) =>
            {
                if (_fullScreen || Math.Abs(BodyWidth(e.NewSize.Width) - _width) < 8) return;
                _width = BodyWidth(e.NewSize.Width);
                Render();
            };

            var root = new Grid();
            root.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            root.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
            Grid.SetRow(_scroll, 1);
            Grid.SetRowSpan(_fit, 2);
            Grid.SetRowSpan(_fsExit, 2);
            foreach (var c in new UIElement[] { _top, _scroll, _fit, _fsExit }) root.Children.Add(c);
            Content = root;

            var esc = new Microsoft.UI.Xaml.Input.KeyboardAccelerator { Key = Windows.System.VirtualKey.Escape };
            esc.Invoked += (_, e) => { if (_fullScreen) { SetFullScreen(false); e.Handled = true; } };
            var f11 = new Microsoft.UI.Xaml.Input.KeyboardAccelerator { Key = Windows.System.VirtualKey.F11 };
            f11.Invoked += (_, e) => { SetFullScreen(!_fullScreen); e.Handled = true; };
            root.KeyboardAccelerators.Add(esc);
            root.KeyboardAccelerators.Add(f11);

            // proxkube status (VMs, Host) ist teurer (SSH) und kommt deshalb seltener als die Cluster-Daten
            _poll = new DispatcherTimerLike(DispatcherQueue, TimeSpan.FromSeconds(60), () =>
            {
                if (Pk.EngineOk && !AppState.Main.Busy && DateTime.Now - AppState.SnapshotTime > TimeSpan.FromSeconds(55)) AppState.RefreshSnapshot();
            });
            ClusterWatch.Changed += () => { _topo = ClusterWatch.Latest; if (_shown) Render(); };
            AppState.SnapshotChanged += () => { if (_shown) Render(); };
            AppState.ConfigChanged += () => { _topo = null; _deps = null; _detailNs = null; if (_shown) { Render(); Fetch(); } };
        }

        static double BodyWidth(double viewport) => Math.Clamp(viewport - 72, 320, MaxWidthBody);

        public void Shown()
        {
            _shown = true;
            if (Pk.EngineOk && (AppState.Snapshot == null || DateTime.Now - AppState.SnapshotTime > TimeSpan.FromSeconds(60))) AppState.RefreshSnapshot();
            ClusterWatch.Fast = true;
            _topo = ClusterWatch.Latest;
            Render();
            Fetch();
            _poll.Start();
        }

        public void Hidden()
        {
            if (_fullScreen) SetFullScreen(false);
            _shown = false;
            ClusterWatch.Fast = false;
            _poll.Stop();
        }

        async void Fetch()
        {
            ClusterWatch.RefreshNow();
            if (_fetching || _deps != null || !Pk.EngineOk) return;
            _fetching = true;
            try { _deps = await Task.Run(AddonGraph.Load); }
            finally { _fetching = false; }
            Render();
        }

        /// <summary>Für die Bildschirmfotos: 0 = Aufbau, 1 = Abhängigkeiten, 2 = eine App.</summary>
        internal void ShowDemoView(int view, string ns = null)
        {
            _detailNs = ns;
            _view.SelectedItem = view == 1 ? _itemDeps : view == 2 ? _itemDetail : _itemCluster;
        }

        void Render()
        {
            var t = _topo;
            _stamp.Text = t == null ? "Lade Live-Daten …" : t.Ok ? $"Live · Stand {t.Time:HH:mm:ss}" : $"Kubernetes nicht erreichbar · {t.Time:HH:mm:ss}";
            _live.Fill = t == null ? Res.Muted : t.Ok ? Res.Ok : Res.Err;
            _info.IsOpen = t != null && !t.Ok;
            if (_info.IsOpen) _info.Message = t.Error;
            _pick.Visibility = _mode == Mode.Detail ? Visibility.Visible : Visibility.Collapsed;

            _body.Children.Clear();
            switch (_mode)
            {
                case Mode.Deps: RenderDeps(); break;
                case Mode.Detail: RenderDetail(); break;
                default: RenderCluster(); break;
            }
        }

        void OpenDetail(string ns)
        {
            _detailNs = ns;
            if (_view.SelectedItem == _itemDetail) { Render(); _scroll.ChangeView(null, 0, null, true); }
            else _view.SelectedItem = _itemDetail;   // löst Render aus
        }

        // ------------------------------------------------------------------ Vollbild und Bild

        void StartPresentation()
        {
            _view.SelectedItem = _itemCluster;
            SetFullScreen(true);
            _present ??= new DispatcherTimerLike(DispatcherQueue, TimeSpan.FromSeconds(20), () =>
            {
                if (!_fullScreen) { _present.Stop(); return; }
                _view.SelectedItem = _view.SelectedItem == _itemCluster ? _itemDeps : _itemCluster;
            });
            _present.Start();
        }

        void SetFullScreen(bool on)
        {
            if (_fullScreen == on) return;
            _fullScreen = on;
            if (!on) _present?.Stop();
            AppState.Window?.SetFullScreen(on);
            _top.Visibility = _scroll.Visibility = on ? Visibility.Collapsed : Visibility.Visible;
            _fit.Visibility = _fsExit.Visibility = on ? Visibility.Visible : Visibility.Collapsed;
            // ein Element kann nur an einer Stelle hängen
            if (on)
            {
                _scroll.Content = null;
                if (_sheet.Parent is Panel p) p.Children.Remove(_sheet);
                _sheet.Width = _width = MaxWidthBody;
                _fit.Child = _sheet;
                _fsExit.Focus(FocusState.Programmatic);
            }
            else
            {
                _fit.Child = null;
                _sheet.Width = double.NaN;
                _scroll.Content = Ui.Center(_sheet, MaxWidthBody);
                if (_scroll.ActualWidth > 0) _width = BodyWidth(_scroll.ActualWidth);
            }
            Render();
        }

        async void ExportPng()
        {
            try
            {
                var picker = new Windows.Storage.Pickers.FileSavePicker { SuggestedFileName = $"proxkube-architektur-{DateTime.Now:yyyyMMdd-HHmm}" };
                picker.FileTypeChoices.Add("PNG-Bild", new List<string> { ".png" });
                WinRT.Interop.InitializeWithWindow.Initialize(picker, WinRT.Interop.WindowNative.GetWindowHandle(AppState.Window));
                var file = await picker.PickSaveFileAsync();
                if (file == null) return;

                var rtb = new Microsoft.UI.Xaml.Media.Imaging.RenderTargetBitmap();
                try
                {
                    _sheet.Background = Res.Brush("PageBackgroundBrush", Windows.UI.Color.FromArgb(255, 0x12, 0x0D, 0x2E));
                    await rtb.RenderAsync(_sheet);
                }
                finally { _sheet.Background = null; }
                var pixels = await rtb.GetPixelsAsync();
                using (var stream = await file.OpenAsync(Windows.Storage.FileAccessMode.ReadWrite))
                {
                    stream.Size = 0;
                    var enc = await Windows.Graphics.Imaging.BitmapEncoder.CreateAsync(Windows.Graphics.Imaging.BitmapEncoder.PngEncoderId, stream);
                    enc.SetPixelData(Windows.Graphics.Imaging.BitmapPixelFormat.Bgra8, Windows.Graphics.Imaging.BitmapAlphaMode.Premultiplied,
                        (uint)rtb.PixelWidth, (uint)rtb.PixelHeight, 96, 96,
                        System.Runtime.InteropServices.WindowsRuntime.WindowsRuntimeBufferExtensions.ToArray(pixels));
                    await enc.FlushAsync();
                }
                AppState.Toast("Bild gespeichert: " + file.Path, InfoBarSeverity.Success);
            }
            catch (Exception ex) { AppState.Toast("Bild konnte nicht gespeichert werden: " + ex.Message, InfoBarSeverity.Error); }
        }

        // ------------------------------------------------------------------ gemeinsame Daten

        static string E(string k) => AppState.Snapshot?.Env.GetValueOrDefault(k) ?? "";
        static List<AddonRow> AllAddons => AppState.Snapshot?.Addons ?? new List<AddonRow>();
        static List<AddonRow> Installed => AllAddons.Where(a => a.Installed && a.Name.Length > 0).ToList();
        static string LabelOf(AddonRow a) => a.Label.Length > 0 ? a.Label : a.Name;
        /// <summary>Apps aus dem Katalog sind keine Add-ons, der Snapshot kennt ihre Namen nicht.</summary>
        static readonly Dictionary<string, string> AppNames = new()
        {
            ["adguard-home"] = "AdGuard Home", ["immich"] = "Immich", ["jellyfin"] = "Jellyfin", ["mealie"] = "Mealie", ["nextcloud"] = "Nextcloud", ["paperless-ngx"] = "Paperless-ngx",
        };

        static string AddonLabel(string name) => AllAddons.FirstOrDefault(a => a.Name == name) is { } r ? LabelOf(r) : AppNames.GetValueOrDefault(name, name);

        /// <summary>Installierte Add-ons und die Apps aus dem Katalog, die gerade laufen.</summary>
        List<AddonRow> Running() => Installed.Concat((_topo?.Pods ?? new()).Select(p => p.Ns).Distinct().Where(AppNames.ContainsKey)
            .Select(ns => new AddonRow { Name = ns, Label = AppNames[ns], Namespace = ns, Status = "installed" })).ToList();

        /// <summary>Alle Namespaces mit Pods plus die der installierten Add-ons.</summary>
        Dictionary<string, List<Topology.KPod>> NsGroups()
        {
            var g = (_topo?.Pods ?? new()).GroupBy(p => p.Ns).ToDictionary(x => x.Key, x => x.ToList());
            foreach (var a in Installed.Where(a => a.Namespace.Length > 0)) g.TryAdd(a.Namespace, new());
            return g;
        }

        /// <summary>Gehört der Namespace zu Kubernetes selbst (oder zu keinem bekannten Add-on)?</summary>
        static bool IsSystem(string ns) => ns.StartsWith("kube-") || ns is "default" || !Installed.Any(a => a.Namespace == ns) && !AppIcons.Has(ns);

        static string NsTitle(string ns)
        {
            if (ns == "kube-system") return "Kubernetes-System";
            var labels = Installed.Where(a => a.Namespace == ns).Select(LabelOf).Distinct().ToList();
            return labels.Count switch { 0 => AddonLabel(ns), 1 => labels[0], 2 => labels[0] + " + " + labels[1], _ => $"{labels[0]} + {labels.Count - 1} weitere" };
        }

        static string IconOf(string ns) =>
            ns == "kube-system" ? "metrics-server"   // trägt das Kubernetes-Logo
            : Installed.Where(a => a.Namespace == ns).Select(a => a.Name).FirstOrDefault(AppIcons.Has) ?? ns;

        static string PodsState(IReadOnlyCollection<Topology.KPod> pods) =>
            pods.Count == 0 ? "" : pods.Any(p => p.State == "err") ? "err" : pods.Any(p => p.State == "warn") ? "warn" : "ok";

        static string PodText(Topology.KPod p) =>
            $"{p.Name} · {p.Phase}{(p.Reason.Length > 0 ? " (" + p.Reason + ")" : "")} · {p.ReadyC}/{p.TotalC} bereit · {p.Restarts} Neustarts{(p.Node.Length > 0 ? " · " + p.Node : "")}";

        /// <summary>Welches Add-on stellt diese StorageClass bereit? "sc:…", wenn es keines ist.</summary>
        string StorageProvider(string className)
        {
            var prov = _topo?.StorageClasses.FirstOrDefault(s => s.Name == className)?.Provisioner ?? "";
            if (className.Contains("longhorn") || prov.Contains("longhorn")) return "longhorn";
            if (className.Contains("local-path") || prov.Contains("local-path")) return "local-path";
            return "sc:" + className;
        }

        string DefaultStorageProvider() =>
            _topo?.StorageClasses.OrderByDescending(s => s.Default).FirstOrDefault() is { } sc ? StorageProvider(sc.Name) : null;

        // ------------------------------------------------------------------ Bausteine

        /// <summary>Gleich breite Spalten; die Zeilen sind so hoch wie ihr Inhalt.</summary>
        static Grid Columns(IEnumerable<FrameworkElement> items, int cols, double gap = 12)
        {
            var list = items.ToList();
            var g = new Grid { ColumnSpacing = gap, RowSpacing = gap };
            for (var c = 0; c < cols; c++) g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            for (var i = 0; i < list.Count; i++)
            {
                if (i % cols == 0) g.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
                Grid.SetColumn(list[i], i % cols);
                Grid.SetRow(list[i], i / cols);
                g.Children.Add(list[i]);
            }
            return g;
        }

        static int Fit(double width, double min, int count) => Math.Clamp((int)(width / min), 1, Math.Max(1, count));

        static Brush Soft => Res.Brush("LayerFillColorDefaultBrush", Windows.UI.Color.FromArgb(20, 255, 255, 255));

        static Border Tile(UIElement content) => new() { Child = content, Background = Soft, CornerRadius = new CornerRadius(12), Padding = new Thickness(14, 12, 14, 12) };

        /// <summary>Kachel zum Anklicken, auch mit der Tastatur erreichbar.</summary>
        static Button TileButton(UIElement content, Action click, string tip = null)
        {
            var b = new Button
            {
                Content = content, Background = Soft, BorderThickness = new Thickness(0), CornerRadius = new CornerRadius(12), Padding = new Thickness(14, 12, 14, 12),
                HorizontalAlignment = HorizontalAlignment.Stretch, VerticalAlignment = VerticalAlignment.Stretch,
                HorizontalContentAlignment = HorizontalAlignment.Stretch, VerticalContentAlignment = VerticalAlignment.Top,
            };
            b.Click += (_, _) => click();
            if (tip != null) ToolTipService.SetToolTip(b, tip);
            return b;
        }

        /// <summary>Bild links, Titel mit Zeile darunter, rechts ein kurzer Zustand in Ampelfarbe.</summary>
        static Grid Header(FrameworkElement icon, string title, string sub, string state, string right)
        {
            var g = new Grid { ColumnSpacing = 12 };
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            var text = new StackPanel { VerticalAlignment = VerticalAlignment.Center };
            text.Children.Add(new TextBlock { Text = title, FontWeight = FontWeights.SemiBold, TextTrimming = TextTrimming.CharacterEllipsis });
            if (!string.IsNullOrEmpty(sub)) text.Children.Add(Ui.Hint(sub));
            var r = new TextBlock { Text = right ?? "", FontSize = 12, Foreground = Res.ForState(state), VerticalAlignment = VerticalAlignment.Center };
            Grid.SetColumn(text, 1);
            Grid.SetColumn(r, 2);
            if (icon != null) g.Children.Add(icon);
            else { Grid.SetColumn(text, 0); Grid.SetColumnSpan(text, 2); }
            g.Children.Add(text);
            g.Children.Add(r);
            return g;
        }

        static FrameworkElement Glyph(string glyph, double size = 34) => new Border
        {
            Width = size, Height = size, CornerRadius = new CornerRadius(size / 4.5), Background = Res.Frame, VerticalAlignment = VerticalAlignment.Center,
            Child = new FontIcon { Glyph = glyph, FontSize = size / 2, Foreground = new SolidColorBrush(Microsoft.UI.Colors.White) },
        };

        static UIElement Dots(IEnumerable<Topology.KPod> pods)
        {
            var p = new FlowPanel { Spacing = 4 };
            foreach (var x in pods.OrderBy(x => x.State == "ok" ? 1 : 0))
            {
                var e = new Ellipse { Width = 9, Height = 9, Fill = Res.ForState(x.State) };
                ToolTipService.SetToolTip(e, PodText(x));
                p.Children.Add(e);
            }
            return p;
        }
    }
}
