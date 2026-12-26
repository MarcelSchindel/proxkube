using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using ProxkubeDesktop.Core;
using ProxkubeDesktop.Pages;

namespace ProxkubeDesktop
{
    public sealed partial class MainWindow : Window
    {
        readonly Microsoft.UI.Dispatching.DispatcherQueueTimer _toastTimer;
        bool _started, _exiting, _trayHintShown, _fullScreen;

        void RestoreFromTray()
        {
            AppWindow.Show();
            if (AppWindow.Presenter is Microsoft.UI.Windowing.OverlappedPresenter op && op.State == Microsoft.UI.Windowing.OverlappedPresenterState.Minimized) op.Restore();
            Activate();
        }

        public MainWindow()
        {
            InitializeComponent();

            Title = "proxkube Desktop";
            ExtendsContentIntoTitleBar = true;
            SetTitleBar(AppTitleBar);

            try
            {
                AppWindow.Resize(new Windows.Graphics.SizeInt32(1360, 880));
                var ico = Path.Combine(AppContext.BaseDirectory, "Assets", "ProxkubeDesktop.ico");
                if (File.Exists(ico)) AppWindow.SetIcon(ico);
                var tb = AppWindow.TitleBar;   // Fensterknöpfe hell auf dem violetten Rahmen
                tb.ButtonBackgroundColor = tb.ButtonInactiveBackgroundColor = Microsoft.UI.Colors.Transparent;
                tb.ButtonForegroundColor = tb.ButtonHoverForegroundColor = tb.ButtonPressedForegroundColor = Microsoft.UI.Colors.White;
                tb.ButtonInactiveForegroundColor = Windows.UI.Color.FromArgb(255, 0xCF, 0xCA, 0xFF);
                tb.ButtonHoverBackgroundColor = Windows.UI.Color.FromArgb(255, 0x5D, 0x53, 0xDB);
                tb.ButtonPressedBackgroundColor = Windows.UI.Color.FromArgb(255, 0x3D, 0x33, 0xB4);
            }
            catch { }

            TxtVersion.Text = "v" + AppState.Version;
            AppState.ConnectionChanged += UpdateConn;
            AppState.ConfigChanged += UpdateConn;
            AppState.SnapshotChanged += UpdateConn;

            Closed += (_, _) => { WebUi.StopAll(); Tray.Remove(); };   // Portweiterleitungen der Add-on-Oberflächen beenden

            // Infobereich: Schließen versteckt das Fenster, die Überwachung (Benachrichtigungen) läuft weiter
            if (!Demo.On && !Environment.GetCommandLineArgs().Contains("--selftest"))
            {
                Tray.Init(WinRT.Interop.WindowNative.GetWindowHandle(this), Path.Combine(AppContext.BaseDirectory, "Assets", "ProxkubeDesktop.ico"));
                Tray.ShowWindow = () => DispatcherQueue.TryEnqueue(RestoreFromTray);
                Tray.ExitApp = () => DispatcherQueue.TryEnqueue(() => { _exiting = true; Close(); });
                AppWindow.Closing += (_, e) =>
                {
                    if (_exiting || !AppState.Cfg.CloseToTray) return;
                    e.Cancel = true;
                    if (_fullScreen) SetFullScreen(false);
                    AppWindow.Hide();
                    if (!_trayHintShown)
                    {
                        _trayHintShown = true;
                        Tray.Info("proxkube Desktop läuft weiter", "Die Überwachung läuft im Infobereich weiter. Rechtsklick auf das Symbol → Beenden schließt die App.");
                    }
                };
                ClusterWatch.Start(DispatcherQueue);
                McpBridge.Start(DispatcherQueue);
            }

            _toastTimer = DispatcherQueue.CreateTimer();
            _toastTimer.Interval = TimeSpan.FromSeconds(6);
            _toastTimer.Tick += (_, _) => { _toastTimer.Stop(); Toast.IsOpen = false; };

            ApplyTheme();
            PageArea.ActualThemeChanged += (_, _) => ThemeChanged();

            // Strg+K: Befehlspalette
            var acc = new Microsoft.UI.Xaml.Input.KeyboardAccelerator { Key = Windows.System.VirtualKey.K, Modifiers = Windows.System.VirtualKeyModifiers.Control };
            acc.Invoked += (_, a) => { a.Handled = true; ShowPalette(); };
            RootGrid.KeyboardAccelerators.Add(acc);
            RootGrid.KeyboardAcceleratorPlacementMode = Microsoft.UI.Xaml.Input.KeyboardAcceleratorPlacementMode.Hidden;   // sonst erscheint „Strg+K“ überall als Tooltip

            // Englische Oberfläche: sichtbare Texte nach jedem Layout-Durchlauf übersetzen
            Lang.Attach(RootGrid, DispatcherQueue);

            // Erst nach Loaded ist das Template der NavigationView angewendet (SettingsItem != null)
            Nav.Loaded += OnFirstLoaded;
            UpdateConn();
        }

