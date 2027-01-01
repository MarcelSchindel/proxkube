using System.Diagnostics;
using System.Text.Json;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Den Cluster in die App Nautik bringen: „proxkube nautik --json“ legt einen Zugang an und bietet ihn unter einer kurzen
    /// Adresse im Tailnet an, bis seine Eingabe geschlossen wird oder 15 Minuten um sind.
    /// </summary>
    public static class NautikLink
    {
        public static async void Show(XamlRoot root)
        {
            if (!AppState.EnsureReady()) return;
            if (!await Ui.Confirm(root, "Nautik vollen Zugriff geben?",
                    "Der Link enthält einen Schlüssel, der im Cluster alles darf und nicht abläuft. Wer den Link oder das Handy hat, hat vollen Zugriff. Nautik verbindet sich über Tailscale, ohne das Zertifikat von Kubernetes zu prüfen.\n\n" +
                    "So nimmst du den Zugriff später zurück: kubectl delete serviceaccount -n default proxkube-nautik", "Link erzeugen")) return;
            AppState.Toast("Der Zugang wird vorbereitet, das kann zwei Minuten dauern …", InfoBarSeverity.Informational);
            Process p = null;
            try
            {
                p = await Task.Run(() => Pk.StartQuiet(Pk.Argv("nautik --json")));
                var errors = p.StandardError.ReadToEndAsync();
                var line = await p.StandardOutput.ReadLineAsync();
                if (line == null) throw new InvalidOperationException(HetznerApi.Error(Remote.FirstLine(await errors) ?? "keine Antwort"));
                using var doc = JsonDocument.Parse(line);
                var e = doc.RootElement;
                var dlg = new ContentDialog
                {
                    RequestedTheme = Res.Theme, Title = "Nautik verbinden", CloseButtonText = "Link beenden", XamlRoot = root,
                    Content = new ScrollViewer
                    {
                        Content = new StackPanel
                        {
                            Spacing = 14, MaxWidth = 440,
                            Children =
                            {
                                MobileQr.Draw(e.GetProperty("qr").EnumerateArray().Select(r => r.GetString() ?? "").ToArray()),
                                new TextBlock { Text = HetznerApi.S(e, "url"), IsTextSelectionEnabled = true, TextWrapping = TextWrapping.Wrap, HorizontalAlignment = HorizontalAlignment.Center },
                                new TextBlock
                                {
                                    TextWrapping = TextWrapping.Wrap,
                                    Text = Lang.T("1. Auf dem iPhone Tailscale einschalten (gleiches Konto).") + "\n" + Lang.T("2. QR-Code mit der Kamera scannen, die Seite öffnet sich in Safari.") + "\n" + Lang.T("3. Auf „Open in Nautik“ tippen."),
                                },
                                Ui.Hint("Der Link gilt 15 Minuten und endet, wenn du dieses Fenster schließt."),
                            },
                        },
                    },
                };
                await dlg.ShowAsync();
            }
            catch (Exception ex) { AppState.Toast("Nautik: " + ex.Message, InfoBarSeverity.Error); }
            finally { if (p != null) _ = Task.Run(() => End(p)); }
        }

        /// <summary>proxkube räumt den Link selbst auf, sobald seine Eingabe zu ist.</summary>
        static void End(Process p)
        {
            try
            {
                p.StandardInput.Close();
                if (!p.WaitForExit(30000)) p.Kill(true);
            }
            catch (Exception ex) { App.Log("Nautik", ex); }
            finally { p.Dispose(); }
        }
    }
}
