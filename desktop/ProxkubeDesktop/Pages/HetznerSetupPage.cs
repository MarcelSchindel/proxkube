using System.Globalization;
using System.Text.Json;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using ProxkubeDesktop.Core;
using static ProxkubeDesktop.Core.HetznerApi;

namespace ProxkubeDesktop.Pages
{
    /// <summary>
    /// Einrichtung auf einem Hetzner-Server: verbinden, Server wählen oder mieten, Name und Apps festlegen, einrichten.
    /// Eine Bestellung geht immer nur einmal raus und erst, nachdem Preis und Server bestätigt sind – geprüft wird das
    /// zusätzlich in der Engine (internal/hetzner/orders.go).
    /// </summary>
    public sealed class HetznerSetupPage : ActionPage
    {
        protected override bool TwoColumns => false;

        sealed record Server(int Number, string Name, string Ip, string Product, string Dc, string Status, bool Cancelled, string PaidUntil);

        sealed record Offer(string Id, bool Market, string Name, string Cpu, int Ram, string Drives, bool Ssd, string Location,
                            string[] Description, double Monthly, double Setup, double Hourly, double Ipv4, string Currency, string Confirm)
        {
            /// <summary>In der Börse heißen alle Server „Server Auction“ – dort unterscheidet sie nur die Nummer.</summary>
            public string Title => Market ? $"{Cpu} · #{Id}" : Name;
        }

        /// <summary>Was hinter einer Zeile in Schritt 2 steckt: ein vorhandener Server, eine offene Bestellung oder ein Angebot.</summary>
        sealed record Item(string Title, string Location, Server Server = null, string OrderId = null, Offer Offer = null)
        {
            /// <summary>FSN1-DC5 → FSN. Ein Cluster braucht kurze Wege, also einen gemeinsamen Standort.</summary>
            public string Site => new(Location.TakeWhile(char.IsLetter).ToArray());
        }

        /// <summary>Was in Schritt 2 gewählt ist und was der Knopf in Schritt 4 damit macht.</summary>
        sealed record Choice(string Title, string Text, string Button, Action Go);

        readonly SetupChoice _where = new(SetupWay.Hetzner);
        readonly TextBox _user = Ui.Input("Webservice-Benutzer", "", "#ws+…", 220);
        readonly PasswordBox _password = new() { Header = "Webservice-Passwort", Width = 240, PasswordRevealMode = PasswordRevealMode.Peek };
        readonly TextBlock _loginState = new() { TextWrapping = TextWrapping.Wrap };
        readonly StackPanel _servers = new() { Spacing = 8 };
        readonly ComboBox _kind = Ui.Combo("Angebot", new[] { "Serverbörse (gebraucht, stundengenau)", "Neue Server" }, 0, 330);
        readonly NumberBox _ram = Ui.Number("RAM ab (GB)", 64, 16, 2048, 130);
        readonly NumberBox _price = Ui.Number("Preis bis (pro Stunde)", double.NaN, 0, 100, 190);
        readonly ComboBox _country = Ui.Combo("Standort", new[] { "Alle Standorte", "Deutschland", "Finnland" }, 0, 170);
        readonly CheckBox _ssd = new() { Content = "Nur mit SSD", IsChecked = true };
        readonly CheckBox _noSetup = new() { Content = "Ohne Einrichtungsgebühr" };
        readonly StackPanel _offers = new() { Spacing = 8 };
        readonly ComboBox _size = Ui.Combo("Cluster auf", new[] { "1 Server", "3 Server (hochverfügbar)", "4 Server (hochverfügbar)", "5 Server (hochverfügbar)" }, 0, 260);
        readonly TextBlock _sizeHint = Ui.Hint("");
        readonly CheckBox _replicate = new() { Content = "Daten der Apps auf mehrere Server kopieren (Longhorn)", IsChecked = true, Visibility = Visibility.Collapsed };
        readonly CheckBox _template = new() { Content = "Abgesicherten Cluster einrichten (empfohlen)", IsChecked = true };
        // Domain: wird vor der Installation eingetragen, denn Zertifikate, DNS und Anmeldung hängen an ihr
        readonly PasswordBox _token = new() { Header = "Cloudflare-Token", Width = 300, PasswordRevealMode = PasswordRevealMode.Peek };
        readonly ComboBox _zone = new() { Header = "Domain", Width = 220, Visibility = Visibility.Collapsed };
        readonly TextBox _domain = Ui.Input("Für die Apps", "", "k8s.example.com", 260);
        readonly TextBlock _domainState = Ui.Hint("Ohne Domain sind die Apps nur über Port-Weiterleitung erreichbar, sie lässt sich später nachtragen.");
        readonly TextBox _name = Ui.Input("Clustername", "hetzner", "", 200);
        readonly BundlePicker _apps = new();
        readonly TextBlock _chosenText = new() { TextWrapping = TextWrapping.Wrap };
        readonly Button _go;
        readonly TextBlock _goText = new();
        readonly StackPanel _result = new() { Spacing = 8 };
        readonly List<(string key, Button button, TextBlock text)> _picks = new();
        readonly Dictionary<string, Item> _items = new();
        /// <summary>Gewählte Zeilen, wenn der Cluster auf mehrere Server kommt.</summary>
        readonly List<string> _group = new();
        string _chosen = "";
        Choice _choice;
        bool _loaded;

