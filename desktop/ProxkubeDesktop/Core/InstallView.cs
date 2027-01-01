using System.Text.Json;
using System.Text.RegularExpressions;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Media.Animation;
using Microsoft.UI.Xaml.Shapes;
using Windows.Foundation;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Animierte Darstellung einer Cluster-Installation: liest dieselben Zeilen wie die Konsole (proxkube install)
    /// und zeigt Fortschritt, Phasen und je Proxmox-Host die VMs, die entstehen, wandern, starten und dem Cluster beitreten.
    /// </summary>
    public class InstallView : UserControl, IRunView
    {
        enum Stage { Cloning, Migrating, Created, Started, Reachable, Prepared, Joining, Joined, Ready, Removed }

        enum Role { ControlPlane, Worker, LoadBalancer }

        class Vm
        {
            public string Name = "", Ip = "", Host = "";
            public int Vmid;
            public Role Role;
            public Stage Stage;
            public Border Tile;
            public TextBlock Status, IpText;
            public Ellipse Dot;
            public Storyboard Pulse;
            public StackPanel Dots;
            public FrameworkElement Arrow;
        }

        static readonly (string title, string de, int phase)[] Steps =
        {
            ("Ensure SSH keypair", "SSH-Schlüssel prüfen", 0),
            ("Ensure host bridge and NAT", "Netzwerk des Hosts prüfen", 0),
            ("Preflight VMID conflicts", "Freie VM-Nummern prüfen", 0),
            ("Template existence check", "VM-Abbild bereitstellen", 1),
            ("Create VMs from template", "VMs anlegen", 2),
            ("Start VMs", "VMs starten", 2),
            ("Wait for SSH reachability", "Warten, bis die VMs erreichbar sind", 2),
            ("Configure load balancer (HAProxy + keepalived)", "Load-Balancer einrichten", 3),
            ("Install Kubernetes packages", "Kubernetes vorbereiten", 4),
            ("Initialize control plane", "Erste Control-Plane starten", 4),
            ("Install CNI", "Cluster-Netzwerk installieren", 4),
            ("Join additional control planes", "Weitere Control-Planes aufnehmen", 4),
            ("Join worker nodes", "Worker aufnehmen", 4),
            ("Approve kubelet serving certificates", "Zertifikate freigeben", 4),
            ("Wait for all nodes Ready", "Warten, bis alle Nodes bereit sind", 4),
            ("Apply node labels and taints", "Nodes beschriften", 5),
            ("Fetch kubeconfig to local host", "Zugang (kubeconfig) holen", 5),
            ("Upload kubeconfig to Proxmox", "Zugang auf Proxmox ablegen", 5),
            ("Install Helm on Proxmox host", "Helm installieren", 5),
            ("Write cluster inventory file", "Inventar schreiben", 5),
        };

        static readonly (string label, string glyph)[] ClusterPhases =
        {
            ("Vorbereitung", ""), ("VM-Abbild", ""), ("VMs", ""),
            ("Load-Balancer", ""), ("Kubernetes", ""), ("Abschluss", ""), ("Add-ons", "\uEA86"),
        };

        /// <summary>Weg vom gemieteten Server zum Cluster (Hetzner) – gleich viele Phasen, damit die Anzeige dieselbe bleibt.</summary>
        static readonly (string label, string glyph)[] ServerPhases =
        {
            ("Lieferung", "\uE7BF"), ("Rescue", "\uE95E"), ("Debian", "\uEDA2"), ("Proxmox", "\uE968"),
            ("VMs", ""), ("Kubernetes", ""), ("Add-ons", "\uEA86"),
        };

        /// <summary>Phasen der Cluster-Installation auf die Phasen des Server-Wegs abgebildet.</summary>
        static readonly int[] ToServerPhase = { 4, 4, 4, 5, 5, 5, 6 };

        /// <summary>Schritte der Engine beim Einrichten des Servers: Phase, Anteil am Ganzen (von, bis), übliche Dauer in Sekunden.</summary>
        static readonly Dictionary<string, (string de, int phase, double from, double to, int secs)> ServerSteps = new()
        {
            ["delivery"] = ("Hetzner stellt den Server bereit", 0, 0, 0.05, 600),
            ["check"] = ("Server wird geprüft", 0, 0.05, 0.06, 5),
            ["rescue"] = ("Rescue-System startet", 1, 0.06, 0.12, 180),
            ["hardware"] = ("Hardware wird geprüft", 1, 0.12, 0.13, 5),
            ["debian"] = ("Debian 13 wird installiert", 2, 0.13, 0.24, 200),
            ["kernel"] = ("Proxmox-Kernel wird installiert", 3, 0.24, 0.34, 300),
            ["proxmox"] = ("Proxmox VE wird installiert", 3, 0.34, 0.42, 300),
            ["network"] = ("Server werden über ein privates Netz verbunden", 3, 0.42, 0.43, 120),
            ["cluster"] = ("Server werden zu einem Proxmox-Cluster", 3, 0.43, 0.44, 90),
            ["token"] = ("Zugang für proxkube wird angelegt", 3, 0.44, 0.45, 5),
            ["ready"] = ("Proxmox läuft", 3, 0.45, 0.45, 1),
        };

        (string label, string glyph)[] _phases = ClusterPhases;
        /// <summary>Ein Bild je Server; bei mehreren stehen sie nebeneinander.</summary>
        readonly List<ServerBuildView> _builds = new();
        readonly Grid _buildRow = new() { ColumnSpacing = 12, Visibility = Visibility.Collapsed };
        /// <summary>Wie weit jeder Server ist (Anteil aus ServerSteps). Titel und Balken folgen dem langsamsten.</summary>
        readonly Dictionary<string, double> _serverAt = new();
        double _serverShown;
        int _appCount;
        bool _server;
        string _error = "";
        (double from, double to, int secs, DateTime since) _creep;

        static readonly Regex StepStart = new(@"^\[(\d+)/(\d+)\] (.+?) \.\.\.$");
        static readonly Regex StepOk = new(@"^✓ (.+) \(([^()]+)\)$");
        static readonly Regex StepFail = new(@"^✗ (.+?) \(([^()]+)\): (.+)$");
        static readonly Regex Querying = new(@"querying existing VMs on (.+)$");
        static readonly Regex Cloning = new(@"cloning (\S+) \(VMID (\d+)\)(?: on node (\S+))?");
        static readonly Regex Migrating = new(@"migrating (\S+) \(VMID \d+\) to node (\S+)");
        static readonly Regex Created = new(@"✓ (\S+) created \(VMID");
        static readonly Regex Started = new(@"✓ (\S+) started");
        static readonly Regex WaitSsh = new(@"waiting for ssh on (\S+) \(([\d.]+)\)");
        static readonly Regex SshOk = new(@"ssh ok: (\S+) \(([\d.]+)\)");
        static readonly Regex Prepared = new(@"✓ (\S+) ready$");
        static readonly Regex VipReady = new(@"load balancer pair ready: VIP ([\d.]+)");
        static readonly Regex KeepalivedVip = new(@"keepalived configured \(VIP: ([\d.]+)\)");
        static readonly Regex Removed = new(@"removed VMID (\d+)");

        readonly TextBlock _title = new() { FontFamily = Res.Display, FontSize = 24, TextWrapping = TextWrapping.Wrap };
        readonly TextBlock _ticker = new() { Opacity = 0.75, TextWrapping = TextWrapping.Wrap, MaxLines = 2, TextTrimming = TextTrimming.CharacterEllipsis };
        readonly TextBlock _percent = new() { FontFamily = Res.Display, FontSize = 34, HorizontalAlignment = HorizontalAlignment.Right };
        readonly TextBlock _elapsed = new() { Opacity = 0.6, HorizontalAlignment = HorizontalAlignment.Right };
        readonly ScaleTransform _fill = new() { ScaleX = 0 };
        Rectangle _shine;
        readonly Border _fillBar = new() { CornerRadius = new CornerRadius(5) };
        readonly Grid _phaseRow = new();
        readonly List<(Ellipse circle, FontIcon icon, Ellipse ring, Storyboard ringAnim, TextBlock label, Rectangle link)> _phaseUi = new();
        readonly Grid _hosts = new() { ColumnSpacing = 12 };
        readonly Dictionary<string, StackPanel> _hostCols = new();
        readonly Dictionary<string, Vm> _vms = new();
        readonly Border _vipBanner = new() { Visibility = Visibility.Collapsed, CornerRadius = new CornerRadius(10), Padding = new Thickness(14, 10, 14, 10) };
        /// <summary>Adresse der Proxmox-Oberfläche, sobald sie benutzbar ist (nur bei gemieteten Servern, den eigenen Host kennt man).</summary>
        readonly Border _proxmox = new() { Visibility = Visibility.Collapsed, CornerRadius = new CornerRadius(10), Padding = new Thickness(16, 12, 16, 14) };
        readonly SortedDictionary<string, string> _ips = new(StringComparer.Ordinal);
        readonly TextBlock _vipText = new() { TextWrapping = TextWrapping.Wrap };
        readonly Border _result = new() { Visibility = Visibility.Collapsed, CornerRadius = new CornerRadius(10), Padding = new Thickness(16, 12, 16, 12) };
        readonly TextBlock _resultText = new() { TextWrapping = TextWrapping.Wrap, FontWeight = FontWeights.SemiBold };
        readonly DispatcherTimer _clock = new() { Interval = TimeSpan.FromSeconds(1) };

        DateTime _start;
        int _step, _total = 20, _phase = -1;
        string _stepTitle = "";
        bool _done;
        /// <summary>Die Engine liefert „@@EV {json}“-Ereignisse – dann zählen nur diese, die Textzeilen bleiben fürs Lauftext-Band.</summary>
        bool _events;

        public InstallView()
        {
            var root = new StackPanel { Spacing = 18, Padding = new Thickness(4, 4, 8, 12) };

            _buildRow.Margin = new Thickness(0, 0, 0, 2);
            root.Children.Add(_buildRow);

            // Kopf: aktueller Schritt, Prozent, Laufzeit
            var head = new Grid { ColumnSpacing = 12 };
            head.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            head.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            var left = new StackPanel { Spacing = 4 };
            left.Children.Add(_title);
            left.Children.Add(_ticker);
            head.Children.Add(left);
            var right = new StackPanel();
            right.Children.Add(_percent);
            right.Children.Add(_elapsed);
            Grid.SetColumn(right, 1);
            head.Children.Add(right);
            root.Children.Add(head);

            root.Children.Add(BuildProgressBar());
            root.Children.Add(BuildPhases());
            root.Children.Add(_proxmox);

            _vipBanner.Background = Ui.Color(40, 0x3D, 0xD6, 0x8C);
            var vipDot = new Ellipse { Width = 10, Height = 10, Fill = Res.Ok, VerticalAlignment = VerticalAlignment.Center };
            Pulse(vipDot, 0.25, 1, 700).Begin();
            _vipBanner.Child = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 10, Children = { vipDot, _vipText } };
            root.Children.Add(_vipBanner);

            _result.Child = _resultText;   // über den VMs, sonst steht der Grund eines Abbruchs außerhalb des Bildes
            root.Children.Add(_result);

            root.Children.Add(_hosts);

            Content = new ScrollViewer { Content = root };
            _clock.Tick += (_, _) => { UpdateElapsed(); Creep(); };
            Reset();
        }

        // ── Aufbau ───────────────────────────────────────────────────────────

        FrameworkElement BuildProgressBar()
        {
            var track = new Grid { Height = 10, Background = Res.Brush("SubtleFillColorSecondaryBrush", Windows.UI.Color.FromArgb(40, 255, 255, 255)), CornerRadius = new CornerRadius(5) };
            _fillBar.Background = new LinearGradientBrush
            {
                StartPoint = new Point(0, 0), EndPoint = new Point(1, 0),
                GradientStops =
                {
                    new GradientStop { Color = Windows.UI.Color.FromArgb(255, 0x4A, 0x3F, 0xD0), Offset = 0 },
                    new GradientStop { Color = Windows.UI.Color.FromArgb(255, 0x8F, 0x86, 0xF5), Offset = 0.6 },
                    new GradientStop { Color = Windows.UI.Color.FromArgb(255, 0xCF, 0xCA, 0xFF), Offset = 1 },
                },
            };
            _fillBar.RenderTransform = _fill;
            _fillBar.RenderTransformOrigin = new Point(0, 0.5);
            track.Children.Add(_fillBar);

            // Glanzlicht, das ständig über den Balken läuft
            var shine = _shine = new Rectangle
            {
                Width = 90, HorizontalAlignment = HorizontalAlignment.Left,
                Fill = new LinearGradientBrush
                {
                    StartPoint = new Point(0, 0), EndPoint = new Point(1, 0),
                    GradientStops =
                    {
                        new GradientStop { Color = Windows.UI.Color.FromArgb(0, 255, 255, 255), Offset = 0 },
                        new GradientStop { Color = Windows.UI.Color.FromArgb(90, 255, 255, 255), Offset = 0.5 },
                        new GradientStop { Color = Windows.UI.Color.FromArgb(0, 255, 255, 255), Offset = 1 },
                    },
                },
            };
            var move = new TranslateTransform { X = -90 };
            shine.RenderTransform = move;
            track.Children.Add(shine);
            Storyboard shineSb = null;
            track.SizeChanged += (_, e) =>
            {
                track.Clip = new RectangleGeometry { Rect = new Rect(0, 0, e.NewSize.Width, e.NewSize.Height) };
                shineSb?.Stop();
                var sb = shineSb = new Storyboard();
                var a = new DoubleAnimation { From = -90, To = e.NewSize.Width, Duration = Ms(1800), RepeatBehavior = RepeatBehavior.Forever };
                Storyboard.SetTarget(a, move);
                Storyboard.SetTargetProperty(a, "X");
                sb.Children.Add(a);
                sb.Begin();
            };
            return track;
        }

        FrameworkElement BuildPhases()
        {
            for (var i = 0; i < ClusterPhases.Length; i++)
            {
                _phaseRow.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
                var link = new Rectangle { Height = 3, Fill = Tint(40), VerticalAlignment = VerticalAlignment.Top, Margin = new Thickness(26, 19, 26, 0), RadiusX = 1.5, RadiusY = 1.5 };
                var ring = new Ellipse { Width = 40, Height = 40, Stroke = Res.Accent, StrokeThickness = 2, Opacity = 0, RenderTransformOrigin = new Point(0.5, 0.5), RenderTransform = new ScaleTransform() };
                var circle = new Ellipse { Width = 40, Height = 40, Fill = Idle, Stroke = Tint(60), StrokeThickness = 1.5 };
                var icon = new FontIcon { Glyph = _phases[i].glyph, FontSize = 16, Opacity = 0.6 };
                var bubble = new Grid { Width = 40, Height = 40, HorizontalAlignment = HorizontalAlignment.Center, Children = { ring, circle, icon } };
                var label = new TextBlock { Text = _phases[i].label, FontSize = 12, Opacity = 0.6, HorizontalAlignment = HorizontalAlignment.Center, TextAlignment = TextAlignment.Center };
                var col = new Grid();
                if (i > 0)
                {
                    // Verbindung zur vorigen Phase: die Linie liegt um eine halbe Spaltenbreite nach links verschoben
                    var shift = new TranslateTransform();
                    link.RenderTransform = shift;
                    col.Children.Add(link);
                    col.SizeChanged += (_, e) => shift.X = -e.NewSize.Width / 2;
                }
                col.Children.Add(new StackPanel { Spacing = 6, Children = { bubble, label } });
                Grid.SetColumn(col, i);
                _phaseRow.Children.Add(col);

                var sb = new Storyboard { RepeatBehavior = RepeatBehavior.Forever };
                var grow = new DoubleAnimation { From = 1, To = 1.55, Duration = Ms(1300) };
                var grow2 = new DoubleAnimation { From = 1, To = 1.55, Duration = Ms(1300) };
                var fade = new DoubleAnimation { From = 0.8, To = 0, Duration = Ms(1300) };
                Storyboard.SetTarget(grow, ring.RenderTransform);
                Storyboard.SetTargetProperty(grow, "ScaleX");
                Storyboard.SetTarget(grow2, ring.RenderTransform);
                Storyboard.SetTargetProperty(grow2, "ScaleY");
                Storyboard.SetTarget(fade, ring);
                Storyboard.SetTargetProperty(fade, "Opacity");
                sb.Children.Add(grow);
                sb.Children.Add(grow2);
                sb.Children.Add(fade);
                _phaseUi.Add((circle, icon, ring, sb, label, i > 0 ? link : null));
            }
            return _phaseRow;
        }

        /// <summary>Zarte Fläche oder Linie, in beiden Designs sichtbar.</summary>
        static Brush Tint(byte alpha) => Res.Light ? Ui.Color((byte)Math.Min(255, alpha * 1.3), 0x2B, 0x24, 0x61) : Ui.Color(alpha, 255, 255, 255);
        static Brush Idle => Res.Light ? Ui.Color(255, 0xEC, 0xE9, 0xFB) : Ui.Color(255, 0x2A, 0x25, 0x4A);
        static Brush Running => Res.Light ? Ui.Color(255, 0xD9, 0xD5, 0xFF) : Ui.Color(255, 0x3B, 0x30, 0x6B);
        static Brush OnState => Ui.Color(255, 255, 255, 255);

        static Duration Ms(int ms) => new(TimeSpan.FromMilliseconds(ms));

        static Storyboard Pulse(UIElement el, double from, double to, int ms)
        {
            var sb = new Storyboard();
            var a = new DoubleAnimation
            {
                From = from, To = to, Duration = Ms(ms), AutoReverse = true, RepeatBehavior = RepeatBehavior.Forever,
                EasingFunction = new SineEase { EasingMode = EasingMode.EaseInOut },
            };
            Storyboard.SetTarget(a, el);
            Storyboard.SetTargetProperty(a, "Opacity");
            sb.Children.Add(a);
            return sb;
        }

        static void Animate(DependencyObject target, string prop, double to, int ms, double? from = null)
        {
            var sb = new Storyboard();
            var a = new DoubleAnimation { To = to, Duration = Ms(ms), EasingFunction = new CubicEase { EasingMode = EasingMode.EaseOut } };
            if (from != null) a.From = from;
            Storyboard.SetTarget(a, target);
            Storyboard.SetTargetProperty(a, prop);
            sb.Children.Add(a);
            sb.Begin();
        }

        // ── Zustand ──────────────────────────────────────────────────────────

        /// <param name="servers">Anzahl gemieteter Server, bei denen es beginnt; 0 = bei einem fertigen Proxmox.</param>
        public void Reset(string title = "Cluster wird eingerichtet", int servers = 0)
        {
            var server = servers > 0;
            _server = server;
            _phases = server ? ServerPhases : ClusterPhases;
            for (var i = 0; i < _phaseUi.Count; i++) _phaseUi[i].label.Text = _phases[i].label;
            _buildRow.Visibility = server ? Visibility.Visible : Visibility.Collapsed;
            foreach (var b in _builds) b.Reset();   // hält die laufenden Animationen an
            _builds.Clear();
            _buildRow.Children.Clear();
            _buildRow.ColumnDefinitions.Clear();
            for (var i = 0; i < servers; i++)
            {
                var b = new ServerBuildView(servers > 1 ? "pve" + (i + 1) : null);
                _buildRow.ColumnDefinitions.Add(new ColumnDefinition());
                Grid.SetColumn(b, i);
                _buildRow.Children.Add(b);
                _builds.Add(b);
            }
            _serverAt.Clear();
            (_serverShown, _appCount) = (-1, 0);
            _events = false;
            _error = "";
            _creep = default;
            foreach (var vm in _vms.Values) vm.Pulse?.Stop();
            _vms.Clear();
            _hostCols.Clear();
            _hosts.Children.Clear();
            _hosts.ColumnDefinitions.Clear();
            _step = 0;
            _total = 20;
            _phase = -1;
            _stepTitle = "";
            _done = false;
            _title.Text = title;
            _ticker.Text = "Startet …";
            _percent.Text = "0 %";
            _fill.ScaleX = 0;
            _vipBanner.Visibility = Visibility.Collapsed;
            _proxmox.Visibility = Visibility.Collapsed;
            _ips.Clear();
            _result.Visibility = Visibility.Collapsed;
            for (var i = 0; i < _phaseUi.Count; i++) SetPhase(i, "pending");
            _start = DateTime.Now;
            _shine.Visibility = Visibility.Visible;
            UpdateElapsed();
            _clock.Start();
        }

        /// <summary>Ende des Laufs (auch wenn die Ausgabe keine Abschlusszeile hatte).</summary>
        public void Finish(bool ok)
        {
            _clock.Stop();
            UpdateElapsed();
            _shine.Visibility = Visibility.Collapsed;
            foreach (var b in _builds) b.Finish(ok);
            if (_done) return;
            if (ok && _step > 0) ShowSuccess();
            else if (!ok) ShowFailure(_result.Visibility == Visibility.Visible ? null : _error.Length > 0 ? _error : "Abgebrochen – Details in der Log-Ansicht.");
        }

        void UpdateElapsed()
        {
            var t = DateTime.Now - _start;
            _elapsed.Text = (_clock.IsEnabled ? "läuft seit " : "Dauer ") + (t.TotalHours >= 1 ? t.ToString(@"h\:mm\:ss") : t.ToString(@"mm\:ss"));
        }

        /// <summary>Fortschritt der Cluster-Installation; auf dem Server-Weg füllt sie die Mitte des Balkens.</summary>
        void SetProgress(double fraction)
        {
            fraction = Math.Clamp(fraction, 0, 1);
            if (_server && fraction < 1) fraction = 0.45 + fraction * 0.45;
            Show(fraction);
        }

        /// <summary>
        /// Schritte ohne messbaren Fortschritt (Pakete installieren, auf einen Neustart warten): Der Balken nähert sich dem Ende
        /// des Schritts nach dessen üblicher Dauer an, erreicht es aber erst, wenn der nächste beginnt.
        /// </summary>
        void Creep()
        {
            if (_done || _creep.secs == 0) return;
            var t = (DateTime.Now - _creep.since).TotalSeconds / _creep.secs;
            Show(_creep.from + (_creep.to - _creep.from) * (1 - Math.Exp(-1.6 * t)));
        }

        void Show(double fraction)
        {
            _percent.Text = $"{Math.Round(fraction * 100)} %";
            Animate(_fill, "ScaleX", fraction, 600);
        }

        void SetPhase(int i, string state)
        {
            var (circle, icon, ring, anim, label, link) = _phaseUi[i];
            anim.Stop();
            ring.Opacity = 0;
            switch (state)
            {
                case "run":
                    circle.Fill = Running;
                    circle.Stroke = Res.Accent;
                    icon.Glyph = _phases[i].glyph;
                    icon.Opacity = 1;
                    icon.Foreground = state == "run" ? Res.Text : OnState;
                    label.Opacity = 1;
                    label.FontWeight = FontWeights.SemiBold;
                    anim.Begin();
                    break;
                case "ok":
                    circle.Fill = Res.Ok;
                    circle.Stroke = Res.Ok;
                    icon.Glyph = "";
                    icon.Opacity = 1;
                    icon.Foreground = state == "run" ? Res.Text : OnState;
                    label.Opacity = 0.85;
                    label.FontWeight = FontWeights.Normal;
                    break;
                case "err":
                    circle.Fill = Res.Err;
                    circle.Stroke = Res.Err;
                    icon.Glyph = "";
                    icon.Opacity = 1;
                    icon.Foreground = state == "run" ? Res.Text : OnState;
                    label.Opacity = 1;
                    break;
                default:
                    circle.Fill = Idle;
                    circle.Stroke = Tint(60);
                    icon.Glyph = _phases[i].glyph;
                    icon.Opacity = 0.6;
                    icon.Foreground = Res.Text;
                    label.Opacity = 0.6;
                    label.FontWeight = FontWeights.Normal;
                    break;
            }
            if (link != null) link.Fill = state is "ok" or "run" ? Res.Ok : state == "err" ? Res.Err : Tint(40);
        }

        void EnterPhase(int p)
        {
            if (_server) p = ToServerPhase[Math.Clamp(p, 0, ToServerPhase.Length - 1)];
            GoTo(p);
        }

        void GoTo(int p)
        {
            if (p == _phase || p < 0) return;
            for (var i = 0; i < _phaseUi.Count; i++) SetPhase(i, i < p ? "ok" : i == p ? "run" : "pending");
            _phase = p;
        }

        void ShowSuccess()
        {
            _done = true;
            for (var i = 0; i < _phaseUi.Count; i++) SetPhase(i, "ok");
            SetProgress(1);
            foreach (var vm in _vms.Values.Where(v => v.Stage != Stage.Removed)) SetStage(vm, Stage.Ready);
            _title.Text = "Cluster steht";
            _ticker.Text = "Alle Nodes sind bereit.";
            _creep = default;
            _result.Background = Ui.Color(50, 0x3D, 0xD6, 0x8C);
            _resultText.Text = "✓ Fertig – der Cluster läuft. Die Log-Ansicht enthält alle Details.";
            _result.Visibility = Visibility.Visible;
            Animate(_result, "Opacity", 1, 500, 0);
        }

        void ShowFailure(string msg)
        {
            _done = true;
            if (_phase >= 0) SetPhase(_phase, "err");
            _title.Text = "Installation abgebrochen";
            _result.Background = Ui.Color(50, 0xFF, 0x6B, 0x6B);
            if (msg != null) _resultText.Text = "✗ " + msg;
            _result.Visibility = Visibility.Visible;
        }

        // ── Zeilen auswerten ────────────────────────────────────────────────

        public void Feed(string raw)
        {
            if (raw == null) return;
            var line = raw.Trim();
            if (line.Length == 0 || line.StartsWith("[plan ") || line.StartsWith("[libguestfs]")) return;
            if (line.StartsWith("@@EV "))
            {
                _events = true;
                try { OnEvent(JsonDocument.Parse(line[5..]).RootElement); }
                catch (JsonException) { }
                return;
            }
            Match m;

            // Folgeschritte nach der Installation (Add-ons, Prüfungen) kündigt der Schrittläufer mit „>>> Titel“ an
            if (line.StartsWith(">>> "))
            {
                var t = line[4..].Trim();
                if (_step > 0 && t.EndsWith(" installieren") && !t.StartsWith("Cluster"))
                {
                    EnterPhase(6);
                    var app = t[..^" installieren".Length];
                    _title.Text = app + " wird installiert";
                    if (_builds.Count > 0) _builds[_appCount++ % _builds.Count].App(IconOf(app));
                    if (_server) _creep = (0.9, 0.99, 240, _creep.from >= 0.9 ? _creep.since : DateTime.Now);
                }
                else if (_step > 0)
                {
                    _title.Text = t;
                    if (t.StartsWith("Add-ons")) { EnterPhase(6); if (_server) _creep = (0.9, 0.99, 900, DateTime.Now); }
                }
                return;
            }

            // „production up“ installiert alle Add-ons in einem Schritt und kündigt jedes mit „→ Install name“ an
            if (_phase == _phaseUi.Count - 1 && line.StartsWith("→ Install "))
            {
                var addon = line["→ Install ".Length..];
                _title.Text = (Pk.Catalog().FirstOrDefault(a => a.Name == addon)?.Label ?? addon) + " wird installiert";
                if (_builds.Count > 0) _builds[_appCount++ % _builds.Count].App(addon);
                return;
            }

            if (line.StartsWith("proxkube: ")) _error = Lang.FromEngine(line["proxkube: ".Length..]);
            if (line.StartsWith("@@EXIT")) return;

            if (_events)
            {
                // Zustände kommen aus den Ereignissen; Textzeilen nur noch fürs Lauftext-Band
                if (Rollback(line)) { }
                else if (!StepOk.IsMatch(line) && !StepFail.IsMatch(line)) Tick(line);
                return;
            }

            if ((m = StepStart.Match(line)).Success)
            {
                StepBegins(int.Parse(m.Groups[1].Value), int.Parse(m.Groups[2].Value), m.Groups[3].Value);
                Tick(line);
                return;
            }
            if ((m = StepFail.Match(line)).Success)
            {
                StepFailed(m.Groups[1].Value, m.Groups[3].Value);
                return;
            }
            if ((m = StepOk.Match(line)).Success && m.Groups[1].Value == _stepTitle)
            {
                StepCompleted();
                return;
            }
            if ((m = Querying.Match(line)).Success)
            {
                foreach (var h in m.Groups[1].Value.Split(',', StringSplitOptions.TrimEntries | StringSplitOptions.RemoveEmptyEntries)) HostCol(h);
            }
            else if ((m = Cloning.Match(line)).Success)
            {
                var vm = GetVm(m.Groups[1].Value, m.Groups[3].Success ? m.Groups[3].Value : null);
                vm.Vmid = int.Parse(m.Groups[2].Value);
                SetStage(vm, Stage.Cloning);
            }
            else if ((m = Migrating.Match(line)).Success) MoveTo(GetVm(m.Groups[1].Value, m.Groups[2].Value), m.Groups[2].Value);
            else if ((m = Created.Match(line)).Success) SetStage(GetVm(m.Groups[1].Value), Stage.Created);
            else if ((m = Started.Match(line)).Success) SetStage(GetVm(m.Groups[1].Value), Stage.Started);
            else if ((m = WaitSsh.Match(line)).Success) SetIp(GetVm(m.Groups[1].Value), m.Groups[2].Value);
            else if ((m = SshOk.Match(line)).Success)
            {
                var vm = GetVm(m.Groups[1].Value);
                SetIp(vm, m.Groups[2].Value);
                SetStage(vm, Stage.Reachable);
            }
            else if ((m = Prepared.Match(line)).Success && _vms.ContainsKey(m.Groups[1].Value)) SetStage(_vms[m.Groups[1].Value], Stage.Prepared);
            else if ((m = KeepalivedVip.Match(line)).Success) ShowVip(m.Groups[1].Value, false);
            else if ((m = VipReady.Match(line)).Success) ShowVip(m.Groups[1].Value, true);
            else if ((m = Removed.Match(line)).Success)
            {
                var id = int.Parse(m.Groups[1].Value);
                foreach (var vm in _vms.Values.Where(v => v.Vmid == id)) SetStage(vm, Stage.Removed);
            }
            else if (Rollback(line)) { }
            Tick(line);
        }

        /// <summary>Aufräumen nach einem Abbruch; false, wenn die Zeile nichts damit zu tun hat.</summary>
        bool Rollback(string line)
        {
            var text = line.Contains("installer aborted") ? "Räume die angelegten VMs wieder auf …"
                : line.Contains("rollback complete") ? "Die angelegten VMs sind wieder entfernt. Du kannst neu starten."
                : line.Contains("rollback warning") ? "Nicht alles ließ sich aufräumen, Details in der Log-Ansicht." : null;
            if (text != null) _ticker.Text = text;
            return text != null;
        }

        void StepBegins(int idx, int total, string title)
        {
            _step = idx;
            _total = Math.Max(1, total);
            _stepTitle = title;
            _creep = default;
            foreach (var b in _builds) b.Build("kubernetes", "Kubernetes", "");
            var known = Steps.FirstOrDefault(s => s.title == _stepTitle);
            _title.Text = known.de ?? _stepTitle;
            EnterPhase(known.de != null ? known.phase : Math.Min(ClusterPhases.Length - 1, (_step - 1) * ClusterPhases.Length / _total));
            SetProgress((_step - 1) / (double)_total);
            OnStepStart(_stepTitle);
        }

        void StepFailed(string title, string error) =>
            ShowFailure($"{Steps.FirstOrDefault(s => s.title == title).de ?? title}: {error}");

        void StepCompleted()
        {
            SetProgress(_step / (double)_total);
            OnStepDone(_stepTitle);
            if (_step == _total)
            {
                // Kubernetes steht; danach folgen meist noch Add-ons – „fertig“ erst mit dem Ende des Laufs
                SetPhase(5, "ok");
                _title.Text = "Kubernetes läuft";
            }
        }

        /// <summary>Ein Ereignis der Engine (siehe internal/install/events.go).</summary>
        void OnEvent(JsonElement e)
        {
            string S(string k) => e.TryGetProperty(k, out var v) && v.ValueKind == JsonValueKind.String ? v.GetString() : null;
            int I(string k) => e.TryGetProperty(k, out var v) && v.ValueKind == JsonValueKind.Number ? v.GetInt32() : 0;
            switch (S("t"))
            {
                case "step":
                    var name = S("name") ?? "";
                    switch (S("state"))
                    {
                        case "start": StepBegins(I("idx"), I("total"), name); break;
                        case "done": if (name == _stepTitle) StepCompleted(); break;
                        case "failed": StepFailed(name, S("error") ?? ""); break;
                    }
                    break;
                case "server": OnServer(S("id") ?? "", e); break;
                case "hosts":
                    if (e.TryGetProperty("nodes", out var nodes) && nodes.ValueKind == JsonValueKind.Array)
                        foreach (var n in nodes.EnumerateArray()) HostCol(n.GetString());
                    break;
                case "vm":
                    var vmName = S("name");
                    var node = S("node");
                    var state = S("state");
                    if (state == "removed")
                    {
                        var id = I("vmid");
                        foreach (var r in _vms.Values.Where(v => v.Vmid == id)) SetStage(r, Stage.Removed);
                        break;
                    }
                    if (string.IsNullOrEmpty(vmName)) break;
                    if (state == "migrating") { MoveTo(GetVm(vmName, node), node); break; }
                    var vm = GetVm(vmName, state == "cloning" ? node : null);
                    if (I("vmid") > 0) vm.Vmid = I("vmid");
                    if (!string.IsNullOrEmpty(S("ip"))) SetIp(vm, S("ip"));
                    switch (state)
                    {
                        case "cloning": SetStage(vm, Stage.Cloning); break;
                        case "created": SetStage(vm, Stage.Created); break;
                        case "started": SetStage(vm, Stage.Started); break;
                        case "reachable": SetStage(vm, Stage.Reachable); break;
                        case "prepared": SetStage(vm, Stage.Prepared); break;
                    }
                    break;
                case "vip":
                    if (!string.IsNullOrEmpty(S("ip"))) ShowVip(S("ip"), e.TryGetProperty("pair", out var pair) && pair.ValueKind == JsonValueKind.True);
                    break;
            }
        }

        /// <summary>Fortschritt beim Einrichten des Servers (internal/hetzner/provision.go, Event).</summary>
        void OnServer(string id, JsonElement e)
        {
            string S(string k) => e.TryGetProperty(k, out var v) && v.ValueKind == JsonValueKind.String ? v.GetString() ?? "" : "";
            int I(string k) => e.TryGetProperty(k, out var v) && v.ValueKind == JsonValueKind.Number ? v.GetInt32() : 0;
            var node = S("node");
            // pve2 → zweites Bild; ohne Namen betrifft es alle
            var which = _builds.Count > 1 && node.StartsWith("pve") && int.TryParse(node[3..], out var n) && n >= 1 && n <= _builds.Count ? _builds.GetRange(n - 1, 1) : _builds;
            void Each(Action<ServerBuildView> f) => which.ForEach(f);
            switch (id)
            {
                case "reboot":
                    Each(b => b.Restarting());
                    _ticker.Text = which.Count < _builds.Count ? $"{node} startet neu, das dauert ein paar Minuten." : "Der Server startet neu, das dauert ein paar Minuten.";
                    return;
                case "up":
                    Each(b => b.Up());
                    Each(b => b.Fact("ip", S("ip")));
                    if (S("ip").Length > 0) _ips[node] = S("ip");   // nach einem Neustart kommt „up“ ohne Adresse
                    Each(b => b.Fact("place", HetznerCosts.Place(S("location"))));
                    return;
                case "facts":
                    Each(b => b.Fact("cpu", $"{I("threads")} Threads · {I("ramGB")} GB RAM"));
                    if (e.TryGetProperty("disks", out var d) && d.ValueKind == JsonValueKind.Array)
                    {
                        var disks = string.Join(" + ", d.EnumerateArray().Select(x => x.GetString()));
                        Each(b => b.Fact("disk", disks));
                    }
                    return;
            }
            if (!ServerSteps.TryGetValue(id, out var step)) return;
            switch (id)
            {
                case "delivery": Each(b => b.Waiting()); _ticker.Text = "Bestellt. proxkube fragt jede Minute nach."; break;
                case "debian": Each(b => b.Build("debian", "Debian 13", "\uEDA2")); break;
                case "kernel" or "proxmox": Each(b => b.Build("proxmox", "Proxmox VE 9", "\uE968")); break;
            }
            if (id == "ready") ShowProxmox();
            if (which.Count < _builds.Count)
            {
                _serverAt[node] = step.from;
                var slowest = _serverAt.Values.Min();
                if (slowest == _serverShown) return;
                step = ServerSteps.Values.First(s => s.from == slowest);
            }
            _serverShown = step.from;
            _title.Text = step.de;
            GoTo(step.phase);
            Show(step.from);
            _creep = (step.from, step.to, step.secs, DateTime.Now);
        }

        /// <summary>Link zur Proxmox-Oberfläche. Bei mehreren Servern genügt der erste: Im Proxmox-Cluster zeigt jeder alle.</summary>
        void ShowProxmox()
        {
            if (_ips.Count == 0) return;
            var ip = _ips.First().Value;
            var url = $"https://{ip}:8006";
            _proxmox.Background = Tint(22);
            _proxmox.Child = new StackPanel
            {
                Spacing = 8,
                Children =
                {
                    new TextBlock { Text = "Proxmox ist erreichbar", FontWeight = FontWeights.SemiBold },
                    new TextBlock { Text = url, IsTextSelectionEnabled = true, TextWrapping = TextWrapping.Wrap },
                    Ui.Hint((_ips.Count > 1 ? "Dort siehst du alle Server zusammen. " : "") +
                            "Lege zuerst ein langes Passwort fest, die Oberfläche ist über das Internet erreichbar. Anmelden mit „root“ und „Linux PAM“. Die Warnung im Browser ist normal, Proxmox nutzt ein eigenes Zertifikat."),
                    Ui.Row(
                        Ui.Btn("Proxmox öffnen", "\uE8A7", (_, _) => Tools.OpenUrl(url)),
                        Ui.Btn("Passwort festlegen …", "\uE8D7", (_, _) => Tools.OpenTerminal(new Config { Host = ip, User = "root", Key = AppState.Cfg.Key },
                            "passwd && echo Fertig - Fenster kann geschlossen werden && sleep 5", "Proxmox-Passwort"), tip: "Öffnet ein Terminal auf dem Server. Beim Tippen ist nichts zu sehen.")),
                },
            };
            _proxmox.Visibility = Visibility.Visible;
            Animate(_proxmox, "Opacity", 1, 500, 0);
        }

        /// <summary>Symbol zu einer Beschriftung wie „Traefik“ oder „Local-Path-Speicher“.</summary>
        static string IconOf(string label) =>
            Pk.Catalog().FirstOrDefault(a => string.Equals(a.Label, label, StringComparison.OrdinalIgnoreCase))?.Name ?? label.ToLowerInvariant().Replace(' ', '-');

        void Tick(string line)
        {
            if (line.StartsWith("[pull]") || line.StartsWith("[imgbuild]") || line.StartsWith("[pre-init]")) line = line[(line.IndexOf(']') + 1)..].Trim();
            line = line.TrimStart('-', '›', ' ');
            if (line.Length == 0 || _done || line.StartsWith("Next: proxkube")) return;   // der Ablauf geht von selbst weiter
            var host = Regex.Match(line, @"^\[(pve\d+)\]\s+(.+)$");
            _ticker.Text = host.Success ? host.Groups[1].Value + ": " + Lang.FromEngine(host.Groups[2].Value) : Lang.FromEngine(line);
            Animate(_ticker, "Opacity", 0.75, 250, 0.2);
        }

        void OnStepStart(string title)
        {
            switch (title)
            {
                case "Initialize control plane":
                    foreach (var vm in FirstCp()) SetStage(vm, Stage.Joining);
                    break;
                case "Join additional control planes":
                    foreach (var vm in Cps().Skip(1)) SetStage(vm, Stage.Joining);
                    break;
                case "Join worker nodes":
                    foreach (var vm in Workers()) SetStage(vm, Stage.Joining);
                    break;
            }
        }

        void OnStepDone(string title)
        {
            switch (title)
            {
                case "Configure load balancer (HAProxy + keepalived)":
                    foreach (var vm in _vms.Values.Where(v => v.Role == Role.LoadBalancer && v.Stage != Stage.Removed)) SetStage(vm, Stage.Ready);
                    break;
                case "Initialize control plane":
                    foreach (var vm in FirstCp()) SetStage(vm, Stage.Joined);
                    break;
                case "Join additional control planes":
                    foreach (var vm in Cps().Skip(1)) SetStage(vm, Stage.Joined);
                    break;
                case "Join worker nodes":
                    foreach (var vm in Workers()) SetStage(vm, Stage.Joined);
                    break;
                case "Wait for all nodes Ready":
                    foreach (var vm in _vms.Values.Where(v => v.Role != Role.LoadBalancer && v.Stage != Stage.Removed)) SetStage(vm, Stage.Ready);
                    break;
            }
        }

        IEnumerable<Vm> Cps() => _vms.Values.Where(v => v.Role == Role.ControlPlane && v.Stage != Stage.Removed).OrderBy(v => v.Name);
        IEnumerable<Vm> FirstCp() => Cps().Take(1);
        IEnumerable<Vm> Workers() => _vms.Values.Where(v => v.Role == Role.Worker && v.Stage != Stage.Removed);

        void ShowVip(string vip, bool pair)
        {
            var lbs = _vms.Values.Where(v => v.Role == Role.LoadBalancer).OrderBy(v => v.Name).Select(v => Short(v.Name)).ToList();
            _vipText.Text = pair && lbs.Count > 1
                ? $"API-Adresse {vip} ist aktiv auf {lbs[0]} – fällt er aus, übernimmt {lbs[1]} automatisch."
                : $"API-Adresse {vip} ist eingerichtet.";
            if (_vipBanner.Visibility != Visibility.Visible)
            {
                _vipBanner.Visibility = Visibility.Visible;
                Animate(_vipBanner, "Opacity", 1, 500, 0);
            }
        }

        // ── Hosts und VM-Kacheln ────────────────────────────────────────────

        StackPanel HostCol(string host)
        {
            host = string.IsNullOrEmpty(host) ? "Proxmox" : host;
            if (_hostCols.TryGetValue(host, out var col)) return col;
            col = new StackPanel { Spacing = 8 };
            var head = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8, Margin = new Thickness(2, 0, 0, 4) };
            head.Children.Add(new FontIcon { Glyph = "", FontSize = 15, Foreground = Res.Accent });
            head.Children.Add(new TextBlock { Text = host, FontWeight = FontWeights.SemiBold });
            var card = new Border
            {
                CornerRadius = new CornerRadius(12), Padding = new Thickness(10), MinHeight = 120,
                Background = Tint(18), BorderBrush = Tint(30), BorderThickness = new Thickness(1),
                Child = new StackPanel { Children = { head, col } },
                Opacity = 0, RenderTransform = new TranslateTransform { Y = 12 },
            };
            _hosts.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star), MinWidth = 150 });
            Grid.SetColumn(card, _hostCols.Count);
            _hosts.Children.Add(card);
            _hostCols[host] = col;
            Animate(card, "Opacity", 1, 450);
            Animate(card.RenderTransform, "Y", 0, 450);
            return col;
        }

        Vm GetVm(string name, string host = null)
        {
            if (_vms.TryGetValue(name, out var vm))
            {
                if (host != null && vm.Host != host && vm.Stage != Stage.Migrating) MoveTo(vm, host, animateOnly: true);
                return vm;
            }
            vm = new Vm
            {
                Name = name,
                Host = host ?? _hostCols.Keys.FirstOrDefault() ?? "Proxmox",
                Role = name.Contains("-lb") ? Role.LoadBalancer : name.Contains("-worker") ? Role.Worker : Role.ControlPlane,
            };
            vm.Tile = BuildTile(vm);
            _vms[name] = vm;
            AddTile(vm);
            return vm;
        }

        void AddTile(Vm vm)
        {
            var col = HostCol(vm.Host);
            // Reihenfolge in der Spalte: Load-Balancer, Control-Planes, Worker
            var order = new Func<Vm, string>(v => $"{(int)(v.Role == Role.LoadBalancer ? 0 : v.Role == Role.ControlPlane ? 1 : 2)}{v.Name}");
            var siblings = _vms.Values.Where(v => v != vm && v.Host == vm.Host && col.Children.Contains(v.Tile)).OrderBy(order).ToList();
            var idx = siblings.Count(v => string.CompareOrdinal(order(v), order(vm)) < 0);
            col.Children.Insert(idx, vm.Tile);
            vm.Tile.Opacity = 0;
            ((TranslateTransform)vm.Tile.RenderTransform).Y = 14;
            Animate(vm.Tile, "Opacity", vm.Stage == Stage.Removed ? 0.35 : 1, 400);
            Animate(vm.Tile.RenderTransform, "Y", 0, 400);
        }

        void MoveTo(Vm vm, string host, bool animateOnly = false)
        {
            if (vm.Host != host)
            {
                if (vm.Tile.Parent is Panel p) p.Children.Remove(vm.Tile);
                vm.Host = host;
                AddTile(vm);
            }
            if (!animateOnly) SetStage(vm, Stage.Migrating);
        }

        void SetIp(Vm vm, string ip)
        {
            vm.Ip = ip;
            vm.IpText.Text = ip;
        }

        static string Short(string name)
        {
            foreach (var key in new[] { "-cp-", "-worker-", "-lb" })
            {
                var i = name.IndexOf(key, StringComparison.Ordinal);
                if (i > 0) return name[(i + 1)..];
            }
            return name;
        }

        Border BuildTile(Vm vm)
        {
            var (glyph, color, roleText) = vm.Role switch
            {
                Role.LoadBalancer => ("", Res.Warn, "Load-Balancer"),
                Role.Worker => ("", Res.Ok, "Worker"),
                _ => ("", Res.Accent, "Control-Plane"),
            };
            var badge = new Grid
            {
                Width = 34, Height = 34, VerticalAlignment = VerticalAlignment.Top,
                Children =
                {
                    new Ellipse { Fill = color, Opacity = 0.18 },
                    new FontIcon { Glyph = glyph, FontSize = 15, Foreground = color },
                },
            };
            vm.IpText = new TextBlock { Text = roleText, FontSize = 12, Opacity = 0.6 };
            vm.Status = new TextBlock { FontSize = 12, TextWrapping = TextWrapping.Wrap };
            vm.Dot = new Ellipse { Width = 8, Height = 8, VerticalAlignment = VerticalAlignment.Center };
            vm.Dots = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 3, Margin = new Thickness(0, 4, 0, 0) };
            for (var i = 0; i < 6; i++) vm.Dots.Children.Add(new Rectangle { Width = 14, Height = 3, RadiusX = 1.5, RadiusY = 1.5, Fill = Tint(40) });

            // Pfeil für „wandert von pve1 hierher“
            var arrow = new FontIcon { Glyph = "", FontSize = 11, Foreground = Res.Accent, RenderTransform = new TranslateTransform() };
            var arrowSb = new Storyboard { RepeatBehavior = RepeatBehavior.Forever };
            var ax = new DoubleAnimation { From = -4, To = 8, Duration = Ms(700), AutoReverse = true };
            Storyboard.SetTarget(ax, arrow.RenderTransform);
            Storyboard.SetTargetProperty(ax, "X");
            arrowSb.Children.Add(ax);
            arrowSb.Begin();
            arrow.Visibility = Visibility.Collapsed;
            vm.Arrow = arrow;

            var text = new StackPanel { Spacing = 1 };
            text.Children.Add(new TextBlock { Text = Short(vm.Name), FontWeight = FontWeights.SemiBold, TextTrimming = TextTrimming.CharacterEllipsis });
            text.Children.Add(vm.IpText);
            text.Children.Add(new StackPanel { Orientation = Orientation.Horizontal, Spacing = 6, Margin = new Thickness(0, 3, 0, 0), Children = { vm.Dot, arrow, vm.Status } });
            text.Children.Add(vm.Dots);

            var grid = new Grid { ColumnSpacing = 10 };
            grid.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            grid.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            grid.Children.Add(badge);
            Grid.SetColumn(text, 1);
            grid.Children.Add(text);

            return new Border
            {
                CornerRadius = new CornerRadius(10), Padding = new Thickness(10, 9, 10, 9),
                Background = Res.Light ? Ui.Color(255, 0xFF, 0xFF, 0xFF) : Ui.Color(255, 0x22, 0x1C, 0x40), BorderThickness = new Thickness(1.5),
                BorderBrush = Tint(40), Child = grid,
                RenderTransform = new TranslateTransform(),
            };
        }

        void SetStage(Vm vm, Stage stage)
        {
            if (vm.Stage == Stage.Removed && stage != Stage.Removed) return;
            if (stage < vm.Stage && stage != Stage.Migrating && vm.Stage != Stage.Migrating && stage != Stage.Removed) return;
            vm.Stage = stage;
            var (text, state, level) = stage switch
            {
                Stage.Cloning => ("wird geklont", "run", 1),
                Stage.Migrating => ("wandert hierher", "run", 1),
                Stage.Created => ("angelegt", "run", 2),
                Stage.Started => ("bootet", "run", 3),
                Stage.Reachable => ("erreichbar", "run", 3),
                Stage.Prepared => ("vorbereitet", "run", 4),
                Stage.Joining => ("tritt dem Cluster bei", "run", 5),
                Stage.Joined => ("im Cluster", "run", 5),
                Stage.Ready => (vm.Role == Role.LoadBalancer ? "leitet weiter" : "bereit", "ok", 6),
                _ => ("entfernt", "removed", 0),
            };
            vm.Status.Text = text;
            vm.Arrow.Visibility = stage == Stage.Migrating ? Visibility.Visible : Visibility.Collapsed;
            vm.Pulse?.Stop();
            vm.Dot.Opacity = 1;
            var brush = state switch { "ok" => Res.Ok, "removed" => Res.Muted, _ => Res.Accent };
            vm.Dot.Fill = brush;
            vm.Status.Foreground = brush;
            vm.Tile.BorderBrush = state == "ok" ? Res.Ok : state == "removed" ? Ui.Color(30, 255, 255, 255) : Ui.Color(120, 0xA7, 0x8B, 0xFA);
            for (var i = 0; i < vm.Dots.Children.Count; i++)
                ((Rectangle)vm.Dots.Children[i]).Fill = i < level ? (state == "ok" ? Res.Ok : Res.Accent) : Tint(40);
            if (state == "run")
            {
                vm.Pulse = Pulse(vm.Dot, 0.2, 1, 650);
                vm.Pulse.Begin();
            }
            Animate(vm.Tile, "Opacity", state == "removed" ? 0.35 : 1, 300);
            if (state == "ok")
            {
                // kurzes Aufleuchten, wenn eine VM fertig ist
                var t = (TranslateTransform)vm.Tile.RenderTransform;
                Animate(t, "Y", 0, 300, -4);
            }
        }
    }
}
