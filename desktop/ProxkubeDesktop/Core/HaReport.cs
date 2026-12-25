using System.Text.Json;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;

namespace ProxkubeDesktop.Core
{
    /// <summary>„Was passiert, wenn Host X ausfällt?“ – Antwort von proxkube ha check/status/suggest und ihre Darstellung.</summary>
    public sealed class HaReport
    {
        public sealed class Impact { public string Host = "", Verdict = ""; public List<string> Lost = new(), Notes = new(); public int EtcdLeft, EtcdTotal; }

        public bool Tolerates;
        public string Summary = "";
        public List<string> Advice = new();
        public List<Impact> Impacts = new();

        static List<string> Strs(JsonElement e, string n) =>
            e.TryGetProperty(n, out var x) && x.ValueKind == JsonValueKind.Array ? x.EnumerateArray().Select(i => Lang.FromEngine(i.GetString() ?? "")).ToList() : new List<string>();

        public static HaReport Read(JsonElement r) => new()
        {
            Tolerates = HetznerApi.B(r, "tolerates"), Summary = Lang.FromEngine(HetznerApi.S(r, "summary")), Advice = Strs(r, "advice"),
            Impacts = r.TryGetProperty("impacts", out var im) && im.ValueKind == JsonValueKind.Array
                ? im.EnumerateArray().Select(i => new Impact
                {
                    Host = HetznerApi.S(i, "host"), Verdict = HetznerApi.S(i, "verdict"), Lost = Strs(i, "lost"), Notes = Strs(i, "notes"),
                    EtcdLeft = (int)HetznerApi.D(i, "etcdLeft"), EtcdTotal = (int)HetznerApi.D(i, "etcdTotal"),
                }).ToList() : new(),
        };

        /// <summary>Je Host eine Zeile mit Ampel und Erklärung; drill ergänzt den Knopf für die Ausfallprobe.</summary>
        public UIElement View(Action<string, bool> drill = null)
        {
            var sp = new StackPanel { Spacing = 6, Margin = new Thickness(0, 8, 0, 0) };
            sp.Children.Add(new TextBlock
            {
                Text = (Tolerates ? "✓ " : "✗ ") + Summary, FontWeight = FontWeights.SemiBold, TextWrapping = TextWrapping.Wrap,
                Foreground = Tolerates ? Res.Ok : Res.Err,
            });
            foreach (var i in Impacts)
            {
                var brush = i.Verdict == "ok" ? Res.Ok : i.Verdict == "degraded" ? Res.Warn : Res.Err;
                var word = i.Verdict == "ok" ? "läuft weiter" : i.Verdict == "degraded" ? "läuft eingeschränkt" : "fällt aus";
                var row = new Grid { ColumnSpacing = 10 };
                row.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
                row.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
                row.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
                row.Children.Add(new Microsoft.UI.Xaml.Shapes.Ellipse { Width = 10, Height = 10, Fill = brush, VerticalAlignment = VerticalAlignment.Top, Margin = new Thickness(0, 5, 0, 0) });
                var text = new StackPanel();
                text.Children.Add(new TextBlock
                {
                    Text = $"Fällt {i.Host} aus → Cluster {word}" + (i.EtcdTotal > 0 ? $" · etcd {i.EtcdLeft}/{i.EtcdTotal}" : ""),
                    FontWeight = FontWeights.SemiBold, TextWrapping = TextWrapping.Wrap,
                });
                if (i.Lost.Count > 0) text.Children.Add(Ui.Hint("betroffen: " + string.Join(", ", i.Lost)));
                foreach (var n in i.Notes) text.Children.Add(new TextBlock { Text = "• " + n, FontSize = 12, TextWrapping = TextWrapping.Wrap, Foreground = Res.TextSecondary });
                Grid.SetColumn(text, 1);
                row.Children.Add(text);
                if (drill != null && i.Lost.Count > 0 && !i.Host.StartsWith("extern"))
                {
                    var b = Ui.Btn("Ausfallprobe", "\uE7E8", (_, _) => drill(i.Host, i.Verdict == "down"), tip: $"Cluster-VMs auf {i.Host} hart abschalten, Ergebnis prüfen, wieder starten");
                    b.VerticalAlignment = VerticalAlignment.Top;
                    Grid.SetColumn(b, 2);
                    row.Children.Add(b);
                }
                sp.Children.Add(row);
            }
            foreach (var a in Advice) sp.Children.Add(new TextBlock { Text = "→ " + a, TextWrapping = TextWrapping.Wrap, Foreground = Res.Accent });
            return sp;
        }
    }
}
