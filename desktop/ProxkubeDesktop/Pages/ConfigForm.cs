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
        readonly StackPanel _groups = new() { Spacing = 10 };
        readonly TextBox _search = new() { PlaceholderText = "Einstellung suchen (z.B. token, worker, grafana) …", Width = 360, HorizontalAlignment = HorizontalAlignment.Left };
        readonly Dictionary<string, (FrameworkElement control, Action<string> set, Grid row, Expander group)> _fields = new();
        bool _updating;

        /// <summary>Deutsche Bereichstitel (die Feldnamen kommen aus proxkube).</summary>
        static readonly Dictionary<string, string> Titles = new()
        {
            ["CLUSTER IDENTITY"] = "Cluster",
            ["PROXMOX CONNECTION"] = "Proxmox-Verbindung",
            ["PROXMOX API TOKEN"] = "Proxmox-API-Token",
            ["HETZNER (DEPLOY_TARGET=hetzner only)"] = "Hetzner (nur DEPLOY_TARGET=hetzner)",
            ["VM TEMPLATE"] = "VM-Vorlage",
            ["KUBERNETES NETWORK"] = "Kubernetes-Netzwerk",
            ["CONTROL PLANE"] = "Control-Plane",
            ["WORKERS"] = "Worker",
            ["HAPROXY LOAD BALANCER (HA only)"] = "HAProxy-Load-Balancer (nur HA)",
            ["LOCAL ACCESS"] = "Lokaler Zugriff",
            ["CLOUDFLARE"] = "Cloudflare (Domain, DNS, TLS)",
            ["CLUSTER TOOLS"] = "Cluster-Werkzeuge",
            ["SECURITY BASELINE"] = "Sicherheits-Grundschutz",
        };

        /// <summary>Bereiche, die beim Öffnen aufgeklappt sind.</summary>
        static readonly HashSet<string> OpenByDefault = new() { "CLUSTER IDENTITY", "PROXMOX CONNECTION", "PROXMOX API TOKEN", "CONTROL PLANE", "WORKERS" };

        public ConfigForm(Func<string> getText, Action<string> setText)
        {
            _getText = getText;
            _setText = setText;
            _search.TextChanged += (_, _) => Filter();
            Content = new ScrollViewer
            {
                HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled,
                Padding = new Thickness(0, 0, 14, 0),
                Content = new StackPanel { Spacing = 12, Children = { _search, _groups } },
            };
        }

        /// <summary>Schema laden (einmal) und das Formular mit den Werten aus dem Text füllen.</summary>
        public async void Refresh()
        {
            if (_schema == null)
            {
                _groups.Children.Clear();
                _groups.Children.Add(Ui.Hint("Lade Einstellungen aus proxkube …"));
                try
                {
                    _schema = await Task.Run(LoadSchema);
                    _defaults = LoadDefaults();
                }
                catch (Exception ex)
                {
                    _groups.Children.Clear();
                    _groups.Children.Add(Ui.Hint("Formular nicht verfügbar: " + ex.Message + " – bitte die Ansicht „.env-Text“ nutzen."));
                    return;
                }
            }
            if (_fields.Count == 0) Build();
            LoadValues();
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

        void Build()
        {
            _groups.Children.Clear();
            foreach (var g in _schema)
            {
                var body = new StackPanel { Spacing = 14 };
                var helper = HelperFor(g.Title);
                if (helper != null) body.Children.Add(helper);
                var exp = new Expander
                {
                    Header = new TextBlock { Text = Titles.TryGetValue(g.Title, out var t) ? t : Pretty(g.Title), FontWeight = FontWeights.SemiBold },
                    IsExpanded = OpenByDefault.Contains(g.Title),
                    HorizontalAlignment = HorizontalAlignment.Stretch,
                    HorizontalContentAlignment = HorizontalAlignment.Stretch,
                    Content = body,
                };
                foreach (var f in g.Fields)
                {
                    var row = FieldRow(f, out var control, out var set);
                    body.Children.Add(row);
                    _fields[f.Key] = (control, set, row, exp);
                }
                _groups.Children.Add(exp);
            }
        }

        /// <summary>"GITOPS" → "GitOps"-ähnlich: erster Buchstabe groß, Rest klein (Akronyme bleiben lesbar genug).</summary>
        static string Pretty(string s) => s.Length <= 4 ? s : char.ToUpper(s[0]) + s.Substring(1).ToLowerInvariant();

        Grid FieldRow(Field f, out FrameworkElement control, out Action<string> set)
        {
            var g = new Grid { ColumnSpacing = 16 };
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1.2, GridUnitType.Star), MaxWidth = 460 });
            var info = new StackPanel { Spacing = 2 };
            info.Children.Add(new TextBlock { Text = f.Label, FontWeight = FontWeights.SemiBold, TextWrapping = TextWrapping.Wrap });
            if (!string.IsNullOrEmpty(f.Desc)) info.Children.Add(new TextBlock { Text = f.Desc, Style = Ui.St("HintText") });
            info.Children.Add(new TextBlock { Text = f.Key, FontSize = 11, Opacity = 0.5, FontFamily = new FontFamily("Cascadia Mono, Consolas"), IsTextSelectionEnabled = true });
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

        void Filter()
        {
            var q = _search.Text.Trim();
            foreach (var exp in _groups.Children.OfType<Expander>())
            {
                var any = false;
                foreach (var (key, f) in _fields.Where(x => x.Value.group == exp))
                {
                    var label = ((f.row.Children[0] as StackPanel)?.Children[0] as TextBlock)?.Text ?? "";
                    var hit = q.Length == 0 || key.Contains(q, StringComparison.OrdinalIgnoreCase) || label.Contains(q, StringComparison.OrdinalIgnoreCase);
                    f.row.Visibility = hit ? Visibility.Visible : Visibility.Collapsed;
                    any |= hit;
                }
                exp.Visibility = any ? Visibility.Visible : Visibility.Collapsed;
                if (q.Length > 0 && any) exp.IsExpanded = true;
            }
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
            var sp = new StackPanel { Spacing = 8, Padding = new Thickness(12), CornerRadius = new CornerRadius(8), Background = Res.Brush("LayerFillColorDefaultBrush", Windows.UI.Color.FromArgb(20, 255, 255, 255)) };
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
