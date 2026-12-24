using System.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>Cluster-Konfigurationen (.env) auf diesem PC anlegen, bearbeiten und als aktiv wählen.</summary>
    public sealed class ConfigPage : Page, IShownPage
    {
        readonly ComboBox _file = new() { Width = 260, VerticalAlignment = VerticalAlignment.Center };
        readonly TextBox _editor = new()
        {
            AcceptsReturn = true,
            TextWrapping = TextWrapping.NoWrap,
            IsSpellCheckEnabled = false,
            FontFamily = new FontFamily("Cascadia Mono, Consolas"),
            FontSize = 13,
        };
        readonly Border _activeBadge = new()
        {
            CornerRadius = new CornerRadius(11),
            Padding = new Thickness(10, 3, 10, 3),
            VerticalAlignment = VerticalAlignment.Center,
            Background = Res.Brush("OkBrush", Windows.UI.Color.FromArgb(255, 0x34, 0xD3, 0x99)),
            Child = new TextBlock { Text = "✓ Aktiver Cluster", FontSize = 12, Foreground = new SolidColorBrush(Windows.UI.Color.FromArgb(255, 0x06, 0x2E, 0x1F)) },
        };
        readonly FontIcon _stateIcon = new() { FontSize = 13, VerticalAlignment = VerticalAlignment.Center };
        readonly TextBlock _state = new() { VerticalAlignment = VerticalAlignment.Center, FontSize = 13 };
        readonly TextBlock _pathInfo = new() { Style = Ui.St("HintText"), IsTextSelectionEnabled = true };
        readonly Button _save, _use;
        readonly ConfigForm _form;
        readonly SelectorBar _view = new();
        string _loadedPath, _loadedText = "";
        bool _filling;

        /// <summary>Das Textfeld speichert Zeilenumbrüche als \r – für Vergleich und Datei auf \n vereinheitlichen.</summary>
        static string Norm(string s) => (s ?? "").Replace("\r\n", "\n").Replace("\r", "\n");

        public ConfigPage()
        {
            Background = new SolidColorBrush(Microsoft.UI.Colors.Transparent);
            ScrollViewer.SetHorizontalScrollBarVisibility(_editor, ScrollBarVisibility.Auto);
            ScrollViewer.SetVerticalScrollBarVisibility(_editor, ScrollBarVisibility.Auto);
            _editor.TextChanged += (_, _) => UpdateState();
            _file.SelectionChanged += (_, _) => { if (!_filling && _file.SelectedItem is string f) Load(Path.Combine(Config.ClustersDir, f + ".env")); };

            _save = Ui.Btn("Speichern", "\uE74E", (_, _) => Save(), true, "Strg+S");
            _use = Ui.Btn("Als aktiven Cluster verwenden", "\uE73E", (_, _) => UseAsActive(), tip: "Alle Seiten arbeiten dann mit diesem Cluster");
            var create = Ui.Btn("Neuer Cluster …", "\uE710", (_, _) => Create(), tip: "Neue Konfiguration aus der kommentierten Vorlage");
            var folder = Ui.Btn("", "\uE838", (_, _) => { Directory.CreateDirectory(Config.ClustersDir); Tools.OpenUrl(Config.ClustersDir); }, tip: "Ordner mit den Konfigurationen öffnen");

            var saveKey = new Microsoft.UI.Xaml.Input.KeyboardAccelerator { Key = Windows.System.VirtualKey.S, Modifiers = Windows.System.VirtualKeyModifiers.Control };
            saveKey.Invoked += (_, a) => { a.Handled = true; if (Dirty) Save(); };
            KeyboardAccelerators.Add(saveKey);

            var root = new Grid { Padding = new Thickness(36, 28, 36, 28), RowSpacing = 16 };
            root.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            root.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            root.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
            var head = new StackPanel();
            head.Children.Add(Ui.Title("Konfiguration"));
            var sub = Ui.Subtitle("Die .env eines Clusters: Proxmox-Zugang (API-Token), IP-Bereiche, Node-Größen, CNI und welche Add-ons installiert werden. " +
                                  "Liegt auf diesem PC; jeder gespeicherte Stand bleibt unter „Versionen …“ erhalten.");
            sub.Margin = new Thickness(0);
            head.Children.Add(sub);
            root.Children.Add(head);

            // Zeile 1: welcher Cluster, ist er aktiv, Aktionen rechts
            var top = new Grid { ColumnSpacing = 10 };
            top.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            top.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            top.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            top.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            top.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            var label = new TextBlock { Text = "Cluster", VerticalAlignment = VerticalAlignment.Center, FontWeight = Microsoft.UI.Text.FontWeights.SemiBold };
            top.Children.Add(label);
            Grid.SetColumn(_file, 1); top.Children.Add(_file);
            var status = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 10, VerticalAlignment = VerticalAlignment.Center, Children = { _activeBadge, _use } };
            Grid.SetColumn(status, 2); top.Children.Add(status);
            var versions = Ui.Btn("Versionen …", "\uE81C", (_, _) => ShowVersions(), tip: "Frühere Stände dieser Konfiguration: was wurde geändert, zurückholen");
            var right = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8, Children = { versions, create, folder } };
            Grid.SetColumn(right, 4); top.Children.Add(right);

            // Zeile 2: Speicherstatus + Speichern, darunter der Pfad
            var saveRow = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 10, Children = { _save, _stateIcon, _state } };

            var bar = new Border
            {
                Style = Ui.St("CardStyle"),
                Padding = new Thickness(18, 14, 18, 14),
                Child = new StackPanel { Spacing = 12, Children = { top, saveRow, _pathInfo } },
            };
            Grid.SetRow(bar, 1);
            root.Children.Add(bar);

            // Zwei Ansichten auf denselben Text: Formular (Standard) und .env-Text
            _form = new ConfigForm(() => Norm(_editor.Text), t => _editor.Text = t) { Visibility = Visibility.Visible };
            _editor.Visibility = Visibility.Collapsed;
            var formItem = new SelectorBarItem { Text = "Formular", IsSelected = true };
            var textItem = new SelectorBarItem { Text = ".env-Text" };
            _view.Items.Add(formItem);
            _view.Items.Add(textItem);
            _view.SelectionChanged += (_, _) =>
            {
                var form = _view.SelectedItem == formItem;
                _form.Visibility = form ? Visibility.Visible : Visibility.Collapsed;
                _editor.Visibility = form ? Visibility.Collapsed : Visibility.Visible;
                if (form) _form.Refresh();
            };
            var views = new Grid { RowSpacing = 8 };
            views.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            views.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
            views.Children.Add(_view);
            Grid.SetRow(_form, 1);
            Grid.SetRow(_editor, 1);
            views.Children.Add(_form);
            views.Children.Add(_editor);
            var card = new Border { Style = Ui.St("CardStyle"), Padding = new Thickness(14, 8, 8, 14), Child = views };
            Grid.SetRow(card, 2);
            root.Children.Add(card);
            Content = Ui.Center(root);
        }

        bool Dirty => _loadedPath != null && Norm(_editor.Text) != _loadedText;

        public void Hidden() { }

        public void Shown()
        {
            Fill();
            if (_loadedPath == null && AppState.Cfg.HasConfig) Load(AppState.Cfg.ActiveConfig);
            UpdateState();
        }

        void Fill(string select = null)
        {
            _filling = true;
            _file.Items.Clear();
            foreach (var f in Pk.FindConfigs()) _file.Items.Add(Path.GetFileNameWithoutExtension(f));
            var want = Path.GetFileNameWithoutExtension(select ?? _loadedPath ?? AppState.Cfg.ActiveConfig);
            if (_file.Items.Contains(want)) _file.SelectedItem = want;
            _filling = false;
        }

        void UpdateState()
        {
            var has = _loadedPath != null;
            var active = has && string.Equals(_loadedPath, AppState.Cfg.ActiveConfig, StringComparison.OrdinalIgnoreCase);
            _activeBadge.Visibility = active ? Visibility.Visible : Visibility.Collapsed;
            _use.Visibility = has && !active ? Visibility.Visible : Visibility.Collapsed;
            _save.IsEnabled = Dirty;
            if (!has)
            {
                _stateIcon.Glyph = "\uE946";
                _stateIcon.Foreground = Res.Warn;
                _state.Text = "Noch keine Konfiguration – oben rechts „Neuer Cluster …“.";
                _state.Foreground = Res.Warn;
                _pathInfo.Text = "";
                return;
            }
            _stateIcon.Glyph = Dirty ? "\uE7BA" : "\uE73E";
            _stateIcon.Foreground = Dirty ? Res.Warn : Res.Ok;
            _state.Text = Dirty ? "Ungespeicherte Änderungen" : "Alles gespeichert";
            _state.Foreground = Dirty ? Res.Warn : Res.Muted;
            _pathInfo.Text = _loadedPath;
        }

        /// <summary>Frühere Stände mit Unterschieden zum aktuellen Text; „Wiederherstellen“ übernimmt einen Stand in den Editor.</summary>
        async void ShowVersions()
        {
            if (_loadedPath == null) return;
            var versions = ConfigHistory.List(_loadedPath);
            if (versions.Count == 0) { AppState.Toast("Noch keine früheren Versionen – sie entstehen beim Speichern.", InfoBarSeverity.Informational); return; }
            var current = Norm(_editor.Text);
            var list = new ListView { Height = 380, Width = 260, SelectionMode = ListViewSelectionMode.Single };
            foreach (var v in versions) list.Items.Add($"{v.Time:dd.MM.yyyy HH:mm:ss}");
            var diff = new StackPanel { Spacing = 4 };
            var diffScroll = new ScrollViewer { Content = diff, Height = 380, Width = 560 };
            void Show()
            {
                diff.Children.Clear();
                if (list.SelectedIndex < 0) return;
                var changes = ConfigHistory.Diff(File.ReadAllText(versions[list.SelectedIndex].File), current);
                diff.Children.Add(Ui.Hint(changes.Count == 0 ? "Identisch mit dem aktuellen Stand." : $"Seit dieser Version {changes.Count} Änderung(en):"));
                foreach (var c in changes)
                    diff.Children.Add(new TextBlock
                    {
                        TextWrapping = TextWrapping.Wrap, FontFamily = new FontFamily("Cascadia Mono, Consolas"), FontSize = 12,
                        Foreground = c.Kind == "neu" ? Res.Ok : c.Kind == "entfernt" ? Res.Err : Res.Warn,
                        Text = c.Kind switch
                        {
                            "neu" => $"+ {c.Key}={c.New}",
                            "entfernt" => $"- {c.Key}={c.Old}",
                            _ => $"~ {c.Key}: {c.Old} → {c.New}",
                        },
                    });
            }
            list.SelectionChanged += (_, _) => Show();
            list.SelectedIndex = 0;
            var grid = new Grid { ColumnSpacing = 16 };
            grid.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            grid.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            Grid.SetColumn(diffScroll, 1);
            grid.Children.Add(list);
            grid.Children.Add(diffScroll);
            var dlg = new ContentDialog
            {
                Title = "Versionen · " + Path.GetFileName(_loadedPath),
                Content = grid,
                PrimaryButtonText = "Diese Version wiederherstellen",
                CloseButtonText = "Schließen",
                XamlRoot = XamlRoot,
            };
            dlg.Resources["ContentDialogMaxWidth"] = 1000.0;
            if (await dlg.ShowAsync() != ContentDialogResult.Primary || list.SelectedIndex < 0) return;
            _editor.Text = Norm(File.ReadAllText(versions[list.SelectedIndex].File));
            if (_form.Visibility == Visibility.Visible) _form.Refresh();
            UpdateState();
            AppState.Toast("Version übernommen – mit „Speichern“ festschreiben (der jetzige Stand bleibt als Version erhalten).", InfoBarSeverity.Informational);
        }

        async void Load(string path)
        {
            if (string.Equals(path, _loadedPath, StringComparison.OrdinalIgnoreCase)) return;
            if (Dirty && !await Ui.Confirm(XamlRoot, "Änderungen verwerfen?", "Die ungespeicherten Änderungen gehen verloren.", "Verwerfen"))
            {
                Fill(_loadedPath);
                return;
            }
            try
            {
                _loadedText = File.Exists(path) ? Norm(File.ReadAllText(path)) : "";
                _loadedPath = path;
                _editor.Text = _loadedText;
                if (_form.Visibility == Visibility.Visible) _form.Refresh();
            }
            catch (Exception ex) { AppState.Toast("Laden fehlgeschlagen: " + ex.Message, InfoBarSeverity.Error); }
            UpdateState();
        }

        void Save()
        {
            if (_loadedPath == null) { AppState.Toast("Erst einen Cluster anlegen.", InfoBarSeverity.Warning); return; }
            var text = Norm(_editor.Text);
            if (!text.EndsWith("\n")) text += "\n";
            try
            {
                Directory.CreateDirectory(Path.GetDirectoryName(_loadedPath)!);
                ConfigHistory.Backup(_loadedPath);
                File.WriteAllText(_loadedPath, text, new UTF8Encoding(false));
                _loadedText = text;
                if (Norm(_editor.Text) != text) _editor.Text = text;   // nur die ergänzte Schlusszeile
                AppState.AddHistory("Konfiguration gespeichert: " + Path.GetFileName(_loadedPath), true);
                AppState.Toast("Gespeichert.", InfoBarSeverity.Success);
                if (string.Equals(_loadedPath, AppState.Cfg.ActiveConfig, StringComparison.OrdinalIgnoreCase)) AppState.RefreshSnapshot();
            }
            catch (Exception ex) { AppState.Toast("Speichern fehlgeschlagen: " + ex.Message, InfoBarSeverity.Error); }
            UpdateState();
        }

        void UseAsActive()
        {
            if (_loadedPath == null || !File.Exists(_loadedPath)) { AppState.Toast("Erst speichern.", InfoBarSeverity.Warning); return; }
            AppState.Cfg.ActiveConfig = _loadedPath;
            AppState.SaveConfig();
            AppState.Toast("Aktiver Cluster: " + Path.GetFileNameWithoutExtension(_loadedPath), InfoBarSeverity.Success);
            UpdateState();
            AppState.RefreshSnapshot();
        }

        /// <summary>Neue .env aus der Vorlage – Clustername, Proxmox-Host und SSH-Schlüssel der App schon eingetragen.</summary>
        async void Create()
        {
            var box = new TextBox { Header = "Name", PlaceholderText = "z.B. homelab", Text = _file.Items.Count == 0 ? "homelab" : "" };
            var dlg = new ContentDialog
            {
                Title = "Neuer Cluster",
                Content = new StackPanel { Spacing = 10, Width = 380, Children = { box, Ui.Hint("Legt eine Konfiguration aus der kommentierten Vorlage an – Clustername, Proxmox-Host und SSH-Schlüssel sind schon eingetragen.") } },
                PrimaryButtonText = "Anlegen",
                CloseButtonText = "Abbrechen",
                DefaultButton = ContentDialogButton.Primary,
                XamlRoot = XamlRoot,
            };
            if (Application.Current.Resources.TryGetValue("DefaultContentDialogStyle", out var st) && st is Style style) dlg.Style = style;
            try { if (await dlg.ShowAsync() != ContentDialogResult.Primary) return; } catch { return; }
            if (Dirty && !await Ui.Confirm(XamlRoot, "Änderungen verwerfen?", "Die ungespeicherten Änderungen am aktuellen Cluster gehen verloren.", "Verwerfen")) return;
            var name = box.Text.Trim().ToLowerInvariant();
            if (!Pk.SafeName(name) || name.Contains('.')) { AppState.Toast("Name nur aus Kleinbuchstaben, Ziffern und -.", InfoBarSeverity.Warning); return; }
            var path = Path.Combine(Config.ClustersDir, name + ".env");
            if (File.Exists(path)) { AppState.Toast("Den Cluster gibt es schon.", InfoBarSeverity.Warning); _loadedPath = null; Fill(path); Load(path); return; }
            var tplFile = Path.Combine(AppContext.BaseDirectory, "Assets", "proxkube.env.example");
            if (!File.Exists(tplFile)) { AppState.Toast("Vorlage fehlt in der Installation.", InfoBarSeverity.Error); return; }
            var c = AppState.Cfg;
            var values = new Dictionary<string, string>
            {
                ["CLUSTER_NAME"] = name,
                ["KUBECONFIG_LOCAL"] = "$HOME/.kube/config-" + name,
            };
            if (c.HasHost) { values["PROXMOX_HOST"] = c.Host; values["PROXMOX_USER"] = c.User; }
            if (c.HasKey) { values["PROXMOX_SSH_KEY"] = c.Key; values["TEMPLATE_SSH_KEY_FILE"] = c.Key + ".pub"; }
            try
            {
                Directory.CreateDirectory(Config.ClustersDir);
                File.WriteAllText(path, Pk.SetEnvValues(File.ReadAllText(tplFile), values), new UTF8Encoding(false));
            }
            catch (Exception ex) { AppState.Toast("Anlegen fehlgeschlagen: " + ex.Message, InfoBarSeverity.Error); return; }
            if (!c.HasConfig) { c.ActiveConfig = path; AppState.SaveConfig(); }
            _loadedPath = null;
            Fill(path);
            Load(path);
            AppState.Toast("Angelegt – jetzt Proxmox-API-Token, IP-Bereiche und Add-ons eintragen und speichern.", InfoBarSeverity.Success);
        }
    }
}
