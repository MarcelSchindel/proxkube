using System.Text.Json;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using ProxkubeDesktop.Core;
using static ProxkubeDesktop.Core.Rows;

namespace ProxkubeDesktop.Pages
{
    /// <summary>Nodes des Clusters: Größe der VMs, Bedarf der Add-ons und Geräte außerhalb von Proxmox.</summary>
    public sealed partial class ClusterPage
    {
        readonly ComboBox _resizeNode = Ui.Combo("Node", Array.Empty<string>(), 0, 220);
        readonly NumberBox _resizeMem = Ui.Number("RAM (MB)", 4096, 1024, 262144, 150);
        readonly NumberBox _resizeCores = Ui.Number("vCPUs", 2, 1, 64, 120);
        readonly TextBlock _resizeHint = new() { Style = Ui.St("HintText"), TextWrapping = TextWrapping.Wrap };
        readonly TextBox _joinHost = Ui.Input("IP-Adresse", "", "z. B. 10.10.1.50", 180);
        readonly TextBox _joinUser = Ui.Input("SSH-Benutzer", "", "z. B. ubuntu", 150);
        readonly TextBox _joinName = Ui.Input("Node-Name", "", "z. B. minipc-1", 170);
        List<(string name, int vmid, int cores, int mem)> _resizeNodes = new();

        readonly ComboBox _node = Ui.Combo("Node", Array.Empty<string>(), 0, 240);

        Border SystemCard() => Ui.Card("Betriebssystem der Nodes", "Spielt die neuesten Pakete ein, ein Node nach dem anderen. Braucht einer danach einen Neustart, wird er vorher geleert. Der nächste folgt erst, wenn alle Daten wieder vollständig kopiert sind.",
            Act("Alle Nodes aktualisieren …", "\uE895", UpdateSystem));

        Border NodeCard() => Ui.Card("Arbeiten an einem Node", "Zum Beispiel für neue Hardware. Ein gesperrter Node behält seine Apps, bekommt aber keine neuen. Beim Leeren ziehen alle Apps auf andere Nodes um.",
            Ui.Inline(_node,
                Act("Leeren …", "\uE8AB", DrainNode),
                Act("Sperren", "\uE72E", () => NodeAction("sperren", "cordon")),
                Act("Wieder freigeben", "\uE785", () => NodeAction("freigeben", "uncordon"))));

        async void UpdateSystem()
        {
            var snap = await ConfirmWithSnapshot("Betriebssystem aktualisieren",
                "Alle Nodes nacheinander aktualisieren, die Worker zuerst? Klappt es bei einem Node nicht, bleiben die übrigen unverändert.", "Aktualisieren", "system");
            if (snap == null) return;
            RunSteps("Betriebssystem aktualisieren", WithSnapshot(snap, Pk.JobStep("Alle Nodes aktualisieren", "maint", "os-upgrade --yes")),
                ok => { if (!ok) OfferRollback(snap, "Die Aktualisierung"); });
        }

        void NodeAction(string what, string command)
        {
            if (_node.SelectedItem is not string n || !Pk.SafeName(n)) { AppState.Toast("Erst einen Node wählen.", InfoBarSeverity.Warning); return; }
            Run($"{n} {what}", $"node {command} {n}");
        }

        async void DrainNode()
        {
            if (_node.SelectedItem is not string n || !Pk.SafeName(n)) { AppState.Toast("Erst einen Node wählen.", InfoBarSeverity.Warning); return; }
            if (!await Confirm("Node leeren", $"Alle Apps von {n} auf andere Nodes umziehen? Neue starten dort erst wieder, wenn du ihn freigibst.", "Leeren")) return;
            RunSteps($"{n} leeren", new List<Step> { Pk.JobStep($"{n} leeren", "maint", $"node drain {n}") });
        }

        Border ResizeCard() => Ui.Card("VM-Größe", "Mehr oder weniger Arbeitsspeicher und Kerne für einen Node. Er wird dafür geleert und neu gestartet.",
            Ui.Inline(_resizeNode, _resizeMem, _resizeCores), _resizeHint,
            Ui.Row(Act("Größe ändern …", "\uE70F", ResizeVm, accent: true), Ui.Btn("Was passt noch hinein?", "\uE8EF", (_, _) => Calculator())));

        Border JoinCard() => Ui.Card("Weiteres Gerät aufnehmen", "Ein Mini-PC oder Raspberry Pi (Ubuntu oder Debian, 64 Bit, mindestens 2 GB RAM) als zusätzlicher Worker, wenn der Proxmox-Host voll ist.",
            Ui.Hint("1. Auf dem Gerät einmal ausführen:"), KeyCommands(),
            Ui.Hint("2. Hier eintragen:"), Ui.Inline(_joinHost, _joinUser, _joinName),
            Act("Als Worker aufnehmen …", "\uE710", JoinNode, true));

        // ------------------------------------------------------------------ VM-Größe

