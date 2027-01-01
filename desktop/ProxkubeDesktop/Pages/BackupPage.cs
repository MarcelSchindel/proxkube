using System.Text.Json;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using ProxkubeDesktop.Core;
using static ProxkubeDesktop.Core.Rows;

namespace ProxkubeDesktop.Pages
{
    /// <summary>
    /// Sicherung: automatische Zeitpläne, vorhandene Sicherungen (etcd und VM-Snapshots) mit Test und Wiederherstellung,
    /// Wartungsfenster und Vault-Schlüssel.
    /// </summary>
    public sealed class BackupPage : ActionPage
    {
        readonly ScheduleEditor _etcdPlan = new("0 3 * * *", 7), _vmPlan = new("0 4 * * 0", 4);
        readonly TextBlock _planState = Ui.Hint("");
        readonly StackPanel _etcd = new(), _vms = new();
        readonly TextBox _vmSnapName = Ui.Input("Name (optional)", "", "z. B. vor-umbau", 220);
        readonly ComboBox _veleroNs = Ui.Combo("Namespace", Array.Empty<string>(), 0, 220);
        readonly ToggleSwitch _maintOn = new() { OnContent = "An", OffContent = "Aus", MinWidth = 0, VerticalAlignment = VerticalAlignment.Bottom };
        readonly ComboBox _maintDay = Ui.Combo("Tag", Maintenance.Days, 0, 150);
        readonly NumberBox _maintHour = Ui.Number("Uhrzeit (Stunde)", 3, 0, 23, 150);
        readonly CheckBox _maintUpd = new() { Content = "Dabei auch Apps und Add-ons aktualisieren" };
        readonly TextBlock _maintState = new() { Style = Ui.St("HintText"), TextWrapping = TextWrapping.Wrap };
        readonly Border _velero, _vault;
        readonly TextBlock _appState = new() { TextWrapping = TextWrapping.Wrap };
        readonly StackPanel _apps = new();
        readonly Button _appRun, _appBack, _appKey, _appOff;
        string _loadedFor;
        bool _filling;

        public BackupPage() : base("Sicherung", "Was gesichert wird, wann das passiert und wie du zu einem früheren Stand zurückkommst.")
        {
            Add(Ui.Card("Daten der Apps", "Fotos, Dokumente und Datenbanken, jede Nacht verschlüsselt auf ein NAS, eine Platte oder einen Speicher im Internet. Läuft im Cluster, auch wenn dieser PC aus ist.",
                _appState, _apps,
                Ui.Row(Act("Einrichten …", "\uE713", SetupApps, accent: true), _appRun = Act("Jetzt sichern", "\uE722", () => RunSteps("Apps sichern", new List<Step> { Pk.JobStep("Apps sichern", "app", "app-backup run") }, _ => LoadApps(), refreshAfter: false)),
                    _appBack = Act("App zurückholen …", "\uE777", () => RestoreApp(null)), _appKey = Ui.Btn("Passwort kopieren", "\uE8C8", (_, _) => CopyBackupKey()), _appOff = Act("Ausschalten …", "\uE711", AppsOff))));

            Add(Ui.Card("Automatisch sichern", "Läuft auf den Servern, auch wenn dieser PC aus ist. Den Cluster-Zustand sichert jede Control-Plane bei sich. Ältere Sicherungen werden gelöscht, sobald die Zahl unter „Behalten“ erreicht ist.",
                Ui.Strong("Cluster-Zustand (etcd)"), _etcdPlan.View,
                Ui.Strong("Ganze VMs (Snapshots)"), _vmPlan.View,
                Act("Zeitpläne speichern", "\uE74E", SavePlans, accent: true), _planState));

            Add(Ui.Card("Cluster-Sicherungen", "Alle Einstellungen und Objekte in Kubernetes, ohne die Daten in Volumes. „Testen“ spielt die Sicherung probeweise zurück, der laufende Cluster bleibt unberührt.",
                Ui.Row(Act("Jetzt sichern", "\uE722", () => Run("Cluster-Zustand sichern", "etcd-snap create", ok => { if (ok) LoadEtcd(); }, refreshAfter: false), accent: true), Ui.Btn("Aktualisieren", "\uE72C", (_, _) => LoadEtcd()),
                    Act("Aus Datei zurückholen …", "\uE8B5", ImportEtcd, tip: "Eine heruntergeladene Sicherung wieder auf die Control-Planes kopieren und testen")),
                _etcd));

            Add(Ui.Card("VM-Snapshots", "Alle Cluster-VMs samt Daten. Vor Installationen und Upgrades legt die App auf Wunsch selbst einen an.",
                Ui.Inline(_vmSnapName, Act("Snapshot anlegen", "\uE722", CreateVmSnap), Ui.Btn("Aktualisieren", "\uE72C", (_, _) => LoadVms())),
                _vms));

            Add(Ui.Card("Wartungsfenster", "Einmal pro Woche: VM-Snapshot, geprüfte Cluster-Sicherung und Zertifikate erneuern, wenn sie bald ablaufen. Dafür muss die App laufen, das Symbol im Infobereich genügt.",
                Ui.Inline(_maintOn, _maintDay, _maintHour), _maintUpd, _maintState,
                Act("Jetzt ausführen", "\uE768", () => Maintenance.RunNow())));

            Add(_velero = Ui.Card("Velero-Sicherung testen", "Stellt einen Namespace aus der neuesten Velero-Sicherung unter anderem Namen wieder her, prüft ihn und löscht ihn wieder.",
                Ui.Inline(_veleroNs, Act("Test starten", "\uE9D5", VeleroCheck))));

            Add(_vault = Ui.Card("Vault", "Nach einem Neustart ist Vault versiegelt. Mit dem automatischen Entsiegeln erledigt sich das von selbst. Ohne die Schlüssel sind alle Daten in Vault verloren, sichere sie deshalb.",
                Ui.Row(
                    Act("Schlüssel sichern …", "\uE8C8", ExportVaultKeys, accent: true, tip: "Unseal-Schlüssel und Root-Token als Datei speichern, danach in den Passwort-Manager übernehmen"),
                    Act("Jetzt entsiegeln", "\uE785", () => Run("Vault entsiegeln", "vault unseal", refreshAfter: false))),
                Ui.Row(
                    Act("Automatisch entsiegeln", "\uE73E", () => Run("Vault automatisch entsiegeln", "vault auto-unseal enable", refreshAfter: false)),
                    Act("Automatik ausschalten", "\uE711", () => Run("Vault-Automatik ausschalten", "vault auto-unseal disable", refreshAfter: false)))));

            _maintOn.Toggled += (_, _) => SaveMaint();
            _maintDay.SelectionChanged += (_, _) => SaveMaint();
            _maintHour.ValueChanged += (_, _) => SaveMaint();
            _maintUpd.Click += (_, _) => SaveMaint();
        }