        public HetznerSetupPage() : base("Einrichtung", "Vorschau: In vier Schritten vom gemieteten Server zum laufenden Cluster. proxkube ist ein unabhängiges Projekt, steht in keiner Verbindung zu Hetzner und nutzt nur deren öffentliche Schnittstellen.")
        {
            Add(_where.Card());

            Add(Ui.Card("1 · Mit Hetzner verbinden",
                "Lege in Robot unter Einstellungen → „Webservice- und App-Einstellungen“ einen Webservice-Zugang an. Das ist nicht dein " +
                "Hetzner-Login. Zum Bestellen dort zusätzlich „Bestellungen“ freischalten. Der Zugang wird auf diesem PC verschlüsselt gespeichert.",
                Ui.Inline(_user, _password),
                Ui.Row(
                    Act("Speichern und prüfen", "\uE73E", SaveLogin, accent: true),
                    Ui.Btn("Robot öffnen", "\uE8A7", (_, _) => Tools.OpenUrl("https://robot.hetzner.com/preferences/index"))),
                _loginState));

            _price.PlaceholderText = "egal";
            _price.SmallChange = 0.01;
            Add(Ui.Card("2 · Server wählen",
                "Einen Server, den du schon hast, oder einen neuen. Preise inklusive IPv4-Adresse und Mehrwertsteuer, so wie Hetzner sie für dein Konto meldet. " +
                "Auf Festplatten (HDD) läuft Kubernetes spürbar langsamer. Cloud-Server fehlen, weil Proxmox dort keine VMs starten kann.",
                _size, _sizeHint,
                Ui.Strong("Deine Server"),
                _servers,
                Act("Server laden", "\uE72C", LoadServers),
                Ui.Strong("Neuen Server mieten"),
                Ui.Inline(_kind, _country, _ram, _price),
                Ui.Inline(_ssd, _noSetup),
                Act("Angebote suchen", "\uE721", Search),
                _offers));

            Add(Ui.Card("3 · Cluster festlegen",
                "Die Größe der VMs passt proxkube an den Server an, ändern geht später unter Konfiguration.",
                _name, _replicate,
                new StackPanel { Spacing = 2, Children = { _template, Ui.Hint("Passwörter verschlüsselt, Protokoll aller Änderungen, getrennte Apps, gehärtete Nodes, Überwachung und nächtliche Sicherung. Dauert etwa 20 Minuten länger.") } },
                Ui.Strong("Eigene Domain (freiwillig)"),
                Ui.Hint("Für Adressen wie immich.k8s.example.com mit Zertifikat. Die Domain muss bei Cloudflare liegen, der Token darf nur sie ändern."),
                Ui.Inline(_token, _zone, _domain),
                Ui.Row(Ui.Btn("Token bei Cloudflare erstellen", "\uE8A7", (_, _) => Tools.OpenUrl(Cloudflare.TokenUrl)), Ui.Btn("Token prüfen", "\uE73E", (_, _) => CheckDomain())),
                _domainState,
                _apps.Box));
            _domain.Visibility = Visibility.Collapsed;
            _token.PasswordChanged += (_, _) => { _zones = null; _zone.Visibility = _domain.Visibility = Visibility.Collapsed; };
            _zone.SelectionChanged += (_, _) => { if (_zone.SelectedItem is string z) _domain.Text = "k8s." + z; };

            _go = Act("", "\uE768", () => _choice?.Go(), accent: true);
            ((StackPanel)_go.Content).Children.RemoveAt(1);
            ((StackPanel)_go.Content).Children.Add(_goText);
            Add(Ui.Card("4 · Einrichten",
                "Installiert Debian 13 und Proxmox VE 9 aus dem Rescue-System, danach den Cluster und die Apps (zusammen etwa eine Stunde), ohne dass du noch etwas tun musst. " +
                "Alle Daten auf den Systemplatten werden dabei gelöscht. Nach einer Unterbrechung macht ein neuer Start dort weiter, wo es stehen blieb.",
                _chosenText, _go, _result));
            _size.SelectionChanged += (_, _) => SizeChosen();
            SizeChosen();
        }

        public override void Shown()
        {
            base.Shown();
            _where.Reset();
            if (Demo.On) { ShowDemo(); return; }
            _apps.Load();
            var login = Login();
            if (_user.Text.Length == 0 && login != null) _user.Text = login["HETZNER_ROBOT_USER"];
            _password.PlaceholderText = login != null ? "gespeichert" : "";
            if (_loginState.Text.Length == 0) State(login != null ? "Zugang gespeichert." : "Noch kein Zugang gespeichert.", Res.TextSecondary);
            if (login != null && !_loaded) { _loaded = true; LoadServers(); }
        }

