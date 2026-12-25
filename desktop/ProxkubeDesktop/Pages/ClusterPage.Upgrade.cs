using System.Text.Json;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using ProxkubeDesktop.Core;
using static ProxkubeDesktop.Core.Rows;

namespace ProxkubeDesktop.Pages
{
    /// <summary>Kubernetes-Upgrade: Plan der Engine zeigen, Zielversion wählen, sichern und Node für Node aktualisieren.</summary>
    public sealed partial class ClusterPage
    {
        readonly StackPanel _upgrade = new() { Spacing = 10 };
        string _planFor;

        Border UpgradeCard() => Ui.Card("Kubernetes-Version", "Ein Node nach dem anderen wird geleert, aktualisiert und wieder aufgenommen. Apps mit mehreren Kopien laufen dabei weiter.",
            _upgrade, Act("Nach neuer Version suchen", "\uE895", LoadPlan));

        void ResetPlan()
        {
            if (_planFor == AppState.Cfg.ActiveConfig) return;
            _planFor = AppState.Cfg.ActiveConfig;
            _upgrade.Children.Clear();
        }

        async void LoadPlan()
        {
            if (!AppState.EnsureReady()) return;
            _upgrade.Children.Clear();
            _upgrade.Children.Add(Ui.Hint("Prüfe Versionen, Nodes und veraltete Schnittstellen … (bis zu einer Minute)"));
            try { ShowPlan(await Json("upgrade --plan --json", 180000)); }
            catch (Exception ex) { _upgrade.Children.Clear(); _upgrade.Children.Add(Error(ex.Message)); }
        }

        void ShowPlan(JsonElement p)
        {
            _upgrade.Children.Clear();
            var nodes = p.GetProperty("nodes").EnumerateArray().Select(n => (name: HetznerApi.S(n, "name"), role: HetznerApi.S(n, "role"), version: HetznerApi.S(n, "version"))).ToList();
            var targets = p.GetProperty("targets").EnumerateArray().Select(t => t.GetString() ?? "").Where(t => System.Text.RegularExpressions.Regex.IsMatch(t, @"^v\d+\.\d+\.\d+$")).ToList();
            var current = HetznerApi.S(p, "current");
            var mixed = nodes.Select(n => n.version).Distinct().Count() > 1;
            _upgrade.Children.Add(Line(targets.Count == 0 ? "ok" : "warn", mixed ? "Die Nodes haben verschiedene Versionen" : $"Installiert: {current}",
                "", mixed ? string.Join(" · ", nodes.Select(n => $"{n.name} {n.version}")) : targets.Count == 0 ? Lang.T("Das ist die neueste Version.") : null));
            if (targets.Count == 0) return;

            var pick = new StackPanel { Spacing = 2 };
            var chosen = targets[0];
            foreach (var t in targets)
            {
                var same = Minor(t) == Minor(current);
                var rb = new RadioButton { GroupName = "k8s-target", IsChecked = t == chosen, Content = $"{t} · " + Lang.T(same ? "Fehlerkorrekturen, geringes Risiko" : "neue Version mit neuen Funktionen") };
                rb.Checked += (_, _) => chosen = t;
                pick.Children.Add(rb);
            }
            _upgrade.Children.Add(pick);

            var areas = ReadAreas(p.GetProperty("checks"));
            var fails = (int)HetznerApi.D(p, "fails");
            if (fails > 0 || areas.Any(a => a.Warn > 0)) _upgrade.Children.Add(Areas(areas.Where(a => a.Fail + a.Warn > 0)));
            if (fails > 0) _upgrade.Children.Add(Error("Erst die roten Punkte beheben, dann ist das Upgrade möglich."));
            else _upgrade.Children.Add(Act("Upgrade starten …", "\uE896", () => Upgrade(chosen, nodes), accent: true));
        }

        static string Minor(string v) => v.LastIndexOf('.') is > 0 and var i ? v[..i] : v;

        async void Upgrade(string target, List<(string name, string role, string version)> nodes)
        {
            var alone = nodes.Count(n => n.role == "worker") <= 1;
            var snap = await ConfirmWithSnapshot($"Upgrade auf {target}",
                $"{nodes.Count} Node(s) werden nacheinander auf {target} gebracht, das dauert etwa 5 bis 10 Minuten je Node. Vorher wird der Cluster-Zustand gesichert.\n\n" +
                (alone ? "Es gibt keinen zweiten Worker, auf den die Apps ausweichen können: Sie sind währenddessen kurz nicht erreichbar." : "Apps mit nur einer Kopie sind beim Umzug kurz nicht erreichbar."),
                "Upgrade starten", "k8s-upgrade");
            if (snap == null) return;
            UseView(() => new UpgradeView(target, nodes));
            RunSteps($"Kubernetes-Upgrade auf {target}", WithSnapshot(snap,
                Pk.JobStep("Cluster-Zustand sichern", "maint", "etcd-snap create"),
                Pk.JobStep("Nodes aktualisieren", "maint", $"upgrade --to {target} --yes")), _ => LoadPlan());
        }

        internal void ShowUpgradeDemo(bool running)
        {
            var nodes = new List<(string, string, string)> { ("homelab-cp-1", "control-plane", "v1.37.4"), ("homelab-worker-1", "worker", "v1.37.4"), ("homelab-worker-2", "worker", "v1.37.4") };
            if (!running)
            {
                ShowPlan(JsonSerializer.SerializeToElement(new
                {
                    current = "v1.37.2", targets = new[] { "v1.37.4", "v1.38.0" }, fails = 0, nodes = nodes.Select(n => new { name = n.Item1, role = n.Item2, version = "v1.37.2" }),
                    checks = Array.Empty<object>(),
                }));
                return;
            }
            var view = new UpgradeView("v1.38.0", nodes);
            ShowViewSample("Kubernetes-Upgrade auf v1.38.0", view,
                """@@EV {"t":"upgrade","idx":1,"total":3,"name":"homelab-cp-1","state":"done"}""", """@@EV {"t":"upgrade","idx":2,"total":3,"name":"homelab-worker-1","state":"drain"}""",
                "  → moving the workloads to other nodes");
        }
    }
}
