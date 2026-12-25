using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Windows.Foundation;

namespace ProxkubeDesktop.Core
{
    /// <summary>Elemente nebeneinander, mit Umbruch in die nächste Zeile, wenn der Platz nicht reicht (fehlt in WinUI).</summary>
    public sealed class FlowPanel : Panel
    {
        public double Spacing { get; set; } = 8;

        /// <summary>Zeilen für die Breite: je Zeile die Elemente und die Höhe.</summary>
        List<(List<UIElement> items, double height)> Lines(double width)
        {
            var lines = new List<(List<UIElement>, double)>();
            var line = new List<UIElement>();
            double x = 0, h = 0;
            foreach (var c in Children)
            {
                if (c.Visibility == Visibility.Collapsed) continue;
                var s = c.DesiredSize;
                if (line.Count > 0 && x + s.Width > width + 0.5)
                {
                    lines.Add((line, h));
                    line = new();
                    x = h = 0;
                }
                line.Add(c);
                x += s.Width + Spacing;
                h = Math.Max(h, s.Height);
            }
            if (line.Count > 0) lines.Add((line, h));
            return lines;
        }

        protected override Size MeasureOverride(Size available)
        {
            foreach (var c in Children) c.Measure(new Size(available.Width, double.PositiveInfinity));
            var lines = Lines(available.Width);
            return new Size(
                lines.Count == 0 ? 0 : lines.Max(l => l.items.Sum(i => i.DesiredSize.Width) + Spacing * (l.items.Count - 1)),
                lines.Sum(l => l.height) + Spacing * Math.Max(0, lines.Count - 1));
        }

        protected override Size ArrangeOverride(Size final)
        {
            double y = 0;
            foreach (var (items, height) in Lines(final.Width))
            {
                double x = 0;
                foreach (var c in items)
                {
                    c.Arrange(new Rect(x, y, c.DesiredSize.Width, height));   // Ausrichtung in der Zeile bestimmt das Element
                    x += c.DesiredSize.Width + Spacing;
                }
                y += height + Spacing;
            }
            return final;
        }
    }
}