        static bool Has(string addon) => AppState.Snapshot?.Addons.Any(a => a.Name == addon && a.Installed) == true;

        public override void Shown()
        {
            base.Shown();
            _filling = true;
            var c = AppState.Cfg;
            _maintOn.IsOn = c.MaintEnabled;
            _maintDay.SelectedIndex = Math.Clamp(c.MaintDay, 0, 6);
            _maintHour.Value = c.MaintHour;
            _maintUpd.IsChecked = c.MaintUpdates;
            _filling = false;
            RenderMaint();
            _velero.Visibility = Has("velero") ? Visibility.Visible : Visibility.Collapsed;
            _vault.Visibility = Has("vault") ? Visibility.Visible : Visibility.Collapsed;
            _veleroNs.Items.Clear();
            foreach (var ns in (ClusterWatch.Latest?.Pods ?? new()).Select(p => p.Ns).Distinct().Where(n => !n.StartsWith("kube-")).OrderBy(n => n)) _veleroNs.Items.Add(ns);
            if (_veleroNs.Items.Count > 0) _veleroNs.SelectedIndex = 0;
            if (Demo.On) { ShowDemo(); return; }
            // je Cluster einmal von selbst laden, danach über „Aktualisieren“
            if (!AppState.Cfg.Ready || AppState.Snapshot?.K8sReachable != true || _loadedFor == c.ActiveConfig) return;
            _loadedFor = c.ActiveConfig;
            LoadApps();
            LoadEtcd();
            LoadVms();
            LoadPlans();
        }

        // ── Daten der Apps ──────────────────────────────────────────────────

        async void LoadApps()
        {
            _appState.Text = "Lese die letzte Sicherung …";
            try { ShowApps(await Json("app-backup status --json")); }
            catch (Exception ex) { _appState.Text = "Der Stand der Sicherung konnte nicht gelesen werden: " + Lang.FromEngine(ex.Message); }
        }