        List<string> _zones;

        /// <summary>Token bei Cloudflare prüfen und seine Domains zur Wahl stellen; false, wenn er nicht geht.</summary>
        async Task<bool> CheckDomain()
        {
            var token = _token.Password.Trim();
            if (token.Length == 0) { AppState.Toast("Erst den Cloudflare-Token eintragen.", InfoBarSeverity.Warning); return false; }
            try
            {
                var zones = await Cloudflare.Zones(token);
                if (zones.Count == 0) { Domain("Der Token gilt, sieht aber keine Domain. Wähle beim Erstellen unter „Zone Resources“ deine Domain aus.", Res.Warn); return false; }
                _zones = zones;
                _zone.ItemsSource = zones;
                _zone.SelectedIndex = 0;
                _zone.Visibility = _domain.Visibility = Visibility.Visible;
                Domain("Der Token gilt. Die DNS-Einträge legt proxkube selbst an.", Res.Ok);
                return true;
            }
            catch (Exception ex) { Domain("Cloudflare-Prüfung fehlgeschlagen: " + ex.Message, Res.Err); return false; }
        }

        void Domain(string text, Microsoft.UI.Xaml.Media.Brush color) => (_domainState.Text, _domainState.Foreground) = (text, color);

        /// <summary>Einstellungen zur Domain für die Konfiguration; null, wenn die Eingaben nicht passen.</summary>
        Dictionary<string, string> DomainValues()
        {
            var values = new Dictionary<string, string>();
            if (_token.Password.Trim().Length == 0) return values;
            var (zone, domain) = (_zone.SelectedItem as string ?? "", _domain.Text.Trim().ToLowerInvariant());
            if (_zones == null) { AppState.Toast("Bitte erst „Token prüfen“ und die Domain wählen.", InfoBarSeverity.Warning); return null; }
            if (domain != zone && !domain.EndsWith("." + zone) || !System.Text.RegularExpressions.Regex.IsMatch(domain, @"^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$"))
            {
                AppState.Toast($"Die Adresse für die Apps muss zu {zone} gehören, zum Beispiel k8s.{zone}.", InfoBarSeverity.Warning);
                return null;
            }
            values["CLOUDFLARE_API_TOKEN"] = _token.Password.Trim();
            values["CLOUDFLARE_ZONE"] = zone;
            values["CLOUDFLARE_DOMAIN"] = domain;
            return values;
        }

        void State(string text, Microsoft.UI.Xaml.Media.Brush color) => (_loginState.Text, _loginState.Foreground) = (text, color);

        // ── Auswahl ─────────────────────────────────────────────────────────────

        /// <summary>Auf wie viele Server der Cluster kommt.</summary>
        int Count => _size.SelectedIndex <= 0 ? 1 : _size.SelectedIndex + 2;

        void SizeChosen()
        {
            _group.Clear();
            _replicate.Visibility = Count > 1 ? Visibility.Visible : Visibility.Collapsed;
            _sizeHint.Text = Count > 1
                ? $"Wähle {Count} Server am selben Standort. Fällt einer davon aus, läuft der Cluster weiter. proxkube verbindet sie über ein privates Netz von Hetzner (kostenlos) zu einem Proxmox-Cluster."
                : "Der einfachste Weg. Fällt der Server aus, steht auch der Cluster.";
            Choose("", null);
        }

        /// <summary>Knopf „Auswählen“ in einer Zeile. Auf einem Server ist höchstens eine Zeile gewählt, sonst so viele wie nötig.</summary>
        Button Pick(string key, Choice c, Item item)
        {
            _items[key] = item;
            var text = new TextBlock();
            var b = new Button { Content = text, MinWidth = 120, MinHeight = 36 };
            b.Click += (_, _) => { if (Count > 1) Toggle(key); else Choose(key, c); };
            _picks.Add((key, b, text));
            Mark(key, b, text);
            return b;
        }

        void Mark(string key, Button b, TextBlock text)
        {
            var on = key == _chosen || _group.Contains(key);
            text.Text = on ? "✓ Ausgewählt" : "Auswählen";
            if (on) b.Style = Ui.St("AccentButtonStyle");
            else b.ClearValue(FrameworkElement.StyleProperty);
        }

        void Choose(string key, Choice c)
        {
            (_chosen, _choice) = (key, c);
            if (c == null && Count > 1) { UpdateGroup(); return; }
            Present();
        }

