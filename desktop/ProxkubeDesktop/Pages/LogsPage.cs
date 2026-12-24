using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using ProxkubeDesktop.Core;
using Windows.ApplicationModel.DataTransfer;

namespace ProxkubeDesktop.Pages
{
    /// <summary>Add-on-Logs live mitlesen (proxkube logs &lt;addon&gt; &lt;tail&gt;) – mit eigenem Runner, blockiert keine anderen Aktionen.</summary>
    public sealed class LogsPage : Page, IShownPage
    {
        /// <summary>Vorauswahl beim Öffnen aus der Add-on-Liste.</summary>
        public static string Pending;

        readonly StepRunner _runner;
        readonly ConsoleView _console = new();
        readonly ComboBox _addon = new() { Header = "Add-on", Width = 220 };
        readonly ComboBox _tail = Ui.Combo("Zeilen", new[] { "100", "300", "1000", "3000" }, 1, 110);
        readonly TextBox _filter = new() { Header = "Filter", PlaceholderText = "z.B. error, level=warn …", Width = 260 };
        readonly Button _start, _stop;
        readonly TextBlock _state = new() { Style = Ui.St("HintText"), VerticalAlignment = VerticalAlignment.Center };
        readonly List<string> _lines = new();

        public LogsPage()
        {
            Background = new Microsoft.UI.Xaml.Media.SolidColorBrush(Microsoft.UI.Colors.Transparent);
            _runner = new StepRunner(DispatcherQueue);

            foreach (var n in AddonsPage.WithLogs.OrderBy(x => x)) _addon.Items.Add(n);
            _addon.SelectedItem = "traefik";

            _start = Ui.Btn("Live mitlesen", "", (_, _) => Start(), true);
            _stop = Ui.Btn("Stopp", "", (_, _) => _runner.Cancel());
            _stop.IsEnabled = false;
            var copy = Ui.Btn("", "", (_, _) =>
            {
                var dp = new DataPackage();
                dp.SetText(_console.Text);
                Clipboard.SetContent(dp);
                AppState.Toast("Log kopiert.", InfoBarSeverity.Success);
            }, tip: "Angezeigte Zeilen kopieren");
            var clear = Ui.Btn("", "", (_, _) => { _lines.Clear(); _console.Clear(); }, tip: "Leeren");
            _filter.TextChanged += (_, _) => Rerender();

            var root = new Grid { Padding = new Thickness(36, 28, 36, 28), RowSpacing = 16 };
            root.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            root.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            root.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
            var head = new StackPanel();
            head.Children.Add(Ui.Title("Logs"));
            var sub = Ui.Subtitle("Pod-Logs eines Add-ons live aus dem Cluster (alle passenden Pods zusammen).");
            sub.Margin = new Thickness(0);
            head.Children.Add(sub);
            root.Children.Add(head);

            var bar = new Border { Style = Ui.St("CardStyle"), Padding = new Thickness(18, 14, 18, 14), Child = Ui.Inline(_addon, _tail, _filter, _start, _stop, copy, clear, _state) };
            Grid.SetRow(bar, 1);
            root.Children.Add(bar);

            var card = new Border { Style = Ui.St("CardStyle"), Child = _console };
            Grid.SetRow(card, 2);
            root.Children.Add(card);
            Content = Ui.Center(root);
        }

        public void Shown()
        {
            if (Pending != null)
            {
                if (_addon.Items.Contains(Pending)) _addon.SelectedItem = Pending;
                Pending = null;
                RestartSoon();
            }
        }

        /// <summary>Laufendes Mitlesen beenden (falls nötig) und neu starten.</summary>
        async void RestartSoon()
        {
            _runner.Cancel();
            for (int i = 0; i < 30 && _runner.Busy; i++) await Task.Delay(100);
            Start();
        }

        public void Hidden()
        {
            _runner.Cancel();   // nicht im Hintergrund weiter mitlesen
        }

        void Start()
        {
            if (!AppState.EnsureReady() || _runner.Busy) return;
            var addon = _addon.SelectedItem as string;
            if (string.IsNullOrEmpty(addon)) return;
            var tail = _tail.SelectedItem as string ?? "300";
            _lines.Clear();
            _console.Clear();
            var st = Pk.Step("Logs " + addon, $"logs {addon} {tail}");
            st.Quiet = true;
            _runner.Console = null;
            _start.IsEnabled = false;
            _stop.IsEnabled = true;
            _state.Text = "läuft …";
            // Zeilen kommen über Output an; Quiet unterdrückt die Konsole -> selbst filtern
            var timer = DispatcherQueue.CreateTimer();
            timer.Interval = TimeSpan.FromMilliseconds(200);
            int seen = 0;
            timer.Tick += (_, _) =>
            {
                while (seen < st.Output.Count) Append(st.Output[seen++]);
            };
            timer.Start();
            _runner.Start(new List<Step> { st }, (ok, _) =>
            {
                timer.Stop();
                while (seen < st.Output.Count) Append(st.Output[seen++]);
                _start.IsEnabled = true;
                _stop.IsEnabled = false;
                _state.Text = ok ? "beendet" : "gestoppt";
            });
        }

        void Append(string line)
        {
            _lines.Add(line);
            if (_lines.Count > 20000) _lines.RemoveRange(0, 5000);
            if (Match(line)) _console.AppendLine(line);
        }

        bool Match(string line)
        {
            var f = _filter.Text.Trim();
            return f.Length == 0 || line.Contains(f, StringComparison.OrdinalIgnoreCase);
        }

        void Rerender() => _console.SetText(string.Join("\n", _lines.Where(Match)));
    }
}
