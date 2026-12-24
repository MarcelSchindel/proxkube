using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>Darstellung der Vorschläge aus dem Advisor mit ausführbaren Knöpfen.</summary>
    public static class AdvisorView
    {
        public static StackPanel Build(Func<XamlRoot> root, IEnumerable<Advisor.Issue> issues)
        {
            var sp = new StackPanel { Spacing = 14 };
            foreach (var i in issues)
            {
                var head = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8 };
                head.Children.Add(new Microsoft.UI.Xaml.Shapes.Ellipse { Width = 9, Height = 9, Fill = Res.ForState(i.Severity), VerticalAlignment = VerticalAlignment.Center });
                head.Children.Add(new TextBlock { Text = i.Title, FontWeight = FontWeights.SemiBold, TextWrapping = TextWrapping.Wrap });
                var item = new StackPanel { Spacing = 4 };
                item.Children.Add(head);
                item.Children.Add(new TextBlock { Text = "Ursache: " + i.Cause, TextWrapping = TextWrapping.Wrap, Foreground = Res.TextSecondary, Margin = new Thickness(17, 0, 0, 0) });
                item.Children.Add(new TextBlock { Text = "Lösung: " + i.Advice, TextWrapping = TextWrapping.Wrap, Margin = new Thickness(17, 0, 0, 0) });
                if (i.Fixes.Count > 0)
                {
                    var row = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8, Margin = new Thickness(17, 4, 0, 0) };
                    foreach (var f in i.Fixes)
                    {
                        var b = new Button { Content = f.Label };
                        b.Click += (_, _) => Execute(root(), f);
                        row.Children.Add(b);
                    }
                    item.Children.Add(row);
                }
                sp.Children.Add(item);
            }
            return sp;
        }

        static async void Execute(XamlRoot root, Advisor.Fix f)
        {
            switch (f.Kind)
            {
                case "logs":
                case "logs-prev":
                    LogDialog.Show(root, f.Ns, f.Pods ?? new List<string>(), f.Kind == "logs-prev");
                    return;
                case "nav":
                    AppState.Window?.Navigate(f.Target);
                    return;
                case "unseal":
                    AppState.Run("Vault entsiegeln", "vault unseal", null, _ => ClusterWatch.RefreshNow(), refreshAfter: false);
                    return;
                case "restart":
                    if (!await Ui.Confirm(root, "Neu starten", $"{f.Target} in {f.Ns} neu starten? Die Pods werden nacheinander ersetzt.", "Neu starten")) return;
                    AppState.Toast("Starte neu …", InfoBarSeverity.Informational);
                    var (rc, rout) = await Task.Run(() => WebUi.Run("rollout", "restart", f.Target, "-n", f.Ns));
                    AppState.Toast(rc == 0 ? $"{f.Target} wird neu gestartet." : "Neustart fehlgeschlagen: " + (Remote.FirstLine(rout) ?? ""), rc == 0 ? InfoBarSeverity.Success : InfoBarSeverity.Error);
                    break;
                case "retry":
                    var args = new List<string> { "delete", "pod", "-n", f.Ns, "--wait=false" };
                    args.AddRange(f.Pods ?? new List<string>());
                    var (dc, dout) = await Task.Run(() => WebUi.Run(args.ToArray()));
                    AppState.Toast(dc == 0 ? "Pods werden neu angelegt – das Image wird erneut geladen." : "Fehlgeschlagen: " + (Remote.FirstLine(dout) ?? ""), dc == 0 ? InfoBarSeverity.Success : InfoBarSeverity.Error);
                    break;
            }
            ClusterWatch.RefreshNow();
        }
    }
}
