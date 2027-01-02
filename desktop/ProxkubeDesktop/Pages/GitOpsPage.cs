using System.Text.Json;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using ProxkubeDesktop.Core;
using static ProxkubeDesktop.Core.Rows;

namespace ProxkubeDesktop.Pages
{
    /// <summary>
    /// GitOps mit Argo CD oder Flux: erst eine Vorschau, dann zwei klar getrennte Gruppen – was Git folgt und was nur
    /// verglichen wird – und ein Schalter, der alles wieder trennt, ohne dass eine App verschwindet.
    /// </summary>
    public sealed class GitOpsPage : ActionPage
    {
        protected override bool TwoColumns => false;

        readonly StackPanel _missing = new() { Spacing = 8 }, _plan = new() { Spacing = 14 }, _apps = new(), _base = new(), _outside = new();
        readonly TextBlock _state = new() { TextWrapping = TextWrapping.Wrap };
        readonly ComboBox _tool = Ui.Combo("Womit?", new[] { "Argo CD – mit eigener Oberfläche im Browser", "Flux – schlank, ohne Oberfläche" }, 0, 360);
        readonly Border _missingCard, _howCard, _planCard, _stateCard, _appsCard, _baseCard, _outsideCard;
        readonly Button _setup;
        bool _filling;

        public GitOpsPage() : base("GitOps", "Der Zustand deiner Apps steht in einem Git-Repository. Jede Änderung ist dort nachzulesen, und jeder frühere Stand lässt sich zurückholen.")
        {
            Add(_missingCard = Ui.Card("Voraussetzungen", "Gitea speichert die Dateien. Argo CD oder Flux hält den Cluster auf ihrem Stand, eines von beiden genügt.", _missing));
            Add(_howCard = Ui.Card("So arbeitet GitOps hier", null,
                Promise("\uE895", "Apps folgen Git von selbst", "Du änderst eine Datei, und wenige Minuten später läuft es so im Cluster. Was jemand von Hand verstellt, wird zurückgestellt."),
                Promise("\uE7B3", "Das Fundament wird nur verglichen", "Speicher, Netzwerk, Anmeldung und Gitea selbst kann Git nicht verändern. Ein Fehler dort legt also nichts lahm."),
                Promise("\uE72E", "Kein Passwort kommt nach Git", "Passwörter bleiben im Cluster. Ein Add-on, das sie in seinen Werten braucht, bleibt draußen."),
                Promise("\uE74D", "Es wird nie etwas gelöscht", "Fehlt etwas in Git, bleibt es im Cluster trotzdem stehen. Das gilt auch für alle Daten.")));
            _setup = Act("GitOps einrichten …", "\uE768", Setup, accent: true);
            Add(_planCard = Ui.Card("Vorschau", "Das würde beim Einrichten passieren. Bis dahin ändert sich nichts.", _tool, _plan, Ui.Row(_setup, Ui.Btn("Neu prüfen", "\uE72C", (_, _) => Load()))));
            Add(_stateCard = Ui.Card("Zustand", null, _state,
                Ui.Row(Act("Alle jetzt vergleichen", "\uE895", () => Go("Alle mit Git vergleichen", "gitops sync --all"), accent: true),
                    Ui.Btn("Aktualisieren", "\uE72C", (_, _) => Load()),
                    Act("Neue Add-ons aufnehmen", "\uE710", () => Go("Neue Add-ons aufnehmen", "gitops setup"), tip: "Schreibt Add-ons, die seit dem Einrichten dazugekommen sind, nach Git"),
                    Act("GitOps abschalten …", "\uE7E8", Off))));
            Add(_appsCard = Ui.Card("Folgt Git", "Änderungen in Git kommen von selbst im Cluster an.", _apps));
            Add(_baseCard = Ui.Card("Wird nur verglichen", "Hier siehst du, ob etwas von Git abweicht. Geändert wird es weiterhin über proxkube, der neue Stand landet dann von selbst in Git.", _base));
            Add(_outsideCard = Ui.Card("Nicht in Git", null, _outside));
            _tool.SelectionChanged += (_, _) => { if (!_filling) Load(); };
        }

