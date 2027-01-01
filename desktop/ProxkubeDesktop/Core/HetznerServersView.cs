using System.Text.Json;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Shapes;
using static ProxkubeDesktop.Core.HetznerApi;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Hardware, Netzwerk und System jedes Hetzner-Servers („proxkube hetzner details“). Die Adressen meldet Hetzner, den Rest
    /// der Server selbst.
    /// </summary>
    public sealed class HetznerServersView : StackPanel
    {
        readonly Dictionary<int, (DateTime at, StackPanel box)> _servers = new();
        bool _loading;

        public HetznerServersView() => Spacing = 18;

        /// <summary>Alle Server neu abfragen, deren Stand älter als maxAge ist.</summary>
        public async void Refresh(TimeSpan maxAge)
        {
            if (Demo.On) { ShowDemo(); return; }
            if (_loading || Login() is not { } login) return;
            var numbers = HetznerCosts.Items.Where(i => !i.Ended).Select(i => i.Server).ToList();
            foreach (var gone in _servers.Keys.Except(numbers).ToList()) { Children.Remove(_servers[gone].box); _servers.Remove(gone); }
            if (numbers.Count == 0)
            {
                Children.Clear();
                Children.Add(Ui.Hint("In diesem Konto gibt es keinen dedizierten Server."));
                return;
            }
            if (_servers.Count == 0) Children.Clear();
            _loading = true;
            try
            {
                foreach (var n in numbers)
                {
                    if (!_servers.TryGetValue(n, out var s))
                    {
                        s = (default, new StackPanel { Spacing = 10, Children = { Ui.Hint($"Frage Server #{n} ab …") } });
                        Children.Add(s.box);
                    }
                    _servers[n] = s;
                    if (DateTime.Now - s.at < maxAge) continue;
                    var key = AppState.Cfg.Key.Replace("\\", "/");
                    var (code, text) = await Task.Run(() => Pk.RunQuick($"hetzner details --server {n} --key \"{key}\" --json", 60000, config: EmptyConfig, extraEnv: login));
                    var start = text.IndexOf('{');
                    if (code == 0 && start >= 0)
                    {
                        using var doc = JsonDocument.Parse(text[start..]);
                        Render(s.box, doc.RootElement);
                        _servers[n] = (DateTime.Now, s.box);
                    }
                    else
                    {
                        if (text.Contains("maintenance on Robot"))   // betrifft alle, einmal genügt
                        {
                            Children.Clear();
                            _servers.Clear();
                            Children.Add(new TextBlock { Text = Error(Remote.FirstLine(text)), Foreground = Res.Warn, TextWrapping = TextWrapping.Wrap });
                            return;
                        }
                        s.box.Children.Clear();
                        s.box.Children.Add(new TextBlock { Text = Error(Remote.FirstLine(text) ?? "keine Antwort"), Foreground = Res.Err, TextWrapping = TextWrapping.Wrap });
                    }
                }
            }
            catch (Exception ex) { App.Log("Hetzner-Server", ex); }
            finally { _loading = false; }
        }

        static IEnumerable<JsonElement> List(JsonElement e, string k) => e.TryGetProperty(k, out var v) && v.ValueKind == JsonValueKind.Array ? v.EnumerateArray() : Enumerable.Empty<JsonElement>();
        static string Texts(JsonElement e, string k) => string.Join("\n", List(e, k).Select(x => x.GetString()));

        static void Render(StackPanel box, JsonElement d)
        {
            box.Children.Clear();
            box.Children.Add(Ui.Strong($"{S(d, "name")} · #{(int)D(d, "server")} · {HetznerCosts.Place(S(d, "location"))}"));
            var hasMachine = d.TryGetProperty("machine", out var m) && m.ValueKind == JsonValueKind.Object;
            var cols = new FlowPanel { Spacing = 28 };

            if (hasMachine)
            {
                var hw = Section("Hardware");
                Row(hw, "\uE950", S(m, "cpu"), $"{(int)D(m, "threads")} Threads");
                Row(hw, "\uE964", $"{(int)D(m, "ramGB")} GB RAM", "");
                foreach (var x in List(m, "disks")) Row(hw, "\uEDA2", $"{S(x, "kind")} {(int)D(x, "gb")} GB", $"{S(x, "name")}{(S(x, "model").Length > 0 ? " · " + S(x, "model") : "")}");
                foreach (var x in List(m, "raid"))
                    Row(hw, "\uE8F1", $"{S(x, "level").ToUpperInvariant()} ({S(x, "name")})", B(x, "syncing") ? "wird abgeglichen" : B(x, "healthy") ? "in Ordnung" : "eine Platte fehlt oder ist defekt",
                        B(x, "healthy") ? Res.Ok : B(x, "syncing") ? Res.Warn : Res.Err);
                cols.Children.Add(hw);
            }

            var net = Section("Netzwerk");
            Row(net, "\uE774", "IPv4", Texts(d, "ipv4"));
            if (List(d, "ipv6").Any()) Row(net, "\uE774", "IPv6", Texts(d, "ipv6"));
            if (hasMachine)
                foreach (var x in List(m, "nics"))
                {
                    var mbit = (int)D(x, "mbit");
                    var what = B(x, "bridge") ? "Proxmox-Bridge" : mbit >= 1000 ? $"{mbit / 1000.0:0.#} Gbit/s" : mbit > 0 ? $"{mbit} Mbit/s" : B(x, "up") ? "" : "nicht verbunden";
                    var sub = string.Join("\n", new[] { S(x, "model"), S(x, "mac"), Texts(x, "addresses") }.Where(t => t.Length > 0));
                    Row(net, B(x, "bridge") ? "\uE968" : "\uE839", S(x, "name") + (what.Length > 0 ? " · " + what : ""), sub, B(x, "up") ? Res.Ok : Res.Muted);
                }
            if (S(d, "traffic").Length > 0) Row(net, "\uE8AB", "Datenverkehr", S(d, "traffic") == "unlimited" ? "unbegrenzt" : S(d, "traffic"));
            cols.Children.Add(net);

            if (hasMachine)
            {
                var sys = Section("System");
                Row(sys, "\uE7F8", S(m, "os"), "Kernel " + S(m, "kernel"));
                if (S(m, "proxmox").Length > 0) Row(sys, "\uE968", "Proxmox VE " + S(m, "proxmox"), "");
                var up = TimeSpan.FromSeconds(D(m, "uptime"));
                Row(sys, "\uE823", "Läuft seit", up.TotalDays >= 1 ? $"{(int)up.TotalDays} Tagen, {up.Hours} Stunden" : up.TotalHours >= 1 ? $"{up.Hours} Stunden, {up.Minutes} Minuten" : $"{up.Minutes} Minuten");
                cols.Children.Add(sys);
            }
            box.Children.Add(cols);
            if (!hasMachine && S(d, "problem").Length > 0) box.Children.Add(Ui.Hint(Error(S(d, "problem"))));
        }

        static StackPanel Section(string title)
        {
            var sp = new StackPanel { Spacing = 10, Width = 340 };
            sp.Children.Add(new TextBlock { Text = title, FontSize = 12.5, Foreground = Res.Accent, FontWeight = Microsoft.UI.Text.FontWeights.SemiBold });
            return sp;
        }

        static void Row(StackPanel into, string glyph, string title, string text, Microsoft.UI.Xaml.Media.Brush state = null)
        {
            var g = new Grid { ColumnSpacing = 12 };
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(20) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.Children.Add(new FontIcon { Glyph = glyph, FontSize = 16, Foreground = Res.TextSecondary, VerticalAlignment = VerticalAlignment.Top, Margin = new Thickness(0, 2, 0, 0) });
            var head = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8 };
            head.Children.Add(new TextBlock { Text = title, TextWrapping = TextWrapping.Wrap, MaxWidth = 285 });
            if (state != null) head.Children.Add(new Ellipse { Width = 8, Height = 8, Fill = state, VerticalAlignment = VerticalAlignment.Center });
            var sp = new StackPanel { Children = { head } };
            // Adressen und MAC sollen sich kopieren lassen
            if (text.Length > 0) sp.Children.Add(new TextBlock { Text = text, Style = Ui.St("HintText"), IsTextSelectionEnabled = true, TextWrapping = TextWrapping.Wrap });
            Grid.SetColumn(sp, 1);
            g.Children.Add(sp);
            into.Children.Add(g);
        }

        void ShowDemo()
        {
            if (Children.Count > 0) return;
            var box = new StackPanel { Spacing = 10 };
            Children.Add(box);
            using var doc = JsonDocument.Parse("""
                {"server":2345678,"name":"Server Auction","location":"FSN1-DC10","traffic":"unlimited","ipv4":["203.0.113.24"],"ipv6":["2001:db8:10:42::/64"],
                 "machine":{"cpu":"Intel(R) Core(TM) i7-7700 CPU @ 3.60GHz","threads":8,"ramGB":64,"os":"Debian GNU/Linux 13 (trixie)","kernel":"7.0.14-36-pve","proxmox":"9.2.1","uptime":5400,
                 "disks":[{"name":"sda","model":"Samsung SSD 850","gb":250,"kind":"SSD"},{"name":"sdb","model":"Samsung SSD 850","gb":250,"kind":"SSD"}],
                 "raid":[{"name":"md0","level":"raid1","healthy":true},{"name":"md1","level":"raid1","healthy":true}],
                 "nics":[{"name":"enp0s31f6","model":"Ethernet Connection (2) I219-LM","mac":"00:00:5e:00:53:24","up":true,"mbit":1000,"addresses":["203.0.113.24/26","2001:db8:10:42::2/64"]},
                         {"name":"vmbr1","bridge":true,"mac":"00:00:5e:00:53:01","up":true,"addresses":["10.10.10.1/24"]}]}}
                """);
            Render(box, doc.RootElement);
        }
    }
}