        void Present(string missing = "Noch kein Server gewählt (Schritt 2).")
        {
            var c = _choice;
            foreach (var p in _picks) Mark(p.key, p.button, p.text);
            _chosenText.Text = c == null ? missing : $"{c.Title}\n{c.Text}";
            _chosenText.Foreground = c == null ? Res.Warn : Res.Text;
            _go.Visibility = c == null ? Visibility.Collapsed : Visibility.Visible;
            _goText.Text = Lang.T(c?.Button ?? "");
        }

        /// <summary>Alle Zeilen einer Liste vergessen, bevor sie neu geladen wird.</summary>
        void Forget(string prefix)
        {
            _picks.RemoveAll(p => p.key.StartsWith(prefix));
            foreach (var k in _items.Keys.Where(k => k.StartsWith(prefix)).ToList()) _items.Remove(k);
            if (_group.RemoveAll(k => k.StartsWith(prefix)) > 0 || _chosen.StartsWith(prefix)) Choose("", null);
        }

        void Toggle(string key)
        {
            if (!_group.Remove(key))
            {
                var it = _items[key];
                var first = _group.Count > 0 ? _items[_group[0]] : null;
                if (first != null && ((first.Offer != null) != (it.Offer != null) || first.Offer?.Market != it.Offer?.Market))
                {
                    AppState.Toast("Bestellte und neue Server lassen sich nicht mischen. Bestelle den fehlenden erst einzeln, danach stehen alle unter „Deine Server“.", InfoBarSeverity.Warning);
                    return;
                }
                if (first != null && first.Site != it.Site) { AppState.Toast("Alle Server müssen am selben Standort stehen.", InfoBarSeverity.Warning); return; }
                if (it.Offer is { Market: false }) _group.Clear();   // ein Modell, davon so viele wie nötig
                else if (_group.Count >= Count) { AppState.Toast($"Es sind schon {Count} Server gewählt. Wähle erst einen ab.", InfoBarSeverity.Informational); return; }
                _group.Add(key);
            }
            UpdateGroup();
        }

        void UpdateGroup()
        {
            var items = _group.Select(k => _items[k]).ToList();
            if (items.Count == 1 && items[0].Offer is { Market: false }) items = Enumerable.Repeat(items[0], Count).ToList();
            _choice = null;
            if (items.Count == Count)
            {
                var text = string.Join("\n", items.Select(i => $"{i.Title} · {HetznerCosts.Place(i.Location)}"));
                _choice = items[0].Offer != null
                    ? new Choice($"{Count} Server", text, "Server bestellen …", () => Order(items.Select(i => i.Offer).ToArray()))
                    : new Choice($"{Count} Server", text, "Server einrichten …", () => SetupGroup(items));
            }
            Present($"{items.Count} von {Count} Servern gewählt (Schritt 2).");
        }

        // ── 1 · Verbinden ───────────────────────────────────────────────────────

        async void SaveLogin()
        {
            var user = _user.Text.Trim();
            var old = Login();
            var pw = _password.Password.Length > 0 ? _password.Password : old != null && old["HETZNER_ROBOT_USER"] == user ? old["HETZNER_ROBOT_PASSWORD"] : "";
            if (user.Length == 0 || pw.Length == 0) { AppState.Toast("Benutzer und Passwort eintragen.", InfoBarSeverity.Warning); return; }
            if ((user + pw).IndexOfAny(new[] { '"', '\n', '\r' }) >= 0) { AppState.Toast("Anführungszeichen sind im Zugang nicht möglich.", InfoBarSeverity.Warning); return; }
            try { HetznerApi.SaveLogin(user, pw); }
            catch (Exception ex) { AppState.Toast("Zugang konnte nicht gespeichert werden: " + ex.Message, InfoBarSeverity.Error); return; }
            _password.Password = "";
            _password.PlaceholderText = "gespeichert";
            // Nur ein Versuch: nach drei falschen Anmeldungen sperrt Hetzner die IP für zehn Minuten
            State("Prüfe …", Res.TextSecondary);
            if (await ListServers()) State("✓ Verbunden.", Res.Ok);
            else State("Hetzner hat die Anmeldung nicht bestätigt. Die Meldung steht unter Schritt 2.", Res.Err);
        }

        // ── 2 · Deine Server ────────────────────────────────────────────────────

        async void LoadServers()
        {
            if (await ListServers()) State("✓ Verbunden.", Res.Ok);
        }

        async Task<bool> ListServers()
        {
            if (await Call("servers", _servers) is not { } servers) return false;
            // bestellte, noch nicht gelieferte Server gehören auch dazu
            var orders = await Call("orders", _servers);
            _servers.Children.Clear();
            ShowServers(servers, orders);
            return true;
        }

