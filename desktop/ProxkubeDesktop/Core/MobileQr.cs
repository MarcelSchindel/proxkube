using System.Text.Json;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Shapes;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// proxkube Mobile aufs iPhone holen: QR-Code mit der Adresse, dazu der Zugangscode (proxkube mobile --json).
    /// Der Code steht absichtlich nicht im QR-Code und ist zunächst verdeckt.
    /// </summary>
    public static class MobileQr
    {
        const double Module = 7;
        const int Quiet = 4;   // heller Rand, den Scanner brauchen

        public static async void Show(XamlRoot root)
        {
            AppState.Toast("Lese die Adresse der App …", InfoBarSeverity.Informational);
            try
            {
                var (exit, text) = await Task.Run(() => Pk.RunQuick("mobile --json", 60000));
                var start = text.IndexOf('{');
                if (exit != 0 || start < 0) throw new InvalidOperationException(HetznerApi.Error(Remote.FirstLine(text) ?? "keine Antwort"));
                using var doc = JsonDocument.Parse(text[start..]);
                var e = doc.RootElement;
                await Dialog(root, HetznerApi.S(e, "url"), HetznerApi.S(e, "code"), HetznerApi.B(e, "tailnet"),
                    e.GetProperty("qr").EnumerateArray().Select(r => r.GetString() ?? "").ToArray());
            }
            catch (Exception ex) { AppState.Toast("proxkube Mobile: " + ex.Message, InfoBarSeverity.Error); }
        }

        static async Task Dialog(XamlRoot root, string url, string code, bool tailnet, string[] qr)
        {
            var hidden = new string('•', Math.Min(16, code.Length));
            var codeText = new TextBlock { Text = hidden, FontFamily = new FontFamily("Cascadia Mono, Consolas"), FontSize = 18, VerticalAlignment = VerticalAlignment.Center };
            var eye = new Button { Content = new FontIcon { Glyph = "\uE7B3", FontSize = 14 }, Padding = new Thickness(8, 6, 8, 6) };
            ToolTipService.SetToolTip(eye, "Anzeigen / verdecken");
            eye.Click += (_, _) => codeText.Text = codeText.Text == hidden ? code : hidden;
            var steps = new TextBlock
            {
                TextWrapping = TextWrapping.Wrap,
                Text = Lang.T(tailnet ? "1. Auf dem iPhone Tailscale einschalten (gleiches Konto)." : "1. Wenn gefragt, mit Authentik anmelden.") + "\n" +
                       Lang.T("2. QR-Code mit der Kamera scannen, die Seite öffnet sich in Safari.") + "\n" +
                       Lang.T("3. Teilen → Zum Home-Bildschirm.") + "\n" +
                       Lang.T("4. proxkube vom Home-Bildschirm öffnen und den Zugangscode eingeben."),
            };
            var dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme, Title = "proxkube Mobile aufs iPhone", CloseButtonText = "Schließen", DefaultButton = ContentDialogButton.Close, XamlRoot = root,
                Content = new ScrollViewer
                {
                    Content = new StackPanel
                    {
                        Spacing = 14, MaxWidth = 440,
                        Children =
                        {
                            Draw(qr),
                            new TextBlock { Text = url, IsTextSelectionEnabled = true, TextWrapping = TextWrapping.Wrap, HorizontalAlignment = HorizontalAlignment.Center },
                            steps,
                            new StackPanel { Orientation = Orientation.Horizontal, Spacing = 10, Children = { new TextBlock { Text = "Zugangscode", VerticalAlignment = VerticalAlignment.Center, Foreground = Res.TextSecondary }, codeText, eye } },
                        },
                    },
                },
            };
            dlg.SecondaryButtonText = "Handy verloren? Neuer Code";
            if (await dlg.ShowAsync() != ContentDialogResult.Secondary) return;
            if (!await Ui.Confirm(root, "Neuer Zugangscode", "Alle angemeldeten Geräte werden abgemeldet, danach gilt nur noch der neue Code.", "Neuen Code erzeugen")) return;
            var (exit, text) = await Task.Run(() => Pk.RunQuick("mobile new-code", 120000));
            if (exit == 0) Show(root);
            else AppState.Toast("proxkube Mobile: " + HetznerApi.Error(Remote.FirstLine(text) ?? ""), InfoBarSeverity.Error);
        }

        /// <summary>Schwarz auf Weiß, auch im dunklen Design – umgekehrt lesen ihn viele Kameras nicht.</summary>
        internal static FrameworkElement Draw(string[] rows)
        {
            var size = (rows.Length + 2 * Quiet) * Module;
            var c = new Canvas { Width = size, Height = size };
            var black = Ui.Color(255, 0, 0, 0);
            for (var y = 0; y < rows.Length; y++)
                for (var x = 0; x < rows[y].Length; x++)
                {
                    if (rows[y][x] != '1') continue;
                    var from = x;
                    while (x + 1 < rows[y].Length && rows[y][x + 1] == '1') x++;
                    // etwas höher als eine Zeile, sonst blitzen bei gebrochener Skalierung weiße Linien durch
                    var r = new Rectangle { Width = (x - from + 1) * Module, Height = Module + 0.4, Fill = black };
                    Canvas.SetLeft(r, (from + Quiet) * Module);
                    Canvas.SetTop(r, (y + Quiet) * Module);
                    c.Children.Add(r);
                }
            var box = new Border { Background = Ui.Color(255, 255, 255, 255), CornerRadius = new CornerRadius(12), Child = c, HorizontalAlignment = HorizontalAlignment.Center };
            Microsoft.UI.Xaml.Automation.AutomationProperties.SetName(box, Lang.T("QR-Code mit der Adresse"));
            return box;
        }

        /// <summary>Beispiel für die Screenshots; der Code führt zu https://proxkube.example.ts.net.</summary>
        internal static async void ShowDemo(XamlRoot root)
        {
            var rows = new uint[]
            {
                0x1fc34e7f, 0x105d8e41, 0x1746255d, 0x1743975d, 0x1755965d, 0x10427f41, 0x1fd5557f, 0x22f00, 0x15421f12, 0x1530b1c9, 0x5527817, 0x169bda72, 0x67469eb, 0xd386d49, 0x186b81eb,
                0x190c2a1a, 0x1ae81acb, 0x38bdcd, 0x14e27c43, 0xc17dfea, 0x17617df0, 0x116317, 0x1fc59b5b, 0x10433919, 0x175e09f2, 0x17441314, 0x1756ca39, 0x104cfb22, 0x1fd859db,
            };
            try { await Dialog(root, "https://proxkube.example.ts.net", "demo-code", true, rows.Select(r => Convert.ToString(r, 2).PadLeft(rows.Length, '0')).ToArray()); }
            catch (Exception ex) { App.Log("QR-Beispiel", ex); }
        }
    }
}
