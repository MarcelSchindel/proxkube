using System.Text.Json;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>
    /// Zugänge: alle Add-on-Oberflächen mit Adresse, Benutzer und Passwort/Token an einem Ort (proxkube secrets --json).
    /// Passwörter sind verdeckt, „Kopieren“ legt sie in die Zwischenablage. Gespeichert wird nichts.
    /// </summary>
    public sealed class AccessPage : Page, IShownPage
    {
        readonly StackPanel _list = new() { Spacing = 16 };
        readonly TextBlock _state = new() { Style = Ui.St("HintText"), TextWrapping = TextWrapping.Wrap };
        readonly ProgressRing _ring = new() { Width = 18, Height = 18 };
        bool _loading;
        DateTime _loaded = DateTime.MinValue;

        /// <summary>Abschnittstitel aus proxkube → Add-on-Name (für „Öffnen“ per Portweiterleitung).</summary>
        static readonly (string match, string addon)[] TitleToAddon =
        {
            ("Headlamp", "headlamp"), ("ArgoCD", "argocd"), ("Grafana", "monitoring"), ("Longhorn", "longhorn"), ("Gitea", "gitea"),
            ("Woodpecker", "woodpecker"), ("Harbor", "harbor"), ("Vaultwarden", "vaultwarden"), ("Vault", "vault"), ("Authentik", "authentik"),
            ("Hubble", "hubble-ui"), ("Uptime", "uptime-kuma"), ("Traefik", "traefik"), ("proxkube Mobile", "mobile"),
        };

        public AccessPage()
        {
            Background = new SolidColorBrush(Microsoft.UI.Colors.Transparent);
            var reload = Ui.Btn("Aktualisieren", "", (_, _) => Load(), true);
            var head = new StackPanel
            {
                Spacing = 6,
                Children =
                {
                    Ui.Title("Zugänge"),
                    Ui.Subtitle("Alle Oberflächen deiner Apps und Add-ons mit Adresse und Login. „Öffnen“ klappt auch ohne Domain (Portweiterleitung)."),
                    new StackPanel { Orientation = Orientation.Horizontal, Spacing = 10, Margin = new Thickness(0, 6, 0, 0), Children = { reload, _ring, _state } },
                },
            };
            var page = new StackPanel { Spacing = 16, Padding = new Thickness(36, 28, 36, 28), Children = { head, _list } };
            Content = new ScrollViewer { Content = Ui.Center(page, 1100), HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled };
            AppState.ConfigChanged += () => { _list.Children.Clear(); _loaded = DateTime.MinValue; };
        }

        public void Shown()
        {
            if (DateTime.Now - _loaded > TimeSpan.FromMinutes(1)) Load();
        }

        public void Hidden() { }

        async void Load()
        {
            if (_loading || !Pk.EngineOk) return;
            _loading = true;
            _ring.IsActive = true;
            _state.Text = "Lese Zugangsdaten aus dem Cluster …";
            try
            {
                var (code, json) = await Task.Run(() => Pk.RunQuick("secrets --json", 120000));
                var start = json.IndexOf('{');
                if (code != 0 || start < 0) throw new InvalidOperationException(Remote.FirstLine(json) ?? "proxkube secrets fehlgeschlagen");
                using var doc = JsonDocument.Parse(json.Substring(start));
                _list.Children.Clear();
                foreach (var sec in doc.RootElement.GetProperty("sections").EnumerateArray())
                    _list.Children.Add(Section(sec.GetProperty("title").GetString() ?? "",
                        sec.GetProperty("rows").EnumerateArray().Select(r => (Key: S(r, "key"), Value: S(r, "value"),
                            Cmd: r.TryGetProperty("cmd", out var c) && c.ValueKind == JsonValueKind.True)).ToList(),
                        S(sec, "app"), S(sec, "service"), sec.TryGetProperty("port", out var port) && port.TryGetInt32(out var n) ? n : 0));
                if (_list.Children.Count == 0) _list.Children.Add(Ui.Hint("Keine Zugänge – noch keine Add-ons mit Oberfläche installiert."));
                _loaded = DateTime.Now;
                _state.Text = $"Stand {DateTime.Now:HH:mm} · nur angezeigt, nicht gespeichert.";
            }
            catch (Exception ex)
            {
                _state.Text = "Fehler: " + ex.Message;
            }
            finally
            {
                _loading = false;
                _ring.IsActive = false;
            }
        }

        static string S(JsonElement e, string p) => e.TryGetProperty(p, out var v) && v.ValueKind == JsonValueKind.String ? v.GetString() ?? "" : "";

        static bool Secret(string key) =>
            new[] { "pass", "token", "secret", "key", "kennwort" }.Any(k => key.Contains(k, StringComparison.OrdinalIgnoreCase));

        UIElement Section(string title, List<(string Key, string Value, bool Cmd)> rows, string app, string service, int port)
        {
            var body = new StackPanel { Spacing = 6 };
            foreach (var (key, value, cmd) in rows)
            {
                var hidden = Secret(key) && value.Length > 0 && !value.StartsWith("<");
                body.Children.Add(Rows.Credential(title, Lang.FromEngine(key), value == "<not available>" ? "nicht verfügbar" : Lang.FromEngine(value), hidden, cmd));
            }

            var addon = app.Length > 0 ? null : TitleToAddon.FirstOrDefault(t => title.Contains(t.match, StringComparison.OrdinalIgnoreCase)).addon;
            if (addon != null && WebUi.HasUi(addon))
            {
                var ns = AppState.Snapshot?.Addons.FirstOrDefault(a => a.Name == addon)?.Namespace ?? "";
                // die eigene Adresse zuerst: Über eine Weiterleitung kommt die Anmeldung von Authentik nicht zurück
                var own = rows.Select(r => r.Value).FirstOrDefault(v => v.StartsWith("https://")) ?? "";
                body.Children.Add(Ui.Btn("Öffnen", "", async (_, _) =>
                {
                    if (own.Length > 0) { Tools.OpenUrl(own); return; }
                    AppState.Toast($"{title}: Verbindung wird aufgebaut …", InfoBarSeverity.Informational);
                    try { Tools.OpenUrl(await Task.Run(() => WebUi.Start(addon, ns))); }
                    catch (Exception ex) { AppState.Toast($"{title}: {ex.Message}", InfoBarSeverity.Error); }
                }, true));
            }
            if (service.Length > 0)
                body.Children.Add(Ui.Btn("Öffnen", "\uE8A7", async (_, _) =>
                {
                    AppState.Toast($"{title}: Verbindung wird aufgebaut …", InfoBarSeverity.Informational);
                    try { Tools.OpenUrl(await Task.Run(() => WebUi.StartService(app, service, port))); }
                    catch (Exception ex) { AppState.Toast($"{title}: {ex.Message}", InfoBarSeverity.Error); }
                }, true));
            if (addon == "mobile") body.Children.Add(Ui.Row(Ui.Btn("QR-Code fürs iPhone", "\uED14", (_, _) => MobileQr.Show(XamlRoot)), Ui.Btn("Status-API …", "\uE943", (_, _) => StatusApi.Show(XamlRoot))));
            var icon = app.Length > 0 ? app : addon;
            if (icon == null || !AppIcons.Has(icon)) return Ui.Card(title, null, body);
            var head = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 12, Children = { AppIcons.Tile(icon, 32), new TextBlock { Text = title, Style = Ui.St("CardTitle"), Margin = new Thickness(0), VerticalAlignment = VerticalAlignment.Center } } };
            return Ui.Card(null, null, head, body);
        }
    }
}