        async void LoadResizeNodes()
        {
            if (!AppState.EnsureReady()) return;
            _resizeHint.Text = "Lade …";
            var (code, json) = await Task.Run(() => Pk.RunQuick("vm-resize --list --json", 60000));
            try
            {
                var start = json.IndexOf('{');
                if (code != 0 || start < 0) throw new InvalidOperationException(Remote.FirstLine(json) ?? "fehlgeschlagen");
                using var doc = JsonDocument.Parse(json.Substring(start));
                _resizeNodes = doc.RootElement.GetProperty("nodes").EnumerateArray()
                    .Select(n => (n.GetProperty("name").GetString() ?? "", n.GetProperty("vmid").GetInt32(), n.GetProperty("cores").GetInt32(), n.GetProperty("memoryMB").GetInt32()))
                    .Where(n => n.Item2 > 0).ToList();
            }
            catch (Exception ex)
            {
                _resizeHint.Text = "Fehler: " + ex.Message;
                return;
            }
            _resizeNode.Items.Clear();
            foreach (var n in _resizeNodes) _resizeNode.Items.Add(n.name);
            _resizeNode.SelectionChanged -= ResizeNodeChanged;
            _resizeNode.SelectionChanged += ResizeNodeChanged;
            if (_resizeNode.Items.Count > 0) _resizeNode.SelectedIndex = 0;
            else _resizeHint.Text = "Keine Cluster-VMs gefunden.";
        }

        void ResizeNodeChanged(object sender, SelectionChangedEventArgs e)
        {
            var i = _resizeNode.SelectedIndex;
            if (i < 0 || i >= _resizeNodes.Count) return;
            var n = _resizeNodes[i];
            _resizeMem.Value = n.mem;
            _resizeCores.Value = n.cores;
            var host = ClusterWatch.Host;
            _resizeHint.Text = $"Aktuell {n.cores} vCPU, {n.mem} MB." + (host != null && host.MaxMem > 0
                ? $" Proxmox-Host: {Gb(host.MaxMem - host.Mem)} von {Gb(host.MaxMem)} frei – mehr RAM für die VM geht diesen Gästen ab."
                : "");
        }

        async void ResizeVm()
        {
            var i = _resizeNode.SelectedIndex;
            if (i < 0 || i >= _resizeNodes.Count) { AppState.Toast("Erst einen Node wählen.", InfoBarSeverity.Warning); return; }
            var n = _resizeNodes[i];
            var mem = (int)_resizeMem.Value;
            var cores = (int)_resizeCores.Value;
            if (mem == n.mem && cores == n.cores) { AppState.Toast("Keine Änderung.", InfoBarSeverity.Informational); return; }
            var host = ClusterWatch.Host;
            if (host != null && host.MaxMem > 0 && (mem - n.mem) * 1048576L > host.MaxMem - host.Mem)
                AppState.Toast("Achtung: Auf dem Proxmox-Host ist weniger RAM frei, als die VM zusätzlich bekommen soll.", InfoBarSeverity.Warning);
            var snap = await ConfirmWithSnapshot($"{n.name} ändern",
                $"{n.name}: {n.cores} → {cores} vCPU, {n.mem} → {mem} MB RAM.\nDie VM wird dafür neu gestartet; bei nur einem Node ist der Cluster 1–3 Minuten offline.", "Ändern", "resize");
            if (snap == null) return;
            RunSteps($"{n.name} ändern", WithSnapshot(snap, Pk.JobStep($"{n.name}: {cores} vCPU, {mem} MB", "maint", $"vm-resize {n.name} --memory {mem} --cores {cores}")),
                ok => { if (!ok) OfferRollback(snap, "Die Größenänderung"); else LoadResizeNodes(); });
        }

        // ------------------------------------------------------------------ Kapazitätsrechner

