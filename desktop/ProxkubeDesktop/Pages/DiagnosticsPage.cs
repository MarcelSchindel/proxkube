using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>Audit (strukturiert), Health, Doctor, Sicherheitsüberblick, URLs, Kosten, Secrets.</summary>
    public sealed class DiagnosticsPage : ActionPage
    {
        readonly StackPanel _audit = new() { Spacing = 6 };
        readonly TextBlock _auditSum = new() { TextWrapping = TextWrapping.Wrap };
        readonly ProgressRing _auditRing = new() { Width = 18, Height = 18, IsActive = false };
        readonly ComboBox _filter = Ui.Combo("Anzeigen", new[] { "Probleme (WARN/FAIL)", "Alle Prüfungen" }, 0, 220);
        Pk.AuditReport _report;
        Button _auditBtn;

        public DiagnosticsPage() : base("Diagnose", "Audit, Health-Checks und Vorab-Prüfungen des Clusters.")
        {
            _auditBtn = Act("Audit starten", "", RunAudit, true);
            _filter.SelectionChanged += (_, _) => RenderAudit();
            Add(Ui.Card("Cluster-Audit",
                "Nicht-destruktive Prüfung: Nodes, Add-ons, Chart-Versionen, TLS, Exposure, GitOps, Backups.",
                Ui.Inline(_auditBtn, _filter, _auditRing),
                _auditSum,
                _audit));

            Add(Ui.Card("Prüfungen", null,
                Ui.Row(3,
                    Act("Health", "", () => Run("Health-Checks", "health", refreshAfter: false), tip: "Nodes, Pods und Add-ons"),
                    Act("Doctor", "", () => Run("Doctor", "doctor", refreshAfter: false), tip: "Proxmox-API, Vorlage, Speicher, VMID/IP, DNS"),
                    Act("Sicherheit", "", () => Run("Sicherheitsüberblick", "security", refreshAfter: false), tip: "PSA, TLS, Kyverno, Backups")),
                Ui.Row(3,
                    Act("URLs prüfen", "", () => Run("URLs prüfen", "check-urls", refreshAfter: false), tip: "Ingress-URLs aller Add-ons"),
                    Act("Ressourcen/Kosten", "", () => Run("Ressourcen je VM", "cost", refreshAfter: false), tip: "CPU, RAM und Platte je VM auf Proxmox"),
                    Act("Status (Text)", "", () => Run("Status", "status", refreshAfter: false)))));

            Add(Ui.Card("Zugangsdaten",
                "Zeigt die von proxkube erzeugten Passwörter und Tokens (Grafana, Gitea, Traefik, …) im Klartext an.",
                Act("Secrets anzeigen …", "", ShowSecrets)));
        }

        async void ShowSecrets()
        {
            if (!await Confirm("Secrets anzeigen", "Passwörter und Tokens werden im Klartext in der Ausgabe angezeigt. Fortfahren?", "Anzeigen")) return;
            Run("Secrets", "secrets", refreshAfter: false);
        }

        async void RunAudit()
        {
            if (!AppState.EnsureReady()) return;
            _auditBtn.IsEnabled = false;
            _auditRing.IsActive = true;
            _auditSum.Text = "Audit läuft (kann bis zu einer Minute dauern) …";
            _audit.Children.Clear();
            try
            {
                var json = await Task.Run(() =>
                {
                    var (code, text) = Pk.RunQuick("audit --json", 300000);
                    if (text.IndexOf('{') < 0) throw new InvalidOperationException(Remote.FirstLine(text) ?? $"Exitcode {code}");
                    return text;
                });
                _report = Pk.ParseAudit(json);
                _auditSum.Text = $"{_report.Pass} bestanden · {_report.Warn} Warnungen · {_report.Fail} Fehler · {_report.Skip} übersprungen" +
                                 AuditTime(_report.Timestamp);
                _auditSum.Foreground = _report.Fail > 0 ? Res.Err : _report.Warn > 0 ? Res.Warn : Res.Ok;
                RenderAudit();
            }
            catch (Exception ex)
            {
                _auditSum.Text = "Audit fehlgeschlagen: " + ex.Message;
                _auditSum.Foreground = Res.Err;
            }
            _auditRing.IsActive = false;
            _auditBtn.IsEnabled = !AppState.Main.Busy;
        }

        static string AuditTime(string ts)
        {
            if (ts.Length == 0) return "";
            return "   (" + (DateTime.TryParse(ts, out var t) ? t.ToLocalTime().ToString("dd.MM. HH:mm") : ts) + ")";
        }

        void RenderAudit()
        {
            _audit.Children.Clear();
            if (_report == null) return;
            var all = _filter.SelectedIndex == 1;
            string section = null;
            foreach (var c in _report.Checks.Where(c => all || c.Status == "WARN" || c.Status == "FAIL"))
            {
                if (c.Section != section)
                {
                    section = c.Section;
                    _audit.Children.Add(new TextBlock { Text = section, FontWeight = FontWeights.SemiBold, Margin = new Thickness(0, 8, 0, 0), Foreground = Res.Accent });
                }
                var g = new Grid { ColumnSpacing = 10 };
                g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
                g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
                g.Children.Add(new FontIcon { Glyph = c.Glyph, FontSize = 14, Foreground = c.StateBrush, VerticalAlignment = VerticalAlignment.Top, Margin = new Thickness(0, 2, 0, 0) });
                var sp = new StackPanel();
                sp.Children.Add(new TextBlock { Text = c.Name, TextWrapping = TextWrapping.Wrap });
                if (c.Sub.Length > 0) sp.Children.Add(new TextBlock { Text = c.Sub, Style = Ui.St("HintText"), IsTextSelectionEnabled = true });
                Grid.SetColumn(sp, 1);
                g.Children.Add(sp);
                _audit.Children.Add(g);
            }
            if (_audit.Children.Count == 0)
                _audit.Children.Add(new TextBlock { Text = "Keine Warnungen oder Fehler. ✓", Foreground = Res.Ok });
        }
    }
}
