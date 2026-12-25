using System.Text;
using System.Text.Json;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>
    /// Homelab-Apps (proxkube app …): Katalog mit RAM-Prüfung, fertige Pakete aus Add-ons und Apps, eigene Container
    /// aus einem Image oder einer docker-compose.yml. Jede App bekommt Speicher, Login, Adresse und einen Uptime-Kuma-Monitor.
    /// </summary>
    public sealed class AppsPage : ActionPage
    {
        protected override bool TwoColumns => false;

        public class AppInfo
        {
            public string Name = "", Label = "", Description = "", Category = "", Login = "", Note = "", Web = "", Pods = "", Url = "";
            public long MemMiB;
            public int WebPort;
            public bool Installed, Ready, Addon, Custom;
        }

        public class BundleInfo
        {
            public string Name = "", Label = "", Description = "";
            public List<string> Items = new();
        }

        List<AppInfo> _apps;
        List<BundleInfo> _bundles = new();
        long _freeMiB = -1;
        bool _loading, _visible;
        string _error;

        readonly StackPanel _bundleList = new() { Spacing = 8 };
        readonly StackPanel _appList = new() { Spacing = 4 };
        readonly TextBlock _info = new() { Style = Ui.St("HintText"), TextWrapping = TextWrapping.Wrap };

        // eigener Container
        readonly TextBox _cName = Ui.Input("Name", "", "z. B. whoami", 180);
        readonly TextBox _cImage = Ui.Input("Image", "", "z. B. traefik/whoami:latest", 300);
        readonly TextBox _cPort = Ui.Input("Port", "", "80", 90);
        readonly TextBox _cVolumes = Ui.Input("Volumes (Pfad=Größe, mit Komma)", "", "/data=5Gi", 300);
        readonly TextBox _cEnv = new() { Header = "Umgebungsvariablen (eine je Zeile, NAME=Wert)", AcceptsReturn = true, Height = 90, Width = 480, HorizontalAlignment = HorizontalAlignment.Left };
        // docker-compose
        readonly TextBox _yName = Ui.Input("Name", "", "z. B. meine-app", 180);
        readonly TextBox _ySize = Ui.Input("Größe je Volume", "5Gi", "", 120);
        readonly TextBox _yText = new()
        {
            Header = "docker-compose.yml (einfügen oder Datei wählen)", AcceptsReturn = true, Height = 200, Width = 560, HorizontalAlignment = HorizontalAlignment.Left,
            FontFamily = new Microsoft.UI.Xaml.Media.FontFamily("Cascadia Mono, Consolas"), FontSize = 12, TextWrapping = TextWrapping.NoWrap,
        };

        public AppsPage() : base("Apps", "Beliebte Homelab-Apps mit einem Klick – mit Speicher, Login, Adresse und Überwachung. Dazu fertige Pakete und eigene Container.")
        {
            var reload = Ui.Btn("Aktualisieren", "", (_, _) => Load());
            Add(Ui.Card("Pakete", "Fertige Zusammenstellungen – ein Klick installiert alle noch fehlenden Teile in der richtigen Reihenfolge.", _bundleList));
            Add(Ui.Card("App-Katalog", null, Ui.Inline(reload), _info, _appList));

            var deploy = Ui.Btn("Bereitstellen", "", (_, _) => DeployImage(), accent: true);
            Add(Ui.Card("Eigener Container",
                "Ein Docker-Image als Deployment mit Service, Volumes und – wenn eine Domain eingerichtet ist – eigener Adresse <name>.<domain>.",
                Ui.Inline(_cName, _cImage, _cPort), _cVolumes, _cEnv, deploy));

            var pick = Ui.Btn("Datei wählen …", "", (_, _) => PickCompose());
            var deployY = Ui.Btn("Bereitstellen", "", (_, _) => DeployCompose(), accent: true);
            Add(Ui.Card("Aus docker-compose.yml",
                "Jeder Dienst wird ein Deployment mit Service gleichen Namens (Dienste finden sich also wie gewohnt), jedes Volume ein Kubernetes-Volume. " +
                "Nicht übertragbar sind build:, einzelne Datei-Einbindungen und der Docker-Socket – proxkube meldet sie vor dem Start.",
                Ui.Inline(_yName, _ySize, pick), _yText, deployY));

            AppState.BusyChanged += () => { if (_visible) Render(); };
            ClusterWatch.Changed += () => { if (_visible && _apps == null) Render(); };
        }

        public override void Shown()
        {
            base.Shown();
            _visible = true;
            if (_apps == null) Load();
            else Render();
            if (AddonGraph.Cached == null && Pk.EngineOk) _ = Task.Run(AddonGraph.Load);
        }

        public override void Hidden()
        {
            base.Hidden();
            _visible = false;
        }

        // ── Daten ───────────────────────────────────────────────────────────────

        async void Load()
        {
            if (_loading || !Pk.EngineOk) return;
            _loading = true;
            _error = null;
            Render();
            var (code, json) = await Task.Run(() => Pk.RunQuick(Demo.On ? "app-catalog" : "app list --json", 90000));
            _loading = false;
            var start = json.IndexOf('{');
            if (code != 0 || start < 0)
            {
                _error = Remote.FirstLine(json) ?? "proxkube app list fehlgeschlagen";
                Render();
                return;
            }
            try
            {
                using var doc = JsonDocument.Parse(json.Substring(start));
                static string S(JsonElement e, string n) => e.TryGetProperty(n, out var x) && x.ValueKind == JsonValueKind.String ? x.GetString() ?? "" : "";
                static bool B(JsonElement e, string n) => e.TryGetProperty(n, out var x) && x.ValueKind == JsonValueKind.True;
                static long L(JsonElement e, string n) => e.TryGetProperty(n, out var x) && x.ValueKind == JsonValueKind.Number ? x.GetInt64() : 0;
                var apps = new List<AppInfo>();
                foreach (var a in doc.RootElement.GetProperty("apps").EnumerateArray())
                    apps.Add(new AppInfo
                    {
                        Name = S(a, "name"), Label = S(a, "label"), Description = Lang.FromEngine(S(a, "description")), Category = Lang.FromEngine(S(a, "category")),
                        Login = Lang.FromEngine(S(a, "login")), Note = Lang.FromEngine(S(a, "note")), Web = S(a, "web"), Pods = S(a, "pods"), Url = S(a, "url"),
                        MemMiB = L(a, "memMiB"), WebPort = (int)L(a, "webPort"),
                        Installed = B(a, "installed"), Ready = B(a, "ready"), Addon = B(a, "addon"), Custom = B(a, "custom"),
                    });
                var bundles = new List<BundleInfo>();
                foreach (var b in doc.RootElement.GetProperty("bundles").EnumerateArray())
                    bundles.Add(new BundleInfo
                    {
                        Name = S(b, "name"), Label = Lang.FromEngine(S(b, "label")), Description = Lang.FromEngine(S(b, "description")),
                        Items = b.GetProperty("items").EnumerateArray().Select(i => i.GetString() ?? "").ToList(),
                    });
                _apps = apps;
                _bundles = bundles;
                _freeMiB = doc.RootElement.TryGetProperty("freeMiB", out var f) ? f.GetInt64() : -1;
            }
            catch (Exception ex)
            {
                _error = ex.Message;
            }
            if (_visible) Render();
        }

        /// <summary>Freier Cluster-Speicher in MiB: von proxkube, sonst vom ClusterWatch (-1 = unbekannt).</summary>
        long FreeMiB => _freeMiB >= 0 ? _freeMiB : ClusterWatch.FreeBytes >= 0 ? ClusterWatch.FreeBytes / 1048576 : -1;

        /// <summary>Add-on aus dem Snapshot (für Pakete, die Add-ons enthalten).</summary>
        static AddonRow AddonOf(string name) => (AppState.Snapshot?.Addons ?? Pk.Catalog()).FirstOrDefault(a => a.Name == name);

        bool ItemInstalled(string item) =>
            _apps?.FirstOrDefault(a => a.Name == item) is { } app ? app.Installed : AddonOf(item)?.Installed == true;

        long ItemMemMiB(string item)
        {
            if (_apps?.FirstOrDefault(a => a.Name == item) is { } app) return app.MemMiB;
            return AddonGraph.Cached != null && AddonGraph.Cached.TryGetValue(item, out var info) ? info.MemMiB : 0;
        }

        string ItemLabel(string item) => _apps?.FirstOrDefault(a => a.Name == item)?.Label ?? AddonOf(item)?.Label ?? item;

        // ── Anzeige ─────────────────────────────────────────────────────────────

        void Render()
        {
            _bundleList.Children.Clear();
            _appList.Children.Clear();
            if (!Pk.EngineOk) { _info.Text = "proxkube.exe fehlt."; return; }
            if (_loading && _apps == null) { _info.Text = "Lade Katalog und Cluster-Status …"; return; }
            if (_apps == null) { _info.Text = "Katalog nicht geladen" + (_error != null ? ": " + _error : "."); return; }
            var free = FreeMiB;
            _info.Text = $"{_apps.Count(a => a.Installed)} von {_apps.Count} installiert" +
                         (free >= 0 ? $" · im Cluster frei: {free / 1024.0:0.0} GB RAM" : " · freier Speicher unbekannt (metrics-server fehlt)") +
                         (_error != null ? " · Fehler: " + _error : "") + (_loading ? " · aktualisiere …" : "");
            var busy = AppState.Main.Busy;
            foreach (var b in _bundles) _bundleList.Children.Add(BundleRow(b, busy));
            foreach (var grp in _apps.GroupBy(a => a.Custom ? "Eigene Container" : a.Category).OrderBy(g => g.Key == "Eigene Container" ? 1 : 0).ThenBy(g => g.Key))
            {
                _appList.Children.Add(new TextBlock { Text = grp.Key, FontWeight = FontWeights.SemiBold, Foreground = Res.Accent, Margin = new Thickness(0, 10, 0, 2) });
                foreach (var a in grp) _appList.Children.Add(AppRow(a, busy));
            }
        }

        /// <summary>„~0,9 GB RAM · passt / knapp / zu wenig frei“ (300 MB Reserve wie in proxkube).</summary>
        Border FitBadge(long needMiB, bool forBundle = false)
        {
            if (needMiB <= 0) return null;
            var need = needMiB / 1024.0;
            var text = $"~{need:0.0} GB RAM";
            Microsoft.UI.Xaml.Media.Brush brush = Res.Muted;
            var tip = "Geschätzter Speicherbedarf" + (forBundle ? " aller noch fehlenden Teile" : "") + ".";
            var free = FreeMiB;
            if (free >= 0)
            {
                var rest = (free - needMiB - 300) / 1024.0;
                (text, brush) = rest < 0 ? (text + " · zu wenig frei", Res.Err) : rest < 1 ? (text + " · knapp", Res.Warn) : (text + " · passt", Res.Ok);
                tip += $" Im Cluster frei: {free / 1024.0:0.0} GB." + (rest < 0 ? " proxkube bricht die Installation ab – VM vergrößern (Cluster → VM-Größe) oder etwas entfernen." : "");
            }
            var badge = new Border
            {
                CornerRadius = new CornerRadius(8), Padding = new Thickness(7, 1, 7, 2), BorderThickness = new Thickness(1), BorderBrush = brush,
                VerticalAlignment = VerticalAlignment.Center, Child = new TextBlock { Text = text, FontSize = 11, Foreground = brush },
            };
            ToolTipService.SetToolTip(badge, tip);
            return badge;
        }

        UIElement BundleRow(BundleInfo b, bool busy)
        {
            var missing = b.Items.Where(i => !ItemInstalled(i)).ToList();
            var g = new Grid { ColumnSpacing = 14, Padding = new Thickness(12, 10, 10, 10), CornerRadius = new CornerRadius(8),
                               Background = Res.Brush("LayerFillColorDefaultBrush", Windows.UI.Color.FromArgb(20, 255, 255, 255)) };
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });

            var icons = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 4, VerticalAlignment = VerticalAlignment.Center };
            foreach (var i in b.Items)
            {
                var t = AppIcons.Tile(i, 34);
                if (ItemInstalled(i)) t.Opacity = 0.55;
                ToolTipService.SetToolTip(t, ItemLabel(i) + (ItemInstalled(i) ? " (installiert)" : ""));
                icons.Children.Add(t);
            }
            g.Children.Add(icons);

            var text = new StackPanel { Spacing = 2 };
            var title = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8 };
            title.Children.Add(new TextBlock { Text = b.Label, FontWeight = FontWeights.SemiBold });
            if (missing.Count == 0) title.Children.Add(new TextBlock { Text = "vollständig", FontSize = 12, Foreground = Res.Ok, VerticalAlignment = VerticalAlignment.Bottom });
            else if (FitBadge(missing.Sum(ItemMemMiB), true) is { } badge) title.Children.Add(badge);
            text.Children.Add(title);
            text.Children.Add(new TextBlock { Text = b.Description, Style = Ui.St("HintText"), TextWrapping = TextWrapping.Wrap });
            text.Children.Add(new TextBlock { Text = string.Join(" · ", b.Items.Select(i => ItemLabel(i) + (ItemInstalled(i) ? " ✓" : ""))), FontSize = 12, Foreground = Res.TextSecondary });
            Grid.SetColumn(text, 1);
            g.Children.Add(text);

            var btn = Ui.Btn(missing.Count == b.Items.Count ? "Paket installieren" : "Fehlende installieren", "", (_, _) => InstallBundle(b, missing));
            btn.IsEnabled = !busy && missing.Count > 0;
            btn.VerticalAlignment = VerticalAlignment.Center;
            Grid.SetColumn(btn, 2);
            g.Children.Add(btn);
            return g;
        }

        UIElement AppRow(AppInfo a, bool busy)
        {
            var g = new Grid { ColumnSpacing = 12, Padding = new Thickness(10, 8, 6, 8), CornerRadius = new CornerRadius(6),
                               Background = Res.Brush("LayerFillColorDefaultBrush", Windows.UI.Color.FromArgb(20, 255, 255, 255)) };
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });

            var state = !a.Installed ? Res.Muted : a.Ready ? Res.Ok : Res.Warn;
            var logo = new Grid { Width = 40, Height = 40, VerticalAlignment = VerticalAlignment.Center };
            logo.Children.Add(AppIcons.Tile(a.Name, 36));
            if (a.Installed)
                logo.Children.Add(new Microsoft.UI.Xaml.Shapes.Ellipse
                {
                    Width = 11, Height = 11, Fill = state, HorizontalAlignment = HorizontalAlignment.Right, VerticalAlignment = VerticalAlignment.Bottom,
                });
            g.Children.Add(logo);

            var text = new StackPanel();
            var title = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8 };
            title.Children.Add(new TextBlock { Text = a.Label.Length > 0 ? a.Label : a.Name, FontWeight = FontWeights.SemiBold });
            var status = !a.Installed ? "" : a.Ready ? "läuft" : $"startet ({a.Pods})";
            if (status.Length > 0) title.Children.Add(new TextBlock { Text = status, FontSize = 12, Foreground = state, VerticalAlignment = VerticalAlignment.Bottom });
            if (a.Addon) title.Children.Add(new TextBlock { Text = "Add-on", FontSize = 12, Foreground = Res.Muted, VerticalAlignment = VerticalAlignment.Bottom });
            if (!a.Installed && FitBadge(a.MemMiB) is { } badge) title.Children.Add(badge);
            text.Children.Add(title);
            text.Children.Add(new TextBlock { Text = a.Description, Style = Ui.St("HintText"), TextWrapping = TextWrapping.Wrap });
            if (a.Installed && a.Url.Length > 0) text.Children.Add(new TextBlock { Text = a.Url, FontSize = 12, Foreground = Res.Accent });
            Grid.SetColumn(text, 1);
            g.Children.Add(text);

            var actions = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 4, VerticalAlignment = VerticalAlignment.Center };
            Button Icon(string glyph, string tip, Action click, bool enabled = true)
            {
                var b = new Button { Content = new FontIcon { Glyph = glyph, FontSize = 14 }, Padding = new Thickness(8, 6, 8, 6), IsEnabled = enabled };
                ToolTipService.SetToolTip(b, tip);
                b.Click += (_, _) => click();
                return b;
            }
            if (a.Installed)
            {
                if (a.Addon) actions.Children.Add(Icon("", "Auf der Seite Add-ons verwalten", () => AppState.Window?.Navigate("addons")));
                else
                {
                    if (a.Web.Length > 0) actions.Children.Add(Ui.Btn("Öffnen", "", (_, _) => Open(a), tip: "Im Browser öffnen (über eine Portweiterleitung, auch ohne Domain)"));
                    if (a.Url.Length > 0) actions.Children.Add(Icon("", "Über die Domain öffnen: " + a.Url, () => Tools.OpenUrl(a.Url)));
                    if (a.Login.Length > 0) actions.Children.Add(Icon("", "Anmeldedaten anzeigen", () => ShowLogin(a)));
                    actions.Children.Add(Icon("", "Neu ausrollen (Images aktualisieren, Daten bleiben)", () => Reinstall(a), !busy));
                    actions.Children.Add(Icon("", "Entfernen", () => Remove(a), !busy));
                }
            }
            else
            {
                var b = Ui.Btn("Installieren", "", (_, _) => Install(a));
                b.IsEnabled = !busy;
                actions.Children.Add(b);
            }
            Grid.SetColumn(actions, 2);
            g.Children.Add(actions);
            return g;
        }

        // ── Aktionen ────────────────────────────────────────────────────────────

        void Done(bool ok) => Load();

        async void Install(AppInfo a)
        {
            var msg = new StringBuilder($"{a.Label} installieren?\n\n{a.Description}");
            if (a.MemMiB > 0) msg.Append($"\n\nSpeicherbedarf: ca. {a.MemMiB / 1024.0:0.0} GB RAM" + (FreeMiB >= 0 ? $" (frei: {FreeMiB / 1024.0:0.0} GB)." : "."));
            if (a.Note.Length > 0) msg.Append("\n\nHinweis: " + a.Note);
            if (a.Login.Length > 0 && !a.Login.Contains('{')) msg.Append("\n\nAnmeldung: " + a.Login);
            msg.Append("\n\nDas erste Herunterladen der Images kann einige Minuten dauern.");
            if (!await Confirm($"{a.Label} installieren", msg.ToString(), "Installieren")) return;
            RunSteps($"{a.Label} installieren", new List<Step> { Pk.JobStep($"{a.Label} installieren", "app", $"app install {a.Name}") }, ok =>
            {
                Done(ok);
                if (ok && a.Login.Contains('{')) ShowLogin(a);
            });
        }

        async void InstallBundle(BundleInfo b, List<string> missing)
        {
            var need = missing.Sum(ItemMemMiB);
            var msg = $"Paket „{b.Label}“: es werden installiert\n\n" + string.Join("\n", missing.Select(i => "• " + ItemLabel(i) + (ItemMemMiB(i) > 0 ? $" (~{ItemMemMiB(i) / 1024.0:0.0} GB)" : ""))) +
                      (need > 0 ? $"\n\nZusammen ca. {need / 1024.0:0.0} GB RAM" + (FreeMiB >= 0 ? $", frei: {FreeMiB / 1024.0:0.0} GB." : ".") : "") +
                      "\n\nJedes Teil prüft vor der Installation selbst, ob der Speicher noch reicht; reicht er nicht, stoppt das Paket dort.";
            if (FreeMiB >= 0 && need + 300 > FreeMiB)
                msg += "\n\nAchtung: Nach der Schätzung passt das Paket nicht ganz – die letzten Teile werden vermutlich abgelehnt.";
            if (!await Confirm($"Paket {b.Label}", msg, "Installieren")) return;
            var steps = missing.Select(i => Pk.JobStep($"{ItemLabel(i)} installieren", "app", $"app install {i}")).ToList();
            RunSteps($"Paket {b.Label}", steps, ok => { AppState.RefreshSnapshot(); Done(ok); });
        }

        async void Reinstall(AppInfo a)
        {
            if (!await Confirm($"{a.Label} neu ausrollen", $"{a.Label} mit den aktuellen Images neu starten? Daten und Anmeldedaten bleiben erhalten.", "Neu ausrollen")) return;
            var steps = new List<Step>
            {
                new($"{a.Label}: Images neu laden", async (log, ct) =>
                {
                    var (code, outp) = await Task.Run(() => WebUi.Run("rollout", "restart", "deployment", "-n", a.Name, "-l", "proxkube.io/app=" + a.Name), ct);
                    foreach (var l in outp.Split('\n', StringSplitOptions.RemoveEmptyEntries)) log(l);
                    if (code != 0) throw new InvalidOperationException("kubectl rollout restart fehlgeschlagen");
                }),
            };
            if (!a.Custom) steps.Add(Pk.JobStep($"{a.Label} abgleichen", "app", $"app install {a.Name}"));
            RunSteps($"{a.Label} neu ausrollen", steps, Done);
        }

        async void Remove(AppInfo a)
        {
            var keep = new CheckBox { Content = "Daten behalten (Volumes und Anmeldedaten bleiben, eine spätere Installation übernimmt sie)", IsChecked = true };
            var dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme,
                Title = $"{a.Label} entfernen",
                Content = new StackPanel
                {
                    Spacing = 12,
                    Children =
                    {
                        new TextBlock { Text = $"{a.Label} aus dem Cluster entfernen?", TextWrapping = TextWrapping.Wrap },
                        keep,
                        Ui.Hint("Ohne Häkchen wird der Namespace mit allen Daten gelöscht – das lässt sich nicht rückgängig machen."),
                    },
                },
                PrimaryButtonText = "Entfernen",
                CloseButtonText = "Abbrechen",
                XamlRoot = XamlRoot,
            };
            if (await dlg.ShowAsync() != ContentDialogResult.Primary) return;
            var keepData = keep.IsChecked == true;
            if (!keepData && !await Confirm("Wirklich alle Daten löschen?", $"Alle Daten von {a.Label} werden gelöscht. Zur Bestätigung den Namen eintippen.", "Löschen", a.Name)) return;
            RunSteps($"{a.Label} entfernen", new List<Step> { Pk.JobStep($"{a.Label} entfernen", "app", $"app remove {a.Name}" + (keepData ? " --keep-data" : "")) }, Done);
        }

        async void Open(AppInfo a)
        {
            AppState.Toast($"{a.Label}: Verbindung wird aufgebaut …", InfoBarSeverity.Informational);
            try
            {
                var url = await Task.Run(() => WebUi.StartService(a.Name, a.Web, a.WebPort));
                Tools.OpenUrl(url);
                AppState.Toast($"{a.Label} geöffnet: {url} (läuft, solange die App offen ist)", InfoBarSeverity.Success);
            }
            catch (Exception ex)
            {
                AppState.Toast($"{a.Label} ließ sich nicht öffnen: {ex.Message}", InfoBarSeverity.Error);
            }
        }

        async void ShowLogin(AppInfo a)
        {
            var (code, json) = await Task.Run(() => Pk.RunQuick($"app login {a.Name} --json", 60000));
            string text = a.Login, user = "", password = "";
            var start = json.IndexOf('{');
            if (code == 0 && start >= 0)
            {
                try
                {
                    using var doc = JsonDocument.Parse(json.Substring(start));
                    text = Lang.FromEngine(HetznerApi.S(doc.RootElement, "login"));
                    user = HetznerApi.S(doc.RootElement, "user");
                    password = HetznerApi.S(doc.RootElement, "password");
                }
                catch (JsonException) { }
            }
            var body = new StackPanel { Spacing = 14, Width = 420 };
            if (password.Length > 0)
            {
                body.Children.Add(Rows.Credential(a.Label, "Benutzer", user, false));
                body.Children.Add(Rows.Credential(a.Label, "Passwort", password, true));
                body.Children.Add(Ui.Hint("Du findest beides jederzeit über das Schlüssel-Symbol der App wieder."));
            }
            else if (code != 0 && a.Login.Contains('{')) body.Children.Add(Rows.Error("Die Zugangsdaten ließen sich nicht lesen. Versuche es gleich noch einmal über das Schlüssel-Symbol der App."));
            else body.Children.Add(new TextBlock { Text = text, TextWrapping = TextWrapping.Wrap, IsTextSelectionEnabled = true });
            var head = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 12, Children = { AppIcons.Tile(a.Name, 36), new TextBlock { Text = a.Label, VerticalAlignment = VerticalAlignment.Center } } };
            var dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme, Title = head, Content = body, XamlRoot = XamlRoot,
                PrimaryButtonText = a.Web.Length > 0 ? "Öffnen" : "", CloseButtonText = "Schließen", DefaultButton = ContentDialogButton.Primary,
            };
            try { if (await dlg.ShowAsync() == ContentDialogResult.Primary) Open(a); }
            catch (Exception ex) { App.Log("Anmeldung", ex); }   // es ist schon ein Dialog offen
        }

        /// <summary>Für die proxkube-Argumentzeile: Leerzeichen, Anführungszeichen und Backslashes maskieren.</summary>
        static string Arg(string s)
        {
            var sb = new StringBuilder();
            foreach (var ch in s)
            {
                if (char.IsWhiteSpace(ch) || ch is '"' or '\'' or '\\') sb.Append('\\');
                sb.Append(ch);
            }
            return sb.Length > 0 ? sb.ToString() : "\"\"";
        }

        static string Sanitize(string s) =>
            new string(s.Trim().ToLowerInvariant().Select(c => char.IsAsciiLetterOrDigit(c) ? c : '-').ToArray()).Trim('-');

        async void DeployImage()
        {
            var name = Sanitize(_cName.Text);
            var image = _cImage.Text.Trim();
            if (name.Length == 0 || image.Length == 0) { AppState.Toast("Name und Image angeben.", InfoBarSeverity.Warning); return; }
            var args = new StringBuilder($"app deploy --name {Arg(name)} --image {Arg(image)}");
            foreach (var p in _cPort.Text.Split(',', StringSplitOptions.RemoveEmptyEntries | StringSplitOptions.TrimEntries))
            {
                if (!int.TryParse(p, out _)) { AppState.Toast($"Port „{p}“ ist keine Zahl.", InfoBarSeverity.Warning); return; }
                args.Append(" --port ").Append(p);
            }
            foreach (var v in _cVolumes.Text.Split(',', StringSplitOptions.RemoveEmptyEntries | StringSplitOptions.TrimEntries))
                args.Append(" --volume ").Append(Arg(v));
            foreach (var e in _cEnv.Text.Split('\n', StringSplitOptions.RemoveEmptyEntries | StringSplitOptions.TrimEntries))
            {
                if (!e.Contains('=')) { AppState.Toast($"Zeile „{e}“: erwartet NAME=Wert.", InfoBarSeverity.Warning); return; }
                args.Append(" --env ").Append(Arg(e));
            }
            if (args.ToString().Contains('!')) { AppState.Toast("Werte dürfen kein ! enthalten.", InfoBarSeverity.Warning); return; }
            if (!await Confirm("Container bereitstellen", $"„{image}“ als App „{name}“ bereitstellen?", "Bereitstellen")) return;
            RunSteps($"{name} bereitstellen", new List<Step> { Pk.JobStep($"{name} bereitstellen", "app", args.ToString()) }, Done);
        }

        async void PickCompose()
        {
            var picker = new Windows.Storage.Pickers.FileOpenPicker();
            picker.FileTypeFilter.Add(".yml");
            picker.FileTypeFilter.Add(".yaml");
            WinRT.Interop.InitializeWithWindow.Initialize(picker, WinRT.Interop.WindowNative.GetWindowHandle(AppState.Window));
            var file = await picker.PickSingleFileAsync();
            if (file == null) return;
            _yText.Text = await File.ReadAllTextAsync(file.Path);
            if (_yName.Text.Trim().Length == 0)
                _yName.Text = Sanitize(Path.GetFileName(Path.GetDirectoryName(file.Path) ?? "") ?? "");
        }

        async void DeployCompose()
        {
            var name = Sanitize(_yName.Text);
            if (name.Length == 0 || _yText.Text.Trim().Length == 0) { AppState.Toast("Name und docker-compose.yml angeben.", InfoBarSeverity.Warning); return; }
            var dir = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "ProxkubeDesktop", "compose");
            Directory.CreateDirectory(dir);
            var file = Path.Combine(dir, name + ".yml");
            await File.WriteAllTextAsync(file, _yText.Text.Replace("\r\n", "\n"));
            var size = _ySize.Text.Trim();
            if (!await Confirm("docker-compose bereitstellen", $"Die Dienste aus der docker-compose.yml als App „{name}“ bereitstellen?\n\n" +
                    "Hinweise zu Dingen, die nicht übertragen werden, erscheinen in der Ausgabe.", "Bereitstellen")) return;
            var args = $"app deploy --name {Arg(name)} --compose {Arg(file)}" + (size.Length > 0 ? " --size " + Arg(size) : "");
            RunSteps($"{name} bereitstellen", new List<Step> { Pk.JobStep($"{name} bereitstellen", "app", args) }, Done);
        }
    }
}