        void ShowServers(JsonElement list, JsonElement? orders)
        {
            Forget("server-");
            foreach (var s in list.EnumerateArray().Select(e => new Server((int)D(e, "server_number"), S(e, "server_name"), S(e, "server_ip"), S(e, "product"),
                         S(e, "dc"), S(e, "status"), B(e, "cancelled"), S(e, "paid_until"))))
            {
                var note = s.Status != "ready" ? "wird noch bereitgestellt" : s.Cancelled ? $"gekündigt, läuft bis {s.PaidUntil}" : s.Ip.Length == 0 ? "ohne IPv4-Adresse nicht nutzbar" : "";
                var title = $"{s.Product} · {(s.Name.Length > 0 ? s.Name : "#" + s.Number)}";
                var text = string.Join(" · ", new[] { s.Ip, HetznerCosts.Place(s.Dc), "#" + s.Number, note }.Where(x => x.Length > 0));
                var b = Pick("server-" + s.Number, new Choice(title, text, "Server einrichten …", () => SetupServer(s)), new Item(title, s.Dc, Server: s));
                b.Visibility = s.Status == "ready" && s.Ip.Length > 0 ? Visibility.Visible : Visibility.Collapsed;
                _servers.Children.Add(RowCard(title, text, b));
            }
            if (orders is { } o)
                foreach (var r in o.EnumerateArray().Where(r => S(r, "state") == "placed" && S(r, "status") is not ("ready" or "cancelled") && Pk.SafeId(S(r, "transaction"))))
                {
                    var (id, title) = (S(r, "transaction"), $"{S(r, "name")} #{S(r, "product")}");
                    var text = $"bestellt, wird bereitgestellt · {HetznerCosts.Place(S(r, "location"))}";
                    _servers.Children.Add(RowCard(title, text, Pick("server-" + id, new Choice(title, text, "Einrichten, sobald er geliefert ist",
                        () => { if (ClusterFile("", out var path)) StartSetup(path, "--order " + id); }), new Item(title, S(r, "location"), OrderId: id))));
                }
            if (_servers.Children.Count == 0) _servers.Children.Add(Ui.Hint("In diesem Konto gibt es keinen dedizierten Server."));
        }