        void OnFirstLoaded(object sender, RoutedEventArgs e)
        {
            if (_started) return;
            _started = true;
            if (Nav.SettingsItem is NavigationViewItem set) set.Content = Lang.T("Einstellungen");   // sonst „Settings“
            if (Demo.On) { Demo.Shoot(this); return; }
            if (Environment.GetCommandLineArgs().Contains("--selftest")) { SelfTest(); return; }
            CheckUpdates(false);
            if (!AppState.Cfg.Ready || !AppState.Cfg.SetupDone || !AppState.Cfg.HasConfig)
            {
                Nav.SelectedItem = NavSetup;
                AppState.SetConn(ConnState.Error, "Einrichtung nötig");
                ShowToast("Willkommen! Der Assistent führt in vier Schritten vom leeren Proxmox zum laufenden Cluster.", InfoBarSeverity.Informational);
            }
            else
            {
                Nav.SelectedItem = NavDash;
            }
        }

        internal static readonly string[] Tags = { "dash", "cluster", "arch", "addons", "apps", "access", "health", "gitops", "backup", "logs", "setup", "setup-hetzner", "hetzner", "ha", "config", "update", "settings", "dash" };
        internal FrameworkElement Root => RootGrid;
        internal object Page => ContentHost.Content;

        /// <summary>CI-Starttest: jede Seite einmal öffnen, Ergebnis in selftest.txt, dann beenden (Absturz = Exitcode ≠ 0).</summary>
        async void SelfTest()
        {
            var tags = Tags;
            var log = new List<string>();
            foreach (var t in tags)
            {
                try { Navigate(t); await Task.Delay(1500); log.Add("ok " + t + " " + ContentHost.Content?.GetType().Name); }
                catch (Exception ex) { log.Add("FEHLER " + t + " " + ex); }
            }
            try
            {
                Directory.CreateDirectory(Config.Dir);
                File.WriteAllLines(Path.Combine(Config.Dir, "selftest.txt"), log);
            }
            catch { }
            Tray.Remove();
            Application.Current.Exit();
        }

        /// <summary>Echtes Vollbild (z. B. für das Architekturdiagramm): Titelleiste und Navigation ausblenden.</summary>
        public void SetFullScreen(bool on)
        {
            try
            {
                AppWindow.SetPresenter(on ? Microsoft.UI.Windowing.AppWindowPresenterKind.FullScreen
                                          : Microsoft.UI.Windowing.AppWindowPresenterKind.Overlapped);
            }
            catch { }
            _fullScreen = on;
            AppTitleBar.Visibility = on ? Visibility.Collapsed : Visibility.Visible;
            RootGrid.RowDefinitions[0].Height = new GridLength(on ? 0 : 48);
            Nav.IsPaneVisible = !on;
            if (on) UpdateBar.IsOpen = false;
        }