        async void Calculator()
        {
            var graph = AddonGraph.Cached ?? (Pk.EngineOk ? await Task.Run(AddonGraph.Load) : null);
            if (graph == null || graph.Count == 0) { AppState.Toast("Speicherbedarf der Add-ons nicht verfügbar (proxkube-Engine).", InfoBarSeverity.Warning); return; }
            var installed = (AppState.Snapshot?.Addons ?? new()).Where(a => a.Installed).Select(a => a.Name).ToHashSet();
            var free = ClusterWatch.FreeBytes;
            var host = ClusterWatch.Host;
            var result = new TextBlock { TextWrapping = TextWrapping.Wrap, FontWeight = FontWeights.SemiBold };
            var detail = Ui.Hint("");
            detail.TextWrapping = TextWrapping.Wrap;
            var list = new StackPanel { Spacing = 2 };
            var boxes = new List<(CheckBox cb, long mib)>();
            void Update()
            {
                var need = boxes.Where(b => b.cb.IsChecked == true).Sum(b => b.mib);
                if (need == 0) { result.Text = "Add-ons auswählen …"; result.Foreground = Res.TextSecondary; detail.Text = ""; return; }
                var needGb = need / 1024.0;
                if (free < 0)
                {
                    result.Text = $"Bedarf ca. {needGb:0.0} GB – freier Cluster-Speicher unbekannt (metrics-server fehlt).";
                    result.Foreground = Res.Muted;
                }
                else
                {
                    var rest = free / 1073741824.0 - needGb - 0.3;
                    result.Text = rest < 0 ? $"Passt nicht: es fehlen ca. {-rest:0.0} GB im Cluster." : rest < 1 ? $"Passt knapp: danach ca. {rest:0.0} GB Reserve." : $"Passt: danach noch ca. {rest:0.0} GB frei.";
                    result.Foreground = rest < 0 ? Res.Err : rest < 1 ? Res.Warn : Res.Ok;
                }
                detail.Text = $"Bedarf {needGb:0.0} GB · im Cluster frei {(free < 0 ? "?" : (free / 1073741824.0).ToString("0.0"))} GB (300 MB Reserve)" +
                              (host != null && host.MaxMem > 0 ? $" · Proxmox-Host frei {(host.MaxMem - host.Mem) / 1073741824.0:0.0} GB – reicht der Cluster nicht, die VM vergrößern (Karte „VM-Größe“)." : "");
            }
            foreach (var info in graph.Values.Where(i => i.MemMiB > 0 && !installed.Contains(i.Name)).OrderBy(i => i.Name))
            {
                var label = AppState.Snapshot?.Addons.FirstOrDefault(a => a.Name == info.Name)?.Label ?? info.Name;
                var cb = new CheckBox { Content = $"{label}  ·  ~{info.MemMiB / 1024.0:0.0} GB" };
                cb.Click += (_, _) => Update();
                boxes.Add((cb, info.MemMiB));
                list.Children.Add(cb);
            }
            Update();
            var dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme,
                Title = "Was passt noch?",
                Content = new StackPanel
                {
                    Spacing = 12, Width = 520,
                    Children =
                    {
                        new ScrollViewer { Content = list, MaxHeight = 360 },
                        result, detail,
                        Ui.Hint("Schätzwerte für alle Pods eines Add-ons mit Standard-Werten. Kleine Add-ons (Homepage, Headlamp …) brauchen jeweils unter 0,2 GB."),
                    },
                },
                CloseButtonText = "Schließen",
                XamlRoot = XamlRoot,
            };
            await dlg.ShowAsync();
        }

        // ------------------------------------------------------------------ Externer Worker

        UIElement KeyCommands()
        {
            var pubPath = AppState.Cfg.Key + ".pub";
            var pub = File.Exists(pubPath) ? File.ReadAllText(pubPath).Trim() : "";
            var cmd = pub.Length == 0
                ? "(Kein öffentlicher Schlüssel gefunden – erst unter Einstellungen den SSH-Schlüssel einrichten.)"
                : $"mkdir -p ~/.ssh && echo '{pub}' >> ~/.ssh/authorized_keys\necho \"$USER ALL=(ALL) NOPASSWD:ALL\" | sudo tee /etc/sudoers.d/proxkube";
            var box = new TextBox
            {
                Text = cmd, IsReadOnly = true, AcceptsReturn = true, TextWrapping = TextWrapping.Wrap,
                FontFamily = new FontFamily("Cascadia Mono, Consolas"), FontSize = 12,
            };
            var copy = Ui.Btn("Befehle kopieren", "", (_, _) =>
            {
                var dp = new Windows.ApplicationModel.DataTransfer.DataPackage();
                dp.SetText(cmd);
                Windows.ApplicationModel.DataTransfer.Clipboard.SetContent(dp);
                AppState.Toast("Kopiert – auf dem Gerät in ein Terminal einfügen.", InfoBarSeverity.Success);
            });
            copy.IsEnabled = pub.Length > 0;
            return new StackPanel { Spacing = 6, Children = { box, copy } };
        }

        async void JoinNode()
        {
            var host = _joinHost.Text.Trim();
            var user = _joinUser.Text.Trim();
            var name = _joinName.Text.Trim().ToLowerInvariant();
            if (!System.Net.IPAddress.TryParse(host, out _)) { AppState.Toast("Bitte die IP-Adresse des Geräts eintragen.", InfoBarSeverity.Warning); return; }
            if (!Pk.SafeName(user)) { AppState.Toast("Ungültiger Benutzername.", InfoBarSeverity.Warning); return; }
            if (!System.Text.RegularExpressions.Regex.IsMatch(name, "^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$")) { AppState.Toast("Node-Name: Kleinbuchstaben, Ziffern und Bindestrich.", InfoBarSeverity.Warning); return; }
            if (!await Confirm("Worker aufnehmen", $"{user}@{host} als Node „{name}“ in den Cluster aufnehmen? Auf dem Gerät werden containerd, kubeadm und kubelet installiert und Swap abgeschaltet.", "Aufnehmen")) return;
            RunSteps("Worker aufnehmen: " + name, new List<Step> { Pk.JobStep("Worker aufnehmen: " + name, "scale", $"node-join --host {host} --user {user} --name {name}") });
        }

    }
}
