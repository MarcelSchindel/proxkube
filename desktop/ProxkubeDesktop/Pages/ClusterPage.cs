using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>Cluster anlegen, skalieren, aktualisieren und abbauen.</summary>
    public sealed partial class ClusterPage : ActionPage
    {
        readonly NumberBox _addCount = Ui.Number("Anzahl", 1, 1, 20, 120);
        readonly ComboBox _worker = new() { Header = "Worker", Width = 240, IsEditable = true, PlaceholderText = "z.B. homelab-worker-3" };
        readonly CheckBox _debug = new() { Content = "Bei der nächsten Installation ausführlich protokollieren" };
        readonly Border _installCard;

        public ClusterPage() : base("Cluster", "Kubernetes-Version, Nodes und ihre Größe.")
        {
            Add(_installCard = Ui.Card("Cluster installieren",
                "Legt die VMs an, richtet Kubernetes ein und dauert 15 bis 30 Minuten. Läuft weiter, auch wenn die App geschlossen wird, der PC muss an bleiben.",
                Ui.Row(
                    Act("Cluster installieren", "\uE768", Install, true),
                    Ui.Btn("Vorab prüfen", "\uE9D9", (_, _) => { if (AppState.EnsureReady()) Rows.CheckDialog(XamlRoot, "Vorab-Prüfung", "doctor --json"); }, tip: "Proxmox-Zugang, Vorlage, Speicher, freie Nummern und Adressen, DNS"),
                    Ui.Btn("Konfiguration", "\uE70F", (_, _) => AppState.Window?.Navigate("config")))));

            Add(ProductionCard());
            Add(UpgradeCard());
            Add(SystemCard());

            Add(Ui.Card("Worker", "Mehr Worker bringen mehr Platz und Ausweichmöglichkeiten. Vor dem Entfernen ziehen die Apps auf andere Nodes um.",
                Ui.Inline(_addCount, Act("Hinzufügen", "\uE710", AddWorkers)),
                Ui.Inline(_worker, Act("Entfernen", "\uE738", RemoveWorker))));

            Add(NodeCard());
            Add(ResizeCard());
            Add(JoinCard());

            Add(Ui.Card("Cluster löschen", "Löscht alle VMs des Clusters, seine DNS-Einträge, Tailscale-Geräte und den Zugang auf diesem PC. Das lässt sich nicht rückgängig machen.",
                Act("Cluster löschen …", "\uE74D", Destroy),
                new Expander
                {
                    Header = new TextBlock { Text = "Selten gebraucht" }, HorizontalAlignment = Microsoft.UI.Xaml.HorizontalAlignment.Stretch, HorizontalContentAlignment = Microsoft.UI.Xaml.HorizontalAlignment.Stretch,
                    Content = new StackPanel
                    {
                        Spacing = 10,
                        Children =
                        {
                            Ui.Row(
                                Act("Neu installieren …", "\uE72C", Reinstall, tip: "Bestehenden Cluster abbauen und neu aufsetzen"),
                                Act("Letzte Installation ansehen", "\uE81C", () => { UseInstallView(); RunSteps("Installation (Ausgabe)", new List<Step> { Pk.JobAttachStep("Installation (Ausgabe)", "install") }, refreshAfter: false); })),
                            Ui.Row(
                                Act("Verwaiste VMs suchen", "\uE721", () => Run("Verwaiste VMs suchen", "scale prune --dry-run", refreshAfter: false), tip: "VMs mit dem Namen des Clusters, die zu keinem Node gehören"),
                                Act("Verwaiste VMs löschen …", "\uE74D", PruneOrphans)),
                            _debug,
                        },
                    },
                }));

            AppState.SnapshotChanged += FillWorkers;
            FillWorkers();
        }

        public override void Shown()
        {
            base.Shown();
            FillWorkers();
            ResetPlan();
            ResetProduction();
            if (Demo.On) { ShowUpgradeDemo(false); return; }
            if (_resizeNodes.Count == 0 && AppState.Snapshot?.K8sReachable == true && AppState.Cfg.Ready) LoadResizeNodes();
        }

        string ClusterName => AppState.Snapshot?.ClusterName ?? "";
        string Debug => _debug.IsChecked == true ? " --debug" : "";

        void FillWorkers()
        {
            var nodes = AppState.Snapshot?.Nodes ?? new List<NodeRow>();
            var text = _worker.Text;
            _worker.Items.Clear();
            foreach (var n in nodes.Where(n => !n.Role.Contains("control-plane")))
                _worker.Items.Add(n.Name);
            _worker.Text = text;
            var chosen = _node.SelectedItem as string;
            _node.Items.Clear();
            foreach (var n in nodes) _node.Items.Add(n.Name);
            _node.SelectedItem = nodes.Any(n => n.Name == chosen) ? chosen : nodes.FirstOrDefault()?.Name;
            // steht der Cluster schon, wäre „Installieren“ nur eine Falle
            _installCard.Visibility = AppState.Snapshot?.K8sReachable == true ? Microsoft.UI.Xaml.Visibility.Collapsed : Microsoft.UI.Xaml.Visibility.Visible;
        }

        async void Install()
        {
            if (!await Confirm("Cluster installieren",
                    $"Cluster \"{(ClusterName.Length > 0 ? ClusterName : AppState.Cfg.ConfigLabel)}\" mit {Path.GetFileName(AppState.Cfg.ActiveConfig)} auf {AppState.Snapshot?.Env.GetValueOrDefault("PROXMOX_HOST") ?? AppState.Cfg.Host} installieren?",
                    "Installieren")) return;
            UseInstallView();
            RunSteps("Cluster installieren", new List<Step> { Pk.JobStep("Cluster installieren", "install", "install" + Debug) });
        }

        async void Reinstall()
        {
            if (ClusterName.Length == 0) { AppState.Toast("Erst die Übersicht laden (Clustername unbekannt).", InfoBarSeverity.Warning); return; }
            if (!await Confirm("Cluster neu installieren",
                    "Der bestehende Cluster wird abgebaut (alle VMs und Daten darin) und neu aufgesetzt.", "Neu installieren", ClusterName)) return;
            UseInstallView();
            RunSteps("Cluster neu installieren", new List<Step> { Pk.JobStep("Cluster neu installieren", "install", "install --reinstall" + Debug) });
        }

        async void AddWorkers()
        {
            var n = double.IsNaN(_addCount.Value) ? 1 : (int)_addCount.Value;
            if (!await Confirm("Worker hinzufügen", $"{n} neue Worker-VM(s) anlegen und dem Cluster hinzufügen?", "Hinzufügen")) return;
            RunSteps($"{n} Worker hinzufügen", new List<Step> { Pk.JobStep($"{n} Worker hinzufügen", "scale", $"scale add {n}") });
        }

        async void RemoveWorker()
        {
            var w = (_worker.Text ?? "").Trim();
            if (!Pk.SafeName(w)) { AppState.Toast("Bitte einen gültigen Worker-Namen wählen.", InfoBarSeverity.Warning); return; }
            // ein Worker, der nicht mehr antwortet, lässt sich nicht leeren
            var dead = AppState.Snapshot?.Nodes.Any(n => n.Name == w && n.Ready != "Ready") == true;
            var text = dead
                ? $"Worker {w} antwortet nicht mehr. proxkube kann ihn deshalb nicht leeren. Daten, die nur auf ihm liegen, gehen verloren. Entferne ihn nur, wenn er nicht mehr zurückkommt."
                : $"Worker {w} entfernen und seine VM löschen? Vorher kopiert proxkube die Daten auf andere Nodes und zieht die Apps um. Klappt das nicht, bleibt der Worker erhalten.";
            if (!await Confirm("Worker entfernen", text, "Entfernen", w)) return;
            RunSteps($"Worker {w} entfernen", new List<Step> { Pk.JobStep($"Worker {w} entfernen", "scale", $"scale remove {w}" + (dead ? " --force" : "")) });
        }

        async void PruneOrphans()
        {
            if (!await Confirm("Verwaiste VMs löschen",
                    "Alle VMs mit dem Clusternamen, die keinem Kubernetes-Node entsprechen, werden gelöscht. Vorher am besten \"Verwaiste VMs suchen\".",
                    "Löschen")) return;
            Run("Verwaiste VMs löschen", "scale prune --yes");
        }

        async void Destroy()
        {
            if (ClusterName.Length == 0) { AppState.Toast("Erst die Übersicht laden (Clustername unbekannt).", InfoBarSeverity.Warning); return; }
            var server = File.Exists(AppState.Cfg.ActiveConfig) ? Pk.ReadEnv(AppState.Cfg.ActiveConfig).GetValueOrDefault("HETZNER_SERVER_NUMBER", "") : "";
            if (!await Confirm("Cluster löschen",
                    $"Cluster \"{ClusterName}\" vollständig löschen: alle VMs, DNS-Einträge, Tailscale-Geräte und die kubeconfig." +
                    (server.Length > 0 ? $"\n\nDer Hetzner-Server #{server} läuft danach weiter und kostet Geld, bis du ihn in Robot kündigst." : ""),
                    "Endgültig löschen", ClusterName)) return;
            // proxkube destroy fragt den Clusternamen auf stdin ab
            RunSteps("Cluster löschen", new List<Step> { Pk.JobStep("Cluster löschen", "destroy", "destroy", ClusterName) });
        }
    }
}
