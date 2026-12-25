using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Shapes;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Der Cluster als Regal, wie auf proxkube.dev: jeder Node ein Server (Control-Plane hoch, Worker flach), obendrauf die
    /// installierten Apps und Add-ons, auf dem Regalbrett Name und Auslastung. Ausgefallene Nodes haben eine rote Lampe.
    /// </summary>
    public sealed class ShelfView : UserControl
    {
        const double W = 1200, H = 206, TileSize = 50, Step = 57;
        const int MaxNodes = 6;

        static readonly Brush Ink = Hex(0x15, 0x10, 0x3A), Panel = Hex(0x2B, 0x24, 0x61), Edge = Hex(0x3B, 0x32, 0x7F), Shade = Hex(0x0C, 0x08, 0x26),
            Slot = Hex(0x4A, 0x41, 0x92), Lilac = Hex(0xCF, 0xCA, 0xFF), LilacDark = Hex(0x9D, 0x95, 0xF0), Cable = Hex(0x2A, 0x21, 0x8F),
            Good = Hex(0x5F, 0xE0, 0xA5), Bad = Hex(0xFF, 0x5C, 0x6C), Off = Hex(0x8F, 0x89, 0xBD), White = Hex(0xFF, 0xFF, 0xFF);

        static SolidColorBrush Hex(byte r, byte g, byte b) => Ui.Color(255, r, g, b);

        readonly Canvas _canvas = new() { Width = W, Height = H };
        readonly Grid _labels = new() { Padding = new Thickness(0, 10, 0, 14) };
        string _key = "";

        public ShelfView()
        {
            var g = new Grid();
            for (var i = 0; i < 4; i++) g.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            void Row(int row, FrameworkElement e) { Grid.SetRow(e, row); g.Children.Add(e); }
            Row(0, new Viewbox { Stretch = Stretch.Uniform, Child = _canvas });
            Row(1, new Border { Height = 14, Background = Lilac });
            Row(2, new Border { Height = 7, Background = LilacDark });
            Row(3, new Border { Background = Res.FrameDeep, Child = _labels });
            Content = g;
        }

        /// <summary>Neu zeichnen, wenn sich etwas geändert hat. icons: Namen aus AppIcons, die wichtigsten zuerst.</summary>
        public void Update(IReadOnlyList<NodeRow> nodes, IReadOnlyList<string> icons)
        {
            var key = string.Join("|", nodes.Select(n => n.Name + n.Ready + n.ResText)) + "#" + string.Join(",", icons);
            if (key == _key) return;
            _key = key;
            _canvas.Children.Clear();
            _labels.Children.Clear();
            _labels.ColumnDefinitions.Clear();

            var shown = nodes.Take(MaxNodes).ToList();
            var count = Math.Max(1, shown.Count);
            var slot = W / count;
            var width = Math.Min(320, slot * 0.8);
            var perRow = Math.Max(1, (int)((width - 14) / Step));
            // Apps zuerst auf die Worker verteilen, die Control-Plane bekommt den Rest
            bool Tall(int i) => i >= shown.Count || shown[i].Role.Contains("control", StringComparison.OrdinalIgnoreCase);
            var onServer = new List<string>[count];
            var next = 0;
            var order = Enumerable.Range(0, count).OrderBy(i => Tall(i) ? 1 : 0).ToList();
            for (var o = 0; o < count; o++)
            {
                var room = perRow + (Tall(order[o]) ? 0 : 1);
                onServer[order[o]] = icons.Skip(next).Take(Math.Min(room, (int)Math.Ceiling((icons.Count - next) / (double)(count - o)))).ToList();
                next += onServer[order[o]].Count;
            }
            for (var i = 0; i < count; i++)
            {
                var node = i < shown.Count ? shown[i] : null;
                var tall = Tall(i);
                var x = i * slot + (slot - width) / 2;
                var height = tall ? 142.0 : 96.0;
                if (i + 1 < count) Wire(x + width, x + slot);
                Server(x, H - height, width, height, tall, node == null ? Off : node.IsReady ? Good : Bad);

                // auf den flachen Servern steht die letzte App schräg in der zweiten Reihe
                var mine = onServer[i];
                for (var k = 0; k < mine.Count; k++)
                {
                    var top = !tall && mine.Count > 2 && k == mine.Count - 1;
                    var tile = AppIcons.Tile(mine[k], TileSize);
                    ToolTipService.SetToolTip(tile, mine[k]);
                    if (top) { tile.RenderTransformOrigin = new Windows.Foundation.Point(0.5, 0.5); tile.RenderTransform = new RotateTransform { Angle = -7 }; }
                    Put(tile, x + 12 + (top ? Step / 2 : k * Step), H - height - TileSize * (top ? 2 : 1) - (top ? 1 : 0));
                }

                _labels.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
                if (node != null) _labels.Children.Add(Label(node, i));
            }
        }

        static FrameworkElement Label(NodeRow n, int column)
        {
            var sp = new StackPanel { HorizontalAlignment = HorizontalAlignment.Center };
            sp.Children.Add(new TextBlock { Text = n.Name, FontWeight = Microsoft.UI.Text.FontWeights.SemiBold, Foreground = White, HorizontalAlignment = HorizontalAlignment.Center, TextTrimming = TextTrimming.CharacterEllipsis });
            sp.Children.Add(new TextBlock
            {
                Text = !n.IsReady ? "nicht bereit" : n.Cpu.Length > 0 ? $"CPU {n.Cpu} · RAM {n.Mem}" : "bereit",
                FontSize = 12, Foreground = n.IsReady ? Lilac : Hex(0xFF, 0xB3, 0xBA), HorizontalAlignment = HorizontalAlignment.Center,
            });
            ToolTipService.SetToolTip(sp, n.Sub + (n.ResText.Length > 0 ? "\n" + n.ResText : ""));
            Grid.SetColumn(sp, column);
            return sp;
        }

        void Put(UIElement e, double x, double y)
        {
            Canvas.SetLeft(e, x);
            Canvas.SetTop(e, y);
            _canvas.Children.Add(e);
        }

        void Box(double x, double y, double w, double h, CornerRadius r, Brush fill) =>
            Put(new Border { Width = w, Height = h, CornerRadius = r, Background = fill }, x, y);

        void Dot(double x, double y, double d, Brush fill) => Put(new Ellipse { Width = d, Height = d, Fill = fill }, x, y);

        void Wire(double x1, double x2)
        {
            var fig = new PathFigure { StartPoint = new Windows.Foundation.Point(x1 - 4, H - 52) };
            var mid = (x1 + x2) / 2 + 20;
            fig.Segments.Add(new BezierSegment { Point1 = new(mid, H - 52), Point2 = new(mid - 30, H - 14), Point3 = new(x2 + (x2 - x1), H - 14) });
            Put(new Microsoft.UI.Xaml.Shapes.Path { Data = new PathGeometry { Figures = { fig } }, Stroke = Cable, StrokeThickness = 6 }, 0, 0);
        }

        void Server(double x, double y, double w, double h, bool tall, Brush lamp)
        {
            Box(x, y, w, h, new CornerRadius(12, 12, 4, 4), Ink);
            Box(x, y, w, 14, new CornerRadius(12, 12, 0, 0), Edge);
            Box(x + w - 24, y + 14, 24, h - 14, new CornerRadius(0, 0, 4, 0), Shade);
            if (tall)
            {
                for (var i = 0; i < 4; i++) Box(x + 22, y + 32 + i * 18, w - 24 - 44, 7, new CornerRadius(3.5), Panel);
                Put(new Ellipse { Width = 16, Height = 16, Stroke = White, StrokeThickness = 3 }, x + 22, y + h - 30);
                Dot(x + w - 24 - 30, y + h - 26, 9, lamp);
                return;
            }
            var bays = Math.Max(1, (int)((w - 24 - 26) / 48));
            var bw = (w - 24 - 26 - (bays - 1) * 7) / bays;
            for (var i = 0; i < bays; i++)
            {
                var bx = x + 13 + i * (bw + 7);
                Box(bx, y + 25, bw, h - 38, new CornerRadius(4), Panel);
                Box(bx + 6, y + 32, bw - 12, 5, new CornerRadius(2.5), Slot);
                Dot(bx + bw / 2 - 3.5, y + h - 27, 7, lamp);
            }
        }
    }
}
