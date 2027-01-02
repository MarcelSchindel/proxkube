using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>Alle Add-ons mit Status; installieren, aktualisieren, entfernen, freigeben (public/tailnet), Logs.</summary>
    public sealed class AddonsPage : ActionPage
    {
        protected override bool TwoColumns => false;

        /// <summary>Add-ons mit Log-Selektor in proxkube (internal/cluster/logs).</summary>
        public static readonly HashSet<string> WithLogs = new()
        {
            "metallb", "traefik", "cert-manager", "external-dns", "argocd", "longhorn", "vaultwarden", "headlamp", "monitoring", "loki",
            "falco", "authentik", "velero", "uptime-kuma", "alertmanager", "tailscale", "kyverno", "harbor", "vault", "external-secrets",
            "gitea", "woodpecker", "renovate", "flux", "mobile",
        };

        readonly StackPanel _list = new() { Spacing = 4 };
        readonly TextBox _search = new() { PlaceholderText = "Suchen …", Width = 200 };
        readonly ComboBox _show = Ui.Combo(null, new[] { "Alle", "Installiert", "Nicht installiert" }, 0, 170);
        readonly TextBlock _info = new() { Style = Ui.St("HintText") };

        public AddonsPage() : base("Add-ons", "29 Add-ons – Ingress, DNS, TLS und Login über Authentik werden automatisch eingerichtet.")
        {
            _search.TextChanged += (_, _) => Render();
            _show.SelectionChanged += (_, _) => Render();
            var refresh = Ui.Btn("Aktualisieren", "", (_, _) => AppState.RefreshSnapshot());
            Add(Ui.Card(null, null, Ui.Inline(_search, _show, refresh), _info, _list));
            Add(Ui.Card("Letzte Add-on-Aktion", "Add-on-Aktionen laufen im Hintergrund weiter, auch wenn die App geschlossen wird.",
                Act("Ausgabe anzeigen", "", () => RunSteps("Add-on (Ausgabe)", new List<Step> { Pk.JobAttachStep("Add-on (Ausgabe)", "addon") }, refreshAfter: false))));
            AppState.SnapshotChanged += Render;
            AppState.BusyChanged += Render;
            ClusterWatch.Changed += () => { if (_visible) Render(); };
        }

        bool _visible;

        public override void Hidden()
        {
            base.Hidden();
            _visible = false;
        }

        public override void Shown()
        {
            base.Shown();
            _visible = true;
            if (AppState.Snapshot == null && Pk.EngineOk) AppState.RefreshSnapshot();
            Render();
            LoadMemoryEstimates();
        }

        void Render()
        {
            _list.Children.Clear();
            var s = AppState.Snapshot;
            var rows = s?.Addons ?? Pk.Catalog();
            if (AppState.Refreshing) _info.Text = "Lade Add-on-Status …";
            else if (s == null) _info.Text = "Noch kein Status geladen.";
            else if (!s.AddonsOk) _info.Text = "Status unbekannt – der Cluster ist nicht erreichbar oder noch nicht installiert.";
            else _info.Text = $"{rows.Count(r => r.Installed)} von {rows.Count} installiert · Stand {AppState.SnapshotTime:HH:mm:ss}";

            var q = _search.Text.Trim();
            IEnumerable<AddonRow> view = rows;
            if (_show.SelectedIndex == 1) view = view.Where(r => r.Installed);
            if (_show.SelectedIndex == 2) view = view.Where(r => !r.Installed);
            if (q.Length > 0) view = view.Where(r => r.Name.Contains(q, StringComparison.OrdinalIgnoreCase) || r.Label.Contains(q, StringComparison.OrdinalIgnoreCase) || r.Description.Contains(q, StringComparison.OrdinalIgnoreCase));

            var busy = AppState.Main.Busy;
            foreach (var grp in view.GroupBy(r => r.Category).OrderBy(g => g.Min(r => r.Order)))
            {
                _list.Children.Add(new TextBlock { Text = grp.Key, FontWeight = FontWeights.SemiBold, Foreground = Res.Accent, Margin = new Thickness(0, 10, 0, 2) });
                foreach (var r in grp.OrderBy(r => r.Order).ThenBy(r => r.Name))
                    _list.Children.Add(RowFor(r, busy));
            }
        }

        UIElement RowFor(AddonRow r, bool busy)
        {
            var g = new Grid { ColumnSpacing = 12, Padding = new Thickness(10, 8, 6, 8), CornerRadius = new CornerRadius(6),
                               Background = Res.Brush("LayerFillColorDefaultBrush", Windows.UI.Color.FromArgb(20, 255, 255, 255)) };
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            // Logo mit Statuspunkt unten rechts
            var logo = new Grid { Width = 36, Height = 36, VerticalAlignment = VerticalAlignment.Center };
            logo.Children.Add(AppIcons.Tile(r.Name, 32));
            logo.Children.Add(new Microsoft.UI.Xaml.Shapes.Ellipse
            {
                Width = 11, Height = 11, Fill = r.StateBrush, StrokeThickness = 2, Stroke = Res.Brush("CardBackgroundFillColorDefaultBrush", Windows.UI.Color.FromArgb(255, 32, 32, 32)),
                HorizontalAlignment = HorizontalAlignment.Right, VerticalAlignment = VerticalAlignment.Bottom,
            });
            g.Children.Add(logo);

            var text = new StackPanel();
            var title = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8 };
            title.Children.Add(new TextBlock { Text = r.Label, FontWeight = FontWeights.SemiBold });
            title.Children.Add(new TextBlock { Text = r.StatusText, FontSize = 12, Foreground = r.StateBrush, VerticalAlignment = VerticalAlignment.Bottom });
            if (!r.Installed && MemoryBadge(r) is { } badge) title.Children.Add(badge);
            var upd = HealthPage.Updates?.FirstOrDefault(u => u.addon == r.Name && u.outdated);
            if (r.Installed && upd is { } u && u.addon != null)
            {
                var ub = new Border
                {
                    CornerRadius = new CornerRadius(8), Padding = new Thickness(7, 1, 7, 2), BorderThickness = new Thickness(1), BorderBrush = Res.Warn,
                    VerticalAlignment = VerticalAlignment.Bottom,
                    Child = new TextBlock { Text = $"Update {u.installed} → {u.latest}", FontSize = 11, Foreground = Res.Warn },
                };
                ToolTipService.SetToolTip(ub, "Neuere Chart-Version verfügbar – mit dem Aktualisieren-Knopf rechts (mit Snapshot-Schutz).");
                title.Children.Add(ub);
            }
            text.Children.Add(title);
            text.Children.Add(new TextBlock { Text = r.Sub, Style = Ui.St("HintText"), TextTrimming = TextTrimming.CharacterEllipsis, TextWrapping = TextWrapping.NoWrap });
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
            if (r.Installed)
            {
                if (WebUi.HasUi(r.Name))
                {
                    var open = Ui.Btn("Öffnen", "\uE8A7", (_, _) => OpenUi(r), tip: "Oberfläche im Browser öffnen (über eine Portweiterleitung, auch ohne Domain)");
                    actions.Children.Add(open);
                }
                if (r.Url.Length > 0) actions.Children.Add(Icon("\uE774", "Über die Domain öffnen: " + r.Url, () => Tools.OpenUrl(r.Url)));
                if (r.Name == "uptime-kuma")
                    actions.Children.Add(Icon("\uE9D9", "Monitore abgleichen: für jedes installierte Add-on einen Monitor anlegen (vorhandene bleiben)",
                        () => Run("Uptime Kuma: Monitore abgleichen", "uptime-kuma-sync", refreshAfter: false), !busy));
                if (r.Name == "mobile") { actions.Children.Add(Icon("\uED14", "QR-Code fürs iPhone", () => MobileQr.Show(XamlRoot))); actions.Children.Add(Icon("\uE943", "Status-API für andere Programme", () => StatusApi.Show(XamlRoot))); }
                if (WithLogs.Contains(r.Name)) actions.Children.Add(Icon("", "Logs", () => AppState.Window?.Navigate("logs", r.Name)));
                if (r.Exposable)
                {
                    var b = Icon("", "Freigabe: öffentlich oder nur im Tailnet", () => { }, !busy);
                    var fly = new MenuFlyout();
                    var pub = new MenuFlyoutItem { Text = "Öffentlich (Internet)" };
                    pub.Click += (_, _) => Expose(r, "public");
                    var tn = new MenuFlyoutItem { Text = "Nur Tailnet" };
                    tn.Click += (_, _) => Expose(r, "tailnet");
                    fly.Items.Add(pub);
                    fly.Items.Add(tn);
                    b.Flyout = fly;
                    actions.Children.Add(b);
                }
                actions.Children.Add(Icon("\uE70F", "Helm-Werte ansehen und eigene Werte setzen", () => AddonValuesDialog.Show(XamlRoot, r, () => ApplyValues(r)), !busy));
                actions.Children.Add(Icon("", "Aktualisieren (helm upgrade)", () => Upgrade(r), !busy));
                actions.Children.Add(Icon("", "Entfernen", () => Remove(r), !busy));
            }
            else if (r.Status != "n/a")
            {
                var b = Ui.Btn("Installieren", "", (_, _) => Install(r));
                b.IsEnabled = !busy;
                // Hubble gehört zu Cilium – mit einem anderen Netzwerk-Plugin gibt es nichts zu installieren
                if (r.Name == "hubble-ui" && !UsesCilium())
                {
                    b.IsEnabled = false;
                    ToolTipService.SetToolTip(b, "Nur mit dem Netzwerk-Plugin Cilium (CNI_PLUGIN=\"cilium\") – dein Cluster nutzt " + Cni());
                }
                actions.Children.Add(Icon("\uE70F", "Helm-Werte ansehen und eigene Werte für die Installation setzen", () => AddonValuesDialog.Show(XamlRoot, r, null), !busy));
                actions.Children.Add(b);
            }
            Grid.SetColumn(actions, 2);
            g.Children.Add(actions);
            return g;
        }

        async void LoadMemoryEstimates()
        {
            if (AddonGraph.Cached != null || !Pk.EngineOk) return;
            await Task.Run(AddonGraph.Load);
            if (_visible) Render();
        }

        /// <summary>„~1,5 GB RAM · passt / knapp / zu wenig frei“ – Schätzung aus proxkube, freier Speicher vom ClusterWatch.</summary>
        static UIElement MemoryBadge(AddonRow r)
        {
            var graph = AddonGraph.Cached;
            if (graph == null || !graph.TryGetValue(r.Name, out var info) || info.MemMiB <= 0) return null;
            var need = info.MemMiB / 1024.0;
            var text = $"~{need:0.0} GB RAM";
            var free = ClusterWatch.FreeBytes;
            Microsoft.UI.Xaml.Media.Brush brush = Res.Muted;
            string tip = "Geschätzter Speicherbedarf (alle Pods zusammen). Freien Speicher misst der metrics-server – ohne ihn keine Bewertung.";
            if (free >= 0)
            {
                var freeGb = free / 1073741824.0;
                var rest = freeGb - need - 0.3;   // 300 MB Reserve wie in der proxkube-Prüfung
                (text, brush) = rest < 0 ? (text + " · zu wenig frei", Res.Err) : rest < 1 ? (text + " · knapp", Res.Warn) : (text + " · passt", Res.Ok);
                tip = $"Bedarf ca. {need:0.0} GB, im Cluster frei: {freeGb:0.0} GB." + (rest < 0 ? " proxkube bricht die Installation ab – VM vergrößern oder ein anderes Add-on entfernen." : "");
            }
            var badge = new Border
            {
                CornerRadius = new CornerRadius(8), Padding = new Thickness(7, 1, 7, 2), BorderThickness = new Thickness(1), BorderBrush = brush,
                VerticalAlignment = VerticalAlignment.Bottom,
                Child = new TextBlock { Text = text, FontSize = 11, Foreground = brush },
            };
            ToolTipService.SetToolTip(badge, tip);
            return badge;
        }

        static string Cni()
        {
            var env = AppState.Snapshot?.Env;
            return env != null && env.TryGetValue("CNI_PLUGIN", out var c) && c.Length > 0 ? c.ToLowerInvariant() : "flannel";
        }

        static bool UsesCilium() => Cni() == "cilium";

        async void OpenUi(AddonRow r)
        {
            AppState.Toast($"{r.Label}: Verbindung wird aufgebaut …", InfoBarSeverity.Informational);
            try
            {
                var url = await Task.Run(() => WebUi.Start(r.Name, r.Namespace));
                Tools.OpenUrl(url);
                if (r.Name == "headlamp")
                {
                    var token = await Task.Run(WebUi.HeadlampToken);
                    if (token != null)
                    {
                        var dp = new Windows.ApplicationModel.DataTransfer.DataPackage();
                        dp.SetText(token);
                        Windows.ApplicationModel.DataTransfer.Clipboard.SetContent(dp);
                        AppState.Toast($"Headlamp geöffnet ({url}). Login-Token ist in der Zwischenablage – im Browser bei „Token“ einfügen.", InfoBarSeverity.Success);
                        return;
                    }
                }
                AppState.Toast($"{r.Label} geöffnet: {url} (läuft, solange die App offen ist)", InfoBarSeverity.Success);
            }
            catch (Exception ex)
            {
                AppState.Toast($"{r.Label} ließ sich nicht öffnen: {ex.Message}", InfoBarSeverity.Error);
            }
        }

        /// <summary>
        /// Was dem Add-on zwingend fehlt, als Text; leer, wenn nichts fehlt. Wird vor dem Snapshot gefragt: Sonst liefe der
        /// erst durch und die Installation bräche danach sofort ab.
        /// </summary>
        static async Task<(string text, string key)> Missing(AddonRow r)
        {
            try
            {
                var (code, text) = await Task.Run(() => Pk.RunQuick($"addon check {r.Name} --json", 60000));
                var start = text.IndexOf('[');
                if (code != 0 || start < 0) return ("", null);   // die Installation meldet es dann selbst
                using var doc = System.Text.Json.JsonDocument.Parse(text[start..]);
                var lines = new List<string>();
                string first = null;   // Einstellung, zu der der Knopf im Hinweis führt
                foreach (var n in doc.RootElement.EnumerateArray().Where(n => HetznerApi.B(n, "required")))
                {
                    var label = HetznerApi.S(n, "label");
                    foreach (System.Text.RegularExpressions.Match m in System.Text.RegularExpressions.Regex.Matches(label, @"(addon|env): (\S+)"))
                    {
                        var key = m.Groups[2].Value;
                        if (m.Groups[1].Value == "env") first ??= key;
                        lines.Add("• " + (m.Groups[1].Value == "addon"
                            ? Lang.T($"Add-on „{Pk.Catalog().FirstOrDefault(a => a.Name == key)?.Label ?? key}“")
                            : Lang.T($"Einstellung „{(!Lang.En && ConfigLabelsDe.Map.TryGetValue(key, out var l) ? l.Label : key)}“")));
                    }
                    lines.Add("   " + Lang.FromEngine(HetznerApi.S(n, "reason")));
                }
                return (string.Join("\n", lines), first);
            }
            catch (Exception ex) { App.Log("Add-on prüfen", ex); return ("", null); }
        }

        async void Install(AddonRow r)
        {
            var (missing, key) = await Missing(r);
            if (missing.Length > 0)
            {
                if (await Ui.Info(XamlRoot, $"{r.Label} braucht noch etwas", Lang.T("Das fehlt noch:") + "\n\n" + missing, key == null ? "" : "Zur Konfiguration")) AppState.Window?.Navigate("config", key);
                return;
            }
            var snap = await ConfirmWithSnapshot($"{r.Label} installieren", $"{r.Label} ({r.Description}) im Cluster installieren?", "Installieren", r.Name);
            if (snap == null) return;
            RunSteps($"{r.Label} installieren", WithSnapshot(snap, Pk.JobStep($"{r.Label} installieren", "addon", $"addon install {r.Name}")),
                ok =>
                {
                    if (!ok) OfferRollback(snap, $"Die Installation von {r.Label}");
                    else if (r.Name == "mobile") MobileQr.Show(XamlRoot);
                });
        }

        /// <summary>Neu installieren (helm upgrade --install) mit allen erzeugten und den eigenen Werten.</summary>
        async void ApplyValues(AddonRow r)
        {
            var snap = await ConfirmWithSnapshot($"{r.Label}: Werte anwenden",
                $"{r.Label} mit den gespeicherten Werten neu ausrollen (helm upgrade --install)? Pods können dabei neu starten.", "Anwenden", r.Name);
            if (snap == null) return;
            RunSteps($"{r.Label}: Werte anwenden", WithSnapshot(snap, Pk.JobStep($"{r.Label}: Werte anwenden", "addon", $"addon install {r.Name}")),
                ok => { if (!ok) OfferRollback(snap, $"Das Anwenden der Werte für {r.Label}"); });
        }

        async void Upgrade(AddonRow r)
        {
            var snap = await ConfirmWithSnapshot($"{r.Label} aktualisieren", $"{r.Label} auf die aktuelle Chart-Version bringen (helm upgrade)?", "Aktualisieren", r.Name);
            if (snap == null) return;
            RunSteps($"{r.Label} aktualisieren", WithSnapshot(snap, Pk.JobStep($"{r.Label} aktualisieren", "addon", $"addon upgrade {r.Name}")),
                ok => { if (!ok) OfferRollback(snap, $"Das Upgrade von {r.Label}"); });
        }

        async void Remove(AddonRow r)
        {
            var msg = $"{r.Label} aus dem Cluster entfernen?" + (r.Dangerous ? "\n\nAchtung: Dabei können gespeicherte Daten (Volumes, Datenbanken) verloren gehen." : "");
            if (!await Confirm($"{r.Label} entfernen", msg, "Entfernen", r.Dangerous ? r.Name : null)) return;
            // proxkube fragt bei manchen Add-ons auf der Konsole nach "yes" – bestätigt wurde schon oben
            RunSteps($"{r.Label} entfernen", new List<Step> { Pk.JobStep($"{r.Label} entfernen", "addon", $"addon remove {r.Name}", "yes") });
        }

        void Expose(AddonRow r, string mode)
        {
            Run($"{r.Label}: Freigabe {(mode == "public" ? "öffentlich" : "Tailnet")}", $"addon expose {r.Name} {mode}");
        }
    }
}
