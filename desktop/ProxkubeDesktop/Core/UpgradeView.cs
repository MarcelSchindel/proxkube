using System.Text.Json;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Media.Animation;
using Microsoft.UI.Xaml.Shapes;

namespace ProxkubeDesktop.Core
{
    /// <summary>Animierte Ansicht eines Laufs, die ActionPage statt der Konsole zeigt.</summary>
    public interface IRunView
    {
        void Feed(string line);
        void Finish(bool ok);
    }

    /// <summary>
    /// Kubernetes-Upgrade: alle Nodes nebeneinander, jeder mit seiner Version. Der Node, an dem gearbeitet wird, pulsiert;
    /// fertige zeigen die neue Version. Die Ereignisse kommen aus internal/lifecycle/upgrade (T = "upgrade").
    /// </summary>
    public sealed class UpgradeView : UserControl, IRunView
    {
        static SolidColorBrush Hex(byte r, byte g, byte b) => Ui.Color(255, r, g, b);
        static readonly Brush Ink = Hex(0x15, 0x10, 0x3A), Edge = Hex(0x3B, 0x32, 0x7F), Lilac = Hex(0xCF, 0xCA, 0xFF), Good = Hex(0x5F, 0xE0, 0xA5), Bad = Hex(0xFF, 0x5C, 0x6C),
            Off = Hex(0x5A, 0x52, 0x92), White = Hex(0xFF, 0xFF, 0xFF);

        sealed class Box
        {
            public Border Frame;
            public Ellipse Lamp;
            public TextBlock Version, State;
            public Storyboard Pulse;
        }

        readonly Dictionary<string, Box> _boxes = new();
        readonly string _target;
        readonly TextBlock _title = new() { FontFamily = Res.Display, FontSize = 24, TextWrapping = TextWrapping.Wrap };
        readonly TextBlock _ticker = new() { Opacity = 0.75, TextWrapping = TextWrapping.Wrap, MaxLines = 2, TextTrimming = TextTrimming.CharacterEllipsis };
        readonly TextBlock _percent = new() { FontFamily = Res.Display, FontSize = 34 };
        readonly ProgressBar _bar = new() { Maximum = 1, Height = 8, CornerRadius = new CornerRadius(4) };
        readonly TextBlock _result = new() { TextWrapping = TextWrapping.Wrap, FontWeight = FontWeights.SemiBold, Visibility = Visibility.Collapsed };
        string _error = "";

        public UpgradeView(string target, IEnumerable<(string name, string role, string version)> nodes)
        {
            _target = target;
            var row = new FlowPanel { Spacing = 12 };
            foreach (var n in nodes.OrderBy(n => n.role.Contains("worker") ? 1 : 0)) row.Children.Add(Draw(n.name, n.role, n.version));
            var head = new Grid { ColumnSpacing = 16 };
            head.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            head.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            head.Children.Add(new StackPanel { Children = { _title, _ticker } });
            Grid.SetColumn(_percent, 1);
            head.Children.Add(_percent);
            _title.Text = "Upgrade wird vorbereitet";
            _ticker.Text = "Startet …";
            Progress(0);
            Content = new ScrollViewer
            {
                HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled,
                Content = new StackPanel
                {
                    Spacing = 18,
                    Children = { new Border { Background = Res.Frame, CornerRadius = new CornerRadius(16), Padding = new Thickness(18), Child = row }, head, _bar, _result },
                },
            };
        }

        UIElement Draw(string name, string role, string version)
        {
            var b = new Box
            {
                Lamp = new Ellipse { Width = 9, Height = 9, Fill = version == _target ? Good : Off, VerticalAlignment = VerticalAlignment.Center },
                Version = new TextBlock { Text = version, Foreground = White, FontSize = 19, FontWeight = FontWeights.SemiBold },
                State = new TextBlock { Text = version == _target ? "schon aktuell" : "wartet", Foreground = Lilac, FontSize = 12.5, TextWrapping = TextWrapping.Wrap },
            };
            b.Frame = new Border
            {
                Width = 186, MinHeight = 112, Background = Ink, BorderBrush = Edge, BorderThickness = new Thickness(2), CornerRadius = new CornerRadius(12), Padding = new Thickness(14, 12, 14, 12),
                Child = new StackPanel
                {
                    Spacing = 6,
                    Children =
                    {
                        new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8, Children = { b.Lamp, new TextBlock { Text = name, Foreground = White, TextTrimming = TextTrimming.CharacterEllipsis, MaxWidth = 140 } } },
                        b.Version, b.State,
                    },
                },
            };
            ToolTipService.SetToolTip(b.Frame, role);
            b.Pulse = new Storyboard { RepeatBehavior = RepeatBehavior.Forever, AutoReverse = true };
            var a = new DoubleAnimation { From = 1, To = 0.55, Duration = new Duration(TimeSpan.FromMilliseconds(900)), EasingFunction = new SineEase() };
            Storyboard.SetTarget(a, b.Frame);
            Storyboard.SetTargetProperty(a, "Opacity");
            b.Pulse.Children.Add(a);
            _boxes[name] = b;
            return b.Frame;
        }

