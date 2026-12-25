using System.Net.Http;
using System.Net.Http.Headers;
using System.Text.Json;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>
    /// Formular für die Cluster-.env. Die Felder kommen aus `proxkube config-schema` (dieselbe Liste wie im
    /// proxkube-Menü). Quelle der Wahrheit bleibt der .env-Text: jede Änderung wird sofort hineingeschrieben,
    /// Kommentare und unbekannte Zeilen bleiben erhalten. Leere Felder = Zeile auskommentiert = Vorgabe von proxkube.
    /// </summary>
    public sealed class ConfigForm : UserControl
    {
        record Field(string Key, string Type, string Label, string Desc, string[] Options);
        record Group(string Title, List<Field> Fields);

        static List<Group> _schema;
        static Dictionary<string, string> _defaults;

        readonly Func<string> _getText;
        readonly Action<string> _setText;
        /// <summary>Ein Eintrag links: ein oder mehrere Bereiche aus dem Schema auf einer Seite.</summary>
        sealed record Section(string Title, string Hint, string Glyph, string Icon, string[] Groups, bool Addon = false);

        static readonly Section[] Basics =
        {
            new("Cluster", "Name, Ziel und Zugriff von diesem PC", "\uE8F1", null, new[] { "CLUSTER IDENTITY", "LOCAL ACCESS" }),
            new("Proxmox", "Verbindung zum Host und API-Token", "\uE968", null, new[] { "PROXMOX CONNECTION", "PROXMOX API TOKEN" }),
            new("Hetzner", "Gemieteter Server und Zugang zu Robot", "\uE753", null, new[] { Hetzner }),
            new("Nodes", "Anzahl und Größe der VMs", "\uE7F4", null, new[] { "CONTROL PLANE", "WORKERS", "HAPROXY LOAD BALANCER (HA only)" }),
            new("Netzwerk", "Netzwerk-Plugin und interne Adressbereiche", "\uEC27", null, new[] { "KUBERNETES NETWORK" }),
            new("Domain und DNS", "Cloudflare für öffentliche Adressen und Zertifikate", "\uE774", null, new[] { "CLOUDFLARE" }),
            new("VM-Vorlage", "Ubuntu-Vorlage, aus der alle VMs entstehen", "\uE8C8", null, new[] { "VM TEMPLATE" }),
            new("Sicherheit", "Netzwerkregeln und Richtlinien", "\uE72E", null, new[] { "SECURITY BASELINE" }),
            new("GitOps", "Repository, aus dem der Cluster seine Apps bezieht", "\uE8AB", null, new[] { "GITOPS" }),
        };

        const string Hetzner = "HETZNER (DEPLOY_TARGET=hetzner only)";

        static readonly Section[] Addons =
        {
            Addon("Traefik", "traefik", "TRAEFIK"), Addon("cert-manager", "cert-manager", "CERT-MANAGER"), Addon("ExternalDNS", "external-dns", "EXTERNAL-DNS"),
            Addon("MetalLB", "metallb", "METALLB"), Addon("Tailscale", "tailscale", "TAILSCALE"), Addon("Local Path Storage", "local-path", "LOCAL PATH STORAGE"),
            Addon("Longhorn", "longhorn", "LONGHORN"), Addon("Velero", "velero", "VELERO"), Addon("Monitoring", "monitoring", "MONITORING"),
            Addon("Uptime Kuma", "uptime-kuma", "UPTIME KUMA"), Addon("Authentik", "authentik", "AUTHENTIK"), Addon("Vault", "vault", "VAULT"),
            Addon("External Secrets", "external-secrets", "EXTERNAL SECRETS"), Addon("Vaultwarden", "vaultwarden", "VAULTWARDEN"), Addon("Harbor", "harbor", "HARBOR"),
            Addon("Gitea", "gitea", "GITEA"), Addon("Woodpecker CI", "woodpecker", "WOODPECKER CI"), Addon("Renovate", "renovate", "RENOVATE"),
            Addon("Argo CD", "argocd", "ARGOCD"), Addon("Flux", "flux", "FLUX CD"), Addon("proxkube Mobile", "mobile", "PROXKUBE MOBILE"),
            new("Weitere Werkzeuge", "Metrics Server, Headlamp und Kyverno", "\uE90F", null, new[] { "CLUSTER TOOLS" }, true),
        };

        static Section Addon(string title, string icon, string group) => new(title, null, "\uEA86", icon, new[] { group }, true);

        /// <summary>
        /// Felder, die sofort sichtbar sind. Alles andere steht unter „Weitere Einstellungen“, solange es auf der Vorgabe steht;
        /// Passwörter und geänderte Werte sind immer sichtbar.
        /// </summary>
        static readonly HashSet<string> Essential = new()
        {
            "CLUSTER_NAME", "DEPLOY_TARGET", "PROXMOX_HOST", "PROXMOX_USER", "PROXMOX_NODE", "PROXMOX_STORAGE", "PROXMOX_BRIDGE", "PROXMOX_API_TOKEN_ID",
            "HETZNER_PUBLIC_IP", "HETZNER_SERVER_NUMBER", "CP_COUNT", "CP_CORES", "CP_MEMORY", "CP_DISK", "CP_IP_START",
            "WORKER_COUNT", "WORKER_CORES", "WORKER_MEMORY", "WORKER_DISK", "WORKER_IP_START", "LB_ENABLED", "LB_VIP", "CNI_PLUGIN",
            "CLOUDFLARE_DOMAIN", "CLOUDFLARE_ZONE", "CLOUDFLARE_PROXIED", "METALLB_IP_RANGE", "LONGHORN_REPLICA_COUNT", "MONITORING_PROFILE", "MONITORING_RETENTION",
            "TAILSCALE_OAUTH_CLIENT_ID", "MOBILE_ACCESS", "MOBILE_HOSTNAME", "MOBILE_ACTIONS", "VELERO_BACKEND", "VELERO_S3_URL", "VELERO_S3_BUCKET", "VELERO_S3_ACCESS_KEY",
            "GITOPS_ENFORCE", "GITOPS_REPO_URL", "GITOPS_BRANCH", "WOODPECKER_GITEA_CLIENT", "RENOVATE_CRON_SCHEDULE", "UPTIME_KUMA_ADMIN_USER",
            "NETWORK_POLICIES_ENABLED", "ADDON_METRICS_SERVER", "ADDON_HEADLAMP", "ADDON_KYVERNO", "ADDON_TRAEFIK_DASHBOARD",
        };

        readonly TextBox _search = new() { PlaceholderText = "Einstellung suchen", Margin = new Thickness(12, 12, 12, 6) };
        readonly ListView _nav = new() { SelectionMode = ListViewSelectionMode.Single, Padding = new Thickness(6, 0, 6, 12) };
        readonly StackPanel _body = new() { Spacing = 4, Padding = new Thickness(28, 22, 28, 28), MaxWidth = 980, HorizontalAlignment = HorizontalAlignment.Stretch };
        readonly ScrollViewer _scroll;
        readonly Dictionary<string, (FrameworkElement control, Action<string> set)> _fields = new();
        readonly Dictionary<Section, Microsoft.UI.Xaml.Shapes.Ellipse> _dots = new();
        List<Section> _sections = new();
        Section _current;
        bool _updating, _selecting;

        /// <summary>Beim nächsten Anzeigen den Bereich mit diesem Schlüssel öffnen (z. B. aus „Add-ons“: Zugang fehlt).</summary>
        public static string Pending;

        /// <summary>Überschriften innerhalb einer Seite, wenn sie mehrere Bereiche hat.</summary>
        static readonly Dictionary<string, string> Titles = new()
        {
            ["CLUSTER IDENTITY"] = "Allgemein",
            ["LOCAL ACCESS"] = "Zugriff von diesem PC",
            ["PROXMOX CONNECTION"] = "Verbindung",
            ["PROXMOX API TOKEN"] = "API-Token",
            ["CONTROL PLANE"] = "Control-Plane",
            ["WORKERS"] = "Worker",
            ["HAPROXY LOAD BALANCER (HA only)"] = "Load-Balancer (nur bei mehreren Control-Planes)",
        };

        public ConfigForm(Func<string> getText, Action<string> setText)
        {
            _getText = getText;
            _setText = setText;
            _search.TextChanged += (_, _) => { if (!_selecting) Search(_search.Text.Trim()); };
            _nav.SelectionChanged += (_, _) =>
            {
                if (_selecting) return;
                if ((_nav.SelectedItem as ListViewItem)?.Tag is Section sec) Open(sec);
                else Select(_current);   // Überschrift per Tastatur getroffen
            };
            _scroll = new ScrollViewer { HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled, Content = _body };

            var left = new Grid();
            left.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            left.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
            left.Children.Add(_search);
            Grid.SetRow(_nav, 1);
            left.Children.Add(_nav);
            var side = new Border { Child = left, Background = Soft, CornerRadius = new CornerRadius(15, 0, 0, 15) };
            var g = new Grid();
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(250) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            Grid.SetColumn(_scroll, 1);
            g.Children.Add(side);
            g.Children.Add(_scroll);
            Content = g;
        }

        static Brush Soft => Res.Brush("LayerFillColorDefaultBrush", Windows.UI.Color.FromArgb(20, 255, 255, 255));

        /// <summary>Schema laden (einmal) und das Formular mit den Werten aus dem Text füllen.</summary>
        public async void Refresh()
        {
            if (_schema == null)
            {
                _body.Children.Clear();
                _body.Children.Add(Ui.Hint("Lade Einstellungen aus proxkube …"));
                try
                {
                    _schema = await Task.Run(LoadSchema);
                    _defaults = LoadDefaults();
                }
                catch (Exception ex)
                {
                    _body.Children.Clear();
                    _body.Children.Add(Ui.Hint("Formular nicht verfügbar: " + ex.Message + " – bitte über „⋯“ den .env-Text nutzen."));
                    return;
                }
            }
            BuildNav();
            var key = Pending;
            Pending = null;
            var target = key == null ? null : _sections.FirstOrDefault(x => GroupsOf(x).Any(g => g.Fields.Any(f => f.Key == key)));
            // nach einem Wechsel des Clusters auf derselben Seite bleiben, wenn es sie dort gibt
            Select(target ?? _sections.FirstOrDefault(x => x.Title == _current?.Title) ?? _sections[0], key);
        }

        static List<Group> LoadSchema()
        {
            if (!Pk.EngineOk) throw new InvalidOperationException("proxkube.exe fehlt");
            var (code, json) = Pk.RunQuick("config-schema", 20000, withConfig: false);
            if (code != 0 || json.IndexOf('{') < 0) throw new InvalidOperationException(Remote.FirstLine(json) ?? $"Exitcode {code}");
            using var doc = JsonDocument.Parse(json.Substring(json.IndexOf('{')));
            var list = new List<Group>();
            foreach (var g in doc.RootElement.GetProperty("groups").EnumerateArray())
            {
                var fields = new List<Field>();
                foreach (var f in g.GetProperty("fields").EnumerateArray())
                {
                    var key = f.GetProperty("key").GetString();
                    var label = f.GetProperty("label").GetString();
                    var desc = f.TryGetProperty("desc", out var d) ? d.GetString() : "";
                    // deutsche Texte, wo vorhanden; der Schlüssel steht klein darunter
                    if (!Lang.En && ConfigLabelsDe.Map.TryGetValue(key, out var de)) (label, desc) = de;
                    fields.Add(new Field(key, f.GetProperty("type").GetString(), label, desc,
                        f.TryGetProperty("options", out var o) ? o.EnumerateArray().Select(x => x.GetString()).ToArray() : Array.Empty<string>()));
                }
                list.Add(new Group(g.GetProperty("title").GetString(), fields));
            }
            return list;
        }

        /// <summary>Vorgaben aus der kommentierten Vorlage (auch „# KEY=…“-Zeilen) – als Platzhalter und für Schalter.</summary>
        static Dictionary<string, string> LoadDefaults()
        {
            var f = Path.Combine(AppContext.BaseDirectory, "Assets", "proxkube.env.example");
            return File.Exists(f) ? Pk.ParseEnvText(File.ReadAllText(f), commented: true) : new Dictionary<string, string>();
        }

        // ------------------------------------------------------------------ Übersicht links

        static IEnumerable<Group> GroupsOf(Section s) => s.Groups.Select(t => _schema.FirstOrDefault(g => g.Title == t)).Where(g => g != null);

        /// <summary>Der Schalter, der das Add-on dieser Seite einschaltet.</summary>
        static Field MainSwitch(Section s) =>
            s.Icon == null ? null : GroupsOf(s).SelectMany(g => g.Fields).FirstOrDefault(f => f.Type == "bool" && f.Key.StartsWith("ADDON_"));

        string Default(string key) => _defaults.TryGetValue(key, out var d) ? d : "";

        bool IsOn(string key) => (Get(key) is { Length: > 0 } v ? v : Default(key)).Equals("true", StringComparison.OrdinalIgnoreCase);

        void BuildNav()
        {
            _selecting = true;
            _nav.Items.Clear();
            _dots.Clear();
            var hetzner = Get("DEPLOY_TARGET") == "hetzner";
            _sections = Basics.Where(s => s.Groups[0] != Hetzner || hetzner).Concat(Addons).Where(s => GroupsOf(s).Any()).ToList();
            // Neue Bereiche der Engine, die hier noch keinen Platz haben, gehen nicht verloren
            var known = Basics.Concat(Addons).SelectMany(s => s.Groups).ToHashSet();
            _sections.AddRange(_schema.Where(g => !known.Contains(g.Title)).Select(g => new Section(char.ToUpper(g.Title[0]) + g.Title[1..].ToLowerInvariant(), null, "\uE713", null, new[] { g.Title }, true)));
            Header("Grundlagen");
            foreach (var s in _sections.Where(s => !s.Addon)) Entry(s);
            Header("Add-ons");
            foreach (var s in _sections.Where(s => s.Addon)) Entry(s);
            _selecting = false;
        }

        void Header(string text) => _nav.Items.Add(new ListViewItem
        {
            IsHitTestVisible = false, IsTabStop = false, MinHeight = 0, Padding = new Thickness(10, 14, 0, 4),
            Content = new TextBlock { Text = Lang.T(text), FontSize = 12.5, FontWeight = FontWeights.SemiBold, Foreground = Res.Accent },
        });

        void Entry(Section s)
        {
            var g = new Grid { ColumnSpacing = 11 };
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(22) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            g.Children.Add(Symbol(s, 22));
            var t = new TextBlock { Text = Lang.T(s.Title), VerticalAlignment = VerticalAlignment.Center, TextTrimming = TextTrimming.CharacterEllipsis };
            Grid.SetColumn(t, 1);
            g.Children.Add(t);
            if (MainSwitch(s) is { } main)
            {
                var dot = new Microsoft.UI.Xaml.Shapes.Ellipse { Width = 8, Height = 8, Fill = Res.Ok, VerticalAlignment = VerticalAlignment.Center };
                ToolTipService.SetToolTip(dot, Lang.T("Eingeschaltet"));
                Grid.SetColumn(dot, 2);
                g.Children.Add(dot);
                _dots[s] = dot;
                dot.Visibility = IsOn(main.Key) ? Visibility.Visible : Visibility.Collapsed;
            }
            _nav.Items.Add(new ListViewItem { Content = g, Tag = s, MinHeight = 38, Padding = new Thickness(10, 0, 10, 0), HorizontalContentAlignment = HorizontalAlignment.Stretch });
        }

        static FrameworkElement Symbol(Section s, double size)
        {
            if (s.Icon != null && AppIcons.Has(s.Icon)) return AppIcons.Tile(s.Icon, size);
            return new FontIcon { Glyph = s.Glyph, FontSize = size * 0.75, Width = size, Height = size, VerticalAlignment = VerticalAlignment.Center };
        }

        void Select(Section s, string key = null)
        {
            _selecting = true;
            _nav.SelectedItem = _nav.Items.OfType<ListViewItem>().FirstOrDefault(i => i.Tag == s);
            if (_nav.SelectedItem != null) _nav.ScrollIntoView(_nav.SelectedItem);
            if (_search.Text.Length > 0) _search.Text = "";
            _selecting = false;
            Open(s, key);
        }

        // ------------------------------------------------------------------ Bereich rechts

        void Open(Section s, string key = null)
        {
            if (s == null) return;
            _current = s;
            Clear();
            if (_search.Text.Length > 0) { _selecting = true; _search.Text = ""; _selecting = false; }
            var main = MainSwitch(s);
            _body.Children.Add(PageHead(s, main));
            var groups = GroupsOf(s).ToList();
            var more = new StackPanel { Spacing = 4 };
            var hidden = 0;
            foreach (var g in groups)
            {
                var fields = g.Fields.Where(f => f != main).ToList();
                var basic = fields.Where(Visible).ToList();
                if (groups.Count == 1 && basic.Count == 0) basic = fields;   // sonst stünde dort nur „Weitere Einstellungen“
                var rest = fields.Except(basic).ToList();
                var helper = HelperFor(g.Title);
                if (groups.Count > 1 && (basic.Count > 0 || helper != null)) _body.Children.Add(GroupHead(g.Title));
                if (helper != null) _body.Children.Add(helper);
                foreach (var f in basic) _body.Children.Add(Row(f));
                if (rest.Count == 0) continue;
                if (groups.Count > 1) more.Children.Add(GroupHead(g.Title));
                foreach (var f in rest) more.Children.Add(Row(f));
                hidden += rest.Count;
            }
            if (hidden > 0)
                _body.Children.Add(new Expander
                {
                    Header = new TextBlock { Text = Lang.T($"Weitere Einstellungen ({hidden})") }, Content = more, Margin = new Thickness(0, 18, 0, 0),
                    IsExpanded = key != null && groups.SelectMany(g => g.Fields).Any(f => f.Key == key && f != main && !Visible(f)),
                    HorizontalAlignment = HorizontalAlignment.Stretch, HorizontalContentAlignment = HorizontalAlignment.Stretch,
                });
            if (main != null && groups.Sum(g => g.Fields.Count) == 1) _body.Children.Add(Ui.Hint("Hier gibt es nichts weiter einzustellen."));
            LoadValues();
            _scroll.ChangeView(null, 0, null, true);
        }

        bool Visible(Field f) => Essential.Contains(f.Key) || f.Type == "password" || Get(f.Key) is { Length: > 0 } v && v != Default(f.Key);

        void Clear()
        {
            _body.Children.Clear();
            _fields.Clear();
        }

        FrameworkElement PageHead(Section s, Field main)
        {
            var g = new Grid { ColumnSpacing = 14, Margin = new Thickness(0, 0, 0, 10) };
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            g.Children.Add(Symbol(s, 36));
            var hint = s.Hint ?? main?.Desc;
            var text = new StackPanel { VerticalAlignment = VerticalAlignment.Center, Children = { new TextBlock { Text = Lang.T(s.Title), Style = Ui.St("CardTitle"), FontSize = 22, Margin = new Thickness(0) } } };
            if (!string.IsNullOrEmpty(hint)) text.Children.Add(Ui.Hint(Lang.T(hint)));
            Grid.SetColumn(text, 1);
            g.Children.Add(text);
            if (main != null)
            {
                var ts = new ToggleSwitch { OnContent = Lang.T("Eingeschaltet"), OffContent = Lang.T("Ausgeschaltet"), VerticalAlignment = VerticalAlignment.Center, MinWidth = 0 };
                ToolTipService.SetToolTip(ts, Lang.T("Gehört zum Cluster und wird bei einer Neuinstallation mit eingerichtet. Installieren und entfernen geht unter „Add-ons“."));
                ts.Toggled += (_, _) =>
                {
                    Write(main.Key, ts.IsOn ? "true" : "false");
                    if (_dots.TryGetValue(s, out var dot)) dot.Visibility = ts.IsOn ? Visibility.Visible : Visibility.Collapsed;
                };
                _fields[main.Key] = (ts, _ => ts.IsOn = IsOn(main.Key));
                Grid.SetColumn(ts, 2);
                g.Children.Add(ts);
            }
            return g;
        }

        static TextBlock GroupHead(string title) => new()
        {
            Text = Lang.T(Titles.TryGetValue(title, out var t) ? t : title), FontWeight = FontWeights.SemiBold, FontSize = 15, Foreground = Res.Accent, Margin = new Thickness(0, 16, 0, 4),
        };

        /// <summary>Feld mit feiner Linie darüber.</summary>
        FrameworkElement Row(Field f)
        {
            var row = FieldRow(f, out var control, out var set);
            _fields[f.Key] = (control, set);
            return new Border { Child = row, Padding = new Thickness(0, 12, 0, 12), BorderThickness = new Thickness(0, 1, 0, 0), BorderBrush = Res.CardStroke };
        }

        /// <summary>Treffer aus allen Bereichen untereinander.</summary>
        void Search(string q)
        {
            if (_schema == null) return;
            if (q.Length == 0) { Select(_current); return; }
            _selecting = true;
            _nav.SelectedItem = null;
            _selecting = false;
            Clear();
            bool Hit(string s) => s != null && s.Contains(q, StringComparison.OrdinalIgnoreCase);
            foreach (var s in _sections)
            {
                var fields = GroupsOf(s).SelectMany(g => g.Fields.Select(f => (g, f))).Where(x => Hit(Lang.T(s.Title)) || Hit(x.f.Key) || Hit(x.f.Label) || Hit(x.f.Desc)).ToList();
                if (fields.Count == 0) continue;
                var head = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 10, Margin = new Thickness(0, _body.Children.Count == 0 ? 0 : 20, 0, 6) };
                head.Children.Add(Symbol(s, 24));
                head.Children.Add(new HyperlinkButton { Content = Lang.T(s.Title), FontWeight = FontWeights.SemiBold, Padding = new Thickness(0) });
                ((HyperlinkButton)head.Children[1]).Click += (_, _) => Select(s);
                _body.Children.Add(head);
                foreach (var (_, f) in fields) _body.Children.Add(Row(f));
            }
            if (_body.Children.Count == 0) _body.Children.Add(Ui.Hint("Nichts gefunden."));
            LoadValues();
            _scroll.ChangeView(null, 0, null, true);
        }

        Grid FieldRow(Field f, out FrameworkElement control, out Action<string> set)
        {
            var g = new Grid { ColumnSpacing = 16 };
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(320) });
            g.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            g.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            var info = new StackPanel { Spacing = 2, VerticalAlignment = VerticalAlignment.Center, Background = new SolidColorBrush(Microsoft.UI.Colors.Transparent) };
            info.Children.Add(new TextBlock { Text = f.Label, TextWrapping = TextWrapping.Wrap });
            if (!string.IsNullOrEmpty(f.Desc)) info.Children.Add(new TextBlock { Text = f.Desc, Style = Ui.St("HintText") });
            ToolTipService.SetToolTip(info, f.Key);   // so heißt die Einstellung in der .env
            g.Children.Add(info);

            var def = _defaults.TryGetValue(f.Key, out var d) ? d : "";
            switch (f.Type)
            {
                case "bool":
                    var ts = new ToggleSwitch { OnContent = "An", OffContent = "Aus", VerticalAlignment = VerticalAlignment.Center };
                    ts.Toggled += (_, _) => Write(f.Key, ts.IsOn ? "true" : "false");
                    control = ts;
                    set = v => ts.IsOn = (v.Length > 0 ? v : def).Equals("true", StringComparison.OrdinalIgnoreCase);
                    break;
                case "select":
                    var cb = new ComboBox { HorizontalAlignment = HorizontalAlignment.Stretch, VerticalAlignment = VerticalAlignment.Center, PlaceholderText = def.Length > 0 ? "Vorgabe: " + def : "Vorgabe" };
                    cb.Items.Add("(Vorgabe)");
                    foreach (var o in f.Options) cb.Items.Add(o);
                    cb.SelectionChanged += (_, _) => Write(f.Key, cb.SelectedIndex <= 0 ? "" : cb.SelectedItem as string);
                    control = cb;
                    set = v => cb.SelectedItem = f.Options.Contains(v) ? v : "(Vorgabe)";
                    break;
                case "password":
                    var pb = new PasswordBox { PlaceholderText = "nicht gesetzt", PasswordRevealMode = PasswordRevealMode.Peek, VerticalAlignment = VerticalAlignment.Center };
                    pb.PasswordChanged += (_, _) => Write(f.Key, pb.Password.Trim());
                    control = pb;
                    set = v => pb.Password = v;
                    break;
                default:
                    var tb = new TextBox { PlaceholderText = def.Length > 0 ? def : "leer = Vorgabe", VerticalAlignment = VerticalAlignment.Center };
                    // bei jeder Eingabe in den Text schreiben – so erfasst auch Strg+S den gerade getippten Wert
                    tb.TextChanged += (_, _) => Write(f.Key, tb.Text.Trim());
                    control = tb;
                    set = v => tb.Text = v;
                    break;
            }
            Grid.SetColumn(control, 1);
            g.Children.Add(control);
            var input = control;
            g.SizeChanged += (_, e) =>
            {
                var narrow = e.NewSize.Width < 560;
                if (narrow == (Grid.GetRow(input) == 1)) return;
                Grid.SetRow(input, narrow ? 1 : 0);
                Grid.SetColumn(input, narrow ? 0 : 1);
                g.ColumnDefinitions[1].Width = new GridLength(narrow ? 0 : 320);
                input.Margin = new Thickness(0, narrow ? 8 : 0, 0, 0);
            };
            return g;
        }

        void Write(string key, string value)
        {
            if (_updating) return;
            var text = _getText();
            var cur = Pk.ParseEnvText(text).TryGetValue(key, out var c) ? c : "";
            if (cur == value) return;
            _setText(Pk.SetOrUnsetEnv(text, key, value));
        }

        /// <summary>Werte aus dem aktuellen Text in die Felder übernehmen (ohne zurückzuschreiben).</summary>
        public void LoadValues()
        {
            if (_fields.Count == 0) return;
            var env = Pk.ParseEnvText(_getText());
            _updating = true;
            try
            {
                foreach (var (key, f) in _fields)
                    f.set(env.TryGetValue(key, out var v) ? v : "");
            }
            finally { _updating = false; }
        }

        void Set(string key, string value)
        {
            _setText(Pk.SetOrUnsetEnv(_getText(), key, value));
            LoadValues();
        }

        string Get(string key) => Pk.ParseEnvText(_getText()).TryGetValue(key, out var v) ? v : "";

        // ------------------------------------------------------------------ Helfer je Bereich

        UIElement HelperFor(string title) => title switch
        {
            "PROXMOX CONNECTION" => HelperBar("Node-Name, Storage und Netzwerkbrücke direkt vom Proxmox-Host lesen (SSH aus den Einstellungen).",
                Ui.Btn("Werte vom Host holen", "", (_, _) => FetchFromHost(), true)),
            "PROXMOX API TOKEN" => HelperBar("Erstellt per SSH einen API-Token für root@pam (volle Rechte) und trägt ID und Secret ein.",
                Ui.Btn("Token auf dem Host erstellen", "", (_, _) => CreateProxmoxToken(), true)),
            "CLOUDFLARE" => HelperBar("1. Token bei Cloudflare erstellen (Rechte sind vorausgefüllt: Zone DNS bearbeiten, Zone lesen) und unten bei „API Token“ einfügen. " +
                                      "2. „Token prüfen“ lädt deine Zonen zur Auswahl.",
                Ui.Btn("Token bei Cloudflare erstellen", "", (_, _) => Tools.OpenUrl(CloudflareTokenUrl)),
                Ui.Btn("Token prüfen & Zone wählen", "", (_, _) => CheckCloudflare(), true)),
            "TAILSCALE" => HelperBar("1. Unter „Access controls“ die Tags anlegen: \"tag:k8s-operator\": [], \"tag:k8s\": [\"tag:k8s-operator\"]. 2. OAuth-Client mit Schreibrechten für Devices Core und Auth Keys und dem Tag tag:k8s-operator anlegen, Client-ID und Secret hier eintragen.",
                Ui.Btn("Tags anlegen", "\uE8A7", (_, _) => Tools.OpenUrl("https://login.tailscale.com/admin/acls")),
                Ui.Btn("Tailscale-Verwaltung öffnen", "", (_, _) => Tools.OpenUrl("https://login.tailscale.com/admin/settings/oauth"))),
            _ => null,
        };

        static UIElement HelperBar(string text, params UIElement[] buttons)
        {
            var sp = new StackPanel { Spacing = 8, Padding = new Thickness(14, 12, 14, 12), Margin = new Thickness(0, 4, 0, 10), CornerRadius = new CornerRadius(10), Background = Soft };
            sp.Children.Add(new TextBlock { Text = text, TextWrapping = TextWrapping.Wrap, Style = Ui.St("HintText") });
            sp.Children.Add(Ui.Row(buttons));
            return sp;
        }

        const string CloudflareTokenUrl =
            "https://dash.cloudflare.com/profile/api-tokens?name=proxkube" +
            "&permissionGroupKeys=%5B%7B%22key%22%3A%22dns%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22zone%22%2C%22type%22%3A%22read%22%7D%5D";

        async void FetchFromHost()
        {
            if (!AppState.EnsureHost()) return;
            try
            {
                var txt = await Task.Run(() => Remote.Text(
                    "echo @@node; hostname; echo @@storage; pvesm status --content images 2>/dev/null | awk 'NR>1 && $3==\"active\" {print $1\" \"$2\" \"$6}'; " +
                    "echo @@bridge; ip -o link show type bridge 2>/dev/null | awk -F': ' '{print $2}' | grep '^vmbr'", 20000));
                var sec = Sections(txt);
                var node = sec.GetValueOrDefault("node")?.FirstOrDefault() ?? "";
                // bevorzugt Thin-LVM/ZFS (Snapshots, schnelles Klonen), sonst der größte freie Speicher
                var storages = (sec.GetValueOrDefault("storage") ?? new()).Select(l => l.Split(' ')).Where(p => p.Length >= 3).ToList();
                var storage = storages.OrderBy(p => p[1] is "lvmthin" or "zfspool" ? 0 : 1).ThenByDescending(p => long.TryParse(p[2], out var a) ? a : 0).FirstOrDefault()?[0] ?? "";
                var bridge = (sec.GetValueOrDefault("bridge") ?? new()).FirstOrDefault(b => b == "vmbr0") ?? sec.GetValueOrDefault("bridge")?.FirstOrDefault() ?? "";
                var text = _getText();
                var values = new Dictionary<string, string> { ["PROXMOX_HOST"] = AppState.Cfg.Host, ["PROXMOX_USER"] = AppState.Cfg.User };
                if (node.Length > 0) values["PROXMOX_NODE"] = node;
                if (storage.Length > 0) values["PROXMOX_STORAGE"] = storage;
                if (bridge.Length > 0) values["PROXMOX_BRIDGE"] = bridge;
                _setText(Pk.SetEnvValues(text, values));
                LoadValues();
                AppState.Toast($"Übernommen: Node {node}, Storage {storage}, Brücke {bridge}" +
                               (storages.Count > 1 ? $" (verfügbar: {string.Join(", ", storages.Select(p => p[0]))})" : ""), InfoBarSeverity.Success);
            }
            catch (Exception ex) { AppState.Toast("Werte konnten nicht gelesen werden: " + ex.Message, InfoBarSeverity.Error); }
        }

        static Dictionary<string, List<string>> Sections(string text)
        {
            var d = new Dictionary<string, List<string>>();
            List<string> cur = null;
            foreach (var l in text.Split('\n').Select(x => x.Trim()))
            {
                if (l.StartsWith("@@")) { cur = new List<string>(); d[l.Substring(2)] = cur; }
                else if (l.Length > 0) cur?.Add(l);
            }
            return d;
        }

        async void CreateProxmoxToken()
        {
            if (!AppState.EnsureHost()) return;
            if (Get("PROXMOX_API_TOKEN_SECRET").Length > 0 &&
                !await Ui.Confirm(XamlRoot, "Neuen Token erstellen?", "In der Konfiguration ist schon ein Token eingetragen. Einen neuen erstellen und ihn ersetzen?", "Neu erstellen"))
                return;
            var id = "proxkube-" + DateTime.Now.ToString("yyyyMMdd-HHmm");
            try
            {
                var json = await Task.Run(() => Remote.Text($"pveum user token add root@pam {id} --privsep 0 --output-format json", 20000));
                using var doc = JsonDocument.Parse(json.Substring(json.IndexOf('{')));
                var full = doc.RootElement.GetProperty("full-tokenid").GetString();
                var secret = doc.RootElement.GetProperty("value").GetString();
                _setText(Pk.SetEnvValues(_getText(), new Dictionary<string, string>
                {
                    ["PROXMOX_API_TOKEN_ID"] = full,
                    ["PROXMOX_API_TOKEN_SECRET"] = secret,
                    ["PROXMOX_API_INSECURE_TLS"] = "true",
                }));
                LoadValues();
                AppState.Toast($"Token {full} erstellt und eingetragen – jetzt speichern.", InfoBarSeverity.Success);
            }
            catch (Exception ex) { AppState.Toast("Token konnte nicht erstellt werden: " + ex.Message, InfoBarSeverity.Error); }
        }

        async void CheckCloudflare()
        {
            var token = Get("CLOUDFLARE_API_TOKEN");
            if (token.Length == 0) { AppState.Toast("Erst den Cloudflare-Token bei „API Token“ einfügen.", InfoBarSeverity.Warning); return; }
            try
            {
                using var http = new HttpClient { Timeout = TimeSpan.FromSeconds(20) };
                http.DefaultRequestHeaders.Authorization = new AuthenticationHeaderValue("Bearer", token);
                var verify = JsonDocument.Parse(await http.GetStringAsync("https://api.cloudflare.com/client/v4/user/tokens/verify"));
                if (!verify.RootElement.GetProperty("success").GetBoolean()) throw new InvalidOperationException("Token ungültig");
                var zonesDoc = JsonDocument.Parse(await http.GetStringAsync("https://api.cloudflare.com/client/v4/zones?per_page=50"));
                var zones = zonesDoc.RootElement.GetProperty("result").EnumerateArray().Select(z => z.GetProperty("name").GetString()).ToList();
                if (zones.Count == 0) { AppState.Toast("Token gültig, aber er sieht keine Zone – beim Erstellen „Zone Resources“ auf deine Domain setzen.", InfoBarSeverity.Warning); return; }

                var zoneBox = new ComboBox { Header = "Zone (Domain bei Cloudflare)", Width = 320 };
                foreach (var z in zones) zoneBox.Items.Add(z);
                zoneBox.SelectedItem = zones.Contains(Get("CLOUDFLARE_ZONE")) ? Get("CLOUDFLARE_ZONE") : zones[0];
                var domainBox = new TextBox { Header = "Cluster-Domain (Add-ons unter <name>.<domain>)", Width = 320 };
                void Suggest() => domainBox.Text = Get("CLOUDFLARE_DOMAIN").Length > 0 ? Get("CLOUDFLARE_DOMAIN") : "k8s." + zoneBox.SelectedItem;
                zoneBox.SelectionChanged += (_, _) => { if (Get("CLOUDFLARE_DOMAIN").Length == 0) domainBox.Text = "k8s." + zoneBox.SelectedItem; };
                Suggest();
                var dlg = new ContentDialog
                {
                    RequestedTheme = Res.Theme,
                    Title = "Cloudflare-Token ist gültig ✓",
                    Content = new StackPanel { Spacing = 12, Children = { zoneBox, domainBox, Ui.Hint("Beispiel: Zone schindel.xyz, Cluster-Domain k8s.schindel.xyz → Headlamp unter headlamp.k8s.schindel.xyz") } },
                    PrimaryButtonText = "Übernehmen",
                    CloseButtonText = "Abbrechen",
                    DefaultButton = ContentDialogButton.Primary,
                    XamlRoot = XamlRoot,
                };
                if (Application.Current.Resources.TryGetValue("DefaultContentDialogStyle", out var st) && st is Style style) dlg.Style = style;
                if (await dlg.ShowAsync() != ContentDialogResult.Primary) return;
                var zone = zoneBox.SelectedItem as string ?? "";
                var domain = domainBox.Text.Trim();
                _setText(Pk.SetEnvValues(_getText(), new Dictionary<string, string>
                {
                    ["CLOUDFLARE_ZONE"] = zone,
                    ["CLOUDFLARE_DOMAIN"] = domain.Length > 0 ? domain : zone,
                }));
                LoadValues();
                AppState.Toast("Cloudflare übernommen – jetzt speichern. Für TLS und DNS die Add-ons Cert-Manager und External-DNS einschalten.", InfoBarSeverity.Success);
            }
            catch (Exception ex) { AppState.Toast("Cloudflare-Prüfung fehlgeschlagen: " + ex.Message, InfoBarSeverity.Error); }
        }
    }
}