        public void Navigate(string tag, string param = null)
        {
            if (tag == "logs") LogsPage.Pending = param;
            if (tag == "config") ConfigForm.Pending = param;
            if (tag is "setup-hetzner" or "setup-proxmox" or "ha")
            {
                SetupChoice.Way = tag switch { "setup-hetzner" => SetupWay.Hetzner, "ha" => SetupWay.Hosts, _ => SetupWay.Proxmox };
                tag = "setup";
            }
            Nav.SelectedItem = tag switch
            {
                "cluster" => NavCluster,
                "arch" => NavArch,
                "access" => NavAccess,
                "health" => NavHealth,
                "addons" => NavAddons,
                "apps" => NavApps,
                "setup" => NavSetup,
                "hetzner" => NavHetzner,
                "gitops" => NavGitops,
                "backup" => NavBackup,
                "logs" => NavLogs,
                "config" => NavConfig,
                "update" => NavUpdate,
                "settings" => Nav.SettingsItem,
                _ => NavDash,
            };
            // beide Wege der Einrichtung teilen sich einen Menüpunkt – der ist beim Wechsel schon gewählt
            if (tag == "setup") Show(SetupChoice.Page);
            // gleiche Seite erneut gewählt (z.B. Logs mit anderem Add-on) -> Shown trotzdem auslösen
            if (tag == "logs" && ContentHost.Content is LogsPage lp && param != null) lp.Shown();
        }

        void Nav_SelectionChanged(NavigationView sender, NavigationViewSelectionChangedEventArgs args)
        {
            if (args.SelectedItem == null && !args.IsSettingsSelected) return;
            Type page;
            if (args.IsSettingsSelected)
                page = typeof(SettingsPage);
            else
            {
                var tag = (args.SelectedItem as NavigationViewItem)?.Tag as string;
                page = tag switch
                {
                    "cluster" => typeof(ClusterPage),
                    "arch" => typeof(ArchitecturePage),
                    "access" => typeof(AccessPage),
                    "health" => typeof(HealthPage),
                    "addons" => typeof(AddonsPage),
                    "apps" => typeof(AppsPage),
                    "setup" => SetupChoice.Page,
                    "hetzner" => typeof(HetznerPage),
                    "gitops" => typeof(GitOpsPage),
                    "backup" => typeof(BackupPage),
                    "logs" => typeof(LogsPage),
                    "config" => typeof(ConfigPage),
                    "update" => typeof(UpdatesPage),
                    _ => typeof(DashboardPage),
                };
            }
            Show(page);
        }

        readonly Dictionary<Type, Page> _pages = new();

        /// <summary>Seite anzeigen (einmal angelegt, danach wiederverwendet) – ohne Frame.Navigate, siehe IShownPage.</summary>
        void Show(Type type)
        {
            if (ContentHost.Content?.GetType() == type) return;
            (ContentHost.Content as IShownPage)?.Hidden();
            if (!_pages.TryGetValue(type, out var page))
            {
                page = type.Name switch
                {
                    nameof(ClusterPage) => new ClusterPage(),
                    nameof(ArchitecturePage) => new ArchitecturePage(),
                    nameof(AccessPage) => new AccessPage(),
                    nameof(HealthPage) => new HealthPage(),
                    nameof(AddonsPage) => new AddonsPage(),
                    nameof(AppsPage) => new AppsPage(),
                    nameof(SetupPage) => new SetupPage(),
                    nameof(HetznerSetupPage) => new HetznerSetupPage(),
                    nameof(HetznerPage) => new HetznerPage(),
                    nameof(HaPage) => new HaPage(),
                    nameof(GitOpsPage) => new GitOpsPage(),
                    nameof(BackupPage) => new BackupPage(),
                    nameof(LogsPage) => new LogsPage(),
                    nameof(ConfigPage) => new ConfigPage(),
                    nameof(UpdatesPage) => new UpdatesPage(),
                    nameof(SettingsPage) => new SettingsPage(),
                    _ => new DashboardPage(),
                };
                _pages[type] = page;
            }
            ContentHost.Content = page;
            (page as IShownPage)?.Shown();
        }

