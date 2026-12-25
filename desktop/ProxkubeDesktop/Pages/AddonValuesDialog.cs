using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>
    /// Helm-Werte eines Add-ons: was proxkube erzeugt, was im Cluster aktiv ist (beides mit maskierten Geheimnissen)
    /// und die eigenen Werte zum Bearbeiten. „Speichern &amp; anwenden“ installiert das Add-on mit allen Werten neu
    /// (helm upgrade --install), damit auch entfernte eigene Werte wieder verschwinden.
    /// </summary>
    public static class AddonValuesDialog
    {
        /// <param name="apply">startet die Neuinstallation mit den gespeicherten Werten (nur bei installierten Add-ons)</param>
        public static async void Show(XamlRoot root, AddonRow r, Action apply)
        {
            if (root == null) return;
            TextBox Box(bool readOnly) => new()
            {
                IsReadOnly = readOnly, AcceptsReturn = true, TextWrapping = TextWrapping.NoWrap, IsSpellCheckEnabled = false,
                FontFamily = new FontFamily("Cascadia Mono, Consolas"), FontSize = 12, Height = 420,
            };
            var own = Box(false);
            var generated = Box(true);
            var deployed = Box(true);
            foreach (var b in new[] { own, generated, deployed })
            {
                ScrollViewer.SetHorizontalScrollBarVisibility(b, ScrollBarVisibility.Auto);
                ScrollViewer.SetVerticalScrollBarVisibility(b, ScrollBarVisibility.Auto);
            }
            own.PlaceholderText = "# Eigene Helm-Werte, z. B.\ncore:\n  replicas: 2";
            var hint = new TextBlock { Style = Ui.St("HintText"), TextWrapping = TextWrapping.Wrap };
            var status = new TextBlock { TextWrapping = TextWrapping.Wrap, Visibility = Visibility.Collapsed };

            var bar = new SelectorBar();
            var ownItem = new SelectorBarItem { Text = "Eigene Werte", IsSelected = true };
            var genItem = new SelectorBarItem { Text = "Von proxkube erzeugt" };
            var depItem = new SelectorBarItem { Text = "Im Cluster aktiv" };
            bar.Items.Add(ownItem);
            bar.Items.Add(genItem);
            bar.Items.Add(depItem);

            var template = Ui.Btn("Erzeugte Werte als Vorlage", "", (_, _) => { }, tip: "Fügt die erzeugten Werte auskommentiert ein – einzelne Zeilen dann ohne # übernehmen und ändern");
            var versions = new ComboBox { PlaceholderText = "Frühere Version laden …", MinWidth = 220 };
            var ownTools = Ui.Inline(template, versions);

            void ShowTab()
            {
                own.Visibility = bar.SelectedItem == ownItem ? Visibility.Visible : Visibility.Collapsed;
                ownTools.Visibility = own.Visibility;
                generated.Visibility = bar.SelectedItem == genItem ? Visibility.Visible : Visibility.Collapsed;
                deployed.Visibility = bar.SelectedItem == depItem ? Visibility.Visible : Visibility.Collapsed;
            }
            bar.SelectionChanged += (_, _) => ShowTab();
            ShowTab();

            var content = new StackPanel { Spacing = 10, Width = 860, Children = { hint, bar, ownTools, own, generated, deployed, status } };
            var dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme,
                Title = $"Werte · {r.Label}",
                Content = content,
                PrimaryButtonText = r.Installed ? "Speichern & anwenden" : "Speichern",
                SecondaryButtonText = r.Installed ? "Nur speichern" : null,
                CloseButtonText = "Abbrechen",
                DefaultButton = ContentDialogButton.Primary,
                IsPrimaryButtonEnabled = false,
                IsSecondaryButtonEnabled = false,
                XamlRoot = root,
            };
            dlg.Resources["ContentDialogMaxWidth"] = 960.0;

            AddonValues.Report rep = null;
            template.Click += (_, _) =>
            {
                if (rep == null || rep.Generated.Length == 0) return;
                own.Text = (own.Text.TrimEnd().Length > 0 ? own.Text.TrimEnd() + "\n\n" : "") + AddonValues.AsCommentedTemplate(rep.Generated);
            };
            var history = AddonValues.Versions(AppState.Cfg.ActiveConfig, r.Name);
            foreach (var v in history) versions.Items.Add(v.Time.ToString("dd.MM.yyyy HH:mm:ss"));
            versions.IsEnabled = history.Count > 0;
            versions.SelectionChanged += (_, _) =>
            {
                if (versions.SelectedIndex < 0) return;
                try { own.Text = File.ReadAllText(history[versions.SelectedIndex].File); }
                catch (Exception ex) { ShowStatus(ex.Message, true); }
            };

            void ShowStatus(string text, bool error)
            {
                status.Text = text;
                status.Foreground = error ? Res.Err : Res.Ok;
                status.Visibility = string.IsNullOrEmpty(text) ? Visibility.Collapsed : Visibility.Visible;
            }

            async Task<bool> Save()
            {
                dlg.IsPrimaryButtonEnabled = dlg.IsSecondaryButtonEnabled = false;
                var text = own.Text;
                var err = await Task.Run(() => AddonValues.Save(r.Name, text));
                dlg.IsPrimaryButtonEnabled = dlg.IsSecondaryButtonEnabled = true;
                if (err != null) { ShowStatus(err, true); bar.SelectedItem = ownItem; return false; }
                return true;
            }

            dlg.PrimaryButtonClick += async (_, e) =>
            {
                var def = e.GetDeferral();
                if (!await Save()) e.Cancel = true;
                def.Complete();
            };
            dlg.SecondaryButtonClick += async (_, e) =>
            {
                var def = e.GetDeferral();
                if (!await Save()) e.Cancel = true;
                def.Complete();
            };

            hint.Text = "Lade Werte …";
            _ = LoadAsync();
            async Task LoadAsync()
            {
                try
                {
                    rep = await Task.Run(() => AddonValues.Load(r.Name));
                }
                catch (Exception ex)
                {
                    hint.Text = "Werte konnten nicht geladen werden: " + ex.Message;
                    return;
                }
                if (!rep.Helm)
                {
                    hint.Text = $"{r.Label} wird nicht per Helm installiert – es gibt keine Helm-Werte zum Anpassen.";
                    bar.Visibility = ownTools.Visibility = own.Visibility = Visibility.Collapsed;
                    return;
                }
                hint.Text = $"Chart {rep.Chart} · Release {rep.Release} in {rep.Namespace}.\n" +
                            "Deine Werte gewinnen gegen alles, was proxkube erzeugt (Domain, Ingress, OIDC, Speicher …). " +
                            "Gespeichert in " + rep.OverridePath + (r.Installed ? "" : " – sie gelten bei der Installation.");
                own.Text = rep.Override.Replace("\r\n", "\n");
                generated.Text = Fmt(rep.Generated, rep.GeneratedError, "(keine – proxkube übergibt die Standardwerte des Charts)");
                deployed.Text = Fmt(rep.Deployed, rep.DeployedError == "not installed" ? "nicht installiert" : rep.DeployedError, "(keine eigenen Werte im Release)");
                if (rep.OverrideError.Length > 0) ShowStatus("Die gespeicherte Datei ist ungültig: " + rep.OverrideError, true);
                template.IsEnabled = rep.Generated.Length > 0;
                dlg.IsPrimaryButtonEnabled = dlg.IsSecondaryButtonEnabled = true;
            }

            static string Fmt(string text, string err, string empty) =>
                err.Length > 0 ? "(" + err + ")" : text.Trim().Length == 0 ? empty : text.Replace("\r\n", "\n");

            var result = await dlg.ShowAsync();
            if (result == ContentDialogResult.Primary && r.Installed) apply?.Invoke();
            else if (result != ContentDialogResult.None)
                AppState.Toast(r.Installed ? $"{r.Label}: Werte gespeichert – sie gelten beim nächsten Installieren oder Aktualisieren."
                                           : $"{r.Label}: Werte gespeichert – sie gelten bei der Installation.", InfoBarSeverity.Success);
        }
    }
}
