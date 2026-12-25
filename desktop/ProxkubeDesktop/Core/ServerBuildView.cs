using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Media.Animation;
using Microsoft.UI.Xaml.Shapes;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Der gemietete Server im Regal, während er entsteht: Er wird geliefert, dann legt sich Schicht für Schicht darauf, was
    /// installiert ist (Debian, Proxmox, Kubernetes), zuletzt stehen die Apps oben. Lampen und Platten blinken bei der Arbeit
    /// und gehen aus, wenn er neu startet. Dieselbe Bildsprache wie ShelfView.
    /// </summary>
    public sealed class ServerBuildView : UserControl
    {
        const double H = 330, ServerX = 40, ServerW = 400, ServerH = 104, LayerH = 42, TileSize = 44;

        static readonly Brush Ink = Hex(0x15, 0x10, 0x3A), Panel = Hex(0x2B, 0x24, 0x61), Edge = Hex(0x3B, 0x32, 0x7F), Shade = Hex(0x0C, 0x08, 0x26),
            Slot = Hex(0x4A, 0x41, 0x92), Lilac = Hex(0xCF, 0xCA, 0xFF), LilacDark = Hex(0x9D, 0x95, 0xF0), Good = Hex(0x5F, 0xE0, 0xA5), Bad = Hex(0xFF, 0x5C, 0x6C),
            Off = Hex(0x5A, 0x52, 0x92), White = Hex(0xFF, 0xFF, 0xFF);

        static SolidColorBrush Hex(byte r, byte g, byte b) => Ui.Color(255, r, g, b);

        sealed class Layer
        {
            public string Id;
            public Border Box;
            public FontIcon Mark;
            public TextBlock State;
            public Storyboard Anim;
            public bool Done;
        }

        /// <summary>Einer von mehreren Servern nebeneinander: ohne Eckdaten daneben, dafür Name und Adresse darunter.</summary>
        readonly bool _small;
        readonly TextBlock _label = new() { Foreground = White, FontSize = 13, HorizontalAlignment = HorizontalAlignment.Center, TextAlignment = TextAlignment.Center, TextWrapping = TextWrapping.Wrap, Margin = new Thickness(8, 10, 8, 0) };

        readonly Canvas _canvas = new() { Height = H };
        readonly Canvas _server = new() { Width = ServerW, Height = ServerH, RenderTransform = new TranslateTransform() };
        readonly List<Ellipse> _lamps = new();
        readonly Ellipse _power = new() { Width = 10, Height = 10 };
        readonly List<Layer> _layers = new();
        readonly List<string> _apps = new();
        readonly StackPanel _facts = new() { Spacing = 9, Width = 260 };
        readonly Dictionary<string, (TextBlock text, StackPanel row)> _factText = new();
        readonly Storyboard _blink = new() { RepeatBehavior = RepeatBehavior.Forever };
        readonly Border _restart;
        readonly Storyboard _spin;
        Storyboard _waiting;
        bool _working, _up, _failed;

        public ServerBuildView(string name = null)
        {
            _small = name != null;
            _label.Text = name ?? "";
            _canvas.Width = _small ? ServerW + 2 * ServerX : 760;
            Box(_server, 0, 0, ServerW, ServerH, new CornerRadius(12, 12, 4, 4), Ink);
            Box(_server, 0, 0, ServerW, 14, new CornerRadius(12, 12, 0, 0), Edge);
            Box(_server, ServerW - 26, 14, 26, ServerH - 14, new CornerRadius(0, 0, 4, 0), Shade);
            for (var i = 0; i < 6; i++)
            {
                var x = 14 + i * 58.0;
                Box(_server, x, 27, 51, ServerH - 40, new CornerRadius(4), Panel);
                Box(_server, x + 6, 34, 39, 5, new CornerRadius(2.5), Slot);
                var lamp = new Ellipse { Width = 8, Height = 8 };
                Put(_server, lamp, x + 21, ServerH - 30);
                _lamps.Add(lamp);
                // jede Lampe in ihrem eigenen Takt, sonst wirkt es wie eine Lichterkette
                var a = new DoubleAnimationUsingKeyFrames { RepeatBehavior = RepeatBehavior.Forever };
                foreach (var (ms, v) in new[] { (0, 1.0), (140 + i * 35, 0.15), (300 + i * 60, 1.0), (520 + i * 45, 0.3), (900 + i * 70, 1.0) })
                    a.KeyFrames.Add(new DiscreteDoubleKeyFrame { KeyTime = KeyTime.FromTimeSpan(TimeSpan.FromMilliseconds(ms)), Value = v });
                Storyboard.SetTarget(a, lamp);
                Storyboard.SetTargetProperty(a, "Opacity");
                _blink.Children.Add(a);
            }
            Put(_server, _power, ServerW - 18, 26);
            Put(_canvas, _server, ServerX, H - ServerH);

            var arrow = new FontIcon { Glyph = "\uE72C", FontSize = 15, Foreground = Ink, RenderTransformOrigin = new(0.5, 0.5), RenderTransform = new RotateTransform() };
            _restart = new Border
            {
                Background = Lilac, CornerRadius = new CornerRadius(15), Padding = new Thickness(12, 6, 14, 6), Visibility = Visibility.Collapsed,
                Child = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8, Children = { arrow, new TextBlock { Text = "startet neu", Foreground = Ink, FontWeight = FontWeights.SemiBold } } },
            };
            _spin = new Storyboard { RepeatBehavior = RepeatBehavior.Forever };
            _spin.Children.Add(Double(arrow.RenderTransform, "Angle", 0, 360, 1200));
            Put(_canvas, _restart, ServerX + 128, H - ServerH + 36);

            foreach (var (key, glyph) in new[] { ("ip", "\uE774"), ("place", "\uE707"), ("cpu", "\uE950"), ("disk", "\uEDA2") })
            {
                var t = new TextBlock { Foreground = White, FontSize = 14, TextWrapping = TextWrapping.Wrap, VerticalAlignment = VerticalAlignment.Center, MaxWidth = _facts.Width - 30 };
                var row = new StackPanel
                {
                    Orientation = Orientation.Horizontal, Spacing = 10, Visibility = Visibility.Collapsed, RenderTransform = new TranslateTransform(),
                    Children = { new FontIcon { Glyph = glyph, FontSize = 16, Foreground = Lilac }, t },
                };
                _factText[key] = (t, row);
                _facts.Children.Add(row);
            }
            if (!_small) Put(_canvas, _facts, ServerX + ServerW + 40, H - ServerH - 44);

            var shelf = new Grid();
            for (var i = 0; i < 4; i++) shelf.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            var drawing = new Viewbox { Stretch = Stretch.Uniform, Child = _canvas, MaxHeight = 360, Margin = new Thickness(0, 14, 0, 0) };
            var board = new Border { Height = 12, Background = Lilac };
            var board2 = new Border { Height = 6, Background = LilacDark };
            Grid.SetRow(board, 1);
            Grid.SetRow(board2, 2);
            shelf.Children.Add(drawing);
            shelf.Children.Add(board);
            shelf.Children.Add(board2);
            Grid.SetRow(_label, 3);
            if (_small) shelf.Children.Add(_label);
            Content = new Border { Background = Res.Frame, CornerRadius = new CornerRadius(16), Child = shelf, Padding = new Thickness(0, 0, 0, 14) };
            Reset();
        }

        public void Reset()
        {
            foreach (var l in _layers) { l.Anim?.Stop(); _canvas.Children.Remove(l.Box); }
            _layers.Clear();
            foreach (var t in _canvas.Children.OfType<FrameworkElement>().Where(e => e.Tag is "app").ToList()) _canvas.Children.Remove(t);
            _apps.Clear();
            foreach (var f in _facts.Children) f.Visibility = Visibility.Collapsed;
            _up = _failed = false;
            _restart.Visibility = Visibility.Collapsed;
            _waiting?.Stop();
            _server.Opacity = 1;
            Work(false);
        }

        // ── Zustände ─────────────────────────────────────────────────────────

        /// <summary>Bestellt, aber noch nicht da: blass und langsam pulsierend.</summary>
        public void Waiting()
        {
            _waiting = new Storyboard { RepeatBehavior = RepeatBehavior.Forever, AutoReverse = true };
            _waiting.Children.Add(Double(_server, "Opacity", 0.25, 0.6, 1400));
            _waiting.Begin();
        }

        /// <summary>Der Server antwortet.</summary>
        public void Up()
        {
            _restart.Visibility = Visibility.Collapsed;
            _spin.Stop();
            if (_waiting != null)
            {
                _waiting.Stop();
                _waiting = null;
                _server.Opacity = 1;
                Play(Double(_server.RenderTransform, "Y", -40, 0, 700, new BounceEase { Bounces = 2, Bounciness = 4 }));
            }
            _up = true;
            Work(_working);
        }

        public void Restarting()
        {
            _up = false;
            Work(_working);
            _restart.Visibility = Visibility.Visible;
            _spin.Begin();
        }

        void Work(bool on)
        {
            _working = on;
            _blink.Stop();
            foreach (var l in _lamps) { l.Fill = _failed ? Bad : _up ? Good : Off; l.Opacity = 1; }
            _power.Fill = _failed ? Bad : _up ? Good : Off;
            if (on && _up && !_failed) _blink.Begin();
        }

        public void Fact(string key, string text)
        {
            if (_small && key == "ip" && text.Length > 0) _label.Text = _label.Text.Split('\n')[0] + "\n" + text;
            if (text.Length == 0 || !_factText.TryGetValue(key, out var f)) return;
            var (t, row) = f;   // t.Parent ist null, solange die Zeile nicht im sichtbaren Baum hängt
            t.Text = Lang.T(text);
            if (row.Visibility == Visibility.Visible) return;
            row.Visibility = Visibility.Visible;
            Play(Double(row, "Opacity", 0, 1, 500));
            Play(Double(row.RenderTransform, "X", 24, 0, 500, new CubicEase()));
        }

        /// <summary>Nächste Schicht beginnt; die vorherige ist damit fertig.</summary>
        public void Build(string id, string title, string glyph)
        {
            if (_layers.Any(l => l.Id == id)) return;
            foreach (var l in _layers) Complete(l);
            var mark = new FontIcon { Glyph = glyph, FontSize = 17, Foreground = White };
            var state = new TextBlock { Text = "wird installiert", FontSize = 12.5, Visibility = _small ? Visibility.Collapsed : Visibility.Visible, Foreground = Lilac, VerticalAlignment = VerticalAlignment.Center };
            var g = new Grid { ColumnSpacing = 12, Padding = new Thickness(16, 0, 16, 0) };
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            var name = new TextBlock { Text = title, FontWeight = FontWeights.SemiBold, FontSize = _small ? 21 : 15, Foreground = White, VerticalAlignment = VerticalAlignment.Center };
            Grid.SetColumn(name, 1);
            Grid.SetColumn(state, 2);
            g.Children.Add(mark);
            g.Children.Add(name);
            g.Children.Add(state);
            var n = _layers.Count;
            var box = new Border
            {
                Width = ServerW - 24 - n * 20, Height = LayerH - 4, CornerRadius = new CornerRadius(8), Child = g, RenderTransform = new TranslateTransform(),
                Background = Hex(0x6A, 0x5F, 0xE6), BorderBrush = Lilac, BorderThickness = new Thickness(1.5),
            };
            Put(_canvas, box, ServerX + 12 + n * 10, H - ServerH - (n + 1) * LayerH + 2);
            var layer = new Layer { Id = id, Box = box, Mark = mark, State = state };
            _layers.Add(layer);
            Play(Double(box.RenderTransform, "Y", -70, 0, 650, new BounceEase { Bounces = 1, Bounciness = 5 }));
            // solange daran gearbeitet wird, atmet die Schicht
            layer.Anim = new Storyboard { RepeatBehavior = RepeatBehavior.Forever, AutoReverse = true };
            layer.Anim.Children.Add(Double(box, "Opacity", 1, 0.55, 900, new SineEase()));
            layer.Anim.Begin();
            Work(true);
        }

        void Complete(Layer l)
        {
            if (l.Done) return;
            l.Done = true;
            l.Anim?.Stop();
            l.Box.Opacity = 1;
            l.Box.Background = Ink;
            l.Box.BorderBrush = Edge;
            l.State.Text = "✓";
            l.State.Visibility = Visibility.Visible;
            l.State.Foreground = Good;
            l.State.FontSize = 17;
        }

        /// <summary>App oder Add-on obendrauf stellen (Name aus AppIcons).</summary>
        public void App(string name)
        {
            if (_apps.Contains(name) || !AppIcons.Has(name) || _apps.Count >= (_small ? 6 : 7)) return;
            foreach (var l in _layers) Complete(l);
            var tile = AppIcons.Tile(name, TileSize);
            tile.Tag = "app";
            tile.RenderTransform = new TranslateTransform();
            ToolTipService.SetToolTip(tile, name);
            Put(_canvas, tile, ServerX + 12 + _layers.Count * 10 + _apps.Count * (TileSize + 7), H - ServerH - _layers.Count * LayerH - TileSize);
            _apps.Add(name);
            Play(Double(tile.RenderTransform, "Y", -60, 0, 600, new BounceEase { Bounces = 2, Bounciness = 3 }));
        }

        public void Finish(bool ok)
        {
            if (ok) foreach (var l in _layers) Complete(l);
            else
            {
                _failed = true;
                foreach (var l in _layers.Where(l => !l.Done))
                {
                    l.Anim?.Stop();
                    l.Box.Opacity = 1;
                    l.Box.BorderBrush = Bad;
                    l.State.Text = "abgebrochen";
                }
                _restart.Visibility = Visibility.Collapsed;
            }
            _waiting?.Stop();
            _server.Opacity = 1;
            Work(false);
        }

        // ── Zeichnen ─────────────────────────────────────────────────────────

        static void Put(Canvas c, UIElement e, double x, double y)
        {
            Canvas.SetLeft(e, x);
            Canvas.SetTop(e, y);
            c.Children.Add(e);
        }

        static void Box(Canvas c, double x, double y, double w, double h, CornerRadius r, Brush fill) =>
            Put(c, new Border { Width = w, Height = h, CornerRadius = r, Background = fill }, x, y);

        static DoubleAnimation Double(DependencyObject target, string prop, double from, double to, int ms, EasingFunctionBase ease = null)
        {
            var a = new DoubleAnimation { From = from, To = to, Duration = new Duration(TimeSpan.FromMilliseconds(ms)), EasingFunction = ease };
            Storyboard.SetTarget(a, target);
            Storyboard.SetTargetProperty(a, prop);
            return a;
        }

        static void Play(DoubleAnimation a)
        {
            var sb = new Storyboard();
            sb.Children.Add(a);
            sb.Begin();
        }
    }
}