        void UpdateConn()
        {
            var s = AppState.Snapshot;
            var extra = AppState.Conn == ConnState.Ok && s != null && s.K8sReachable ? $" · {s.Nodes.Count(n => n.IsReady)}/{s.Nodes.Count} Nodes" : "";
            ConnText.Text = AppState.ConnText + extra;
            var c = AppState.Cfg;
            ConnHost.Text = c == null || !c.HasHost ? "" : (s != null ? s.ClusterName + " · " : "") + c.Target;
            ConnDot.Fill = AppState.Conn switch
            {
                ConnState.Ok when s != null && (!s.BinaryOk || !s.ConfigOk || !s.K8sReachable || s.Nodes.Any(n => !n.IsReady)) => Res.OnDark("WarnBrush"),
                ConnState.Ok => Res.OnDark("OkBrush"),
                ConnState.Error => Res.OnDark("ErrBrush"),
                ConnState.Busy => Res.OnDark("WarnBrush"),
                _ => Res.OnDark("MutedBrush"),
            };
        }

        // ------------------------------------------------------------ Selbst-Update

        /// <summary>Neueste Version auf GitHub prüfen. verbose: Ergebnis auch melden, wenn alles aktuell ist.</summary>
        public async void CheckUpdates(bool verbose)
        {
            try
            {
                var rel = await GitHubUpdate.CheckAsync();
                if (GitHubUpdate.UpdateAvailable)
                {
                    UpdateBar.Title = $"proxkube Desktop {rel.Version} ist verfügbar";
                    UpdateBar.Message = $"Installiert: {GitHubUpdate.Current}.";
                    UpdateBar.IsOpen = true;
                }
                else if (verbose)
                    ShowToast($"proxkube Desktop ist aktuell ({GitHubUpdate.Current}).", InfoBarSeverity.Success);
            }
            catch (Exception ex)
            {
                if (verbose) ShowToast("Update-Prüfung fehlgeschlagen: " + ex.Message, InfoBarSeverity.Warning);
            }
        }

        public void StartSelfUpdate()
        {
            UpdateBar.Title = "proxkube Desktop wird aktualisiert";
            UpdateBar.IsOpen = true;
            BtnSelfUpdate_Click(null, null);
        }

        async void BtnSelfUpdate_Click(object sender, RoutedEventArgs e)
        {
            if (AppState.Main.Busy)
            {
                ShowToast("Erst die laufende Aktion abwarten.", InfoBarSeverity.Warning);
                return;
            }
            BtnSelfUpdate.IsEnabled = false;
            UpdateProgress.Visibility = Visibility.Visible;
            UpdateBar.Message = "Lade Update herunter …";
            try
            {
                await GitHubUpdate.PrepareSelfUpdate(new Progress<double>(v => UpdateProgress.Value = v));
                UpdateBar.Message = "Starte neu …";
                await Task.Delay(400);
                Tray.Remove();
            Application.Current.Exit();
            }
            catch (Exception ex)
            {
                BtnSelfUpdate.IsEnabled = true;
                UpdateProgress.Visibility = Visibility.Collapsed;
                UpdateBar.Severity = InfoBarSeverity.Error;
                UpdateBar.Message = "Update fehlgeschlagen: " + ex.Message;
            }
        }

        /// <summary>App wirklich beenden (nicht nur in den Infobereich).</summary>
        public void ExitApp()
        {
            _exiting = true;
            Close();
        }

        public void ShowToast(string text, InfoBarSeverity sev)
        {
            Toast.Severity = sev;
            Toast.Title = "";
            Toast.Message = Lang.T(text);
            Toast.IsOpen = true;
            _toastTimer.Stop();
            _toastTimer.Start();
        }

