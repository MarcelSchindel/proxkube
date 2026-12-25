using System.Globalization;
using System.Text.Json;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>
    /// Hetzner: aus einem gemieteten Server einen Proxmox-Host mit fertigem Cluster machen, oder erst einen mieten.
    /// Eine Bestellung geht immer nur einmal raus und erst, nachdem Preis und Servername bestätigt sind – geprüft wird
    /// das zusätzlich in der Engine (internal/hetzner/orders.go).
    /// </summary>
    public sealed class HetznerPage : ActionPage
    {
        protected override bool TwoColumns => false;

        const string RobotUrl = "https://robot.hetzner.com/server";
        static string LoginFile => Path.Combine(Config.Dir, "hetzner.env");

        sealed record Server(int Number, string Name, string Ip, string Product, string Dc, string Status, bool Cancelled, string PaidUntil);

        sealed record Offer(string Id, bool Market, string Name, string Cpu, int Ram, string Drives, bool Ssd, string Location,
                            string[] Description, double Monthly, double Setup, double Hourly, double Ipv4, string Currency, string Confirm)
        {
            /// <summary>In der Börse heißen alle Server „Server Auction“ – dort unterscheidet sie nur die Nummer.</summary>
            public string Title => Market ? $"{Cpu} · #{Id}" : Name;
        }

        readonly TextBox _user = Ui.Input("Webservice-Benutzer", "", "#ws+…", 220);
        readonly PasswordBox _password = new() { Header = "Webservice-Passwort", Width = 240, PasswordRevealMode = PasswordRevealMode.Peek };
        readonly TextBlock _loginState = new() { TextWrapping = TextWrapping.Wrap };
        readonly TextBox _name = Ui.Input("Clustername", "hetzner", "", 200);
        readonly StackPanel _servers = new() { Spacing = 8 };
        readonly ComboBox _kind = Ui.Combo("Angebot", new[] { "Serverbörse (gebraucht, stundengenau)", "Neue Server" }, 0, 330);
        readonly NumberBox _ram = Ui.Number("RAM ab (GB)", 64, 16, 2048, 130);
        readonly NumberBox _price = Ui.Number("Preis bis (pro Stunde)", double.NaN, 0, 100, 190);
        readonly ComboBox _country = Ui.Combo("Standort", new[] { "Alle Standorte", "Deutschland", "Finnland" }, 0, 170);
        readonly CheckBox _ssd = new() { Content = "Nur mit SSD", IsChecked = true };
        readonly CheckBox _noSetup = new() { Content = "Ohne Einrichtungsgebühr" };
        readonly StackPanel _offers = new() { Spacing = 8 };
        readonly StackPanel _orders = new() { Spacing = 8 };
        bool _calling;

        public HetznerPage() : base("Hetzner", "Vorschau: Ein gemieteter Server wird zum fertigen Cluster. Proxmox, Netz und Kubernetes richtet proxkube ein. proxkube ist ein unabhängiges Projekt, steht in keiner Verbindung zu Hetzner und nutzt nur deren öffentliche Schnittstellen.")
        {
            Add(Ui.Card("1 · Mit Hetzner verbinden",
                "Lege in Robot unter Einstellungen → „Webservice- und App-Einstellungen“ einen Webservice-Zugang an. Das ist nicht dein " +
                "Hetzner-Login. Zum Bestellen dort zusätzlich „Bestellungen“ freischalten. Der Zugang wird auf diesem PC verschlüsselt gespeichert.",
                Ui.Inline(_user, _password),
                Ui.Row(
                    Act("Speichern und prüfen", "\uE73E", SaveLogin, accent: true),
                    Ui.Btn("Robot öffnen", "\uE8A7", (_, _) => Tools.OpenUrl("https://robot.hetzner.com/preferences/index"))),
                _loginState));

            Add(Ui.Card("2 · Vorhandenen Server einrichten",
                "Installiert Debian 13 und Proxmox VE 9 aus dem Rescue-System und danach den Cluster (zusammen etwa 45 Minuten). " +
                "Alle Daten auf den Systemplatten werden dabei gelöscht. Nach einer Unterbrechung macht ein neuer Start dort weiter, wo es stehen blieb.",
                _name,
                Act("Server laden", "\uE72C", LoadServers),
                _servers));

            Add(Ui.Card("3 · Server mieten",
                "Preise inklusive IPv4-Adresse und Mehrwertsteuer, so wie Hetzner sie für dein Konto meldet. Auf Festplatten (HDD) läuft Kubernetes spürbar langsamer. Cloud-Server fehlen, weil Proxmox dort keine VMs starten kann.",
                Ui.Inline(_kind, _country, _ram, _price),
                Ui.Inline(_ssd, _noSetup),
                Act("Angebote suchen", "\uE721", Search),
                _offers));

            _price.PlaceholderText = "egal";
            _price.SmallChange = 0.01;
            Add(Ui.Card("4 · Laufende Kosten",
                "Geschätzt aus den bestätigten Preisen und der Zeit seit der Bestellung, inklusive Mehrwertsteuer. Es zählt die Rechnung von Hetzner.",
                new HetznerCostView(PlanCancel)));

            Add(Ui.Card("5 · Bestellungen",
                "Bestellungen von diesem PC. Ein Server kostet Geld, bis du ihn in Robot kündigst. Den Cluster zu löschen reicht nicht.",
                Ui.Row(
                    Act("Aktualisieren", "\uE72C", LoadOrders),
                    Ui.Btn("Kündigen in Robot", "\uE8A7", (_, _) => Tools.OpenUrl(RobotUrl))),
                _orders));
        }

        public override void Shown()
        {
            base.Shown();
            if (Demo.On) { ShowDemo(); return; }
            HetznerCosts.Refresh(TimeSpan.FromMinutes(1));
            if (_user.Text.Length == 0 && Login() is { } l) _user.Text = l["HETZNER_ROBOT_USER"];
            _password.PlaceholderText = Login() != null ? "gespeichert" : "";
            if (_loginState.Text.Length == 0) State(Login() != null ? "Zugang gespeichert." : "Noch kein Zugang gespeichert.", Res.TextSecondary);
        }

        void State(string text, Microsoft.UI.Xaml.Media.Brush color) => (_loginState.Text, _loginState.Foreground) = (text, color);

        // ── Engine ──────────────────────────────────────────────────────────────

        /// <summary>Zugang für die Engine – nur als Umgebungsvariable ihres Prozesses, nie auf der Befehlszeile.</summary>
        internal static Dictionary<string, string> Login()
        {
            try
            {
                if (!File.Exists(LoginFile)) return null;
                var env = Pk.ParseEnvText(EnvFile.Read(LoginFile));
                return env.GetValueOrDefault("HETZNER_ROBOT_USER", "").Length > 0 && env.GetValueOrDefault("HETZNER_ROBOT_PASSWORD", "").Length > 0 ? env : null;
            }
            catch (Exception ex) { App.Log("Hetzner-Zugang", ex); return null; }
        }

        /// <summary>Engine-Befehl mit JSON-Antwort; null nach einem Fehler (Meldung steht dann in target).</summary>
        async Task<JsonElement?> Call(string args, StackPanel target, string config = null)
        {
            if (_calling) return null;
            if (Login() is not { } login) { AppState.Toast("Erst Schritt 1: Zugang speichern.", InfoBarSeverity.Warning); return null; }
            _calling = true;
            target.Children.Clear();
            target.Children.Add(Ui.Hint("Frage Hetzner …"));
            try
            {
                var (code, text) = await Task.Run(() => Pk.RunQuick("hetzner " + args + " --json", 120000, config: config ?? EmptyConfig, extraEnv: login));
                target.Children.Clear();
                var start = text.IndexOfAny(new[] { '[', '{' });
                if (code == 0 && start >= 0) return JsonDocument.Parse(text[start..]).RootElement.Clone();
                Fail(target, Remote.FirstLine(text) ?? "keine Antwort");
            }
            catch (Exception ex)
            {
                target.Children.Clear();
                Fail(target, ex.Message);
            }
            finally { _calling = false; }
            return null;
        }

        /// <summary>Abfragen brauchen keine Cluster-Konfiguration; so liest die Engine auch keine.</summary>
        internal static string EmptyConfig => Path.Combine(Config.Dir, "hetzner-none.env");

        static void Fail(StackPanel target, string message) =>
            target.Children.Add(new TextBlock { Text = Lang.FromEngine(message.StartsWith("proxkube: ") ? message["proxkube: ".Length..] : message), Foreground = Res.Err, TextWrapping = TextWrapping.Wrap });

        async void SaveLogin()
        {
            var user = _user.Text.Trim();
            var old = Login();
            var pw = _password.Password.Length > 0 ? _password.Password : old != null && old["HETZNER_ROBOT_USER"] == user ? old["HETZNER_ROBOT_PASSWORD"] : "";
            if (user.Length == 0 || pw.Length == 0) { AppState.Toast("Benutzer und Passwort eintragen.", InfoBarSeverity.Warning); return; }
            if ((user + pw).IndexOfAny(new[] { '"', '\n', '\r' }) >= 0) { AppState.Toast("Anführungszeichen sind im Zugang nicht möglich.", InfoBarSeverity.Warning); return; }
            try
            {
                Directory.CreateDirectory(Config.Dir);
                EnvFile.Write(LoginFile, $"HETZNER_ROBOT_USER=\"{user}\"\nHETZNER_ROBOT_PASSWORD=\"{pw}\"\n");
            }
            catch (Exception ex) { AppState.Toast("Zugang konnte nicht gespeichert werden: " + ex.Message, InfoBarSeverity.Error); return; }
            _password.Password = "";
            _password.PlaceholderText = "gespeichert";
            // Nur ein Versuch: nach drei falschen Anmeldungen sperrt Hetzner die IP für zehn Minuten
            State("Prüfe …", Res.TextSecondary);
            if (await Call("servers", _servers) is { } list)
            {
                State("✓ Verbunden.", Res.Ok);
                ShowServers(list);
            }
            else State("Hetzner hat die Anmeldung nicht bestätigt. Die Meldung steht unter Schritt 2.", Res.Err);
        }

        // ── 2 · Vorhandener Server ──────────────────────────────────────────────

        async void LoadServers()
        {
            if (await Call("servers", _servers) is { } list) ShowServers(list);
        }

        static string S(JsonElement e, string k) => e.TryGetProperty(k, out var v) ? v.ValueKind == JsonValueKind.String ? v.GetString() ?? "" : v.ToString() : "";
        static double D(JsonElement e, string k) => e.TryGetProperty(k, out var v) && v.ValueKind == JsonValueKind.Number ? v.GetDouble() : 0;
        static bool B(JsonElement e, string k) => e.TryGetProperty(k, out var v) && v.ValueKind == JsonValueKind.True;

        void ShowServers(JsonElement list)
        {
            var all = list.EnumerateArray().Select(e => new Server((int)D(e, "server_number"), S(e, "server_name"), S(e, "server_ip"), S(e, "product"),
                S(e, "dc"), S(e, "status"), B(e, "cancelled"), S(e, "paid_until"))).ToList();
            if (all.Count == 0) _servers.Children.Add(Ui.Hint("In diesem Konto gibt es keinen dedizierten Server."));
            foreach (var s in all)
            {
                var note = s.Status != "ready" ? "wird noch bereitgestellt" : s.Cancelled ? $"gekündigt, läuft bis {s.PaidUntil}" : s.Ip.Length == 0 ? "ohne IPv4-Adresse nicht nutzbar" : "";
                var b = Act("Einrichten …", "\uE768", () => SetupServer(s));
                b.Visibility = s.Status == "ready" && s.Ip.Length > 0 ? Visibility.Visible : Visibility.Collapsed;
                _servers.Children.Add(RowCard($"{s.Product} · {(s.Name.Length > 0 ? s.Name : "#" + s.Number)}", string.Join(" · ", new[] { s.Ip, s.Dc, "#" + s.Number, note }.Where(x => x.Length > 0)), b));
            }
        }

        static Border RowCard(string title, string text, params UIElement[] right)
        {
            var g = new Grid { ColumnSpacing = 16 };
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            var sp = new StackPanel { Spacing = 2, VerticalAlignment = VerticalAlignment.Center };
            sp.Children.Add(Ui.Strong(title));
            sp.Children.Add(Ui.Hint(text));
            g.Children.Add(sp);
            var r = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 14, VerticalAlignment = VerticalAlignment.Center };
            foreach (var x in right) r.Children.Add(x);
            Grid.SetColumn(r, 1);
            g.Children.Add(r);
            return new Border { Child = g, Padding = new Thickness(0, 10, 0, 10), BorderThickness = new Thickness(0, 1, 0, 0), BorderBrush = Res.Theme == ElementTheme.Light ? Ui.Color(30, 0, 0, 0) : Ui.Color(30, 255, 255, 255) };
        }

        async void SetupServer(Server s)
        {
            if (!ClusterFile(s.Number, out var path)) return;
            if (!await Confirm("Server einrichten",
                    $"{s.Product} mit der Adresse {s.Ip} wird gelöscht und neu installiert. ALLE DATEN auf seinen Systemplatten gehen verloren.\n\n" +
                    "Hat proxkube den Server schon einmal eingerichtet, wird nichts gelöscht, sondern dort weitergemacht.",
                    "Löschen und einrichten", s.Ip)) return;
            StartSetup(path, $"--server {s.Number} --confirm {s.Ip}");
        }

        /// <summary>Konfigurationsdatei zum Clusternamen; false, wenn der Name nicht geht oder schon einem anderen Cluster gehört.</summary>
        bool ClusterFile(int server, out string path)
        {
            var name = _name.Text.Trim();
            path = Path.Combine(Config.ClustersDir, name + ".env");
            if (!System.Text.RegularExpressions.Regex.IsMatch(name, "^[a-z][a-z0-9-]{0,30}$") || name == SetupPage.PlaygroundName)
            {
                AppState.Toast("Name nur aus Kleinbuchstaben, Ziffern und - (nicht „spielwiese“).", InfoBarSeverity.Warning);
                return false;
            }
            if (!File.Exists(path)) return true;
            var env = Pk.ReadEnv(path);
            var number = env.GetValueOrDefault("HETZNER_SERVER_NUMBER", "");
            if (env.GetValueOrDefault("DEPLOY_TARGET", "") == "hetzner" && (number.Length == 0 || number == server.ToString())) return true;
            AppState.Toast($"Eine Konfiguration „{name}“ gibt es schon – anderen Namen wählen.", InfoBarSeverity.Warning);
            return false;
        }

        void StartSetup(string path, string args)
        {
            if (AppState.Main.Busy) { AppState.Toast("Es läuft gerade noch eine andere Aktion.", InfoBarSeverity.Warning); return; }
            if (Login() is not { } login) return;
            var name = Path.GetFileNameWithoutExtension(path);
            try
            {
                if (!File.Exists(path))
                {
                    var tpl = File.ReadAllText(Path.Combine(AppContext.BaseDirectory, "Assets", "proxkube.env.example"));
                    var key = AppState.Cfg.Key;
                    Directory.CreateDirectory(Config.ClustersDir);
                    EnvFile.Write(path, Pk.SetEnvValues(tpl, new Dictionary<string, string>
                    {
                        ["CLUSTER_NAME"] = name, ["DEPLOY_TARGET"] = "hetzner", ["KUBECONFIG_LOCAL"] = "$HOME/.kube/config-" + name,
                        ["PROXMOX_SSH_KEY"] = key, ["TEMPLATE_SSH_KEY_FILE"] = key + ".pub",
                        ["ADDON_LOCAL_PATH"] = "true", ["ADDON_METRICS_SERVER"] = "true", ["ADDON_HOMEPAGE"] = "true", ["ADDON_TRAEFIK"] = "true",
                    }));
                }
            }
            catch (Exception ex) { AppState.Toast("Konfiguration konnte nicht geschrieben werden: " + ex.Message, InfoBarSeverity.Error); return; }
            if (!AppState.Cfg.HasConfig) { AppState.Cfg.ActiveConfig = path; AppState.SaveConfig(); }

            var steps = new List<Step>
            {
                Pk.JobStep("Server einrichten", "hetzner", $"hetzner setup {args} --name {name}", config: path, extraEnv: login),
                // Erst jetzt umschalten: schlägt die Einrichtung fehl, bleibt der bisherige Cluster aktiv
                new Step("Zum neuen Cluster wechseln", (log, _) =>
                {
                    var done = new TaskCompletionSource();
                    if (!DispatcherQueue.TryEnqueue(() =>
                        {
                            try { AppState.UseCluster(path); AppState.Cfg.SetupDone = true; AppState.SaveConfig(); done.SetResult(); }
                            catch (Exception ex) { done.SetException(ex); }
                        })) done.SetResult();
                    return done.Task;
                }),
                Pk.JobStep("Cluster installieren", "install", "install", config: path),
            };
            steps.AddRange(AddonSteps(new[] { "local-path", "metrics-server", "traefik", "homepage" }, path));
            RunSteps("Hetzner-Server " + name, steps, ok =>
            {
                if (ok) AppState.Window?.Navigate("dash");
            });
        }

        // ── 3 · Mieten ──────────────────────────────────────────────────────────

        static string Num(double v) => v.ToString("0.00", CultureInfo.InvariantCulture);
        static string Money(double v, string cur) => HetznerCosts.Money(v, cur);

        async void Search()
        {
            var ram = double.IsNaN(_ram.Value) ? 16 : _ram.Value;
            var max = double.IsNaN(_price.Value) ? 0 : _price.Value;
            var market = _kind.SelectedIndex == 0;
            if (await Call($"offers {(market ? "--auction " : "")}--min-ram {Num(ram)} --max-hourly {max.ToString("0.####", CultureInfo.InvariantCulture)}{(_ssd.IsChecked == true ? " --ssd" : "")}{(_noSetup.IsChecked == true ? " --no-setup-fee" : "")}{new[] { "", " --country DE", " --country FI" }[Math.Max(0, _country.SelectedIndex)]} --limit 25", _offers) is { } list) ShowOffers(list);
        }

        void ShowOffers(JsonElement list)
        {
            var all = list.EnumerateArray().Select(e => new Offer(S(e, "id"), B(e, "market"), S(e, "name"), S(e, "cpu"), (int)D(e, "ramGB"),
                S(e, "drives"), B(e, "ssd"), S(e, "location"),
                e.TryGetProperty("description", out var d) && d.ValueKind == JsonValueKind.Array ? d.EnumerateArray().Select(x => x.GetString() ?? "").ToArray() : Array.Empty<string>(),
                D(e, "monthly"), D(e, "setup"), D(e, "hourly"), D(e, "ipv4Monthly"), S(e, "currency"), S(e, "confirm"))).ToList();
            if (all.Count == 0) _offers.Children.Add(Ui.Hint("Kein passendes Angebot. Preis erhöhen, weniger RAM wählen oder HDD zulassen."));
            foreach (var o in all)
            {
                var price = new StackPanel { VerticalAlignment = VerticalAlignment.Center };
                price.Children.Add(Ui.Strong(o.Hourly > 0 ? $"{Hour(o)} pro Stunde" : $"{Money(o.Monthly, o.Currency)} pro Monat"));
                if (o.Hourly > 0) price.Children.Add(Ui.Hint($"{Money(o.Monthly, o.Currency)} pro Monat"));
                price.Children.Add(new TextBlock
                {
                    Text = o.Setup > 0 ? $"+ {Money(o.Setup, o.Currency)} Einrichtung" : "keine Einrichtungsgebühr",
                    Foreground = o.Setup > 0 ? Res.Warn : Res.Ok, FontSize = 12.5,
                });
                _offers.Children.Add(RowCard($"{o.Title} · {o.Ram} GB RAM", string.Join(" · ", Details(o)), price,
                    Ui.Btn("Ansehen", "\uE8A7", (_, _) => Tools.OpenUrl(OfferUrl(o)), tip: "Dieses Angebot auf der Hetzner-Seite öffnen"),
                    Act("Bestellen …", "\uE7BF", () => Order(o))));
            }
        }

        /// <summary>Angebot auf der Hetzner-Seite: in der Börse über die Nummer gesucht, sonst die Produktseite des Modells.</summary>
        static string OfferUrl(Offer o)
        {
            var site = "https://www.hetzner.com/" + (Lang.En ? "" : "de/");
            if (o.Market) return site + "sb/?freetext=" + Uri.EscapeDataString(o.Id);
            var model = System.Text.RegularExpressions.Regex.Match(o.Id, "^[A-Za-z]{2,3}[0-9]{2,3}");
            return site + "dedicated-rootserver/" + (model.Success ? model.Value.ToLowerInvariant() + "/" : "");
        }

        static string Hour(Offer o) => o.Hourly.ToString("0.000", CultureInfo.CurrentCulture) + (o.Currency == "EUR" ? " €" : " " + o.Currency);

        static IEnumerable<string> Details(Offer o)
        {
            if (!o.Market) yield return o.Cpu;
            if (o.Drives.Length > 0) yield return o.Drives;
            yield return HetznerCosts.Place(o.Location);
        }

        async void Order(Offer o)
        {
            if (!ClusterFile(0, out var path)) return;
            var test = new RadioButton { Content = "Nur testen: Hetzner prüft die Bestellung, es entstehen keine Kosten", IsChecked = true, GroupName = "order" };
            var real = new RadioButton { Content = "Zahlungspflichtig bestellen", GroupName = "order" };
            var auto = new CheckBox { Content = $"Danach automatisch als Cluster „{_name.Text.Trim()}“ einrichten", IsChecked = o.Market, IsEnabled = false };
            var keep = new CheckBox { Content = "Automatisch wieder kündigen", IsEnabled = false };
            var hours = Ui.Number("Stunden nach der Lieferung", 4, 1, 8784, 220);
            hours.Visibility = Visibility.Collapsed;
            var keepHint = Ui.Hint("");
            keepHint.Visibility = Visibility.Collapsed;
            var typed = new TextBox { Header = o.Market ? $"Zur Bestätigung die Angebotsnummer {o.Confirm} eingeben" : $"Zur Bestätigung \"{o.Confirm}\" eingeben" };
            var dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme,
                Title = "Server bestellen",
                Content = new ScrollViewer
                {
                    Content = new StackPanel
                    {
                        Spacing = 12, MaxWidth = 480,
                        Children =
                        {
                            Ui.Strong(o.Title),
                            Ui.Hint(HetznerCosts.Place(o.Location)),
                            new TextBlock { Text = string.Join("\n", o.Description), TextWrapping = TextWrapping.Wrap },
                            Ui.Strong((o.Hourly > 0 ? $"{Hour(o)} pro Stunde · " : "") + $"{Money(o.Monthly, o.Currency)} pro Monat"),
                            Ui.Strong(o.Setup > 0 ? $"Dazu einmalig {Money(o.Setup, o.Currency)} Einrichtungsgebühr" : "Keine Einrichtungsgebühr"),
                            Ui.Hint($"Inklusive Mehrwertsteuer und IPv4-Adresse ({Money(o.Ipv4, o.Currency)} pro Monat). Der Server kostet Geld, bis du ihn in Robot kündigst." +
                                    (o.Market ? " Server aus der Börse rechnet Hetzner stundengenau ab." : o.Setup > 0 ? " Die Einrichtungsgebühr fällt auch bei sofortiger Kündigung an." : "")),
                            test, real, auto, keep, hours, keepHint,
                            Ui.Hint("Die Lieferung kann Minuten oder Tage dauern. Solange proxkube darauf wartet, sind andere Aktionen in der App gesperrt."),
                            typed,
                        },
                    },
                },
                PrimaryButtonText = "Test senden",
                CloseButtonText = "Abbrechen",
                DefaultButton = ContentDialogButton.Close,
                IsPrimaryButtonEnabled = false,
                XamlRoot = XamlRoot,
            };
            void Update()
            {
                dlg.IsPrimaryButtonEnabled = typed.Text.Trim().TrimStart('#') == o.Confirm;
                dlg.PrimaryButtonText = Lang.T(real.IsChecked == true ? "Zahlungspflichtig bestellen" : "Test senden");
                auto.IsEnabled = keep.IsEnabled = real.IsChecked == true;
                hours.Visibility = keepHint.Visibility = real.IsChecked == true && keep.IsChecked == true ? Visibility.Visible : Visibility.Collapsed;
                var h = double.IsNaN(hours.Value) ? 0 : hours.Value;
                keepHint.Text = $"Kostet etwa {Money(Math.Min(h * o.Hourly, o.Monthly) + o.Setup, o.Currency)}. " + CancelNote;
            }
            keep.Checked += (_, _) => Update();
            keep.Unchecked += (_, _) => Update();
            hours.ValueChanged += (_, _) => Update();
            typed.TextChanged += (_, _) => Update();
            real.Checked += (_, _) => Update();
            test.Checked += (_, _) => Update();
            if (await dlg.ShowAsync() != ContentDialogResult.Primary || typed.Text.Trim().TrimStart('#') != o.Confirm) return;
            var buy = real.IsChecked == true;

            var after = buy && keep.IsChecked == true ? double.IsNaN(hours.Value) ? 0 : hours.Value : 0;
            if (buy && keep.IsChecked == true)
            {
                // Erst die Aufgabe, dann die Bestellung: ohne sie würde der Server entgegen der Absprache weiterlaufen
                if (after <= 0) { AppState.Toast("Bitte angeben, nach wie vielen Stunden gekündigt werden soll. Es wurde nichts bestellt.", InfoBarSeverity.Warning); return; }
                if (!await ScheduleTask("Es wurde nichts bestellt.")) return;
            }

            // Genau ein Aufruf. Bleibt die Antwort aus, merkt sich die Engine das und nimmt keine weitere Bestellung an.
            var res = await Call($"order --product \"{o.Id}\" {(o.Market ? "--auction " : $"--location \"{o.Location}\" ")}--confirm \"{o.Confirm}\" --hourly-price {o.Hourly.ToString("0.####", CultureInfo.InvariantCulture)} " +
                                 $"--price {Num(o.Monthly)} --setup-price {Num(o.Setup)}{(buy ? " --buy" : "")}{(after > 0 ? " --cancel-after " + after.ToString("0.##", CultureInfo.InvariantCulture) : "")} --key \"{AppState.Cfg.Key.Replace("\\", "/")}\"", _orders);
            if (res is not { } r) return;
            if (!buy)
            {
                _orders.Children.Add(new TextBlock { Text = $"✓ Test bestanden: Hetzner würde die Bestellung von {o.Title} annehmen. Es wurde nichts gekauft.", Foreground = Res.Ok, TextWrapping = TextWrapping.Wrap });
                return;
            }
            AppState.AddHistory($"Hetzner-Server {o.Title} bestellt", true);
            AppState.Toast($"{o.Title} ist bestellt.", InfoBarSeverity.Success);
            var id = S(r, "transaction");
            ShowOrder(r);
            HetznerCosts.Refresh(TimeSpan.Zero);
            if (auto.IsChecked == true && Pk.SafeId(id)) StartSetup(path, "--order " + id);
        }

        const string CancelNote = "Bei der Kündigung gehen ALLE DATEN auf dem Server verloren. Sie läuft über eine Windows-Aufgabe auf diesem PC, auch bei " +
                                  "geschlossener App. Ist der PC dann aus, wird sie beim nächsten Einschalten nachgeholt; bis dahin kostet der Server weiter Geld.";

        static async Task<bool> ScheduleTask(string consequence)
        {
            try { await Task.Run(HetznerCancel.Schedule); return true; }
            catch (Exception ex)
            {
                App.Log("Hetzner-Kündigung planen", ex);
                AppState.Toast($"Windows konnte die Aufgabe nicht anlegen: {ex.Message} {consequence}", InfoBarSeverity.Error);
                return false;
            }
        }

        /// <summary>Automatische Kündigung eines laufenden Servers planen, ändern oder zurücknehmen.</summary>
        async void PlanCancel(HetznerCosts.Item i)
        {
            if (!Pk.SafeId(i.Order)) return;
            var hours = Ui.Number("Kündigen in … Stunden (ab jetzt)", 4, 1, 8784, 260);
            var typed = new TextBox { Header = $"Zur Bestätigung \"{i.Ip}\" eingeben" };
            var dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme,
                Title = "Automatisch kündigen",
                Content = new StackPanel { Spacing = 12, MaxWidth = 460, Children = { Ui.Strong($"{i.Name} · #{i.Server}"), hours, new TextBlock { Text = CancelNote, TextWrapping = TextWrapping.Wrap }, typed } },
                PrimaryButtonText = "Kündigung planen",
                SecondaryButtonText = i.KeepHours > 0 ? "Nicht mehr kündigen" : "",
                CloseButtonText = "Abbrechen",
                DefaultButton = ContentDialogButton.Close,
                IsPrimaryButtonEnabled = false,
                XamlRoot = XamlRoot,
            };
            typed.TextChanged += (_, _) => dlg.IsPrimaryButtonEnabled = typed.Text.Trim() == i.Ip && i.Ip.Length > 0;
            var res = await dlg.ShowAsync();
            if (res == ContentDialogResult.None || Login() is not { } login) return;
            var keep = res == ContentDialogResult.Secondary;
            if (!keep && (double.IsNaN(hours.Value) || !await ScheduleTask("Es wurde keine Kündigung geplant."))) return;
            var args = $"hetzner cancel --order {i.Order} " + (keep ? "--keep" : "--after " + hours.Value.ToString("0.##", CultureInfo.InvariantCulture));
            var (code, output) = await Task.Run(() => Pk.RunQuick(args, 120000, config: EmptyConfig, extraEnv: login));
            if (code != 0) AppState.Toast("Das hat nicht geklappt: " + Lang.FromEngine((Remote.FirstLine(output) ?? "keine Antwort").Replace("proxkube: ", "")), InfoBarSeverity.Error);
            else AppState.Toast(keep ? "Die Kündigung ist zurückgenommen. Der Server läuft weiter und kostet Geld." : "Die Kündigung ist geplant.", InfoBarSeverity.Success);
            HetznerCosts.Refresh(TimeSpan.Zero);
        }

        // ── 4 · Bestellungen ────────────────────────────────────────────────────

        async void LoadOrders()
        {
            if (await Call("orders", _orders) is not { } list) return;
            var all = list.EnumerateArray().Reverse().ToList();
            if (all.Count == 0) _orders.Children.Add(Ui.Hint("Noch keine Bestellung von diesem PC."));
            foreach (var r in all) ShowOrder(r);
        }

        void ShowOrder(JsonElement r)
        {
            var (id, state, status, server) = (S(r, "transaction"), S(r, "state"), S(r, "status"), (int)D(r, "server"));
            var text = state switch
            {
                "sending" or "unclear" => "Antwort von Hetzner fehlt. Bitte in Robot nachsehen und in 15 Minuten aktualisieren; bis dahin ist keine weitere Bestellung möglich.",
                "rejected" => "von Hetzner abgelehnt",
                "not placed" => "nicht bei Hetzner angekommen, nichts gekauft",
                _ => status switch { "ready" => $"geliefert · {S(r, "ip")} · #{server}", "cancelled" => "von Hetzner storniert", _ => "wird bereitgestellt" },
            };
            var b = Act("Einrichten", "\uE768", () => { if (ClusterFile(server, out var path)) StartSetup(path, "--order " + id); });
            b.Visibility = state == "placed" && status != "cancelled" && !B(r, "provisioned") && Pk.SafeId(id) ? Visibility.Visible : Visibility.Collapsed;
            _orders.Children.Add(RowCard($"{S(r, "name")} #{S(r, "product")} · {HetznerCosts.Place(S(r, "location"))}", text + (id.Length > 0 ? $" · {id}" : ""), b));
        }

        /// <summary>Bestellfenster mit Beispielangebot (Screenshots).</summary>
        internal void ShowOrderDemo() =>
            Order(new Offer("3140446", true, "Server Auction", "AMD Ryzen 5 3600", 64, "2x SSD M.2 NVMe 512 GB", true, "FSN1-DC14",
                new[] { "AMD Ryzen 5 3600", "4x RAM 16384 MB DDR4", "2x SSD M.2 NVMe 512 GB" }, 44.62, 0, 0.0715, 2.02, "EUR", "3140446"));

        void ShowDemo()
        {
            if (_offers.Children.Count > 0) return;
            _user.Text = "#ws+demo";
            State("✓ Verbunden.", Res.Ok);
            ShowServers(JsonDocument.Parse("""[{"server_number":2345678,"server_name":"homelab-fsn","server_ip":"203.0.113.24","product":"AX42","dc":"FSN1-DC18","status":"ready"}]""").RootElement);
            ShowOffers(JsonDocument.Parse("""
                [{"id":"3140446","market":true,"name":"Server Auction","cpu":"AMD Ryzen 5 3600","ramGB":64,"drives":"2x SSD M.2 NVMe 512 GB","ssd":true,"hourly":0.0715,"confirm":"3140446","location":"FSN1-DC14","description":[],"monthly":44.62,"setup":0,"currency":"EUR"},
                 {"id":"3140466","market":true,"name":"Server Auction","cpu":"Intel Xeon E-2276G","ramGB":128,"drives":"2x SSD U.2 NVMe 960 GB","ssd":true,"hourly":0.0944,"confirm":"3140466","location":"HEL1-DC2","description":[],"monthly":58.90,"setup":0,"currency":"EUR"}]
                """).RootElement);
        }
    }
}
