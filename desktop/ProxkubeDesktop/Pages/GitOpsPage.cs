using System.Text.Json;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using ProxkubeDesktop.Core;
using static ProxkubeDesktop.Core.Rows;

namespace ProxkubeDesktop.Pages
{
    /// <summary>GitOps: Apps aus Git mit Zustand, Abgleich, Verlauf, Rückkehr zu einem früheren Stand und Werten in Gitea.</summary>
    public sealed class GitOpsPage : ActionPage
    {
        protected override bool TwoColumns => false;

        readonly StackPanel _apps = new();
        readonly ComboBox _sync = Ui.Combo("Bestehende Werte im Repository", new[] { "Behalten", "Mit dem Stand des Clusters überschreiben" }, 0, 330);
        readonly ToggleSwitch _enforce = new() { OnContent = "Nur noch über Git", OffContent = "Auch direkt über die App" };
        readonly StackPanel _missing = new() { Spacing = 8 };
        readonly Border _appsCard, _setupCard, _enforceCard, _missingCard;
        bool _filling;

        public GitOpsPage() : base("GitOps", "Der Zustand des Clusters steht in einem Git-Repository. Änderungen laufen über Git, jeder frühere Stand ist wieder abrufbar.")
        {
            Add(_missingCard = Ui.Card("Voraussetzungen", "GitOps braucht zwei Add-ons: Gitea speichert die Dateien, Argo CD bringt den Cluster auf ihren Stand.", _missing));
            Add(_appsCard = Ui.Card("Apps aus Git", null,
                Ui.Row(Act("Alle abgleichen", "\uE895", () => Run("Alle Apps abgleichen", "gitops sync --all", ok => { if (ok) LoadSoon(); }, refreshAfter: false), accent: true), Ui.Btn("Aktualisieren", "\uE72C", (_, _) => Load())),
                _apps));
            Add(_setupCard = Ui.Card("Einrichten", "Legt die Repositories in Gitea an, schreibt die Werte deiner Add-ons hinein und verbindet Argo CD. Lässt sich wiederholen, zum Beispiel nach neuen Add-ons.",
                _sync,
                Ui.Row(
                    Act("Einrichten …", "\uE768", Setup, accent: true),
                    Act("Nur prüfen", "\uE721", () => Run("GitOps prüfen", "gitops setup --report-only", refreshAfter: false)))));
            Add(_enforceCard = Ui.Card("Wie dürfen Add-ons geändert werden?", "„Nur noch über Git“ sperrt Installieren und Aktualisieren in der App, damit Cluster und Repository nicht auseinanderlaufen.", _enforce));
            _enforce.Toggled += (_, _) => SaveEnforce();
        }

        static bool Has(string addon) => AppState.Snapshot?.Addons.Any(a => a.Name == addon && a.Installed) == true;

        public override void Shown()
        {
            base.Shown();
            var ready = Demo.On || Has("gitea") && Has("argocd");
            _missingCard.Visibility = ready ? Visibility.Collapsed : Visibility.Visible;
            _appsCard.Visibility = _setupCard.Visibility = _enforceCard.Visibility = ready ? Visibility.Visible : Visibility.Collapsed;
            _missing.Children.Clear();
            if (!ready)
            {
                foreach (var (name, label) in new[] { ("gitea", "Gitea"), ("argocd", "Argo CD") })
                    _missing.Children.Add(Line(Has(name) ? "ok" : "", label, Lang.T(Has(name) ? "installiert" : "fehlt noch"), null));
                _missing.Children.Add(Ui.Btn("Zu den Add-ons", "\uEA86", (_, _) => AppState.Window?.Navigate("addons"), true));
                return;
            }
            _filling = true;
            _enforce.IsOn = File.Exists(AppState.Cfg.ActiveConfig) && Pk.ReadEnv(AppState.Cfg.ActiveConfig).GetValueOrDefault("GITOPS_ENFORCE", "") == "true";
            _filling = false;
            if (Demo.On) ShowApps(JsonDocument.Parse("""[{"name":"addon-homepage","sync":"Synced","health":"Healthy","auto":true},{"name":"addon-monitoring","sync":"OutOfSync","health":"Healthy"},{"name":"addon-traefik","sync":"Synced","health":"Healthy","auto":true}]""").RootElement);
            else Load();
        }

        // ── Apps ────────────────────────────────────────────────────────────

        async void LoadSoon() { await Task.Delay(4000); Load(); }