        /// <summary>Design aus den Einstellungen anwenden (dark / light / system).</summary>
        public void ApplyTheme()
        {
            PageArea.RequestedTheme = AppState.Cfg?.Theme switch
            {
                "light" => ElementTheme.Light,
                "system" => Res.SystemTheme,
                _ => ElementTheme.Dark,
            };
            Res.Light = PageArea.RequestedTheme == ElementTheme.Light;
        }

        /// <summary>Die Seiten holen ihre Farben beim Aufbau – nach einem Wechsel zwischen hell und dunkel neu aufbauen.</summary>
        void ThemeChanged()
        {
            Res.Light = PageArea.ActualTheme == ElementTheme.Light;
            var current = ContentHost.Content?.GetType();
            (ContentHost.Content as IShownPage)?.Hidden();
            ContentHost.Content = null;
            if (!AppState.Main.Busy) _pages.Clear();   // laufende Ausgabe nicht verlieren
            if (current != null) Show(current);
        }

        // ------------------------------------------------------------ Befehlspalette (Strg+K)

        record PaletteCmd(string Title, string Hint, string Glyph, Action Run);

        List<PaletteCmd> PaletteCommands()
        {
            void Quick(string title, string args)
            {
                if (!AppState.Run(title, args, null, refreshAfter: false)) return;
                ShowToast(title + " … (Ausgabe im Verlauf, Details auf der jeweiligen Seite)", InfoBarSeverity.Informational);
            }
            return new List<PaletteCmd>
            {
                new("Übersicht", "Seite", "", () => Navigate("dash")),
                new("Cluster", "Seite · Kubernetes-Version, Nodes, VM-Größe", "", () => Navigate("cluster")),
                new("Architektur", "Seite · welche App auf welchem Server läuft und was voneinander abhängt", "\uE9D2", () => Navigate("arch")),
                new("Zugänge", "Seite · Adressen, Benutzer und Passwörter aller Apps und Add-ons", "\uE8D7", () => Navigate("access")),
                new("Zustand", "Seite · Prüfung, Zertifikate, Speicherplatz, Ausfallsicherheit, Updates, Sicherheits-Scan", "\uE95E", () => Navigate("health")),
                new("Add-ons", "Seite · installieren, aktualisieren, entfernen", "", () => Navigate("addons")),
                new("Apps", "Seite · Jellyfin, Immich, Paperless, Nextcloud … · Pakete · eigene Container", "\uE71E", () => Navigate("apps")),
                new("Einrichtung", "Seite · Assistent vom leeren Proxmox zum Cluster · Spielwiese (Test-Cluster)", "\uE82D", () => Navigate("setup")),
                new("Hetzner", "Seite · laufende Kosten · automatisch kündigen · Bestellungen", "\uE753", () => Navigate("hetzner")),
                new("Hetzner-Server einrichten oder mieten", "Einrichtung · vorhandener Server oder Angebot aus der Serverbörse", "\uE753", () => Navigate("setup-hetzner")),
                new("Hochverfügbaren Cluster einrichten", "Einrichtung · über mehrere Proxmox-Hosts", "\uE8F1", () => Navigate("ha")),
                new("GitOps", "Seite · Gitea + ArgoCD", "", () => Navigate("gitops")),
                new("Sicherung", "Seite · Zeitpläne, Sicherungen, Snapshots, Wartungsfenster, Vault", "\uE81C", () => Navigate("backup")),
                new("Logs", "Seite · Add-on-Logs live", "", () => Navigate("logs")),
                new("Konfiguration", "Seite · Cluster-.env bearbeiten", "", () => Navigate("config")),
                new("Updates", "Seite · App samt proxkube, kubectl, helm", "", () => Navigate("update")),
                new("Einstellungen", "Seite", "", () => Navigate("settings")),
                new("Status aktualisieren", "proxkube status + addon list", "", () => AppState.RefreshSnapshot()),
                new("proxkube im Terminal", "Textoberfläche in eigenem Fenster", "", () => { if (AppState.EnsureReady()) Pk.OpenTui(); }),
                new("Terminal auf dem Proxmox-Host", "SSH in eigenem Fenster", "", () => { if (AppState.EnsureHost()) Tools.OpenTerminal(AppState.Cfg, null, "Proxmox"); }),
                new("Cluster-Zustand sichern", "etcd-snap create", "", () => Quick("Cluster-Zustand sichern", "etcd-snap create")),
                new("Nach Updates suchen", "GitHub", "", () => CheckUpdates(true)),
            };
        }