        void ShowApps(JsonElement s)
        {
            var set = HetznerApi.B(s, "set");
            foreach (var b in new[] { _appRun, _appBack, _appKey, _appOff }) b.Visibility = set ? Visibility.Visible : Visibility.Collapsed;
            _apps.Children.Clear();
            _appState.Foreground = set ? Res.TextSecondary : Res.Warn;
            if (!set) { _appState.Text = "Die Daten deiner Apps werden noch nicht gesichert."; return; }
            var settings = s.GetProperty("settings");
            var last = s.GetProperty("last");
            var error = HetznerApi.S(last, "error");
            var target = settings.GetProperty("target");
            var where = HetznerApi.S(target, "server");
            if (!HetznerApi.B(s, "on")) { _appState.Text = "Nicht eingeschaltet: Die letzte Einrichtung hat nicht geklappt."; _appState.Foreground = Res.Err; }
            else if (error.Length > 0) { _appState.Text = "Die letzte Sicherung ist fehlgeschlagen: " + Lang.FromEngine(error); _appState.Foreground = Res.Err; }
            else _appState.Text = $"Ziel: {where}. Ohne das Passwort kann niemand die Sicherung lesen, auch du nicht. Bewahre eine Kopie außerhalb dieses PCs auf.";
            var results = last.TryGetProperty("apps", out var r) && r.ValueKind == JsonValueKind.Object ? r : default;
            if (!settings.TryGetProperty("apps", out var names) || names.ValueKind != JsonValueKind.Array) return;
            foreach (var n in names.EnumerateArray().Select(x => x.GetString() ?? "").Where(Pk.SafeName).OrderBy(x => x))
            {
                var text = Lang.T("noch nicht gesichert");
                if (results.ValueKind == JsonValueKind.Object && results.TryGetProperty(n, out var a))
                    text = HetznerApi.B(a, "ok")
                        ? $"{When(a)} · {Gb((long)HetznerApi.D(a, "bytes"))} · " + Lang.T($"{(int)HetznerApi.D(a, "stoppedSeconds")} Sekunden angehalten")
                        : Lang.T("fehlgeschlagen: ") + Lang.FromEngine(HetznerApi.S(a, "error"));
                _apps.Children.Add(Item(n, text,
                    Act("Sichern", "\uE722", () => RunSteps($"{n} sichern", new List<Step> { Pk.JobStep($"{n} sichern", "app", $"app-backup run {n}") }, _ => LoadApps(), refreshAfter: false)),
                    Act("Zurückholen …", "\uE777", () => RestoreApp(n))));
            }
            if (_apps.Children.Count == 0) _apps.Children.Add(Ui.Hint("Noch speichert keine App etwas. Neue Apps kommen von selbst dazu."));
        }

        static string When(JsonElement a) => DateTimeOffset.TryParse(HetznerApi.S(a, "lastGood"), out var t) ? t.LocalDateTime.ToString("dd.MM.yyyy HH:mm") : "";

        async void RestoreApp(string only)
        {
            if (!AppState.EnsureReady()) return;
            AppState.Toast("Lese die Sicherungen, das dauert einige Sekunden …", InfoBarSeverity.Informational);
            List<(string App, string Run, string Text)> list;
            try
            {
                var json = await Json("app-backup list" + (only != null ? " " + only : "") + " --json", 300000);
                list = json.ValueKind != JsonValueKind.Array ? new() : json.EnumerateArray().Select(b =>
                {
                    var when = DateTimeOffset.TryParse(HetznerApi.S(b, "time"), out var t) ? t.LocalDateTime.ToString("dd.MM.yyyy HH:mm") : "?";
                    var before = HetznerApi.S(b, "before") switch { "restore" => " · " + Lang.T("vor einer Wiederherstellung"), "update" => " · " + Lang.T("vor einem Update"), _ => "" };
                    return (HetznerApi.S(b, "app"), HetznerApi.S(b, "run"), $"{HetznerApi.S(b, "app")} · {when} · {Gb((long)HetznerApi.D(b, "bytes"))}{before}");
                }).Where(b => Pk.SafeName(b.Item1) && Pk.SafeName(b.Item2)).ToList();
            }
            catch (Exception ex) { AppState.Toast("Sicherungen: " + Lang.FromEngine(ex.Message), InfoBarSeverity.Error); return; }
            if (list.Count == 0) { AppState.Toast("Es gibt noch keine Sicherung.", InfoBarSeverity.Warning); return; }
            var view = new ListView { MaxHeight = 360, ItemsSource = list.Select(b => b.Text).ToList(), SelectedIndex = 0 };
            var dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme, Title = "App zurückholen", PrimaryButtonText = "Weiter", CloseButtonText = "Abbrechen", DefaultButton = ContentDialogButton.Primary, XamlRoot = XamlRoot,
                Content = new StackPanel { Spacing = 12, Children = { Ui.Hint("Auch Apps, die nicht mehr installiert sind. Sie werden dann zuerst neu installiert."), view } },
            };
            if (await dlg.ShowAsync() != ContentDialogResult.Primary || view.SelectedIndex < 0) return;
            var pick = list[view.SelectedIndex];
            if (!await Confirm("App zurückholen", $"Alle Daten von {pick.App} auf diesen Stand bringen? Was seitdem dazukam, ist danach nicht mehr in der App. Der jetzige Stand wird vorher gesichert.\n\n{pick.Text}", "Zurückholen", pick.App)) return;
            RunSteps($"{pick.App} zurückholen", new List<Step> { Pk.JobStep($"{pick.App} zurückholen", "app", $"app-backup restore {pick.App} {pick.Run} --yes") }, _ => LoadApps());
        }