        async void Load()
        {
            _apps.Children.Clear();
            _apps.Children.Add(Ui.Hint("Frage Argo CD …"));
            try { ShowApps(await Json("gitops status --json", 60000)); }
            catch (Exception ex) { _apps.Children.Clear(); _apps.Children.Add(Error(ex.Message)); }
        }

        void ShowApps(JsonElement list)
        {
            _apps.Children.Clear();
            foreach (var a in list.EnumerateArray())
            {
                var name = HetznerApi.S(a, "name");
                if (!Pk.SafeName(name)) continue;
                var (sync, health, auto) = (HetznerApi.S(a, "sync"), HetznerApi.S(a, "health"), HetznerApi.B(a, "auto"));
                var state = health is "Degraded" or "Missing" ? "err" : sync == "Synced" && health == "Healthy" ? "ok" : "warn";
                var text = string.Join(" · ", new[]
                {
                    sync switch { "Synced" => "wie in Git", "OutOfSync" => "weicht von Git ab", _ => "Abgleich unbekannt" },
                    health switch { "Healthy" => "läuft", "Progressing" => "startet gerade", "Degraded" => "gestört", "Missing" => "fehlt im Cluster", "Suspended" => "angehalten", _ => "Zustand unbekannt" },
                    auto ? "" : "Abgleich pausiert",
                }.Where(x => x.Length > 0).Select(Lang.T));
                var addon = name.StartsWith("addon-") ? name[6..] : name;
                var row = Line(state, addon, "", text);
                var buttons = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 6 };
                if (!auto) buttons.Children.Add(Act("Wieder an Git binden", "\uE71B", () => Run($"{addon} wieder an Git binden", $"gitops auto {name} on", ok => { if (ok) LoadSoon(); }, refreshAfter: false),
                    tip: "Der automatische Abgleich ist pausiert, zum Beispiel nach der Rückkehr zu einem früheren Stand"));
                else
                {
                    buttons.Children.Add(Act("Abgleichen", "\uE895", () => Run($"{addon} abgleichen", $"gitops sync {name}", ok => { if (ok) LoadSoon(); }, refreshAfter: false)));
                    buttons.Children.Add(Act("Pausieren", "\uE769", () => Run($"{addon} pausieren", $"gitops auto {name} off", ok => { if (ok) LoadSoon(); }, refreshAfter: false),
                        tip: "Änderungen in Git warten, bis du die App wieder an Git bindest"));
                }
                buttons.Children.Add(Ui.Btn("Verlauf …", "\uE81C", (_, _) => History(name, addon)));
                buttons.Children.Add(Ui.Btn("Werte …", "\uE70F", (_, _) => Values(addon)));
                Grid.SetColumn(buttons, 2);
                row.Children.RemoveAt(row.Children.Count - 1);
                row.Children.Add(buttons);
                _apps.Children.Add(new Border { Child = row, Padding = new Thickness(0, 10, 0, 10), BorderThickness = new Thickness(0, 1, 0, 0), BorderBrush = Res.CardStroke });
            }
            if (_apps.Children.Count == 0) _apps.Children.Add(Ui.Hint("Noch keine Apps. Unten auf „Einrichten …“ klicken."));
        }

