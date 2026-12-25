using System.Text;
using System.Text.Json;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Shapes;

namespace ProxkubeDesktop.Core
{
    /// <summary>Gemeinsame Zeilen für Ergebnisse: Punkt mit Text, Balken, Liste mit Knöpfen und Prüfergebnisse der Engine.</summary>
    public static class Rows
    {
        /// <summary>Punkt in Ampelfarbe, Titel mit Erklärung darunter, rechts ein kurzer Wert.</summary>
        public static Grid Line(string state, string title, string right, string sub)
        {
            var g = new Grid { ColumnSpacing = 10 };
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            g.Children.Add(new Ellipse { Width = 8, Height = 8, Fill = Res.ForState(state), VerticalAlignment = VerticalAlignment.Top, Margin = new Thickness(0, 6, 0, 0) });
            var sp = new StackPanel();
            sp.Children.Add(new TextBlock { Text = title, TextTrimming = TextTrimming.CharacterEllipsis });
            if (!string.IsNullOrEmpty(sub)) sp.Children.Add(new TextBlock { Text = sub, Style = Ui.St("HintText"), TextWrapping = TextWrapping.Wrap });
            Grid.SetColumn(sp, 1);
            g.Children.Add(sp);
            var r = new TextBlock { Text = right ?? "", FontSize = 12, Foreground = Res.ForState(state) };
            Grid.SetColumn(r, 2);
            g.Children.Add(r);
            return g;
        }

        /// <summary>Eintrag einer Liste mit Knöpfen rechts, durch eine feine Linie getrennt.</summary>
        public static Border Item(string title, string sub, params UIElement[] buttons)
        {
            var g = new Grid { ColumnSpacing = 12 };
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            var sp = new StackPanel { VerticalAlignment = VerticalAlignment.Center };
            sp.Children.Add(new TextBlock { Text = title, TextTrimming = TextTrimming.CharacterEllipsis });
            if (!string.IsNullOrEmpty(sub)) sp.Children.Add(Ui.Hint(sub));
            g.Children.Add(sp);
            var right = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 6, VerticalAlignment = VerticalAlignment.Center };
            foreach (var b in buttons) right.Children.Add(b);
            Grid.SetColumn(right, 1);
            g.Children.Add(right);
            return new Border { Child = g, Padding = new Thickness(0, 8, 0, 8), BorderThickness = new Thickness(0, 1, 0, 0), BorderBrush = Res.CardStroke };
        }