        static bool Has(string addon) => Demo.On || AppState.Snapshot?.Addons.Any(a => a.Name == addon && a.Installed) == true;

        static string Label(string addon) => AppState.Snapshot?.Addons.FirstOrDefault(a => a.Name == addon)?.Label is { Length: > 0 } l ? l : addon;

        static Grid Promise(string glyph, string title, string text)
        {
            var g = new Grid { ColumnSpacing = 14 };
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.Children.Add(new FontIcon { Glyph = glyph, FontSize = 18, Foreground = Res.Accent, VerticalAlignment = VerticalAlignment.Top, Margin = new Thickness(0, 2, 0, 0) });
            var sp = new StackPanel { Spacing = 2, Children = { Ui.Strong(title), Ui.Hint(text) } };
            Grid.SetColumn(sp, 1);
            g.Children.Add(sp);
            return g;
        }

        static void Show(bool on, params Border[] cards)
        {
            foreach (var c in cards) c.Visibility = on ? Visibility.Visible : Visibility.Collapsed;
        }

        public override void Shown()
        {
            base.Shown();
            var ready = Has("gitea") && (Has("argocd") || Has("flux"));
            Show(!ready, _missingCard);
            Show(false, _planCard, _stateCard, _appsCard, _baseCard, _outsideCard);
            Show(true, _howCard);
            if (!ready)
            {
                _missing.Children.Clear();
                _missing.Children.Add(Line(Has("gitea") ? "ok" : "", "Gitea", Lang.T(Has("gitea") ? "installiert" : "fehlt noch"), null));
                var tool = Has("argocd") || Has("flux");
                _missing.Children.Add(Line(tool ? "ok" : "", Lang.T("Argo CD oder Flux"), Lang.T(tool ? "installiert" : "fehlt noch"), null));
                _missing.Children.Add(Ui.Btn("Zu den Add-ons", "\uEA86", (_, _) => AppState.Window?.Navigate("addons"), true));
                return;
            }
            _filling = true;
            _tool.Visibility = Has("argocd") && Has("flux") ? Visibility.Visible : Visibility.Collapsed;
            if (!Has("argocd")) _tool.SelectedIndex = 1;
            else if (!Has("flux")) _tool.SelectedIndex = 0;
            _filling = false;
            if (Demo.On) ShowState(JsonDocument.Parse(DemoState).RootElement);
            else Load();
        }

        const string DemoState = """
            {"on":true,"tool":"argocd","apps":[
              {"addon":"homepage","group":"apps","sync":"Synced","health":"Healthy","auto":true,"mayFollow":true},
              {"addon":"monitoring","group":"apps","sync":"Synced","health":"Healthy","auto":true,"mayFollow":true},
              {"addon":"vaultwarden","group":"apps","sync":"Synced","health":"Healthy","auto":false,"mayFollow":true},
              {"addon":"longhorn","group":"base","sync":"Synced","health":"Healthy"},
              {"addon":"traefik","group":"base","sync":"OutOfSync","health":"Healthy","differs":["Deployment/traefik"]},
              {"addon":"falco","group":"base","sync":"Synced","health":"Healthy","mayFollow":true}],
             "outside":[{"addon":"gitea","group":"outside","why":"wants passwords in the values of its chart (gitea.admin.password)"}]}
            """;

        string Tool => _tool.SelectedIndex == 1 ? "flux" : "argocd";

        // ── Laden ───────────────────────────────────────────────────────────

        int _load;

        async void LoadSoon() { await Task.Delay(4000); Load(); }

        void Go(string title, string args) => Run(title, args, ok => { if (ok) LoadSoon(); }, refreshAfter: false);