        // ── 2 · Mieten ──────────────────────────────────────────────────────────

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
            Forget("offer-");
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
                    Pick("offer-" + o.Id + o.Location, new Choice(o.Title, $"{HetznerCosts.Place(o.Location)} · {(o.Hourly > 0 ? $"{Hour(o)} pro Stunde" : $"{Money(o.Monthly, o.Currency)} pro Monat")}", "Server bestellen …", () => Order(o)), new Item(o.Title, o.Location, Offer: o))));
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

        // ── 4 · Einrichten ──────────────────────────────────────────────────────

        async void SetupServer(Server s)
        {
            if (!ClusterFile(s.Number.ToString(), out var path)) return;
            if (!await Confirm("Server einrichten",
                    $"{s.Product} mit der Adresse {s.Ip} wird gelöscht und neu installiert. ALLE DATEN auf seinen Systemplatten gehen verloren.\n\n" +
                    "Hat proxkube den Server schon einmal eingerichtet, wird nichts gelöscht, sondern dort weitergemacht.",
                    "Löschen und einrichten", s.Ip)) return;
            StartSetup(path, $"--server {s.Number} --confirm {s.Ip}");
        }

        async void SetupGroup(List<Item> items)
        {
            var servers = items.Where(i => i.Server != null).Select(i => i.Server).ToList();
            var orders = items.Where(i => i.OrderId != null).Select(i => i.OrderId).ToList();
            if (!ClusterFile(orders.Count == 0 ? string.Join(",", servers.Select(s => s.Number)) : "", out var path)) return;
            if (servers.Count > 0 && !await Confirm("Server einrichten",
                    "Diese Server werden gelöscht und neu installiert. ALLE DATEN auf ihren Systemplatten gehen verloren:\n\n" +
                    string.Join("\n", servers.Select(s => $"{s.Product} · {s.Ip} · #{s.Number}")) +
                    "\n\nHat proxkube sie schon einmal für diesen Cluster eingerichtet, wird nichts gelöscht, sondern dort weitergemacht.",
                    "Löschen und einrichten", _name.Text.Trim())) return;
            var args = new List<string>();
            if (orders.Count > 0) args.Add("--orders " + string.Join(",", orders));
            if (servers.Count > 0) args.Add($"--servers {string.Join(",", servers.Select(s => s.Number))} --confirm {string.Join(",", servers.Select(s => s.Ip))}");
            StartSetup(path, string.Join(" ", args), items.Count);
        }

        /// <summary>Konfigurationsdatei zum Clusternamen; false, wenn der Name nicht geht oder schon einem anderen Cluster gehört.</summary>
        /// <param name="servers">Nummern der Server, durch Komma getrennt; leer, solange sie noch nicht feststehen.</param>
        bool ClusterFile(string servers, out string path)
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
            if (env.GetValueOrDefault("DEPLOY_TARGET", "") == "hetzner" && (number.Length == 0 || number.Split(',').ToHashSet().SetEquals(servers.Split(',')))) return true;
            AppState.Toast($"Eine Konfiguration „{name}“ gibt es schon – anderen Namen wählen.", InfoBarSeverity.Warning);
            return false;
        }

        void StartSetup(string path, string args, int servers = 1)
        {
            var replicated = servers > 1 && _replicate.IsChecked == true;
            if (AppState.Main.Busy) { AppState.Toast("Es läuft gerade noch eine andere Aktion.", InfoBarSeverity.Warning); return; }
            if (Login() is not { } login) return;
            if (DomainValues() is not { } domain) return;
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
                if (domain.Count > 0) EnvFile.Write(path, Pk.SetEnvValues(EnvFile.Read(path), domain));
            }
            catch (Exception ex) { AppState.Toast("Konfiguration konnte nicht geschrieben werden: " + ex.Message, InfoBarSeverity.Error); return; }
            if (!AppState.Cfg.HasConfig) { AppState.Cfg.ActiveConfig = path; AppState.SaveConfig(); }

            var steps = new List<Step>
            {
                Pk.JobStep("Server einrichten", "hetzner", $"hetzner setup {args} --name {name}{(replicated ? " --replicated-storage" : "")}", config: path, extraEnv: login),
                // Erst jetzt umschalten: schlägt die Einrichtung fehl, bleibt der bisherige Cluster aktiv
                new Step("Zum neuen Cluster wechseln", (log, _) =>
                {
                    var done = new TaskCompletionSource();
                    if (!DispatcherQueue.TryEnqueue(() =>
                        {
                            try { AppState.UseCluster(path); AppState.Cfg.SetupDone = true; AppState.SaveConfig(); AppState.RefreshSnapshot(); done.SetResult(); }
                            catch (Exception ex) { done.SetException(ex); }
                        })) done.SetResult();
                    return done.Task;
                }),
            };
            var secured = _template.IsChecked == true;
            if (secured) steps.Add(Pk.JobStep("Absicherung vorbereiten", "production", "production setup", config: path));
            steps.Add(Pk.JobStep("Cluster installieren", "install", "install", config: path));
            if (secured) steps.Add(Pk.JobStep("Add-ons, Sicherung und Prüfung", "production", "production up", config: path));
            else if (domain.Count > 0)
            {
                steps.Add(Pk.JobStep("cert-manager installieren", "addon", "addon install cert-manager", config: path));
                steps.Add(Pk.JobStep("ExternalDNS installieren", "addon", "addon install external-dns", config: path));
            }
            if (!secured) steps.AddRange(AddonSteps(new[] { replicated ? "longhorn" : "local-path", "metrics-server", "traefik", "homepage" }, path));
            steps.AddRange(_apps.Steps(path));
            if (servers > 1) steps.Add(Pk.JobStep("Ausfallsicherheit prüfen", "ha", "ha check", config: path));
            UseInstallView(servers);
            RunSteps("Hetzner-Server " + name, steps, ok =>
            {
                if (secured) ShowKey(path);
                if (!ok) return;
                if (secured && !AppState.Cfg.MaintEnabled) { AppState.Cfg.MaintEnabled = true; AppState.SaveConfig(); }
                if (!secured) AppState.Window?.Navigate("dash");
            });
        }

        /// <summary>Bleibt stehen, bis man es gelesen hat: Ohne den Schlüssel ist eine Cluster-Sicherung auf neuen Servern wertlos.</summary>
        void ShowKey(string path)
        {
            string key;
            try { key = Pk.ReadEnv(path).GetValueOrDefault("SECRETS_ENCRYPTION_KEY", ""); }
            catch (Exception ex) { App.Log("Schlüssel", ex); return; }
            if (key.Length == 0) return;
            _result.Children.Clear();
            _result.Children.Add(Ui.Strong("Bewahre den Schlüssel dieses Clusters auf"));
            _result.Children.Add(Ui.Hint("Mit ihm sind die Passwörter im Cluster verschlüsselt. Ohne ihn lässt sich eine Cluster-Sicherung auf neuen Servern nicht verwenden. Lege ihn in deinen Passwort-Manager."));
            _result.Children.Add(Ui.Row(
                Ui.Btn("Schlüssel kopieren", "\uE8C8", (_, _) =>
                {
                    var data = new Windows.ApplicationModel.DataTransfer.DataPackage();
                    data.SetText(key);
                    Windows.ApplicationModel.DataTransfer.Clipboard.SetContent(data);
                    AppState.Toast("Schlüssel kopiert.", InfoBarSeverity.Success);
                }),
                Ui.Btn("Zur Übersicht", "\uE80F", (_, _) => AppState.Window?.Navigate("dash"))));
        }

        /// <summary>Ein Angebot bestellen oder mehrere mit einer gemeinsamen Bestätigung.</summary>
        async void Order(params Offer[] offers)
        {
            if (!ClusterFile("", out var path)) return;
            var many = offers.Length > 1;
            var o = offers[0];
            var place = o.Location;
            if (many)
                // Summe aller Angebote; bestätigt wird der Gesamtpreis, denn eine einzelne Nummer sagt hier nichts aus
                o = o with
                {
                    Monthly = Math.Round(offers.Sum(x => x.Monthly), 2), Setup = Math.Round(offers.Sum(x => x.Setup), 2), Hourly = offers.Sum(x => x.Hourly), Ipv4 = offers.Sum(x => x.Ipv4),
                    Confirm = Num(Math.Round(offers.Sum(x => x.Monthly), 2)), Description = offers.Select(x => $"{x.Title} · {x.Ram} GB RAM · {x.Drives}").ToArray(),
                };
            var title = many ? $"{offers.Length} Server" : o.Title;
            string Typed(string s) => many ? s.Trim().Replace(',', '.') : s.Trim().TrimStart('#');
            var test = new RadioButton { Content = "Nur testen: Hetzner prüft die Bestellung, es entstehen keine Kosten", IsChecked = true, GroupName = "order" };
            var real = new RadioButton { Content = "Zahlungspflichtig bestellen", GroupName = "order" };
            var auto = new CheckBox { Content = $"Danach automatisch als Cluster „{_name.Text.Trim()}“ einrichten", IsChecked = o.Market, IsEnabled = false };
            var keep = new CheckBox { Content = "Automatisch wieder kündigen", IsEnabled = false };
            var hours = Ui.Number("Stunden nach der Lieferung", 4, 1, 8784, 220);
            hours.Visibility = Visibility.Collapsed;
            var keepHint = Ui.Hint("");
            keepHint.Visibility = Visibility.Collapsed;
            var typed = new TextBox { Header = many ? $"Zur Bestätigung den Gesamtpreis pro Monat eingeben: {o.Confirm}" : o.Market ? $"Zur Bestätigung die Angebotsnummer {o.Confirm} eingeben" : $"Zur Bestätigung \"{o.Confirm}\" eingeben" };
            var dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme,
                Title = many ? $"{offers.Length} Server bestellen" : "Server bestellen",
                Content = new ScrollViewer
                {
                    Content = new StackPanel
                    {
                        Spacing = 12, MaxWidth = 480,
                        Children =
                        {
                            Ui.Strong(many ? "Für einen hochverfügbaren Cluster" : title),
                            Ui.Hint(HetznerCosts.Place(place)),
                            new TextBlock { Text = string.Join("\n", o.Description), TextWrapping = TextWrapping.Wrap },
                            Ui.Strong((many ? "Zusammen " : "") + (o.Hourly > 0 ? $"{Hour(o)} pro Stunde · " : "") + $"{Money(o.Monthly, o.Currency)} pro Monat"),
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
                dlg.IsPrimaryButtonEnabled = Typed(typed.Text) == o.Confirm;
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
            if (await dlg.ShowAsync() != ContentDialogResult.Primary || Typed(typed.Text) != o.Confirm) return;
            var buy = real.IsChecked == true;

            var after = buy && keep.IsChecked == true ? double.IsNaN(hours.Value) ? 0 : hours.Value : 0;
            if (buy && keep.IsChecked == true)
            {
                // Erst die Aufgabe, dann die Bestellung: ohne sie würde der Server entgegen der Absprache weiterlaufen
                if (after <= 0) { AppState.Toast("Bitte angeben, nach wie vielen Stunden gekündigt werden soll. Es wurde nichts bestellt.", InfoBarSeverity.Warning); return; }
                if (!await ScheduleTask("Es wurde nichts bestellt.")) return;
            }

            // Genau ein Aufruf. Bleibt die Antwort aus, merkt sich die Engine das und nimmt keine weitere Bestellung an.
            var res = await Call($"order --product \"{string.Join(",", offers.Select(x => x.Id))}\" {(o.Market ? "--auction " : $"--location \"{o.Location}\" ")}--confirm \"{o.Confirm}\" --hourly-price {o.Hourly.ToString("0.####", CultureInfo.InvariantCulture)} " +
                                 $"--price {Num(o.Monthly)} --setup-price {Num(o.Setup)}{(buy ? " --buy" : "")}{(after > 0 ? " --cancel-after " + after.ToString("0.##", CultureInfo.InvariantCulture) : "")} --key \"{AppState.Cfg.Key.Replace("\\", "/")}\"", _result);
            if (res is not { } r) return;
            if (!buy)
            {
                _result.Children.Add(new TextBlock { Text = $"✓ Test bestanden: Hetzner würde die Bestellung von {title} annehmen. Es wurde nichts gekauft.", Foreground = Res.Ok, TextWrapping = TextWrapping.Wrap });
                return;
            }
            var ids = many ? r.GetProperty("orders").EnumerateArray().Select(x => S(x, "transaction")).ToList() : new List<string> { S(r, "transaction") };
            if (many && S(r, "error") is { Length: > 0 } error)
            {
                // Nur ein Teil ist bestellt. Nichts wiederholen und nichts einrichten – das entscheidet der Benutzer.
                AppState.AddHistory($"Hetzner: {ids.Count} von {offers.Length} Servern bestellt", false);
                Forget("offer-");
                _offers.Children.Clear();
                Choose("", null);
                LoadServers();
                _result.Children.Add(new TextBlock
                {
                    Text = $"{ids.Count} von {offers.Length} Servern sind bestellt und kosten Geld. Der Rest nicht: {Error(error)}\n" +
                           "Bestelle einen Ersatz einzeln, danach kannst du alle zusammen unter „Deine Server“ auswählen und einrichten. Oder kündige die bestellten auf der Seite „Hetzner“.",
                    Foreground = Res.Err, TextWrapping = TextWrapping.Wrap,
                });
                HetznerCosts.Refresh(TimeSpan.Zero);
                return;
            }
            AppState.AddHistory($"Hetzner-Server {title} bestellt", true);
            // Diese Angebote sind vergeben. Blieben sie gewählt, ließen sich die gelieferten Server unter „Deine Server“ nicht auswählen.
            Forget("offer-");
            _offers.Children.Clear();
            AppState.Toast($"{title} bestellt.", InfoBarSeverity.Success);
            _result.Children.Add(Ui.Hint("Bestellung, Kosten und Kündigung stehen auf der Seite „Hetzner“."));
            Choose("", null);
            (_chosenText.Text, _chosenText.Foreground) = ($"✓ {title} bestellt.", Res.Ok);
            HetznerCosts.Refresh(TimeSpan.Zero);
            if (auto.IsChecked == true && ids.All(Pk.SafeId)) StartSetup(path, (many ? "--orders " : "--order ") + string.Join(",", ids), offers.Length);
        }

        /// <summary>Bestellfenster mit Beispielangebot (Screenshots).</summary>
        internal void ShowOrderDemo() =>
            Order(new Offer("3140446", true, "Server Auction", "AMD Ryzen 5 3600", 64, "2x SSD M.2 NVMe 512 GB", true, "FSN1-DC14",
                new[] { "AMD Ryzen 5 3600", "4x RAM 16384 MB DDR4", "2x SSD M.2 NVMe 512 GB" }, 44.62, 0, 0.0715, 2.02, "EUR", "3140446"));

        /// <summary>Drei Server für einen hochverfügbaren Cluster (Screenshots).</summary>
        internal void ShowGroupDemo(bool order)
        {
            _size.SelectedIndex = 1;
            var offers = new[] { ("3140446", "AMD Ryzen 5 3600", 44.62, 0.0715), ("3140466", "Intel Core i7-8700", 42.10, 0.0675), ("3140471", "Intel Xeon E-2276G", 48.90, 0.0784) }
                .Select(x => new Offer(x.Item1, true, "Server Auction", x.Item2, 64, "2x SSD M.2 NVMe 512 GB", true, "FSN1-DC14", Array.Empty<string>(), x.Item3, 0, x.Item4, 2.02, "EUR", x.Item1)).ToArray();
            if (order) { Order(offers); return; }
            _offers.Children.Clear();
            ShowOffers(JsonDocument.Parse(JsonSerializer.Serialize(offers.Select(x => new { id = x.Id, market = true, name = x.Name, cpu = x.Cpu, ramGB = x.Ram, drives = x.Drives, ssd = true, hourly = x.Hourly, confirm = x.Confirm, location = x.Location, monthly = x.Monthly, setup = 0, currency = "EUR" }))).RootElement);
            foreach (var x in offers.Take(2)) Toggle("offer-" + x.Id + x.Location);
        }

        void ShowDemo()
        {
            if (_offers.Children.Count > 0) return;
            _user.Text = "#ws+demo";
            State("✓ Verbunden.", Res.Ok);
            ShowServers(JsonDocument.Parse("""[{"server_number":2345678,"server_name":"homelab-fsn","server_ip":"203.0.113.24","product":"AX42","dc":"FSN1-DC18","status":"ready"}]""").RootElement, null);
            ShowOffers(JsonDocument.Parse("""
                [{"id":"3140446","market":true,"name":"Server Auction","cpu":"AMD Ryzen 5 3600","ramGB":64,"drives":"2x SSD M.2 NVMe 512 GB","ssd":true,"hourly":0.0715,"confirm":"3140446","location":"FSN1-DC14","description":[],"monthly":44.62,"setup":0,"currency":"EUR"},
                 {"id":"3140466","market":true,"name":"Server Auction","cpu":"Intel Xeon E-2276G","ramGB":128,"drives":"2x SSD U.2 NVMe 960 GB","ssd":true,"hourly":0.0944,"confirm":"3140466","location":"HEL1-DC2","description":[],"monthly":58.90,"setup":0,"currency":"EUR"}]
                """).RootElement);
        }
    }
}
