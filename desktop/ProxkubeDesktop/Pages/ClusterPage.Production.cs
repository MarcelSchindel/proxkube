using System.Text.Json;
using Microsoft.UI.Xaml.Controls;
using ProxkubeDesktop.Core;
using static ProxkubeDesktop.Core.Rows;

namespace ProxkubeDesktop.Pages
{
    /// <summary>Vorlage für einen abgesicherten Cluster, auf den man sich verlassen kann. Geplant und ausgerollt wird von proxkube (production …).</summary>
    public sealed partial class ClusterPage
    {
        readonly StackPanel _production = new() { Spacing = 10 };
        readonly TextBox _firstIp = Ui.Input("Erste freie Adresse", "", "z. B. 192.168.1.210", 180);
        string _productionFor;

        Border ProductionCard() => Ui.Card("Vorlage für den produktiven Einsatz",
            "Passwörter in etcd verschlüsselt, Protokoll aller Änderungen, strenge Regeln für Pods und Netzwerk, gehärtete Nodes, Kyverno, Falco, Überwachung, Sicherung und Wartung. " +
            "Ab drei Proxmox-Servern darf einer davon ausfallen. Für einen neuen Cluster, vor der Installation.",
            Ui.Row(Act("Vorlage prüfen", "\uE9D9", LoadProduction)), _production);

        void ResetProduction()
        {
            if (_productionFor == AppState.Cfg.ActiveConfig) return;
            _productionFor = AppState.Cfg.ActiveConfig;
            _production.Children.Clear();
        }

        async void LoadProduction()
        {
            if (!AppState.EnsureReady()) return;
            _production.Children.Clear();
            _production.Children.Add(Ui.Hint("Frage die Proxmox-Server …"));
            try { ShowProduction(await Json("production plan --json", 120000)); }
            catch (Exception ex) { _production.Children.Clear(); _production.Children.Add(Error(ex.Message)); }
        }

        void ShowProduction(JsonElement p)
        {
            _production.Children.Clear();
            bool Is(string key) => p.TryGetProperty(key, out var v) && v.ValueKind == JsonValueKind.True;
            List<string> List(string key) => p.TryGetProperty(key, out var v) && v.ValueKind == JsonValueKind.Array ? v.EnumerateArray().Select(x => x.GetString() ?? "").ToList() : new();
            var addresses = (int)HetznerApi.D(p, "addresses");
            var saved = Is("saved");
            var installed = Is("installed");

            if (Is("ha")) _production.Children.Add(Line("ok", "Ein Server darf ausfallen, die Apps laufen weiter", "", null));
            foreach (var t in List("problems")) _production.Children.Add(Line("fail", Lang.FromEngine(t), "", null));
            foreach (var t in List("missing"))
            {
                var hint = Ui.Hint(Lang.FromEngine(t));
                hint.TextWrapping = Microsoft.UI.Xaml.TextWrapping.Wrap;
                _production.Children.Add(hint);
            }
            if (installed && !saved)
            {
                _production.Children.Add(Line("warn", "Dieser Cluster ist schon installiert", "", "Verschlüsselung, Netzwerk und die Zahl der Control-Planes stehen seit der Installation fest. Die Vorlage ist für einen neuen Cluster."));
                return;
            }
            if (!installed && List("problems").Count == 0)
            {
                if (addresses > 0)
                {
                    _firstIp.Text = HetznerApi.S(p, "firstIP");
                    _production.Children.Add(Ui.Hint($"Der Cluster braucht {addresses} freie Adressen am Stück. An den vorgeschlagenen hat niemand geantwortet, ein ausgeschaltetes Gerät antwortet aber auch nicht."));
                    _production.Children.Add(Ui.Row(_firstIp));
                }
                _production.Children.Add(Ui.Row(Act("In die Konfiguration schreiben", "\uE74E", () => SaveProduction(addresses > 0), accent: !saved)));
            }
            if (saved) _production.Children.Add(Ui.Row(Act("Alles ausrollen …", "\uE768", RollOut, accent: true)));
        }

        void SaveProduction(bool needsAddress)
        {
            var ip = _firstIp.Text.Trim();
            if (needsAddress && !(System.Net.IPAddress.TryParse(ip, out var a) && a.AddressFamily == System.Net.Sockets.AddressFamily.InterNetwork && ip.Split('.').Length == 4))
            {
                AppState.Toast("IP-Adresse ungültig.", InfoBarSeverity.Warning);
                return;
            }
            Run("Vorlage übernehmen", "production setup" + (needsAddress ? " --first-ip " + ip : ""), ok =>
            {
                if (!ok) return;
                AppState.Toast("Die Konfiguration nutzt jetzt die Vorlage. Bewahre eine Kopie des Schlüssels SECRETS_ENCRYPTION_KEY auf.", InfoBarSeverity.Success);
                LoadProduction();
            });
        }

        async void RollOut()
        {
            if (!await Confirm("Alles ausrollen", "Installiert den Cluster und alle Add-ons der Vorlage. Das dauert 30 bis 60 Minuten. Was schon da ist, wird übersprungen.", "Ausrollen")) return;
            var steps = new List<Step>();
            if (AppState.Snapshot?.K8sReachable != true)
            {
                UseInstallView();
                steps.Add(Pk.JobStep("Cluster installieren", "install", "install" + Debug));
            }
            steps.Add(Pk.JobStep("Add-ons, Sicherung und Prüfung", "production", "production up"));
            RunSteps("Alles ausrollen", steps, ok =>
            {
                if (!ok || AppState.Cfg.MaintEnabled) return;
                AppState.Cfg.MaintEnabled = true;   // wer schon einen Tag gewählt hat, behält ihn
                AppState.SaveConfig();
            });
        }
    }
}