        async void Load()
        {
            var run = ++_load;
            if (_stateCard.Visibility == Visibility.Collapsed)
            {
                Show(true, _planCard);
                _setup.Visibility = Visibility.Collapsed;
                Only(_plan, Ui.Hint("Sehe mir die Add-ons an …"));
            }
            try
            {
                var st = await Json("gitops status --json", 120000);
                if (run != _load) return;
                if (HetznerApi.B(st, "on")) { ShowState(st); return; }
                Show(false, _stateCard, _appsCard, _baseCard, _outsideCard);
                Show(true, _howCard, _planCard);
                var plan = await Json($"gitops plan --with {Tool} --json", 120000);
                if (run == _load) ShowPlan(plan);
            }
            catch (Exception ex)
            {
                if (run != _load) return;
                if (_stateCard.Visibility == Visibility.Visible) { AppState.Toast(ex.Message, InfoBarSeverity.Error); return; }
                Only(_plan, Error(ex.Message));
            }
        }

        static void Only(Panel p, UIElement e) { p.Children.Clear(); p.Children.Add(e); }

        // ── Vorschau ────────────────────────────────────────────────────────

        void ShowPlan(JsonElement plan)
        {
            _plan.Children.Clear();
            var items = plan.GetProperty("items").EnumerateArray().ToList();
            foreach (var (group, title, hint) in new[]
            {
                ("apps", "Folgt danach Git", "Apps können dabei einmal kurz neu starten."),
                ("base", "Wird nur verglichen", "Hier ändert sich nichts."),
                ("outside", "Bleibt draußen", ""),
            })
            {
                var list = items.Where(i => HetznerApi.S(i, "group") == group).ToList();
                if (list.Count == 0) continue;
                var sp = new StackPanel { Spacing = 8, Children = { Ui.Strong(title) } };
                if (hint != "") sp.Children.Add(Ui.Hint(hint));
                if (group == "outside") foreach (var i in list) sp.Children.Add(Named(HetznerApi.S(i, "addon"), Why(i)));
                else sp.Children.Add(Ui.Row(list.Select(i => (UIElement)Chip(HetznerApi.S(i, "addon"))).ToArray()));
                _plan.Children.Add(sp);
            }
            _setup.Visibility = items.Any(i => HetznerApi.S(i, "group") != "outside") ? Visibility.Visible : Visibility.Collapsed;
        }

        static string Why(JsonElement i) => Lang.FromEngine(HetznerApi.S(i, "why"));

        static Border Chip(string addon) => new()
        {
            BorderThickness = new Thickness(1), BorderBrush = Res.CardStroke, CornerRadius = new CornerRadius(8), Padding = new Thickness(6, 5, 12, 5),
            Child = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8, Children = { AppIcons.Tile(addon, 22), new TextBlock { Text = Label(addon), VerticalAlignment = VerticalAlignment.Center } } },
        };

        static Grid Named(string addon, string sub, string state = null, string right = null, UIElement buttons = null)
        {
            var g = new Grid { ColumnSpacing = 14 };
            foreach (var w in new[] { GridLength.Auto, new GridLength(1, GridUnitType.Star), GridLength.Auto, GridLength.Auto }) g.ColumnDefinitions.Add(new ColumnDefinition { Width = w });
            g.Children.Add(AppIcons.Tile(addon, 32));
            var sp = new StackPanel { VerticalAlignment = VerticalAlignment.Center, Children = { new TextBlock { Text = Label(addon), TextTrimming = TextTrimming.CharacterEllipsis } } };
            if (!string.IsNullOrEmpty(sub)) sp.Children.Add(Ui.Hint(sub));
            void Put(FrameworkElement e, int col) { Grid.SetColumn(e, col); e.VerticalAlignment = VerticalAlignment.Center; g.Children.Add(e); }
            Put(sp, 1);
            if (right != null) Put(new TextBlock { Text = right, FontSize = 12, Foreground = Res.ForState(state) }, 2);
            if (buttons is FrameworkElement b) Put(b, 3);
            return g;
        }