        void Progress(double f)
        {
            _bar.Value = Math.Clamp(f, 0, 1);
            _percent.Text = $"{_bar.Value * 100:0} %";
        }

        public void Feed(string line)
        {
            line = line.Trim();
            if (line.StartsWith("@@EV "))
            {
                try
                {
                    using var doc = JsonDocument.Parse(line[5..]);
                    if (HetznerApi.S(doc.RootElement, "t") == "upgrade") Node(doc.RootElement);
                }
                catch (JsonException) { }
                return;
            }
            if (line.Length == 0 || line.StartsWith("@@EXIT")) return;
            if (line.StartsWith(">>> ")) { _title.Text = line[4..]; return; }
            if (line.StartsWith("proxkube: ")) _error = Lang.FromEngine(line["proxkube: ".Length..]);
            _ticker.Text = Lang.FromEngine(line.TrimStart('-', '→', ' '));
        }

        void Node(JsonElement e)
        {
            var name = HetznerApi.S(e, "name");
            if (!_boxes.TryGetValue(name, out var b)) return;
            var state = HetznerApi.S(e, "state");
            // die ersten 10 % gehören den Sicherungen davor
            var part = state switch { "kubeadm" => 0.05, "drain" => 0.45, "kubelet" => 0.65, "done" or "skipped" => 1, _ => 0 };
            if (state != "failed") Progress(0.1 + 0.9 * (HetznerApi.D(e, "idx") - 1 + part) / Math.Max(1, HetznerApi.D(e, "total")));
            if (state is "kubeadm" or "drain" or "kubelet") _title.Text = $"{name} wird aktualisiert";
            switch (state)
            {
                case "kubeadm": Busy(b, "Kubernetes-Werkzeuge werden aktualisiert"); break;
                case "drain": Busy(b, "Apps ziehen auf andere Nodes um"); break;
                case "kubelet": Busy(b, "Node startet mit der neuen Version"); break;
                case "done" or "skipped":
                    Idle(b, Good, Edge);
                    b.Version.Text = _target;
                    b.State.Text = state == "done" ? "fertig ✓" : "schon aktuell";
                    break;
                case "failed":
                    Idle(b, Bad, Bad);
                    b.State.Text = "fehlgeschlagen";
                    _error = Lang.FromEngine(HetznerApi.S(e, "error"));
                    break;
            }
        }

        static void Busy(Box b, string text)
        {
            b.Lamp.Fill = Lilac;
            b.Frame.BorderBrush = Lilac;
            b.State.Text = text;
            b.Pulse.Begin();
        }

        static void Idle(Box b, Brush lamp, Brush edge)
        {
            b.Pulse.Stop();
            b.Frame.Opacity = 1;
            b.Lamp.Fill = lamp;
            b.Frame.BorderBrush = edge;
        }

        public void Finish(bool ok)
        {
            foreach (var b in _boxes.Values) { b.Pulse.Stop(); b.Frame.Opacity = 1; }
            _result.Visibility = Visibility.Visible;
            _result.Foreground = ok ? Res.Ok : Res.Err;
            _ticker.Text = "";
            if (ok)
            {
                Progress(1);
                _title.Text = "Upgrade fertig";
                _result.Text = $"✓ Alle Nodes laufen mit {_target}.";
            }
            else
            {
                _title.Text = "Upgrade angehalten";
                _result.Text = (_error.Length > 0 ? _error + "\n" : "") + Lang.T("Fertige Nodes bleiben aktualisiert, die übrigen laufen mit der alten Version weiter. Starte das Upgrade nach der Behebung noch einmal, es macht dort weiter.");
            }
        }
    }
}
