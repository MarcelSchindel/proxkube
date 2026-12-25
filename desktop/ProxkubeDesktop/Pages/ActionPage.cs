using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>
    /// Grundlage der Aktions-Seiten: links Karten mit Knöpfen (scrollbar), rechts die Ausgabe der laufenden proxkube-Befehle.
    /// </summary>
    public abstract class ActionPage : Page, IShownPage
    {
        protected readonly ConsoleView Output = new() { MinHeight = 240 };
        protected readonly StackPanel Cards = new() { Spacing = 16 };
        readonly TextBlock _outTitle = new() { Text = "Ausgabe", VerticalAlignment = VerticalAlignment.Center };
        readonly ProgressRing _ring = new() { Width = 18, Height = 18, IsActive = false };
        readonly Button _cancel;
        readonly Button _viewToggle = new() { Content = "Log anzeigen", Visibility = Visibility.Collapsed };
        InstallView _visual;
        bool _visualOn, _showLog;
        readonly List<Control> _locked = new();

        protected ActionPage(string title, string subtitle)
        {
            Background = new Microsoft.UI.Xaml.Media.SolidColorBrush(Microsoft.UI.Colors.Transparent);

            var root = new Grid { Padding = new Thickness(36, 28, 36, 28), RowSpacing = 16, ColumnSpacing = 20 };
            root.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            root.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
            root.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star), MinWidth = 380 });
            root.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1.15, GridUnitType.Star) });

            var head = new StackPanel();
            head.Children.Add(Ui.Title(title));
            var sub = Ui.Subtitle(subtitle);
            sub.Margin = new Thickness(0);
            head.Children.Add(sub);
            Grid.SetColumnSpan(head, 2);
            root.Children.Add(head);

            var scroll = new ScrollViewer { Content = Cards, Padding = new Thickness(0, 0, 14, 0) };
            Grid.SetRow(scroll, 1);
            root.Children.Add(scroll);

            _cancel = new Button { Content = "Abbrechen", Visibility = Visibility.Collapsed };
            _cancel.Click += (_, _) => AppState.Main.Cancel();
            var bar = new Grid { ColumnSpacing = 10 };
            bar.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            bar.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            bar.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            bar.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            _outTitle.Style = Ui.St("CardTitle");
            _outTitle.Margin = new Thickness(0);
            bar.Children.Add(_outTitle);
            Grid.SetColumn(_ring, 1);
            bar.Children.Add(_ring);
            Grid.SetColumn(_viewToggle, 2);
            bar.Children.Add(_viewToggle);
            _viewToggle.Click += (_, _) => { _showLog = !_showLog; ApplyView(); };
            Grid.SetColumn(_cancel, 3);
            bar.Children.Add(_cancel);

            var outGrid = new Grid { RowSpacing = 10 };
            outGrid.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            outGrid.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
            outGrid.Children.Add(bar);
            Grid.SetRow(Output, 1);
            outGrid.Children.Add(Output);
            _outGrid = outGrid;
            var outCard = new Border { Style = Ui.St("CardStyle"), Child = outGrid };
            Grid.SetRow(outCard, 1);
            Grid.SetColumn(outCard, 1);
            root.Children.Add(outCard);

            Content = Ui.Center(root);
            AppState.BusyChanged += UpdateBusy;
        }

        public virtual void Shown() => UpdateBusy();

        public virtual void Hidden() { }

        void UpdateBusy()
        {
            var busy = AppState.Main.Busy;
            _ring.IsActive = busy;
            _cancel.Visibility = busy && AppState.Main.Console == Sink ? Visibility.Visible : Visibility.Collapsed;
            foreach (var c in _locked) c.IsEnabled = !busy;
        }

        /// <summary>Knopf, der während einer laufenden Aktion gesperrt ist.</summary>
        protected Button Act(string text, string glyph, Action click, bool accent = false, string tip = null)
        {
            var b = Ui.Btn(text, glyph, (_, _) => click(), accent, tip);
            _locked.Add(b);
            return b;
        }

        protected void Add(Border card) => Cards.Children.Add(card);

        Grid _outGrid;
        Action<string> _sink;
        Action<string> Sink => _sink ??= line =>
        {
            // Maschinen-Ereignisse der Engine gehören nur in die Animation, nicht ins Log
            if (!line.StartsWith("@@EV ")) Output.AppendLine(line);
            if (_visualOn) _visual?.Feed(line);
        };

        /// <summary>
        /// Die nächste Aktion (RunSteps) mit der animierten Installationsansicht statt der reinen Konsole zeigen;
        /// die Konsole bleibt über „Log anzeigen“ erreichbar. Gilt nur für diese eine Aktion.
        /// </summary>
        protected void UseInstallView() => _wantVisual = true;

        bool _wantVisual;

        void SetVisual(bool on)
        {
            _visualOn = on;
            if (on && _visual == null)
            {
                _visual = new InstallView();
                Grid.SetRow(_visual, 1);
                _outGrid.Children.Add(_visual);
            }
            _showLog = false;
            ApplyView();
        }

        void ApplyView()
        {
            var visual = _visualOn && !_showLog;
            if (_visual != null) _visual.Visibility = visual ? Visibility.Visible : Visibility.Collapsed;
            Output.Visibility = visual ? Visibility.Collapsed : Visibility.Visible;
            _viewToggle.Visibility = _visualOn ? Visibility.Visible : Visibility.Collapsed;
            _viewToggle.Content = _showLog ? "Animation anzeigen" : "Log anzeigen";
        }

        /// <summary>proxkube-Befehl ausführen und die Ausgabe rechts anzeigen.</summary>
        protected bool Run(string title, string pkArgs, Action<bool> done = null, bool refreshAfter = true) =>
            RunSteps(title, new List<Step> { Pk.Step(title, pkArgs) }, done, refreshAfter);

        protected bool RunSteps(string title, IList<Step> steps, Action<bool> done = null, bool refreshAfter = true)
        {
            var wantVisual = _wantVisual;
            _wantVisual = false;
            if (AppState.Main.Busy) { AppState.Toast("Es läuft gerade noch eine andere Aktion.", InfoBarSeverity.Warning); return false; }
            Output.Clear();
            _outTitle.Text = title;
            SetVisual(wantVisual);
            if (_visualOn) _visual.Reset(title);
            var visual = _visualOn ? _visual : null;
            var started = AppState.Run(title, steps, Sink, ok =>
            {
                visual?.Finish(ok);
                done?.Invoke(ok);
            }, refreshAfter);
            if (!started) SetVisual(false);
            return started;
        }

        protected Task<bool> Confirm(string title, string message, string primary, string confirmText = null) =>
            Ui.Confirm(XamlRoot, title, message, primary, confirmText);

        /// <summary>
        /// Bestätigung mit Häkchen „Vorher Snapshot aller Cluster-VMs“. Rückgabe: null = abgebrochen,
        /// "" = ohne Snapshot, sonst der Name des anzulegenden Snapshots. Die Wahl wird gemerkt.
        /// </summary>
        protected async Task<string> ConfirmWithSnapshot(string title, string message, string primary, string snapTag)
        {
            var cb = new CheckBox
            {
                Content = "Vorher Snapshot aller Cluster-VMs anlegen (empfohlen) – bei Problemen mit einem Klick zurück",
                IsChecked = AppState.Cfg.SnapshotBeforeRisky,
            };
            var dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme,
                Title = title,
                Content = new StackPanel
                {
                    Spacing = 12,
                    Children =
                    {
                        new TextBlock { Text = message, TextWrapping = TextWrapping.Wrap },
                        cb,
                        Ui.Hint("Dauert meist unter einer Minute. Die letzten 3 automatischen Snapshots bleiben erhalten, ältere werden gelöscht."),
                    },
                },
                PrimaryButtonText = primary,
                CloseButtonText = "Abbrechen",
                DefaultButton = ContentDialogButton.Primary,
                XamlRoot = XamlRoot,
            };
            if (await dlg.ShowAsync() != ContentDialogResult.Primary) return null;
            var want = cb.IsChecked == true;
            if (want != AppState.Cfg.SnapshotBeforeRisky)
            {
                AppState.Cfg.SnapshotBeforeRisky = want;
                AppState.Cfg.Save();
            }
            return want ? SnapName(snapTag) : "";
        }

        /// <summary>Proxmox-tauglicher Name: beginnt mit Buchstaben, nur a-z0-9 und Bindestrich, max. 40 Zeichen.</summary>
        protected static string SnapName(string tag)
        {
            var t = new string(tag.ToLowerInvariant().Where(char.IsAsciiLetterOrDigit).Take(16).ToArray());
            return $"pre-{(t.Length > 0 ? t : "aktion")}-{DateTime.Now:yyMMdd-HHmm}";
        }

        static readonly (string name, string label)[] AddonOrder =
        {
            ("metrics-server", "metrics-server"), ("metallb", "MetalLB"), ("longhorn", "Longhorn"), ("local-path", "Local-Path-Speicher"),
            ("traefik", "Traefik"), ("homepage", "Homepage"),
        };

        /// <summary>
        /// Schritte, die die eingeschalteten Basis-Add-ons nach „proxkube install“ installieren – in der Reihenfolge,
        /// in der sie aufeinander aufbauen (MetalLB vor Traefik, Speicher vor Apps). install selbst baut nur Kubernetes.
        /// </summary>
        protected static IEnumerable<Step> AddonSteps(IEnumerable<string> names, string config = null, string job = "addon")
        {
            var want = names.ToHashSet();
            return AddonOrder.Where(a => want.Contains(a.name))
                .Select(a => Pk.JobStep($"{a.label} installieren", job, $"addon install {a.name}", config: config));
        }

        /// <summary>Schritte mit vorangestelltem Snapshot (wenn snap nicht leer ist).</summary>
        protected static List<Step> WithSnapshot(string snap, params Step[] steps)
        {
            var list = new List<Step>();
            if (!string.IsNullOrEmpty(snap))
                list.Add(Pk.JobStep("Snapshot " + snap, "snap", $"vm-snap create {snap} --keep-pre 3"));
            list.AddRange(steps);
            return list;
        }

        /// <summary>Nach einer fehlgeschlagenen Aktion anbieten, die Cluster-VMs auf den Snapshot von vorher zurückzusetzen.</summary>
        protected async void OfferRollback(string snap, string what)
        {
            if (string.IsNullOrEmpty(snap) || XamlRoot == null) return;
            if (!await Confirm("Zurück zum Snapshot?",
                    $"{what} ist fehlgeschlagen. Sollen die Cluster-VMs auf den Snapshot „{snap}“ von vorher zurückgesetzt werden?\n\n" +
                    "Die VMs starten dabei neu; alles, was seit dem Snapshot im Cluster passiert ist, geht verloren.", "Zurücksetzen")) return;
            RunSteps("Zurück zum Snapshot", new List<Step> { Pk.JobStep("Zurück zum Snapshot " + snap, "snap", $"vm-snap rollback {snap}") });
        }
    }
}
