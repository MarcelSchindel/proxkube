using System.Globalization;
using System.Text.Json;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using ProxkubeDesktop.Core;
using static ProxkubeDesktop.Core.HetznerApi;

namespace ProxkubeDesktop.Pages
{
    /// <summary>Gemietete Hetzner-Server im Betrieb: laufende Kosten, geplante Kündigung, Bestellungen. Eingerichtet und gemietet wird unter Einrichtung.</summary>
    public sealed class HetznerPage : ActionPage
    {
        protected override bool TwoColumns => false;

        readonly HetznerServersView _servers = new();
        readonly StackPanel _orders = new() { Spacing = 8 };

        public HetznerPage() : base("Hetzner", "Hardware, Netzwerk, Kosten und Kündigung deiner gemieteten Server. proxkube ist ein unabhängiges Projekt, steht in keiner Verbindung zu Hetzner und nutzt nur deren öffentliche Schnittstellen.")
        {
            Add(Ui.Card("Laufende Kosten",
                "Geschätzt aus den bestätigten Preisen und der Zeit seit der Bestellung, inklusive Mehrwertsteuer. Es zählt die Rechnung von Hetzner.",
                new HetznerCostView(PlanCancel, CancelNow)));

            Add(Ui.Card("Deine Server",
                "Adressen und Datenverkehr meldet Hetzner, Hardware und Netzwerkkarten der Server selbst.",
                _servers,
                Ui.Btn("Server neu abfragen", "\uE72C", (_, _) => _servers.Refresh(TimeSpan.Zero))));
            HetznerCosts.Changed += () => _servers.Refresh(TimeSpan.FromMinutes(5));

            Add(Ui.Card("Bestellungen",
                "Bestellungen von diesem PC. Ein Server kostet Geld, bis du ihn in Robot kündigst. Den Cluster zu löschen reicht nicht.",
                Ui.Row(
                    Act("Aktualisieren", "\uE72C", LoadOrders),
                    Ui.Btn("Kündigen in Robot", "\uE8A7", (_, _) => Tools.OpenUrl("https://robot.hetzner.com/server"))),
                _orders));

            Add(Ui.Card("Server einrichten oder mieten",
                "Einen vorhandenen Server zum Cluster machen oder einen neuen suchen: beides steht unter Einrichtung.",
                Ui.Btn("Zur Einrichtung", "\uE82D", (_, _) => AppState.Window?.Navigate("setup-hetzner"))));
        }

        public override void Shown()
        {
            base.Shown();
            HetznerCosts.Refresh(TimeSpan.FromMinutes(1));
            _servers.Refresh(TimeSpan.FromMinutes(5));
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
            if (code != 0) AppState.Toast("Das hat nicht geklappt: " + Error(Remote.FirstLine(output) ?? "keine Antwort"), InfoBarSeverity.Error);
            else AppState.Toast(keep ? "Die Kündigung ist zurückgenommen. Der Server läuft weiter und kostet Geld." : "Die Kündigung ist geplant.", InfoBarSeverity.Success);
            HetznerCosts.Refresh(TimeSpan.Zero);
        }

        /// <summary>Einen laufenden Server sofort kündigen. Die Engine vergleicht die Adresse vorher noch einmal mit Hetzner.</summary>
        async void CancelNow(HetznerCosts.Item i)
        {
            if (i.Server <= 0 || !System.Net.IPAddress.TryParse(i.Ip, out _)) return;
            if (!await Ui.Confirm(XamlRoot, "Sofort kündigen",
                    $"{i.Name} · #{i.Server}\n\nHetzner schaltet den Server gleich danach ab. ALLE DATEN darauf gehen verloren, auch die der Apps und die Sicherungen auf dem Server. Das lässt sich nicht zurücknehmen.\n\nGehört er zu einem Cluster aus mehreren Servern, fehlt dort danach dieser Server.",
                    "Endgültig kündigen", i.Ip) || Login() is not { } login) return;
            AppState.Toast($"Server #{i.Server} wird gekündigt …", InfoBarSeverity.Informational);
            var (code, output) = await Task.Run(() => Pk.RunQuick($"hetzner cancel --server {i.Server} --now --confirm {i.Ip}", 120000, config: EmptyConfig, extraEnv: login));
            if (code != 0) AppState.Toast("Das hat nicht geklappt: " + Error(Remote.FirstLine(output) ?? "keine Antwort") + " " + Lang.T("Sieh in Robot nach, ob der Server gekündigt ist."), InfoBarSeverity.Error);
            else AppState.Toast($"Server #{i.Server} ist gekündigt.", InfoBarSeverity.Success);
            HetznerCosts.Refresh(TimeSpan.Zero);
        }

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
            var b = Ui.Btn("Zur Einrichtung", "\uE82D", (_, _) => AppState.Window?.Navigate("setup-hetzner"));
            b.Visibility = state == "placed" && status != "cancelled" && !B(r, "provisioned") && Pk.SafeId(id) ? Visibility.Visible : Visibility.Collapsed;
            _orders.Children.Add(RowCard($"{S(r, "name")} #{S(r, "product")} · {HetznerCosts.Place(S(r, "location"))}", text + (id.Length > 0 ? $" · {id}" : ""), b));
        }
    }
}