        async void Setup()
        {
            var tool = Tool == "flux" ? "Flux" : "Argo CD";
            if (!await Confirm("GitOps einrichten", $"Die Add-ons werden in ein privates Repository in Gitea geschrieben, und {tool} bekommt darauf einen Zugang, der nur lesen kann. Deine Apps laufen weiter, einzelne können kurz neu starten.\n\nAbschalten geht jederzeit, ohne dass eine App verschwindet.", "Einrichten")) return;
            RunSteps("GitOps einrichten", new List<Step> { Pk.JobStep("GitOps einrichten", "gitops", $"gitops setup --with {Tool}") }, ok => { if (ok) Load(); });
        }

        async void Off()
        {
            if (!await Confirm("GitOps abschalten", "Alle Apps laufen weiter wie jetzt, mit allen Daten. Änderungen in Git haben danach keine Wirkung mehr.\n\nDas Repository mit dem Verlauf bleibt in Gitea erhalten, und du kannst GitOps später wieder einrichten.", "Abschalten")) return;
            RunSteps("GitOps abschalten", new List<Step> { Pk.JobStep("GitOps abschalten", "gitops", "gitops off") }, ok =>
            {
                if (!ok) return;
                Show(false, _stateCard, _appsCard, _baseCard, _outsideCard);
                Load();
            });
        }

        // ── Zustand ─────────────────────────────────────────────────────────

        void ShowState(JsonElement st)
        {
            Show(false, _howCard, _planCard);
            var apps = st.GetProperty("apps").EnumerateArray().Where(a => Pk.SafeName(HetznerApi.S(a, "addon"))).ToList();
            var follow = apps.Where(a => HetznerApi.S(a, "group") == "apps").ToList();
            var rest = apps.Except(follow).ToList();
            var tool = HetznerApi.S(st, "tool") == "flux" ? "Flux" : "Argo CD";
            var open = apps.Count(a => StateOf(a).state != "ok");
            _state.Text = Lang.T($"GitOps ist an, mit {tool}.") + " " + (open == 0 ? Lang.T("Alles ist wie in Git.") : Lang.T($"{open} von {apps.Count} brauchen einen Blick."));
            Fill(_apps, follow.Select(AppRow));
            Fill(_base, rest.Select(BaseRow));
            var outside = st.GetProperty("outside").EnumerateArray().ToList();
            Fill(_outside, outside.Select(o => Named(HetznerApi.S(o, "addon"), Why(o))));
            Show(true, _stateCard);
            Show(follow.Count > 0, _appsCard);
            Show(rest.Count > 0, _baseCard);
            Show(outside.Count > 0, _outsideCard);
        }

        static void Fill(StackPanel to, IEnumerable<Grid> rows)
        {
            to.Children.Clear();
            foreach (var r in rows)
                to.Children.Add(new Border { Child = r, Padding = new Thickness(0, 10, 0, 10), BorderThickness = new Thickness(0, to.Children.Count == 0 ? 0 : 1, 0, 0), BorderBrush = Res.CardStroke });
        }

        static (string state, string text) StateOf(JsonElement a)
        {
            var (sync, health, apps) = (HetznerApi.S(a, "sync"), HetznerApi.S(a, "health"), HetznerApi.S(a, "group") == "apps");
            if (health is "Degraded" or "Missing") return ("err", "gestört");
            if (apps && !HetznerApi.B(a, "auto")) return ("warn", "pausiert");
            if (health == "Progressing") return ("warn", "startet gerade");
            return sync switch { "Synced" => ("ok", "wie in Git"), "OutOfSync" => ("warn", "weicht von Git ab"), _ => ("warn", "noch nicht verglichen") };
        }

        static string Detail(JsonElement a)
        {
            var msg = HetznerApi.S(a, "message");
            if (msg != "") return msg.Length > 300 ? msg[..300] + " …" : msg;
            if (!a.TryGetProperty("differs", out var d) || d.ValueKind != JsonValueKind.Array) return "";
            var list = d.EnumerateArray().Select(x => x.GetString()).ToList();
            return string.Join(", ", list.Take(4)) + (list.Count > 4 ? $" +{list.Count - 4}" : "");
        }