        /// <summary>Zugangsdaten: Bezeichnung, Wert (Passwörter verdeckt, mit Auge) und Knopf zum Kopieren.</summary>
        public static Grid Credential(string title, string key, string value, bool hidden, bool mono = false)
        {
            var g = new Grid { ColumnSpacing = 10 };
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(150) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            g.Children.Add(new TextBlock { Text = key, Foreground = Res.TextSecondary, VerticalAlignment = VerticalAlignment.Center, TextWrapping = TextWrapping.Wrap });

            FrameworkElement shown;
            if (value.StartsWith("http://") || value.StartsWith("https://"))
            {
                var link = new HyperlinkButton { Content = value, Padding = new Thickness(0) };
                link.Click += (_, _) => Tools.OpenUrl(value);
                shown = link;
            }
            else
            {
                var text = new TextBlock
                {
                    Text = hidden ? new string('•', Math.Min(16, value.Length)) : value, IsTextSelectionEnabled = !hidden,
                    TextWrapping = TextWrapping.Wrap, VerticalAlignment = VerticalAlignment.Center,
                };
                if (mono || hidden) text.FontFamily = new FontFamily("Cascadia Mono, Consolas");
                shown = text;
            }
            Grid.SetColumn(shown, 1);
            g.Children.Add(shown);

            var actions = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 4 };
            if (hidden && shown is TextBlock tb)
            {
                var eye = new Button { Content = new FontIcon { Glyph = "", FontSize = 13 }, Padding = new Thickness(7, 5, 7, 5) };
                ToolTipService.SetToolTip(eye, "Anzeigen / verdecken");
                eye.Click += (_, _) => tb.Text = tb.Text.StartsWith("•") ? value : new string('•', Math.Min(16, value.Length));
                actions.Children.Add(eye);
            }
            if (value.Length > 0 && !value.StartsWith("<"))
            {
                var copy = new Button { Content = new FontIcon { Glyph = "", FontSize = 13 }, Padding = new Thickness(7, 5, 7, 5) };
                ToolTipService.SetToolTip(copy, "Kopieren");
                copy.Click += (_, _) =>
                {
                    var dp = new Windows.ApplicationModel.DataTransfer.DataPackage();
                    dp.SetText(value);
                    Windows.ApplicationModel.DataTransfer.Clipboard.SetContent(dp);
                    AppState.Toast($"{title}: {key} kopiert.", InfoBarSeverity.Success);
                };
                actions.Children.Add(copy);
            }
            Grid.SetColumn(actions, 2);
            g.Children.Add(actions);
            return g;
        }

        public static UIElement Bar(string title, string right, double pct)
        {
            var brush = pct >= 90 ? Res.Err : pct >= 75 ? Res.Warn : Res.Ok;
            var g = new Grid();
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            g.Children.Add(new TextBlock { Text = title, TextTrimming = TextTrimming.CharacterEllipsis });
            var r = new TextBlock { Text = right, Foreground = brush, FontSize = 12 };
            Grid.SetColumn(r, 1);
            g.Children.Add(r);
            return new StackPanel { Spacing = 2, Children = { g, new ProgressBar { Value = Math.Clamp(pct, 0, 100), Maximum = 100, Foreground = brush } } };
        }

        public static string Gb(long b) => b >= 1073741824 ? $"{b / 1073741824.0:0.0} GB" : $"{b / 1048576.0:0} MB";

        // ── Engine mit JSON-Antwort ─────────────────────────────────────────

        /// <summary>Befehl ausführen und seine JSON-Antwort lesen; Warnungen, die danach auf stderr stehen, stören nicht.</summary>
        public static async Task<JsonElement> Json(string args, int timeoutMs = 120000)
        {
            var (code, text) = await Task.Run(() => Pk.RunQuick(args, timeoutMs));
            var start = text.IndexOfAny(new[] { '[', '{' });
            if (code != 0 || start < 0) throw new InvalidOperationException(HetznerApi.Error(Remote.FirstLine(text) ?? $"proxkube {args}: Exitcode {code}"));
            return First(text[start..]);
        }

        static JsonElement First(string text)
        {
            var reader = new Utf8JsonReader(Encoding.UTF8.GetBytes(text));
            using var doc = JsonDocument.ParseValue(ref reader);
            return doc.RootElement.Clone();
        }

        public static TextBlock Error(string message) => new() { Text = message, Foreground = Res.Err, TextWrapping = TextWrapping.Wrap };

        // ── Prüfergebnisse ──────────────────────────────────────────────────

        /// <summary>Ein Bereich von Prüfungen. Status: ok, warn, err oder leer (nur Information).</summary>
        public sealed record Check(string Status, string Title, string Text);

        public sealed record Area(string Title, List<Check> Checks)
        {
            public int Warn => Checks.Count(c => c.Status == "warn");
            public int Fail => Checks.Count(c => c.Status == "err");
        }

        /// <summary>Antwort von „health/security/doctor --json“ (Liste von Abschnitten).</summary>
        public static List<Area> ReadAreas(JsonElement list) =>
            list.EnumerateArray().Select(s => new Area(Lang.FromEngine(HetznerApi.S(s, "title")),
                s.GetProperty("items").EnumerateArray().Select(i => new Check(
                    HetznerApi.S(i, "status") switch { "ok" => "ok", "warn" => "warn", "fail" => "err", _ => "" },
                    Lang.FromEngine(HetznerApi.S(i, "label")), Lang.FromEngine(HetznerApi.S(i, "value")))).ToList())).Where(a => a.Checks.Count > 0).ToList();

        /// <summary>Je Bereich eine Zeile zum Aufklappen; Bereiche mit Problemen sind offen und stehen oben.</summary>
        public static UIElement Areas(IEnumerable<Area> areas)
        {
            var sp = new StackPanel { Spacing = 6 };
            foreach (var a in areas.OrderByDescending(a => a.Fail).ThenByDescending(a => a.Warn))
            {
                var bad = a.Fail + a.Warn;
                var state = a.Fail > 0 ? "err" : a.Warn > 0 ? "warn" : "ok";
                var body = new StackPanel { Spacing = 8 };
                foreach (var c in a.Checks.OrderBy(c => c.Status switch { "err" => 0, "warn" => 1, _ => 2 })) body.Children.Add(Line(c.Status, c.Title, "", c.Text));
                sp.Children.Add(new Expander
                {
                    Header = Line(state, a.Title, bad == 0 ? Lang.T("in Ordnung") : Lang.T(bad == 1 ? "1 Hinweis" : $"{bad} Hinweise"), null), Content = body, IsExpanded = bad > 0,
                    HorizontalAlignment = HorizontalAlignment.Stretch, HorizontalContentAlignment = HorizontalAlignment.Stretch,
                });
            }
            return sp;
        }

        /// <summary>Prüfung ausführen und das Ergebnis in einem Fenster zeigen.</summary>
        public static async void CheckDialog(XamlRoot root, string title, string args)
        {
            var body = new StackPanel { Spacing = 10, Width = 560, Children = { new ProgressRing { IsActive = true, Width = 28, Height = 28 }, Ui.Hint("Prüfe … (bis zu einer Minute)") } };
            var dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme, Title = title, CloseButtonText = "Schließen", DefaultButton = ContentDialogButton.Close, XamlRoot = root,
                Content = new ScrollViewer { Content = body, MaxHeight = 560 },
            };
            dlg.Resources["ContentDialogMaxWidth"] = 700.0;
            var shown = dlg.ShowAsync();
            try
            {
                var areas = ReadAreas(await Json(args));
                body.Children.Clear();
                body.Children.Add(Summary(areas));
                body.Children.Add(Areas(areas));
            }
            catch (Exception ex)
            {
                body.Children.Clear();
                body.Children.Add(Error(ex.Message));
            }
            await shown;
        }

        public static TextBlock Summary(IReadOnlyCollection<Area> areas)
        {
            int fail = areas.Sum(a => a.Fail), warn = areas.Sum(a => a.Warn), all = areas.Sum(a => a.Checks.Count);
            return new TextBlock
            {
                FontWeight = FontWeights.SemiBold, TextWrapping = TextWrapping.Wrap, Foreground = fail > 0 ? Res.Err : warn > 0 ? Res.Warn : Res.Ok,
                Text = fail + warn == 0 ? $"✓ Alles in Ordnung ({all} Prüfungen)" : $"Fehler: {fail} · Warnungen: {warn} ({all} Prüfungen)",
            };
        }
    }
}