        void CopyBackupKey()
        {
            var key = Pk.ReadEnv(AppState.Cfg.ActiveConfig).GetValueOrDefault("APP_BACKUP_PASSWORD", "");
            if (key.Length == 0) { AppState.Toast("In dieser Konfiguration steht kein Passwort.", InfoBarSeverity.Warning); return; }
            var dp = new Windows.ApplicationModel.DataTransfer.DataPackage();
            dp.SetText(key);
            Windows.ApplicationModel.DataTransfer.Clipboard.SetContent(dp);
            AppState.Toast("Kopiert. Lege es am besten in deinem Passwort-Manager ab.", InfoBarSeverity.Success);
        }

        async void AppsOff()
        {
            if (!await Confirm("Sicherung der Apps ausschalten", "Danach wird nichts mehr gesichert. Vorhandene Sicherungen bleiben, wo sie sind.", "Ausschalten")) return;
            Run("Sicherung der Apps ausschalten", "app-backup off", _ => LoadApps(), refreshAfter: false);
        }

        async void SetupApps()
        {
            if (!AppState.EnsureReady()) return;
            var env = Pk.ReadEnv(AppState.Cfg.ActiveConfig);
            string Env(string k, string def = "") => env.GetValueOrDefault(k, "") is { Length: > 0 } v ? v : def;
            var kinds = new[] { "disk", "nfs", "s3", "sftp" };
            var kind = Ui.Combo("Wohin?", new[] { "Platte in einem Proxmox-Server", "NAS (NFS)", "Speicher im Internet (S3)", "Anderer Server (SSH)" }, Math.Max(0, Array.IndexOf(kinds, Env("APP_BACKUP_TARGET", "disk"))), 420);
            var disk = Ui.Combo("Platte", Array.Empty<string>(), 0, 420);
            var address = Ui.Input("Adresse", "", "", 420);
            var access = Ui.Input("Zugriffsschlüssel (Access Key)", Env("APP_BACKUP_S3_ACCESS_KEY"), "", 420);
            var secret = new PasswordBox { Header = Lang.T("Geheimer Schlüssel (Secret Key)"), Password = Env("APP_BACKUP_S3_SECRET_KEY"), Width = 420 };
            var region = Ui.Input("Region (nur falls dein Anbieter eine nennt)", Env("APP_BACKUP_S3_REGION"), "", 420);
            var cron = Env("APP_BACKUP_SCHEDULE", "30 2 * * *").Split(' ');
            var at = new TimePicker { Header = Lang.T("Jede Nacht um"), ClockIdentifier = "24HourClock", Time = cron.Length == 5 && int.TryParse(cron[0], out var m) && int.TryParse(cron[1], out var h) ? new TimeSpan(h, m, 0) : new TimeSpan(2, 30, 0) };
            var hint = Ui.Hint("");
            hint.TextWrapping = TextWrapping.Wrap;
            var disks = new List<string>();
            void Sync()
            {
                var k = kinds[Math.Max(0, kind.SelectedIndex)];
                Visibility On(bool b) => b ? Visibility.Visible : Visibility.Collapsed;
                disk.Visibility = On(k == "disk");
                address.Visibility = On(k != "disk");
                access.Visibility = secret.Visibility = region.Visibility = On(k == "s3");
                address.PlaceholderText = k switch { "nfs" => "192.168.1.5:/volume1/backup", "s3" => "https://s3.example.com/bucket", _ => "user@192.168.1.5:/path" };
                address.Text = Env("APP_BACKUP_TARGET") == k ? Env("APP_BACKUP_ADDRESS") : "";
                hint.Text = Lang.T(k switch
                {
                    "disk" => "Eine USB-Platte oder eingebaute Platte, in Proxmox unter „Disks“ → „Directory“ eingehängt. Liegen auf derselben Platte auch die VMs, ist bei einem Defekt beides weg.",
                    "nfs" => "Auf dem NAS einen Ordner per NFS für die Cluster-Nodes freigeben, mit Schreibrecht für root (no_root_squash, „keine Zuordnung“).",
                    "s3" => "Beim Anbieter einen Bucket anlegen und einen Schlüssel, der darin lesen, schreiben und löschen darf. Anbieter berechnen den belegten Platz.",
                    _ => "proxkube zeigt beim Start einen Schlüssel. Der Server muss ihn für diesen Benutzer annehmen, danach noch einmal starten.",
                });
            }
            kind.SelectionChanged += (_, _) => Sync();
            Sync();
            async void LoadDisks()
            {
                try
                {
                    foreach (var d in (await Json("app-backup disks --json", 60000)).EnumerateArray().Where(d => HetznerApi.B(d, "mounted")))
                    {
                        var a = $"{HetznerApi.S(d, "host")}:{HetznerApi.S(d, "path")}";
                        disks.Add(a);
                        disk.Items.Add($"{a} · {Gb((long)HetznerApi.D(d, "free"))} " + Lang.T("frei") + (HetznerApi.B(d, "usb") ? " · USB" : ""));
                    }
                    if (disks.Count > 0) disk.SelectedIndex = Math.Max(0, disks.IndexOf(Env("APP_BACKUP_ADDRESS")));
                    else disk.PlaceholderText = Lang.T("Keine weitere Platte gefunden");
                }
                catch (Exception ex) { disk.PlaceholderText = ex.Message; }
            }
            LoadDisks();
            var dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme, Title = "Daten der Apps sichern", PrimaryButtonText = "Einrichten", CloseButtonText = "Abbrechen", DefaultButton = ContentDialogButton.Primary, XamlRoot = XamlRoot,
                Content = new ScrollViewer { Content = new StackPanel { Spacing = 12, MaxWidth = 440, Children = { kind, hint, disk, address, access, secret, region, at,
                    Ui.Hint("Eine App nach der anderen wird kopiert. Am Ende wird jede kurz angehalten, damit Datenbank und Dateien zusammenpassen.") } } },
            };
            if (await dlg.ShowAsync() != ContentDialogResult.Primary) return;
            var chosen = kinds[Math.Max(0, kind.SelectedIndex)];
            var to = chosen == "disk" ? (disk.SelectedIndex >= 0 && disk.SelectedIndex < disks.Count ? disks[disk.SelectedIndex] : "") : address.Text.Trim();
            if (to.Length == 0) { AppState.Toast("Bitte ein Ziel angeben.", InfoBarSeverity.Warning); return; }
            var values = new Dictionary<string, string> { ["APP_BACKUP_TARGET"] = chosen, ["APP_BACKUP_ADDRESS"] = to, ["APP_BACKUP_SCHEDULE"] = $"{at.Time.Minutes} {at.Time.Hours} * * *" };
            if (chosen == "s3")
                (values["APP_BACKUP_S3_ACCESS_KEY"], values["APP_BACKUP_S3_SECRET_KEY"], values["APP_BACKUP_S3_REGION"]) = (access.Text.Trim(), secret.Password.Trim(), region.Text.Trim());
            try
            {
                // in die Konfiguration, nie in eine Befehlszeile: dort könnte jedes Programm die Schlüssel lesen
                var path = AppState.Cfg.ActiveConfig;
                ConfigHistory.Backup(path);
                EnvFile.Write(path, Pk.SetEnvValues(EnvFile.Read(path), values));
            }
            catch (Exception ex) { AppState.Toast("Konfiguration konnte nicht geändert werden: " + ex.Message, InfoBarSeverity.Error); return; }
            RunSteps("Sicherung der Apps einrichten", new List<Step> { Pk.JobStep("Sicherung der Apps einrichten", "app", "app-backup setup") }, _ => LoadApps(), refreshAfter: false);
        }

        // ── Zeitpläne ───────────────────────────────────────────────────────

        async void LoadPlans()
        {
            _planState.Text = "Lese die Zeitpläne …";
            try
            {
                ShowPlans(await Json("backup-schedule status --json"));
            }
            catch (Exception ex) { _planState.Text = "Zeitpläne konnten nicht gelesen werden: " + ex.Message; }
        }

        void ShowPlans(JsonElement list)
        {
            var problems = new List<string>();
            foreach (var s in list.EnumerateArray())
            {
                var etcd = HetznerApi.S(s, "kind") == "etcd";
                var on = HetznerApi.B(s, "installed");
                if (on || HetznerApi.S(s, "schedule").Length > 0) (etcd ? _etcdPlan : _vmPlan).Set(on, HetznerApi.S(s, "schedule"), (int)HetznerApi.D(s, "keep"));
                else (etcd ? _etcdPlan : _vmPlan).On.IsOn = false;
                if (HetznerApi.S(s, "error").Length > 0) problems.Add(Lang.FromEngine(HetznerApi.S(s, "error")));
            }
            _planState.Text = problems.Count > 0 ? string.Join("\n", problems) : _etcdPlan.On.IsOn || _vmPlan.On.IsOn ? "" : "Noch wird nichts automatisch gesichert.";
        }

        void SavePlans()
        {
            var steps = new List<Step>();
            foreach (var (kind, label, plan) in new[] { ("etcd", "Cluster-Zustand", _etcdPlan), ("vm", "VM-Snapshots", _vmPlan) })
            {
                if (!plan.On.IsOn) { steps.Add(Pk.Step($"{label}: Zeitplan aus", $"backup-schedule disable-{kind}")); continue; }
                if (plan.Cron is not { } cron) { AppState.Toast("Ein eigener Zeitplan braucht fünf Felder: Minute, Stunde, Tag, Monat, Wochentag.", InfoBarSeverity.Warning); return; }
                steps.Add(Pk.Step($"{label}: Zeitplan speichern", $"backup-schedule enable-{kind} --schedule {Tools.Sh(cron)} --keep {plan.Keep}"));
            }
            RunSteps("Zeitpläne speichern", steps, ok => { if (ok) LoadPlans(); }, refreshAfter: false);
        }

        // ── Cluster-Sicherungen ─────────────────────────────────────────────

        async void LoadEtcd()
        {
            _etcd.Children.Clear();
            _etcd.Children.Add(Ui.Hint("Lese die Sicherungen …"));
            try { ShowEtcd(await Json("etcd-snap list --json")); }
            catch (Exception ex) { _etcd.Children.Clear(); _etcd.Children.Add(Error(ex.Message)); }
        }

        void ShowEtcd(JsonElement list)
        {
            _etcd.Children.Clear();
            foreach (var s in list.EnumerateArray().OrderByDescending(s => HetznerApi.D(s, "time")))
            {
                var name = HetznerApi.S(s, "name");
                if (!Pk.SafeName(name)) continue;
                var when = $"{DateTimeOffset.FromUnixTimeSeconds((long)HetznerApi.D(s, "time")).LocalDateTime:dd.MM.yyyy HH:mm}";
                var copies = (int)HetznerApi.D(s, "copies");
                var row = Item(when, Gb((long)HetznerApi.D(s, "size")) + (copies > 1 ? " · " + $"{copies} Kopien" : ""),
                    Act("Testen", "\uE9D5", () => Run("Sicherung testen", $"etcd-snap verify {name}", refreshAfter: false)),
                    Act("Wiederherstellen …", "\uE777", () => RestoreEtcd(name, when)),
                    Act("", "\uE896", () => DownloadEtcd(name), tip: "Auf diesen PC herunterladen, damit sie auch den Ausfall der Server übersteht"),
                    Act("", "\uE74D", () => DeleteEtcd(name, when), tip: "Diese Sicherung löschen"));
                ToolTipService.SetToolTip(row, name);
                _etcd.Children.Add(row);
            }
            if (_etcd.Children.Count == 0) _etcd.Children.Add(Ui.Hint("Noch keine Sicherung. „Jetzt sichern“ dauert nur ein paar Sekunden."));
        }

        async void RestoreEtcd(string name, string when)
        {
            if (!await Confirm("Cluster zurücksetzen", $"Den Cluster auf den Stand von {when} zurücksetzen? Alles, was seitdem in Kubernetes geändert wurde, geht verloren. Kubernetes lässt sich dabei ein paar Minuten nicht steuern, laufende Apps bleiben an. Klappt etwas nicht, kommt der jetzige Stand zurück.", "Wiederherstellen", AppState.Cfg.ConfigLabel)) return;
            RunSteps("Cluster zurücksetzen", new List<Step> { Pk.JobStep("Cluster zurücksetzen", "maint", $"etcd-snap restore {name} --yes") });
        }

        static IntPtr Hwnd => WinRT.Interop.WindowNative.GetWindowHandle(AppState.Window);

        async void DownloadEtcd(string name)
        {
            var picker = new Windows.Storage.Pickers.FileSavePicker { SuggestedFileName = AppState.Cfg.ConfigLabel + "-" + Path.GetFileNameWithoutExtension(name) };
            picker.FileTypeChoices.Add("etcd", new List<string> { ".db" });
            WinRT.Interop.InitializeWithWindow.Initialize(picker, Hwnd);
            var file = await picker.PickSaveFileAsync();
            if (file == null) return;
            // erst daneben, dann ersetzen: Klappt es nicht, bleibt eine vorhandene Datei, wie sie ist
            var part = Path.Combine(Path.GetDirectoryName(file.Path)!, Path.GetRandomFileName());
            Run("Sicherung herunterladen", $"etcd-snap download {name} --to \"{part}\"", ok =>
            {
                try
                {
                    if (!ok) { File.Delete(part); return; }
                    File.Move(part, file.Path, true);
                    AppState.Toast("Gespeichert. Die Datei enthält alle Passwörter des Clusters, bewahre sie sicher auf.", InfoBarSeverity.Success);
                }
                catch (Exception ex) { AppState.Toast("Die Datei lässt sich nicht ersetzen: " + ex.Message, InfoBarSeverity.Error); }
            }, refreshAfter: false);
        }

        async void ImportEtcd()
        {
            if (!AppState.EnsureReady()) return;
            var picker = new Windows.Storage.Pickers.FileOpenPicker();
            picker.FileTypeFilter.Add(".db");
            WinRT.Interop.InitializeWithWindow.Initialize(picker, Hwnd);
            var file = await picker.PickSingleFileAsync();
            if (file == null) return;
            if (!await Confirm("Sicherung zurückholen", "Die Datei muss aus genau diesem Cluster stammen. Sie wird auf die Control-Planes kopiert und getestet. Der Cluster ändert sich erst, wenn du sie danach wiederherstellst.", "Zurückholen")) return;
            Run("Sicherung zurückholen", $"etcd-snap import \"{file.Path}\"", ok => { if (ok) LoadEtcd(); }, refreshAfter: false);
        }

        async void DeleteEtcd(string name, string when)
        {
            if (!await Confirm("Sicherung löschen", $"Die Sicherung vom {when} löschen?", "Löschen")) return;
            Run("Sicherung löschen", $"etcd-snap delete {name}", ok => { if (ok) LoadEtcd(); }, refreshAfter: false);
        }

        // ── VM-Snapshots ────────────────────────────────────────────────────

        async void LoadVms()
        {
            _vms.Children.Clear();
            _vms.Children.Add(Ui.Hint("Lese die Snapshots …"));
            try { ShowVms(await Json("vm-snap list --json", 60000)); }
            catch (Exception ex) { _vms.Children.Clear(); _vms.Children.Add(Error(ex.Message)); }
        }

        void ShowVms(JsonElement root)
        {
            var snaps = new Dictionary<string, (long time, string desc, int count)>();
            var total = 0;
            foreach (var vm in root.GetProperty("vms").EnumerateArray())
            {
                total++;
                if (!vm.TryGetProperty("snapshots", out var list) || list.ValueKind != JsonValueKind.Array) continue;
                foreach (var s in list.EnumerateArray())
                {
                    var name = HetznerApi.S(s, "name");
                    snaps.TryGetValue(name, out var old);
                    snaps[name] = (Math.Max(old.time, (long)HetznerApi.D(s, "snaptime")), HetznerApi.S(s, "description"), old.count + 1);
                }
            }
            _vms.Children.Clear();
            foreach (var (name, s) in snaps.OrderByDescending(x => x.Value.time))
            {
                if (!Pk.SafeName(name)) continue;
                var when = $"{DateTimeOffset.FromUnixTimeSeconds(s.time).LocalDateTime:dd.MM.yyyy HH:mm}";
                var part = s.count < total ? " · " + Lang.T($"nur {s.count} von {total} VMs") : "";
                _vms.Children.Add(Item(when, name + part,
                    Act("Zurücksetzen …", "\uE777", () => Rollback(name, when)),
                    Act("", "\uE74D", () => DeleteVmSnap(name, when), tip: "Diesen Snapshot löschen")));
            }
            if (_vms.Children.Count == 0) _vms.Children.Add(Ui.Hint("Noch keine Snapshots."));
        }

        void CreateVmSnap()
        {
            var n = _vmSnapName.Text.Trim();
            if (n.Length > 0 && !Pk.SafeName(n)) { AppState.Toast("Name nur aus Kleinbuchstaben, Ziffern, - und _.", InfoBarSeverity.Warning); return; }
            RunSteps("VM-Snapshot anlegen", new List<Step> { Pk.JobStep("VM-Snapshot anlegen", "maint", "vm-snap create" + (n.Length > 0 ? " " + n : "")) },
                ok => { if (ok) LoadVms(); }, refreshAfter: false);
        }

        async void Rollback(string name, string when)
        {
            if (!await Confirm("VMs zurücksetzen",
                    $"Alle Cluster-VMs auf den Stand von {when} zurücksetzen und neu starten? Alles, was seitdem im Cluster passiert ist, geht verloren, auch Daten in Volumes.", "Zurücksetzen", name)) return;
            RunSteps("VMs zurücksetzen", new List<Step> { Pk.JobStep("Zurück zum Snapshot " + name, "snap", $"vm-snap rollback {name}") });
        }

        async void DeleteVmSnap(string name, string when)
        {
            if (!await Confirm("Snapshot löschen", $"Den Snapshot vom {when} auf allen Cluster-VMs löschen?", "Löschen")) return;
            Run("Snapshot löschen", $"vm-snap delete {name}", ok => { if (ok) LoadVms(); }, refreshAfter: false);
        }

        // ── Wartungsfenster ─────────────────────────────────────────────────

        void SaveMaint()
        {
            if (_filling) return;
            var c = AppState.Cfg;
            c.MaintEnabled = _maintOn.IsOn;
            c.MaintDay = Math.Max(0, _maintDay.SelectedIndex);
            c.MaintHour = double.IsNaN(_maintHour.Value) ? 3 : (int)_maintHour.Value;
            c.MaintUpdates = _maintUpd.IsChecked == true;
            c.Save();
            RenderMaint();
        }

        void RenderMaint()
        {
            var last = Maintenance.LastRun;
            var entry = AppState.Cfg.History.LastOrDefault(h => h.Name.StartsWith("Wartungsfenster"));
            _maintState.Text = (AppState.Cfg.MaintEnabled ? $"Nächste Wartung: {Maintenance.Next():dddd, dd.MM. HH:mm} Uhr. " : "Ausgeschaltet. ") +
                               (last is { } l ? $"Zuletzt: {l:dd.MM. HH:mm}{(entry != null ? (entry.Ok ? " – erfolgreich" : " – mit Fehler (Protokoll im Verlauf)") : "")}." : "Noch nie gelaufen.");
        }

        // ── Velero und Vault ────────────────────────────────────────────────

        void VeleroCheck()
        {
            if (_veleroNs.SelectedItem is not string ns) { AppState.Toast("Erst einen Namespace wählen.", InfoBarSeverity.Warning); return; }
            RunSteps("Velero-Sicherung testen", new List<Step> { Pk.JobStep("Velero-Sicherung testen: " + ns, "maint", $"velero-check --namespace {ns}") }, refreshAfter: false);
        }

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

        void ShowDemo()
        {
            long T(int days) => DateTimeOffset.Now.AddDays(-days).ToUnixTimeSeconds();
            JsonElement J(object o) => JsonSerializer.SerializeToElement(o);
            ShowApps(J(new
            {
                set = true, on = true, settings = new { target = new { server = "192.168.1.5" }, apps = new[] { "immich", "paperless-ngx", "vaultwarden" } },
                last = new { apps = new Dictionary<string, object>
                {
                    ["immich"] = new { ok = true, lastGood = DateTime.Now.Date.AddHours(2.6).ToString("o"), bytes = 84_300_000_000L, stoppedSeconds = 24 },
                    ["paperless-ngx"] = new { ok = true, lastGood = DateTime.Now.Date.AddHours(2.7).ToString("o"), bytes = 3_200_000_000L, stoppedSeconds = 16 },
                    ["vaultwarden"] = new { ok = true, lastGood = DateTime.Now.Date.AddHours(2.8).ToString("o"), bytes = 12_000_000L, stoppedSeconds = 9 },
                } },
            }));
            ShowPlans(J(new[] { new { kind = "etcd", installed = true, schedule = "0 3 * * *", keep = 7, error = "" }, new { kind = "vm", installed = true, schedule = "0 4 * * 0", keep = 4, error = "" } }));
            ShowEtcd(J(new[] { 0, 1, 2 }.Select(d => new { name = $"etcd-{DateTime.Now.AddDays(-d):yyyyMMdd}-030000.db", size = 48_300_000 + d * 700_000, time = T(d), copies = 3 })));
            ShowVms(J(new { vms = new[] { 1, 2, 3 }.Select(_ => new { snapshots = new[] { new { name = "pre-traefik-261225-1549", snaptime = T(1), description = "" }, new { name = "auto-20261220", snaptime = T(5), description = "" } } }) }));
        }
    }
}
