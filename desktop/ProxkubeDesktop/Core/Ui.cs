using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;

namespace ProxkubeDesktop.Core
{
    /// <summary>Bausteine für Seiten, die im Code aufgebaut werden (Karten, Knöpfe, Eingaben) – gleiche Optik wie die XAML-Seiten.</summary>
    public static class Ui
    {
        public static Style St(string key) =>
            Application.Current.Resources.TryGetValue(key, out var v) && v is Style s ? s : null;

        /// <summary>
        /// Inhalt mittig mit Höchstbreite: links und rechts je eine flexible Spalte, in der Mitte der Inhalt
        /// (bis maxWidth breit). MaxWidth direkt am Inhalt zentriert nicht zuverlässig (z.B. im ScrollViewer).
        /// </summary>
        public static Grid Center(UIElement content, double maxWidth = 1500)
        {
            var g = new Grid();
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(100000, GridUnitType.Star), MaxWidth = maxWidth });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            Grid.SetColumn((FrameworkElement)content, 1);
            g.Children.Add(content);
            return g;
        }

        public static TextBlock Title(string text) => new() { Text = text, Style = St("PageTitle") };
        public static TextBlock Subtitle(string text) => new() { Text = text, Style = St("PageSubtitle"), TextWrapping = TextWrapping.Wrap };
        public static TextBlock Hint(string text) => new() { Text = text, Style = St("HintText") };

        public static Border Card(string title, string hint, params UIElement[] children)
        {
            var sp = new StackPanel { Spacing = 10 };
            if (!string.IsNullOrEmpty(title)) sp.Children.Add(new TextBlock { Text = title, Style = St("CardTitle"), Margin = new Thickness(0, 0, 0, 2) });
            if (!string.IsNullOrEmpty(hint)) sp.Children.Add(Hint(hint));
            foreach (var c in children) sp.Children.Add(c);
            return new Border { Style = St("CardStyle"), Child = sp };
        }

        public static Button Btn(string text, string glyph, RoutedEventHandler click, bool accent = false, string tip = null)
        {
            var sp = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8 };
            if (!string.IsNullOrEmpty(glyph)) sp.Children.Add(new FontIcon { Glyph = glyph, FontSize = 14 });
            sp.Children.Add(new TextBlock { Text = text });
            var b = new Button { Content = sp, MinHeight = 36 };
            if (accent) b.Style = St("AccentButtonStyle");
            if (tip != null) ToolTipService.SetToolTip(b, tip);
            b.Click += click;
            return b;
        }

        /// <summary>Knopfleiste, bricht um, wenn der Platz nicht reicht.</summary>
        public static FlowPanel Row(params UIElement[] items) => Flow(8, items);

        static FlowPanel Flow(double spacing, UIElement[] items)
        {
            var p = new FlowPanel { Spacing = spacing };
            foreach (var i in items) p.Children.Add(i);
            return p;
        }

        public static TextBox Input(string header, string text = "", string placeholder = "", double width = 220) =>
            new() { Header = header, Text = text ?? "", PlaceholderText = placeholder, Width = width, HorizontalAlignment = HorizontalAlignment.Left };

        public static NumberBox Number(string header, double value, double min, double max, double width = 140) =>
            new() { Header = header, Value = value, Minimum = min, Maximum = max, Width = width, SpinButtonPlacementMode = NumberBoxSpinButtonPlacementMode.Inline, HorizontalAlignment = HorizontalAlignment.Left };

        public static ComboBox Combo(string header, IEnumerable<string> items, int selected = 0, double width = 220)
        {
            var c = new ComboBox { Header = header, Width = width };
            foreach (var i in items) c.Items.Add(i);
            if (c.Items.Count > selected) c.SelectedIndex = selected;
            return c;
        }

        /// <summary>Eingaben und Knöpfe in einer Zeile, Knöpfe unten auf Höhe der Felder.</summary>
        public static FlowPanel Inline(params UIElement[] items)
        {
            foreach (var b in items.OfType<Button>()) b.VerticalAlignment = VerticalAlignment.Bottom;
            return Flow(10, items);
        }

        public static TextBlock Strong(string text) => new() { Text = text, FontWeight = FontWeights.SemiBold, TextWrapping = TextWrapping.Wrap };

        /// <summary>Hinweis mit einem Vorschlag, wie es weitergeht; true, wenn er angenommen wurde.</summary>
        public static async Task<bool> Info(XamlRoot root, string title, string message, string next)
        {
            var dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme, Title = title, PrimaryButtonText = next, CloseButtonText = "Schließen", DefaultButton = ContentDialogButton.Close, XamlRoot = root,
                Content = new TextBlock { Text = message, TextWrapping = TextWrapping.Wrap, MaxWidth = 460 },
            };
            try { return await dlg.ShowAsync() == ContentDialogResult.Primary; }
            catch (Exception ex) { App.Log("Hinweis", ex); return false; }   // es ist schon ein Dialog offen
        }

        /// <summary>Sicherheitsabfrage. Mit confirmText muss der Benutzer diesen Text eintippen (z.B. Clustername).</summary>
        public static async Task<bool> Confirm(XamlRoot root, string title, string message, string primary, string confirmText = null)
        {
            var sp = new StackPanel { Spacing = 12, MaxWidth = 460 };
            sp.Children.Add(new TextBlock { Text = message, TextWrapping = TextWrapping.Wrap });
            TextBox box = null;
            if (!string.IsNullOrEmpty(confirmText))
            {
                box = new TextBox { Header = $"Zur Bestätigung \"{confirmText}\" eingeben", PlaceholderText = confirmText };
                sp.Children.Add(box);
            }
            var dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme,
                Title = title,
                Content = sp,
                PrimaryButtonText = primary,
                CloseButtonText = "Abbrechen",
                DefaultButton = ContentDialogButton.Close,
                XamlRoot = root,
            };
            if (Application.Current.Resources.TryGetValue("DefaultContentDialogStyle", out var st) && st is Style style) dlg.Style = style;
            if (box != null)
            {
                dlg.IsPrimaryButtonEnabled = false;
                box.TextChanged += (_, _) => dlg.IsPrimaryButtonEnabled = box.Text.Trim() == confirmText;
            }
            try { return await dlg.ShowAsync() == ContentDialogResult.Primary; }
            catch { return false; }
        }

        public static SolidColorBrush Color(byte a, byte r, byte g, byte b) => new(Windows.UI.Color.FromArgb(a, r, g, b));
    }
}
