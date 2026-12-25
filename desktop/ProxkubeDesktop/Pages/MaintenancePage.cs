using Microsoft.UI.Xaml.Controls;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>Tag-2-Betrieb: Snapshots, Zertifikate, Backup-Zeitplan, Vault.</summary>
    public sealed class MaintenancePage : ActionPage
    {
        readonly TextBox _etcdName = Ui.Input("Snapshot", "", "Name aus der Liste", 300);
        readonly TextBox _vmSnapName = Ui.Input("Name (optional)", "", "z.B. vor-upgrade", 220);
        readonly TextBox _etcdCron = Ui.Input("Zeitplan (cron)", "0 3 * * *", "", 160);
        readonly NumberBox _etcdKeep = Ui.Number("Behalten", 7, 1, 365, 120);
        readonly TextBox _vmCron = Ui.Input("Zeitplan (cron)", "0 4 * * 0", "", 160);
        readonly NumberBox _vmKeep = Ui.Number("Behalten", 4, 1, 365, 120);

        public MaintenancePage() : base("Wartung", "Snapshots, Zertifikate, automatische Backups und Vault – ohne das Terminal zu öffnen.")
        {
            Add(Ui.Card("etcd-Snapshots",
                "Sicherung des Cluster-Zustands. Eine Wiederherstellung setzt den Cluster auf den Stand des Snapshots zurück.",
                Ui.Row(3,
                    Act("Snapshot erstellen", "", () => Run("etcd-Snapshot erstellen", "etcd-snap create", refreshAfter: false), true),
                    Act("Snapshots auflisten", "", () => Run("etcd-Snapshots", "etcd-snap list", refreshAfter: false))),
                Ui.Inline(_etcdName, Act("Wiederherstellen …", "", RestoreEtcd))));

            Add(Ui.Card("VM-Snapshots", "Proxmox-Snapshots aller Cluster-VMs (z.B. vor einem Upgrade). Vor Add-on-Installationen legt die App auf Wunsch automatisch einen an (pre-…).",
                Ui.Inline(_vmSnapName, Act("Snapshot aller VMs", "\uE722", CreateVmSnap)),
                Ui.Row(3,
                    Act("Snapshots auflisten", "\uE8FD", () => Run("VM-Snapshots", "vm-snap list", refreshAfter: false)),
                    Act("Zurück zu einem Snapshot …", "\uE7A7", RollbackVmSnap))));

            Add(Ui.Card("Automatische Backups", "Cron-Jobs auf dem Host – laufen auch, wenn dieser PC aus ist.",
                Act("Zeitplan anzeigen", "", () => Run("Backup-Zeitplan", "backup-schedule status", refreshAfter: false)),
                Ui.Strong("etcd"),
                Ui.Inline(_etcdCron, _etcdKeep,
                    Act("Einschalten", "", () => Schedule("etcd", true)),
                    Act("Ausschalten", "", () => Schedule("etcd", false))),
                Ui.Strong("VMs"),
                Ui.Inline(_vmCron, _vmKeep,
                    Act("Einschalten", "", () => Schedule("vm", true)),
                    Act("Ausschalten", "", () => Schedule("vm", false)))));

            Add(Ui.Card("Zertifikate", "kubeadm-Zertifikate auf allen Control-Plane-Nodes erneuern (die API ist dabei kurz nicht erreichbar).",
                Act("Zertifikate erneuern …", "", RotateCerts)));

            Add(Ui.Card("Vault", "Status, Entsiegeln und automatisches Entsiegeln per Cron.",
                Ui.Row(3,
                    Act("Status", "", () => Run("Vault-Status", "vault status", refreshAfter: false)),
                    Act("Entsiegeln", "", () => Run("Vault entsiegeln", "vault unseal", refreshAfter: false))),
                Ui.Row(3,
                    Act("Schlüssel sichern …", "\uE8C8", ExportVaultKeys, tip: "Unseal-Schlüssel und Root-Token als Datei speichern – danach in den Passwort-Manager übernehmen"),
                    Act("Auto-Unseal ein", "", () => Run("Vault Auto-Unseal einschalten", "vault auto-unseal enable", refreshAfter: false)),
                    Act("Auto-Unseal aus", "", () => Run("Vault Auto-Unseal ausschalten", "vault auto-unseal disable", refreshAfter: false)))));
        }

        /// <summary>Snapshots aller Cluster-VMs laden (vm-snap list --json), einen auswählen und zurücksetzen.</summary>
        async void RollbackVmSnap()
        {
            if (!AppState.EnsureReady()) return;
            AppState.Toast("Lade Snapshots …", InfoBarSeverity.Informational);
            var (code, json) = await Task.Run(() => Pk.RunQuick("vm-snap list --json", 60000));
            var snaps = new Dictionary<string, (long time, string desc, List<string> vms)>();
            try
            {
                var start = json.IndexOf('{');
                if (code != 0 || start < 0) throw new InvalidOperationException(Remote.FirstLine(json) ?? "vm-snap list fehlgeschlagen");
                using var doc = System.Text.Json.JsonDocument.Parse(json.Substring(start));
                foreach (var vm in doc.RootElement.GetProperty("vms").EnumerateArray())
                {
                    var vmName = vm.GetProperty("name").GetString() ?? "";
                    foreach (var sn in vm.GetProperty("snapshots").EnumerateArray())
                    {
                        var name = sn.GetProperty("name").GetString() ?? "";
                        var t = sn.TryGetProperty("snaptime", out var st) ? st.GetInt64() : 0;
                        var d = sn.TryGetProperty("description", out var de) ? de.GetString() ?? "" : "";
                        if (!snaps.TryGetValue(name, out var e)) snaps[name] = e = (t, d, new List<string>());
                        e.vms.Add(vmName);
                    }
                }
            }
            catch (Exception ex)
            {
                AppState.Toast("Snapshots konnten nicht geladen werden: " + ex.Message, InfoBarSeverity.Error);
                return;
            }
            if (snaps.Count == 0) { AppState.Toast("Es gibt noch keine VM-Snapshots.", InfoBarSeverity.Informational); return; }

            var ordered = snaps.OrderByDescending(kv => kv.Value.time).ToList();
            var pick = new ComboBox { MinWidth = 420 };
            foreach (var (name, v) in ordered)
                pick.Items.Add($"{name}  ·  {DateTimeOffset.FromUnixTimeSeconds(v.time).LocalDateTime:dd.MM. HH:mm}  ·  {v.vms.Count} VM{(v.vms.Count == 1 ? "" : "s")}");
            pick.SelectedIndex = 0;
            var dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme,
                Title = "Zurück zu einem Snapshot",
                Content = new StackPanel
                {
                    Spacing = 12,
                    Children =
                    {
                        pick,
                        Ui.Hint("Alle Cluster-VMs werden auf diesen Stand zurückgesetzt und neu gestartet. Alles, was seitdem im Cluster passiert ist (Add-ons, Daten in Volumes), geht verloren."),
                    },
                },
                PrimaryButtonText = "Zurücksetzen",
                CloseButtonText = "Abbrechen",
                XamlRoot = XamlRoot,
            };
            if (await dlg.ShowAsync() != ContentDialogResult.Primary || pick.SelectedIndex < 0) return;
            var snap = ordered[pick.SelectedIndex].Key;
            if (!await Confirm("Wirklich zurücksetzen?", $"Cluster-VMs auf „{snap}“ zurücksetzen?", "Zurücksetzen", snap)) return;
            RunSteps("Zurück zum Snapshot", new List<Step> { Pk.JobStep("Zurück zum Snapshot " + snap, "snap", $"vm-snap rollback {snap}") });
        }

        /// <summary>Vault-Schlüssel (Unseal-Keys + Root-Token) in eine Datei schreiben.</summary>
        async void ExportVaultKeys()
        {
            if (!AppState.EnsureReady()) return;
            var picker = new Windows.Storage.Pickers.FileSavePicker { SuggestedFileName = $"vault-keys-{AppState.Cfg.ConfigLabel}-{DateTime.Now:yyyyMMdd}" };
            picker.FileTypeChoices.Add("JSON", new List<string> { ".json" });
            WinRT.Interop.InitializeWithWindow.Initialize(picker, WinRT.Interop.WindowNative.GetWindowHandle(AppState.Window));
            var file = await picker.PickSaveFileAsync();
            if (file == null) return;
            Run("Vault-Schlüssel sichern", $"vault export --export \"{file.Path}\"", ok =>
            {
                if (ok) AppState.Toast("Gespeichert. Inhalt jetzt in den Passwort-Manager (z. B. Vaultwarden) übernehmen und die Datei danach löschen.", InfoBarSeverity.Success);
            }, refreshAfter: false);
        }

        async void RestoreEtcd()
        {
            var n = _etcdName.Text.Trim();
            if (!Pk.SafeName(n)) { AppState.Toast("Bitte einen Snapshot-Namen aus der Liste eintragen.", InfoBarSeverity.Warning); return; }
            if (!await Confirm("etcd wiederherstellen",
                    $"Cluster auf Snapshot {n} zurücksetzen? Alle Änderungen seit dem Snapshot gehen verloren.", "Wiederherstellen", n)) return;
            RunSteps("etcd wiederherstellen", new List<Step> { Pk.JobStep("etcd wiederherstellen", "maint", $"etcd-snap restore {n} --yes") });
        }

        void CreateVmSnap()
        {
            var n = _vmSnapName.Text.Trim();
            if (n.Length > 0 && !Pk.SafeName(n)) { AppState.Toast("Name nur aus Kleinbuchstaben, Ziffern, - und _.", InfoBarSeverity.Warning); return; }
            RunSteps("VM-Snapshot erstellen", new List<Step> { Pk.JobStep("VM-Snapshot erstellen", "maint", "vm-snap create" + (n.Length > 0 ? " " + n : "")) },
                refreshAfter: false);
        }

        void Schedule(string kind, bool on)
        {
            var title = $"{(kind == "etcd" ? "etcd" : "VM")}-Backup {(on ? "einschalten" : "ausschalten")}";
            if (!on) { Run(title, $"backup-schedule disable-{kind}", refreshAfter: false); return; }
            var cron = (kind == "etcd" ? _etcdCron : _vmCron).Text.Trim();
            var keep = (kind == "etcd" ? _etcdKeep : _vmKeep).Value;
            if (cron.Split(' ', StringSplitOptions.RemoveEmptyEntries).Length != 5)
            {
                AppState.Toast("Zeitplan braucht 5 Felder (Minute Stunde Tag Monat Wochentag).", InfoBarSeverity.Warning);
                return;
            }
            Run(title, $"backup-schedule enable-{kind} --schedule {Tools.Sh(cron)} --keep {(int)(double.IsNaN(keep) ? 7 : keep)}", refreshAfter: false);
        }

        async void RotateCerts()
        {
            if (!await Confirm("Zertifikate erneuern",
                    "kubeadm-Zertifikate auf allen Control-Plane-Nodes erneuern? Die Control-Plane-Pods werden dabei neu gestartet.", "Erneuern")) return;
            RunSteps("Zertifikate erneuern", new List<Step> { Pk.JobStep("Zertifikate erneuern", "maint", "cert-rotate --yes") });
        }
    }
}
