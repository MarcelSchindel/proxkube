using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>Logs der Pods eines Workloads (kubectl logs, alle Container, letzte 300 Zeilen) in einem Dialog.</summary>
    public static class LogDialog
    {
        public static async void Show(XamlRoot root, string ns, List<string> pods, bool previousFirst = false)
        {
            if (pods.Count == 0 || root == null) return;
            var pick = new ComboBox { MinWidth = 320 };
            foreach (var p in pods) pick.Items.Add(p);
            pick.SelectedIndex = 0;
            var previous = new CheckBox { Content = "Vorherige Instanz (nach Absturz)", IsChecked = previousFirst };
            var text = new TextBox
            {
                IsReadOnly = true, AcceptsReturn = true, TextWrapping = TextWrapping.NoWrap,
                FontFamily = new FontFamily("Cascadia Mono, Consolas"), FontSize = 12, Height = 460,
            };
            ScrollViewer.SetHorizontalScrollBarVisibility(text, ScrollBarVisibility.Auto);
            ScrollViewer.SetVerticalScrollBarVisibility(text, ScrollBarVisibility.Auto);
            async void Load()
            {
                if (pick.SelectedItem is not string pod) return;
                text.Text = "Lade Logs …";
                var args = new List<string> { "logs", "-n", ns, pod, "--all-containers", "--tail=300", "--timestamps", "--request-timeout=20s" };
                if (previous.IsChecked == true) args.Add("--previous");
                var (_, output) = await Task.Run(() => WebUi.Run(args.ToArray()));
                text.Text = output.Length == 0 ? "(keine Ausgabe)" : output.Replace("\r\n", "\n");
                text.SelectionStart = text.Text.Length;
            }
            pick.SelectionChanged += (_, _) => Load();
            previous.Click += (_, _) => Load();
            var reload = Ui.Btn("Neu laden", "\uE72C", (_, _) => Load());
            var dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme,
                Title = "Logs · " + ns,
                Content = new StackPanel { Spacing = 10, Width = 900, Children = { Ui.Inline(pick, previous, reload), text } },
                CloseButtonText = "Schließen",
                XamlRoot = root,
            };
            dlg.Resources["ContentDialogMaxWidth"] = 1000.0;
            Load();
            await dlg.ShowAsync();
        }
    }
}
