using System.Text.Json;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Status-API der iPhone-App: andere Programme wie Home Assistant fragen damit den Zustand des Clusters ab
    /// (proxkube mobile api). Der Schlüssel wird nur einmal gezeigt und läuft an den Logs der App vorbei.
    /// </summary>
    public static class StatusApi
    {
        const string Help = "https://proxkube.dev/docs/de/status-api", HelpEn = "https://proxkube.dev/docs/status-api";

        public static async void Show(XamlRoot root)
        {
            try
            {
                var (on, url, _) = await Ask("");
                var dlg = Dialog(root, "Status-API",
                    new TextBlock { TextWrapping = TextWrapping.Wrap, Text = "Andere Programme wie Home Assistant können damit abfragen, wie es dem Cluster geht. Ihr Schlüssel darf nur lesen und bekommt keine Passwörter zu sehen." },
                    on ? Field("Adresse", url) : Ui.Hint("Sie ist ausgeschaltet."),
                    Ui.Btn("Anleitung öffnen", "\uE8A7", (_, _) => Tools.OpenUrl(Lang.En ? HelpEn : Help)));
                dlg.PrimaryButtonText = on ? "Neuer Schlüssel" : "Einschalten";
                if (on) dlg.SecondaryButtonText = "Abschalten";
                var answer = await dlg.ShowAsync();
                if (answer == ContentDialogResult.None) return;
                var off = answer == ContentDialogResult.Secondary;
                if (on && !await Ui.Confirm(root, off ? "Status-API abschalten" : "Neuer Schlüssel", "Der bisherige Schlüssel gilt danach nicht mehr. Programme, die ihn benutzen, bekommen keine Antwort mehr.", off ? "Abschalten" : "Neuen Schlüssel erzeugen")) return;
                AppState.Toast(off ? "Schalte die Status-API ab …" : "Erzeuge den Schlüssel, das dauert etwa eine Minute …", InfoBarSeverity.Informational);
                var (_, address, key) = await Ask(off ? "off" : on ? "new-key" : "on");
                if (off) { AppState.Toast("Die Status-API ist aus.", InfoBarSeverity.Success); return; }
                await Dialog(root, "Dein Schlüssel", Field("Adresse", address), Field("Schlüssel", key),
                    Ui.Hint("Der Schlüssel steht nur jetzt hier. Hinterleg ihn dort, wo das andere Programm seine Passwörter aufbewahrt. Geht er verloren, erzeugst du einfach einen neuen.")).ShowAsync();
            }
            catch (Exception ex) { AppState.Toast("Status-API: " + ex.Message, InfoBarSeverity.Error); }
        }

        static async Task<(bool on, string url, string key)> Ask(string what)
        {
            var (exit, text) = await Task.Run(() => Pk.RunQuick($"mobile api {what} --json".Replace("  ", " "), 240000));
            // neben dem JSON kann die Engine Hinweise ausgeben
            var start = text.IndexOf('{');
            if (exit != 0 || start < 0) throw new InvalidOperationException(HetznerApi.Error(Remote.FirstLine(text) ?? "keine Antwort"));
            using var doc = JsonDocument.Parse(text[start..(text.LastIndexOf('}') + 1)]);
            var e = doc.RootElement;
            return (HetznerApi.B(e, "on"), HetznerApi.S(e, "url"), HetznerApi.S(e, "key"));
        }

        static ContentDialog Dialog(XamlRoot root, string title, params UIElement[] parts)
        {
            var sp = new StackPanel { Spacing = 14, Width = 460 };
            foreach (var p in parts) sp.Children.Add(p);
            return new ContentDialog { RequestedTheme = Res.Theme, Title = title, CloseButtonText = "Schließen", DefaultButton = ContentDialogButton.Close, XamlRoot = root, Content = sp };
        }

        static Grid Field(string label, string value)
        {
            var g = new Grid { ColumnSpacing = 8 };
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            g.Children.Add(new TextBox { Header = label, Text = value, IsReadOnly = true, FontFamily = new FontFamily("Cascadia Mono, Consolas"), FontSize = 13 });
            var copy = Ui.Btn("Kopieren", "\uE8C8", (_, _) =>
            {
                var data = new Windows.ApplicationModel.DataTransfer.DataPackage();
                data.SetText(value);
                Windows.ApplicationModel.DataTransfer.Clipboard.SetContent(data);
                AppState.Toast("In die Zwischenablage kopiert.", InfoBarSeverity.Success);
            });
            copy.VerticalAlignment = VerticalAlignment.Bottom;
            Grid.SetColumn(copy, 1);
            g.Children.Add(copy);
            return g;
        }
    }
}
