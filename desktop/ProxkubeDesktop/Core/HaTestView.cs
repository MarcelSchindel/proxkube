using System.Text.Json;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Media.Animation;
using Microsoft.UI.Xaml.Shapes;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Ausfalltest: jedes Szenario eine Zeile mit Stand und Ergebnis. Die Ereignisse kommen aus cmd/proxkube/ha_lab.go (T = "hatest").
    /// </summary>
    public sealed class HaTestView : UserControl, IRunView
    {
        sealed class Row
        {
            public Ellipse Lamp;
            public TextBlock State, Detail;
            public Border Frame;
            public Storyboard Pulse;
            public bool Done;
        }

        readonly Dictionary<int, Row> _rows = new();
        readonly StackPanel _list = new() { Spacing = 8 };
        readonly TextBlock _title = new() { FontFamily = Res.Display, FontSize = 24, TextWrapping = TextWrapping.Wrap, Text = "Cluster wird geprüft" };
        readonly TextBlock _ticker = new() { Opacity = 0.75, TextWrapping = TextWrapping.Wrap, MaxLines = 2, TextTrimming = TextTrimming.CharacterEllipsis, Text = "Vor dem ersten Ausfall muss alles gesund sein." };
        readonly TextBlock _count = new() { FontFamily = Res.Display, FontSize = 34 };
        readonly ProgressBar _bar = new() { Maximum = 1, Height = 8, CornerRadius = new CornerRadius(4) };
        readonly TextBlock _result = new() { TextWrapping = TextWrapping.Wrap, FontWeight = FontWeights.SemiBold, Visibility = Visibility.Collapsed };
        string _error = "";
        int _survived;

        public HaTestView()
        {
            var head = new Grid { ColumnSpacing = 16 };
            head.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            head.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            head.Children.Add(new StackPanel { Children = { _title, _ticker } });
            Grid.SetColumn(_count, 1);
            head.Children.Add(_count);
            Content = new ScrollViewer
            {
                HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled,
                Content = new StackPanel { Spacing = 18, Padding = new Thickness(4, 4, 8, 12), Children = { head, _bar, _result, _list } },
            };
        }

        static string Title(string id, string name) => id switch
        {
            "lb" => $"Load-Balancer fällt aus ({name})",
            "cp" => $"Control-Plane fällt aus ({name})",
            "worker" => $"Worker fällt aus ({name})",
            _ => $"Alle Cluster-VMs auf {name} fallen aus",
        };

        Row Add(int idx, string title, string vms)
        {
            var r = new Row
            {
                Lamp = new Ellipse { Width = 10, Height = 10, Fill = Res.TextSecondary, Opacity = 0.5, VerticalAlignment = VerticalAlignment.Top, Margin = new Thickness(0, 6, 0, 0) },
                State = new TextBlock { Text = "wartet", VerticalAlignment = VerticalAlignment.Top, Foreground = Res.TextSecondary },
                Detail = new TextBlock { Text = vms, FontSize = 12.5, TextWrapping = TextWrapping.Wrap, Foreground = Res.TextSecondary },
            };
            var g = new Grid { ColumnSpacing = 12 };
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            var text = new StackPanel { Spacing = 2, Children = { new TextBlock { Text = title, FontWeight = FontWeights.SemiBold, TextWrapping = TextWrapping.Wrap }, r.Detail } };
            Grid.SetColumn(text, 1);
            Grid.SetColumn(r.State, 2);
            g.Children.Add(r.Lamp);
            g.Children.Add(text);
            g.Children.Add(r.State);
            r.Frame = new Border { Child = g, Padding = new Thickness(14, 10, 14, 12), CornerRadius = new CornerRadius(10), BorderThickness = new Thickness(1.5), BorderBrush = new SolidColorBrush(Microsoft.UI.Colors.Transparent), Background = Res.Brush("SubtleFillColorSecondaryBrush", Windows.UI.Color.FromArgb(24, 128, 128, 160)) };
            r.Pulse = new Storyboard { RepeatBehavior = RepeatBehavior.Forever, AutoReverse = true };
            var a = new DoubleAnimation { From = 1, To = 0.25, Duration = new Duration(TimeSpan.FromMilliseconds(700)), EasingFunction = new SineEase() };
            Storyboard.SetTarget(a, r.Lamp);
            Storyboard.SetTargetProperty(a, "Opacity");
            r.Pulse.Children.Add(a);
            _rows[idx] = r;
            _list.Children.Add(r.Frame);
            return r;
        }

        public void Feed(string line)
        {
            line = line.Trim();
            if (line.StartsWith("@@EV "))
            {
                try
                {
                    using var doc = JsonDocument.Parse(line[5..]);
                    if (HetznerApi.S(doc.RootElement, "t") == "hatest") Scenario(doc.RootElement);
                }
                catch (JsonException) { }
                return;
            }
            if (line.StartsWith("proxkube: ")) _error = Lang.FromEngine(line["proxkube: ".Length..]);
        }

        void Scenario(JsonElement e)
        {
            var (idx, total) = ((int)HetznerApi.D(e, "idx"), Math.Max(1, (int)HetznerApi.D(e, "total")));
            var title = Title(HetznerApi.S(e, "id"), HetznerApi.S(e, "name"));
            var vms = e.TryGetProperty("vms", out var v) && v.ValueKind == JsonValueKind.Array ? string.Join(", ", v.EnumerateArray().Select(x => x.GetString())) : "";
            if (!_rows.TryGetValue(idx, out var r)) r = Add(idx, title, vms);
            var (outage, moved, error) = ((int)HetznerApi.D(e, "outage"), (int)HetznerApi.D(e, "moved"), Lang.FromEngine(HetznerApi.S(e, "error")));
            switch (HetznerApi.S(e, "state"))
            {
                case "start": Busy(r, title, "Die VMs werden hart abgeschaltet, wie bei einem Stromausfall.", "ausgefallen", Res.Err); break;
                case "app": Busy(r, title, "Kubernetes startet die Test-App auf einem anderen Worker. Das dauert ein bis zwei Minuten.", "App zieht um", Res.Warn); break;
                case "recover": Busy(r, title, "Die VMs starten wieder, danach müssen alle Nodes gesund sein.", "erholt sich", Res.Accent); break;
                case "apps": Busy(r, title, "Die Nodes sind zurück. Jetzt müssen alle Apps wieder laufen und alle Kopien der Daten da sein. Das kann einige Minuten dauern.", "Apps starten", Res.Accent); break;
                case "ok":
                    _survived++;
                    Done(r, Res.Ok, "✓ überstanden", (outage > 0 ? $"Steuerung {outage} Sekunden weg" : "Steuerung durchgehend erreichbar") + (moved > 0 ? $" · App nach {moved} Sekunden umgezogen" : ""));
                    break;
                case "failed": Done(r, Res.Err, "✗ nicht überstanden", error); break;
                case "skipped": Done(r, Res.Warn, "ausgelassen", error); break;
            }
            var done = _rows.Values.Count(x => x.Done);
            _bar.Value = done / (double)total;
            _count.Text = $"{done}/{total}";
        }

        void Busy(Row r, string title, string ticker, string state, Brush brush)
        {
            _title.Text = title;
            _ticker.Text = ticker;
            r.State.Text = state;
            r.State.Foreground = r.Lamp.Fill = r.Frame.BorderBrush = brush;
            r.Pulse.Begin();
        }

        static void Done(Row r, Brush brush, string state, string detail)
        {
            r.Done = true;
            r.Pulse.Stop();
            r.Lamp.Opacity = 1;
            r.State.Text = state;
            r.State.Foreground = r.Lamp.Fill = brush;
            r.Frame.BorderBrush = new SolidColorBrush(Microsoft.UI.Colors.Transparent);
            r.Detail.Text = detail;
        }

        public void Finish(bool ok)
        {
            foreach (var r in _rows.Values) r.Pulse.Stop();
            _ticker.Text = "";
            _result.Visibility = Visibility.Visible;
            _result.Foreground = ok ? Res.Ok : Res.Err;
            _title.Text = ok ? "Ausfalltest bestanden" : "Ausfalltest nicht bestanden";
            _result.Text = ok ? $"✓ Der Cluster hat alle {_survived} Ausfälle überstanden." : _error.Length > 0 ? _error : "Abgebrochen – Details in der Log-Ansicht.";
        }
    }
}