        Grid AppRow(JsonElement a)
        {
            var (name, auto) = (HetznerApi.S(a, "addon"), HetznerApi.B(a, "auto"));
            var label = Label(name);
            var (state, text) = StateOf(a);
            var more = new MenuFlyout();
            void Item(string t, Action click) { var i = new MenuFlyoutItem { Text = Lang.T(t) }; i.Click += (_, _) => click(); more.Items.Add(i); }
            Item("Jetzt vergleichen", () => Go($"{label} mit Git vergleichen", $"gitops sync {name}"));
            if (auto) Item("Pausieren", () => Go($"{label} pausieren", $"gitops auto {name} off"));
            Item("Nur noch vergleichen", () => Go($"{label} nur noch vergleichen", $"gitops follow {name} off"));
            var buttons = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 6 };
            if (!auto) buttons.Children.Add(Act("Git wieder folgen", "\uE71B", () => Go($"{label} folgt wieder Git", $"gitops auto {name} on"), accent: true));
            buttons.Children.Add(Ui.Btn("Werte …", "\uE70F", (_, _) => Values(name, label, null)));
            buttons.Children.Add(Ui.Btn("Verlauf …", "\uE81C", (_, _) => History(name, label)));
            buttons.Children.Add(new Button { Content = new FontIcon { Glyph = "\uE712", FontSize = 13 }, Flyout = more, Padding = new Thickness(9) });
            return Named(name, Detail(a), state, Lang.T(text), buttons);
        }

        Grid BaseRow(JsonElement a)
        {
            var name = HetznerApi.S(a, "addon");
            var (state, text) = StateOf(a);
            var follow = HetznerApi.B(a, "mayFollow") ? Act("Git folgen lassen", "\uE71B", () => Follow(name, Label(name))) : null;
            return Named(name, Detail(a), state, Lang.T(text), follow);
        }

        async void Follow(string name, string label)
        {
            if (!await Confirm($"{label} folgt Git", $"Änderungen an {label} in Git kommen dann von selbst im Cluster an. Der Ausgangspunkt ist das, was jetzt läuft.", "Git folgen lassen")) return;
            Go($"{label} folgt Git", $"gitops follow {name} on");
        }

        /// <summary>Frühere Stände eines Add-ons; einer davon lässt sich als neue Änderung zurückholen.</summary>
        async void History(string name, string label)
        {
            JsonElement list;
            try { list = await Json($"gitops history {name} --json", 60000); }
            catch (Exception ex) { AppState.Toast(ex.Message, InfoBarSeverity.Error); return; }
            var view = new ListView { SelectionMode = ListViewSelectionMode.Single, MaxHeight = 340 };
            var ids = new List<string>();
            foreach (var h in list.EnumerateArray())
            {
                ids.Add(HetznerApi.S(h, "rev"));
                var time = DateTime.TryParse(HetznerApi.S(h, "time"), null, System.Globalization.DateTimeStyles.AdjustToUniversal, out var t) ? $"{t.ToLocalTime():dd.MM.yyyy HH:mm}" : "";
                view.Items.Add(Rows.Item(time + (ids.Count == 1 ? " · " + Lang.T("aktuell") : ""), $"{Lang.FromEngine(HetznerApi.S(h, "message"))} · {HetznerApi.S(h, "who")}"));
            }
            if (ids.Count == 0) { AppState.Toast($"{label} hat noch keinen Verlauf.", InfoBarSeverity.Informational); return; }
            var dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme, Title = $"Verlauf · {label}", CloseButtonText = "Schließen", PrimaryButtonText = "Zu diesem Stand zurück", IsPrimaryButtonEnabled = false,
                DefaultButton = ContentDialogButton.Close, XamlRoot = XamlRoot,
                Content = new StackPanel { Spacing = 12, Width = 520, Children = { view, Ui.Hint("Die Dateien von damals werden als neue Änderung nach Git geschrieben. Der Verlauf bleibt vollständig, und du kannst auch diesen Schritt wieder zurücknehmen. Daten der App ändern sich dadurch nicht.") } },
            };
            view.SelectionChanged += (_, _) => dlg.IsPrimaryButtonEnabled = view.SelectedIndex > 0;
            if (await dlg.ShowAsync() != ContentDialogResult.Primary || view.SelectedIndex <= 0) return;
            var id = ids[view.SelectedIndex];
            if (Pk.SafeId(id)) Go($"{label}: zurück zu früherem Stand", $"gitops rollback {name} --id {id}");
        }

        /// <summary>Dateien eines Add-ons in Git bearbeiten.</summary>
        async void Values(string name, string label, string file)
        {
            JsonElement cur;
            try { cur = await Json($"gitops values {name}{(file == null ? "" : " --file " + file)} --json", 60000); }
            catch (Exception ex) { AppState.Toast("Werte konnten nicht gelesen werden: " + ex.Message, InfoBarSeverity.Error); return; }
            static string Norm(string s) => s.Replace("\r\n", "\n").Replace('\r', '\n');
            var before = Norm(HetznerApi.S(cur, "content"));
            file = HetznerApi.S(cur, "file");
            var files = cur.GetProperty("files").EnumerateArray().Select(f => f.GetString()).Where(Pk.SafeName).ToList();
            var box = new TextBox { Text = before, AcceptsReturn = true, IsSpellCheckEnabled = false, TextWrapping = TextWrapping.NoWrap, FontFamily = new FontFamily("Cascadia Mono, Consolas"), FontSize = 13, Height = 400, Width = 700 };
            ScrollViewer.SetVerticalScrollBarVisibility(box, ScrollBarVisibility.Auto);
            ScrollViewer.SetHorizontalScrollBarVisibility(box, ScrollBarVisibility.Auto);
            var which = Ui.Combo("Datei", files, Math.Max(0, files.IndexOf(file)), 320);
            which.Visibility = files.Count > 1 ? Visibility.Visible : Visibility.Collapsed;
            var dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme, Title = $"Werte · {label}", PrimaryButtonText = "In Git speichern", CloseButtonText = "Abbrechen", DefaultButton = ContentDialogButton.Close, IsPrimaryButtonEnabled = false, XamlRoot = XamlRoot,
                Content = new StackPanel { Spacing = 10, Children = { which, box, Ui.Hint("Die Änderung kommt nach dem Speichern von selbst im Cluster an. Passwörter gehören nicht hierher: proxkube speichert die Datei dann nicht.") } },
            };
            dlg.Resources["ContentDialogMaxWidth"] = 800.0;
            string next = null;
            which.SelectionChanged += (_, _) =>
            {
                if (which.SelectedIndex < 0 || files[which.SelectedIndex] == file) return;
                next = files[which.SelectedIndex];
                dlg.Hide();
            };
            box.TextChanged += (_, _) =>
            {
                var changed = Norm(box.Text) != before;
                which.IsEnabled = !changed;   // sonst wären die Änderungen beim Wechsel der Datei weg
                dlg.IsPrimaryButtonEnabled = changed && box.Text.Trim().Length > 0;
            };
            var answer = await dlg.ShowAsync();
            if (next != null) { Values(name, label, next); return; }
            if (answer != ContentDialogResult.Primary) return;
            var sha = HetznerApi.S(cur, "sha");
            if (!Pk.SafeId(sha) || !files.Contains(file)) { AppState.Toast("Gitea hat keinen Stand der Datei gemeldet, es wurde nichts gespeichert.", InfoBarSeverity.Error); return; }
            RunSteps($"{label}: in Git speichern", new List<Step> { Pk.JobStep($"{label}: in Git speichern", "gitops", $"gitops values {name} --file {file} --save - --sha {sha}", Norm(box.Text)) }, ok => { if (ok) LoadSoon(); }, refreshAfter: false);
        }
    }
}