        bool _paletteOpen;

        async void ShowPalette()
        {
            if (_paletteOpen || Content?.XamlRoot == null) return;
            _paletteOpen = true;
            var all = PaletteCommands();
            var box = new TextBox { PlaceholderText = "Befehl oder Seite suchen …" };
            var list = new ListView { SelectionMode = ListViewSelectionMode.Single, MaxHeight = 380 };
            ContentDialog dlg = null;
            PaletteCmd chosen = null;

            ListViewItem Item(PaletteCmd c)
            {
                var g = new Grid { Padding = new Thickness(2, 6, 2, 6), ColumnSpacing = 12 };
                g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
                g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
                g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
                g.Children.Add(new FontIcon { Glyph = c.Glyph, FontSize = 14 });
                var t = new TextBlock { Text = c.Title };
                Grid.SetColumn(t, 1);
                g.Children.Add(t);
                var h = new TextBlock { Text = c.Hint, FontSize = 12, Opacity = 0.6 };
                Grid.SetColumn(h, 2);
                g.Children.Add(h);
                var li = new ListViewItem { Content = g, Tag = c };
                // ListViewItem markiert Tapped selbst als erledigt -> auch erledigte Ereignisse empfangen
                li.AddHandler(UIElement.TappedEvent, new Microsoft.UI.Xaml.Input.TappedEventHandler((_, _) => { chosen = c; dlg?.Hide(); }), true);
                return li;
            }
            void Fill(IEnumerable<PaletteCmd> cmds)
            {
                list.Items.Clear();
                foreach (var c in cmds) list.Items.Add(Item(c));
                if (list.Items.Count > 0) list.SelectedIndex = 0;
            }
            Fill(all);

            dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme,
                Title = "Befehle",
                Content = new StackPanel { Spacing = 10, Width = 460, Children = { box, list } },
                CloseButtonText = "Schließen",
                XamlRoot = Content.XamlRoot,
            };
            if (Application.Current.Resources.TryGetValue("DefaultContentDialogStyle", out var st) && st is Style style) dlg.Style = style;

            box.TextChanged += (_, _) =>
            {
                var q = box.Text.Trim();
                Fill(q.Length == 0 ? all : all.Where(c => c.Title.Contains(q, StringComparison.OrdinalIgnoreCase) || c.Hint.Contains(q, StringComparison.OrdinalIgnoreCase)));
            };
            box.KeyDown += (_, e) =>
            {
                if (e.Key == Windows.System.VirtualKey.Down && list.SelectedIndex < list.Items.Count - 1) { list.SelectedIndex++; e.Handled = true; }
                else if (e.Key == Windows.System.VirtualKey.Up && list.SelectedIndex > 0) { list.SelectedIndex--; e.Handled = true; }
                else if (e.Key == Windows.System.VirtualKey.Enter && list.SelectedItem is ListViewItem li) { chosen = li.Tag as PaletteCmd; dlg.Hide(); e.Handled = true; }
            };
            dlg.Opened += (_, _) => box.Focus(FocusState.Programmatic);
            try { await dlg.ShowAsync(); }
            catch { }
            finally { _paletteOpen = false; }
            chosen?.Run();
        }
    }
}
