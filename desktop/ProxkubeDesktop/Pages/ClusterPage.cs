using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>Cluster anlegen, skalieren, aktualisieren und abbauen.</summary>
    public sealed class ClusterPage : ActionPage
    {
        readonly NumberBox _addCount = Ui.Number("Anzahl", 1, 1, 20, 120);
        readonly ComboBox _worker = new() { Header = "Worker", Width = 240, IsEditable = true, PlaceholderText = "z.B. homelab-worker-3" };
        readonly CheckBox _debug = new() { Content = "Ausführliches Protokoll (--debug)" };

        public ClusterPage() : base("Cluster", "VMs auf Proxmox anlegen, Kubernetes installieren, Worker hinzufügen oder entfernen, Upgrades vorbereiten.")
        {
            Add(Ui.Card("Installation",
                "Legt die VMs aus der Vorlage an, richtet HAProxy/keepalived (HA), kubeadm, CNI und die eingeschalteten Add-ons ein. " +
                "Dauert 15–30 Minuten und läuft im Hintergrund weiter, auch wenn die App geschlossen wird (der PC muss an bleiben).",
                _debug,
                Ui.Row(
                    Act("Cluster installieren", "", Install, true),
                    Act("Neu installieren", "", Reinstall, tip: "Bestehenden Cluster abbauen und neu aufsetzen"),
                    Act("Letzte Ausgabe", "", () => { UseInstallView(); RunSteps("Installation (Ausgabe)", new List<Step> { Pk.JobAttachStep("Installation (Ausgabe)", "install") }, refreshAfter: false); })),
                Ui.Row(
                    Act("Vorab-Prüfung (doctor)", "", () => Run("Vorab-Prüfung", "doctor", refreshAfter: false),
                        tip: "Proxmox-API, Vorlage, Speicher, VMIDs/IPs, DNS prüfen"),
                    Act("Konfiguration bearbeiten", "", () => AppState.Window?.Navigate("config")))));

            Add(Ui.Card("Skalieren", "Worker-VMs hinzufügen oder entfernen. Entfernte Worker werden vorher geleert (drain).",
                Ui.Inline(_addCount, Act("Worker hinzufügen", "", AddWorkers)),
                Ui.Inline(_worker, Act("Worker entfernen", "", RemoveWorker)),
                Ui.Row(
                    Act("Verwaiste VMs suchen", "", () => Run("Verwaiste VMs suchen", "scale prune --dry-run", refreshAfter: false)),
                    Act("Verwaiste VMs löschen", "", PruneOrphans))));

            Add(Ui.Card("Kubernetes-Upgrade",
                "Vor einem Upgrade veraltete APIs, Node-Bereitschaft und Versionsabstände prüfen. Das geführte Upgrade selbst läuft im proxkube-Menü.",
                Ui.Row(
                    Act("Upgrade-Vorabprüfung", "", () => Run("Upgrade-Vorabprüfung", "upgrade-preflight", refreshAfter: false)),
                    Act("Versionsstand prüfen", "", () => Run("Versionsstand", "check-updates", refreshAfter: false)),
                    Act("Geführtes Upgrade (Terminal)", "", GuidedUpgrade))));

            Add(Ui.Card("Informationen", null,
                Ui.Row(
                    Act("Cluster-Info", "", () => Run("Cluster-Info", "cluster-info", refreshAfter: false)),
                    Act("Diagramm", "", () => Run("Cluster-Diagramm", "diagram", refreshAfter: false)),
                    Act("Bekannte Cluster", "", () => Run("Bekannte Cluster", "list", refreshAfter: false)))));

            Add(Ui.Card("Cluster abbauen",
                "Löscht ALLE VMs des Clusters, DNS-Einträge, Tailscale-Geräte und die kubeconfig. Das lässt sich nicht rückgängig machen.",
                Act("Cluster löschen …", "", Destroy)));

            AppState.SnapshotChanged += FillWorkers;
            FillWorkers();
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
            if (!await Confirm("Worker entfernen", $"Worker {w} leeren (drain), aus dem Cluster nehmen und die VM löschen?", "Entfernen", w)) return;
            RunSteps($"Worker {w} entfernen", new List<Step> { Pk.JobStep($"Worker {w} entfernen", "scale", $"scale remove {w}") });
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

        /// <summary>Vor dem geführten Kubernetes-Upgrade (läuft im proxkube-Menü) auf Wunsch einen VM-Snapshot anlegen.</summary>
        async void GuidedUpgrade()
        {
            if (!AppState.EnsureReady()) return;
            var snap = await ConfirmWithSnapshot("Kubernetes-Upgrade",
                "Das geführte Upgrade läuft im proxkube-Menü in einem eigenen Terminal-Fenster.", "Weiter", "k8s-upgrade");
            if (snap == null) return;
            if (snap.Length == 0) { Pk.OpenTui(); return; }
            RunSteps("Snapshot vor dem Upgrade", WithSnapshot(snap), ok =>
            {
                if (ok) Pk.OpenTui();
                else AppState.Toast("Snapshot fehlgeschlagen – Upgrade nicht gestartet. Ohne Snapshot: Häkchen im Dialog entfernen.", InfoBarSeverity.Warning);
            }, refreshAfter: false);
        }
    }
}