        /// <summary>Frühere Stände einer App; einer davon lässt sich wieder ausrollen.</summary>
        async void History(string app, string label)
        {
            JsonElement list;
            try { list = await Json($"gitops history {app} --json", 60000); }
            catch (Exception ex) { AppState.Toast(ex.Message, InfoBarSeverity.Error); return; }
            var view = new ListView { SelectionMode = ListViewSelectionMode.Single, MaxHeight = 340 };
            var ids = new List<long>();
            foreach (var h in list.EnumerateArray())
            {
                ids.Add((long)HetznerApi.D(h, "id"));
                var time = DateTime.TryParse(HetznerApi.S(h, "time"), null, System.Globalization.DateTimeStyles.AdjustToUniversal, out var t) ? $"{t.ToLocalTime():dd.MM.yyyy HH:mm}" : "";
                view.Items.Add(Item(time + (ids.Count == 1 ? " · " + Lang.T("aktuell") : ""), $"{HetznerApi.S(h, "source")} · {HetznerApi.S(h, "revision")}"));
            }
            if (ids.Count == 0) { AppState.Toast($"{label} hat noch keinen Verlauf.", InfoBarSeverity.Informational); return; }
            var dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme, Title = $"Verlauf · {label}", CloseButtonText = "Schließen", PrimaryButtonText = "Zu diesem Stand zurück", IsPrimaryButtonEnabled = false,
                DefaultButton = ContentDialogButton.Close, XamlRoot = XamlRoot,
                Content = new StackPanel
                {
                    Spacing = 12, Width = 520,
                    Children = { view, Ui.Hint("Der automatische Abgleich mit Git wird dafür pausiert, sonst wäre die Rückkehr gleich wieder aufgehoben. „Wieder an Git binden“ schaltet ihn ein, wenn die Ursache behoben ist.") },
                },
            };
            view.SelectionChanged += (_, _) => dlg.IsPrimaryButtonEnabled = view.SelectedIndex > 0;
            if (await dlg.ShowAsync() != ContentDialogResult.Primary || view.SelectedIndex <= 0) return;
            Run($"{label}: zurück zu früherem Stand", $"gitops rollback {app} --id {ids[view.SelectedIndex]}", ok => { if (ok) LoadSoon(); }, refreshAfter: false);
        }

        /// <summary>values.yaml des Add-ons in Gitea bearbeiten.</summary>
        async void Values(string addon)
        {
            JsonElement cur;
            try { cur = await Json($"gitops values {addon} --json", 60000); }
            catch (Exception ex) { AppState.Toast("Werte konnten nicht gelesen werden: " + ex.Message, InfoBarSeverity.Error); return; }
            static string Norm(string s) => s.Replace("\r\n", "\n").Replace('\r', '\n');
            var before = Norm(HetznerApi.S(cur, "content"));
            var box = new TextBox { Text = before, AcceptsReturn = true, IsSpellCheckEnabled = false, TextWrapping = TextWrapping.NoWrap, FontFamily = new FontFamily("Cascadia Mono, Consolas"), FontSize = 13, Height = 420, Width = 700 };
            ScrollViewer.SetVerticalScrollBarVisibility(box, ScrollBarVisibility.Auto);
            ScrollViewer.SetHorizontalScrollBarVisibility(box, ScrollBarVisibility.Auto);
            var dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme, Title = $"Werte · {addon}", PrimaryButtonText = "In Git speichern", CloseButtonText = "Abbrechen", DefaultButton = ContentDialogButton.Close, IsPrimaryButtonEnabled = false, XamlRoot = XamlRoot,
                Content = new StackPanel { Spacing = 10, Children = { box, Ui.Hint("Argo CD übernimmt die Änderung nach dem Speichern, spätestens nach drei Minuten.") } },
            };
            dlg.Resources["ContentDialogMaxWidth"] = 800.0;
            box.TextChanged += (_, _) => dlg.IsPrimaryButtonEnabled = Norm(box.Text) != before && box.Text.Trim().Length > 0;
            if (await dlg.ShowAsync() != ContentDialogResult.Primary) return;
            var sha = HetznerApi.S(cur, "sha");
            if (!Pk.SafeId(sha)) { AppState.Toast("Gitea hat keinen Stand der Datei gemeldet, es wurde nichts gespeichert.", InfoBarSeverity.Error); return; }
            RunSteps($"{addon}: Werte in Git speichern", new List<Step> { Pk.JobStep($"{addon}: Werte in Git speichern", "gitops", $"gitops values {addon} --save - --sha {sha}", Norm(box.Text)) }, ok => { if (ok) LoadSoon(); }, refreshAfter: false);
        }

        // ── Einrichten ──────────────────────────────────────────────────────

        async void Setup()
        {
            var force = _sync.SelectedIndex == 1;
            if (!await Confirm("GitOps einrichten", force ? "GitOps einrichten und vorhandene Werte im Repository mit dem Stand des Clusters überschreiben?" : "GitOps einrichten? Vorhandene Werte im Repository bleiben erhalten.", "Einrichten")) return;
            RunSteps("GitOps einrichten", new List<Step> { Pk.JobStep("GitOps einrichten", "gitops", $"gitops setup --sync-mode {(force ? "force" : "preserve")}") }, ok => { if (ok) Load(); });
        }

        void SaveEnforce()
        {
            var path = AppState.Cfg.ActiveConfig;
            if (_filling || !File.Exists(path)) return;
            try
            {
                ConfigHistory.Backup(path);
                EnvFile.Write(path, Pk.SetEnvValues(EnvFile.Read(path), new Dictionary<string, string> { ["GITOPS_ENFORCE"] = _enforce.IsOn ? "true" : "false" }));
                AppState.Toast(_enforce.IsOn ? "Add-ons lassen sich jetzt nur noch über Git ändern." : "Add-ons lassen sich wieder direkt in der App ändern.", InfoBarSeverity.Success);
            }
            catch (Exception ex) { AppState.Toast("Konfiguration konnte nicht geändert werden: " + ex.Message, InfoBarSeverity.Error); }
        }
    }
}
