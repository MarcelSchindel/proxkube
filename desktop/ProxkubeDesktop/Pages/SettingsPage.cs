using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using ProxkubeDesktop.Core;
using Windows.ApplicationModel.DataTransfer;

namespace ProxkubeDesktop.Pages
{
    /// <summary>Verbindung zum Proxmox-Host, SSH-Schlüssel, Pfade, GitHub, Design.</summary>
    public sealed class SettingsPage : ActionPage
    {
        readonly TextBox _host = Ui.Input("Proxmox-Host", "", "IP oder Name, z.B. 192.168.1.10", 260);
        readonly TextBox _user = Ui.Input("Benutzer", "root", "", 140);
        readonly TextBlock _keyState = new() { TextWrapping = TextWrapping.Wrap };
        readonly TextBox _setupCmd = new() { IsReadOnly = true, TextWrapping = TextWrapping.Wrap, FontFamily = new Microsoft.UI.Xaml.Media.FontFamily("Cascadia Mono, Consolas"), FontSize = 12 };
        readonly ComboBox _theme = Ui.Combo("Design", new[] { "Dunkel", "Hell", "Wie Windows" }, 0, 180);
        readonly ComboBox _lang = Ui.Combo("Sprache / Language", new[] { "Wie Windows / Like Windows", "Deutsch", "English" }, 0, 220);

        public SettingsPage() : base("Einstellungen", "Verbindung zum Proxmox-Host, Aussehen und Benachrichtigungen.")
        {
            Add(Ui.Card("Proxmox-Host", null,
                Ui.Hint("Gilt auch für den aktiven Cluster."),
                Ui.Inline(_host, _user),
                Ui.Row(
                    Ui.Btn("Speichern", "", (_, _) => Save(), true),
                    Act("Verbindung testen", "", Test))));

            Add(Ui.Card("SSH-Schlüssel",
                "Die App meldet sich mit einem eigenen ed25519-Schlüssel an. Den öffentlichen Teil einmal auf dem Host hinterlegen – " +
                "entweder per Passwort-Anmeldung im Terminal oder den Befehl in der Proxmox-Weboberfläche (Node → Shell) einfügen.",
                _keyState,
                Ui.Row(
                    Act("Schlüssel erzeugen", "", CreateKey),
                    Ui.Btn("Mit Passwort übertragen", "", (_, _) => CopyKeyWithPassword(), tip: "Öffnet ein Terminal, fragt einmal nach dem root-Passwort"),
                    Ui.Btn("Befehl kopieren", "", (_, _) => CopySetupCmd())),
                _setupCmd));

            Add(Ui.Card("Design & Sprache", null,
                Ui.Inline(_theme, _lang),
                Ui.Btn("Speichern", "", (_, _) => Save(), true)));

            Add(Ui.Card("Benachrichtigungen & Hintergrund",
                "Die App prüft Cluster und Proxmox-Host regelmäßig und meldet neue Probleme als Windows-Benachrichtigung.",
                Toggle("Benachrichtigungen (Pod abgestürzt, OOM, Vault versiegelt, Speicher knapp, Cluster weg)", c => c.Notify, (c, v) => c.Notify = v),
                Toggle("Schließen-Knopf: im Infobereich weiterlaufen (Beenden über das Symbol)", c => c.CloseToTray, (c, v) => c.CloseToTray = v),
                AutostartToggle(),
                Toggle("Vor Add-on-Installation, -Upgrade und Kubernetes-Upgrade einen VM-Snapshot vorschlagen", c => c.SnapshotBeforeRisky, (c, v) => c.SnapshotBeforeRisky = v)));

            var level = Ui.Combo("Was Claude darf", new[] { "Nichts", "Nur ansehen", "Auch installieren und sichern", "Auch Gefährliches, mit Bestätigung" }, AppState.Cfg.McpLevel, 320);
            level.SelectionChanged += (_, _) =>
            {
                if (level.SelectedIndex < 0 || level.SelectedIndex == AppState.Cfg.McpLevel) return;
                AppState.Cfg.McpLevel = level.SelectedIndex;
                AppState.Cfg.Save();
                McpBridge.Apply();
            };
            Add(Ui.Card("Claude",
                "Claude auf diesem PC kann deinen Cluster ansehen und auf Wunsch bedienen. Was es liest, etwa Namen, Zustand und Logs, geht dabei an Anthropic. " +
                "Passwörter und Tokens entfernt proxkube vorher, soweit es sie erkennt. Zurücksetzen, Upgrades, Ausfalltests und Löschen bestätigst du jedes Mal hier in der App. Bestellen oder kündigen bei Hetzner kann Claude nicht.",
                level,
                Ui.Row(
                    Ui.Btn("In Claude Desktop eintragen", "\uE710", (_, _) => AddToClaude()),
                    Ui.Btn("Befehl für Claude Code kopieren", "\uE8C8", (_, _) => { Copy(McpBridge.ClaudeCodeCommand); AppState.Toast("Befehl kopiert. Füge ihn in ein Terminal ein.", InfoBarSeverity.Success); }))));

            Add(Ui.Card("Mit Authentik bei Kubernetes anmelden",
                "Dann benutzt jeder kubectl mit dem eigenen Konto statt mit einem gemeinsamen Zugang. Dein jetziger Zugang funktioniert weiter.",
                Act("Einrichten …", "\uE77B", SetupOidc)));

            Add(Ui.Card("Nautik",
                "Eine Kubernetes-App für iPhone und Mac von einem anderen Entwickler. Sie bekommt vollen Zugriff auf den Cluster. Zum Nachsehen und Neustarten genügt proxkube Mobile.",
                Act("Verbinden …", "\uED14", () => NautikLink.Show(XamlRoot))));

            Add(Ui.Card("Dateien", null,
                Ui.Hint("Einstellungen und Schlüssel: " + Config.Dir),
                Ui.Row(
                    Ui.Btn("Ordner öffnen", "\uE838", (_, _) =>
                    {
                        Directory.CreateDirectory(Config.Dir);
                        Tools.OpenUrl(Config.Dir);
                    }),
                    Ui.Btn("Fehlerbericht erstellen …", "\uEBE8", (_, _) => CreateReport(),
                        tip: "ZIP mit Logs, Protokollen und Versionen – Passwörter, Tokens und Schlüssel werden vorher entfernt"))));

            Add(Ui.Card("Auf einen anderen PC übertragen",
                "Verbindung, Schalter, alle Cluster-Konfigurationen samt eigener Add-on-Werte und der SSH-Schlüssel in einer Datei – verschlüsselt mit einem Passwort, das du beim Import wieder brauchst.",
                Ui.Row(
                    Ui.Btn("Exportieren …", "\uEDE1", (_, _) => ExportSettings()),
                    Ui.Btn("Importieren …", "\uE8B5", (_, _) => ImportSettings()))));
        }

        async void SetupOidc()
        {
            var (exit, text) = await Task.Run(() => Pk.RunQuick("oidc status --json", 60000));
            string issuer = "", clientId = "kubernetes";
            var authentik = false;
            try
            {
                var start = text.IndexOf('{');
                if (exit != 0 || start < 0) throw new InvalidOperationException(HetznerApi.Error(Remote.FirstLine(text) ?? "keine Antwort"));
                using var doc = System.Text.Json.JsonDocument.Parse(text[start..]);
                (issuer, clientId, authentik) = (HetznerApi.S(doc.RootElement, "issuer"), HetznerApi.S(doc.RootElement, "clientId"), HetznerApi.B(doc.RootElement, "authentik"));
            }
            catch (Exception ex) { AppState.Toast("Authentik: " + ex.Message, InfoBarSeverity.Error); return; }

            var who = Ui.Combo("Wer prüft die Anmeldung?", new[] { "Authentik, proxkube legt alles an", "Ein anderer Dienst" }, authentik ? 0 : 1, 420);
            var url = Ui.Input("Adresse (Issuer)", issuer, "https://…", 420);
            var id = Ui.Input("Client-ID", clientId, "", 420);
            void Sync() => id.Visibility = who.SelectedIndex == 1 ? Visibility.Visible : Visibility.Collapsed;
            who.SelectionChanged += (_, _) => Sync();
            Sync();
            var dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme, Title = "Mit Authentik bei Kubernetes anmelden", PrimaryButtonText = "Einrichten", CloseButtonText = "Abbrechen", DefaultButton = ContentDialogButton.Primary, XamlRoot = XamlRoot,
                Content = new StackPanel
                {
                    Spacing = 12, MaxWidth = 440,
                    Children = { Ui.Hint("Die Control-Planes müssen diese Adresse mit gültigem Zertifikat erreichen. Kubernetes startet dafür auf einer Control-Plane nach der anderen neu."), who, url, id },
                },
            };
            if (!authentik) ((StackPanel)dlg.Content).Children.Insert(0, Ui.Hint("Authentik ist nicht installiert."));
            if (await dlg.ShowAsync() != ContentDialogResult.Primary) return;
            var (address, client) = (url.Text.Trim(), id.Text.Trim());
            if (!System.Text.RegularExpressions.Regex.IsMatch(address, @"^https://[A-Za-z0-9._:/-]+$")) { AppState.Toast("Die Adresse beginnt mit https://", InfoBarSeverity.Warning); return; }
            var own = who.SelectedIndex == 1;
            if (own && !Pk.SafeName(client)) { AppState.Toast("Bitte die Client-ID eintragen.", InfoBarSeverity.Warning); return; }
            RunSteps("Anmeldung einrichten", new List<Step> { Pk.JobStep("Anmeldung einrichten", "maint", $"oidc setup --issuer {address}" + (own ? $" --client-id {client}" : "")) });
        }

        static void AddToClaude()
        {
            if (AppState.Cfg.McpLevel == McpBridge.Off) { AppState.Toast("Wähle zuerst aus, was Claude darf.", InfoBarSeverity.Warning); return; }
            try
            {
                if (McpBridge.AddToClaudeDesktop()) AppState.Toast("Eingetragen. Beende Claude Desktop ganz und starte es neu, dann kennt es proxkube.", InfoBarSeverity.Success);
                else AppState.Toast("Claude Desktop wurde auf diesem PC nicht gefunden.", InfoBarSeverity.Warning);
            }
            catch (Exception ex) { AppState.Toast("Eintragen hat nicht geklappt: " + ex.Message, InfoBarSeverity.Error); }
        }

        static void Copy(string text)
        {
            var dp = new Windows.ApplicationModel.DataTransfer.DataPackage();
            dp.SetText(text);
            Windows.ApplicationModel.DataTransfer.Clipboard.SetContent(dp);
        }

        static IntPtr Hwnd => WinRT.Interop.WindowNative.GetWindowHandle(AppState.Window);

        async void CreateReport()
        {
            var picker = new Windows.Storage.Pickers.FileSavePicker { SuggestedFileName = $"proxkube-fehlerbericht-{DateTime.Now:yyyyMMdd-HHmm}" };
            picker.FileTypeChoices.Add("ZIP-Archiv", new List<string> { ".zip" });
            WinRT.Interop.InitializeWithWindow.Initialize(picker, Hwnd);
            var file = await picker.PickSaveFileAsync();
            if (file == null) return;
            AppState.Toast("Fehlerbericht wird erstellt …", InfoBarSeverity.Informational);
            try
            {
                var n = await Task.Run(() => DiagReport.Create(file.Path));
                AppState.Toast($"Fehlerbericht gespeichert ({n} Dateien, Geheimnisse entfernt): {file.Path}", InfoBarSeverity.Success);
                Tools.OpenUrl(Path.GetDirectoryName(file.Path));
            }
            catch (Exception ex)
            {
                AppState.Toast("Fehlerbericht fehlgeschlagen: " + ex.Message, InfoBarSeverity.Error);
            }
        }

        async Task<string> AskPassword(string title, string hint, bool confirm)
        {
            var pw = new PasswordBox { Header = "Passwort", Width = 320 };
            var pw2 = new PasswordBox { Header = "Wiederholen", Width = 320, Visibility = confirm ? Visibility.Visible : Visibility.Collapsed };
            var dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme,
                Title = title,
                Content = new StackPanel { Spacing = 10, Children = { Ui.Hint(hint), pw, pw2 } },
                PrimaryButtonText = "OK", CloseButtonText = "Abbrechen", DefaultButton = ContentDialogButton.Primary, XamlRoot = XamlRoot,
            };
            if (await dlg.ShowAsync() != ContentDialogResult.Primary) return null;
            if (confirm && pw.Password != pw2.Password) { AppState.Toast("Die Passwörter stimmen nicht überein.", InfoBarSeverity.Warning); return null; }
            if (confirm && pw.Password.Length < 8) { AppState.Toast("Bitte mindestens 8 Zeichen.", InfoBarSeverity.Warning); return null; }
            return pw.Password;
        }

        async void ExportSettings()
        {
            var password = await AskPassword("Einstellungen exportieren", "Die Datei enthält deinen SSH-Schlüssel und alle Tokens – wähle ein gutes Passwort.", true);
            if (password == null) return;
            var picker = new Windows.Storage.Pickers.FileSavePicker { SuggestedFileName = $"proxkube-desktop-{DateTime.Now:yyyyMMdd}" };
            picker.FileTypeChoices.Add("proxkube-Sicherung", new List<string> { ".pkbackup" });
            WinRT.Interop.InitializeWithWindow.Initialize(picker, Hwnd);
            var file = await picker.PickSaveFileAsync();
            if (file == null) return;
            try
            {
                await Task.Run(() => Transfer.Export(file.Path, password));
                AppState.Toast("Exportiert: " + file.Path, InfoBarSeverity.Success);
            }
            catch (Exception ex)
            {
                AppState.Toast("Export fehlgeschlagen: " + ex.Message, InfoBarSeverity.Error);
            }
        }

        async void ImportSettings()
        {
            var picker = new Windows.Storage.Pickers.FileOpenPicker();
            picker.FileTypeFilter.Add(".pkbackup");
            WinRT.Interop.InitializeWithWindow.Initialize(picker, Hwnd);
            var file = await picker.PickSingleFileAsync();
            if (file == null) return;
            var password = await AskPassword("Einstellungen importieren", "Passwort, das beim Export vergeben wurde. Vorhandene Konfigurationen bleiben als Version erhalten.", false);
            if (password == null) return;
            try
            {
                var msg = await Task.Run(() => Transfer.Import(file.Path, password));
                Shown();
                AppState.Toast(msg, InfoBarSeverity.Success);
                AppState.RefreshSnapshot();
            }
            catch (Exception ex)
            {
                AppState.Toast("Import fehlgeschlagen: " + ex.Message, InfoBarSeverity.Error);
            }
        }

        static ToggleSwitch AutostartToggle()
        {
            var t = new ToggleSwitch { OnContent = "An", OffContent = "Aus", Header = "Mit Windows starten (nur im Infobereich – für Benachrichtigungen und das Wartungsfenster)", IsOn = Installation.Autostart };
            t.Toggled += (_, _) => Installation.Autostart = t.IsOn;
            return t;
        }

        static ToggleSwitch Toggle(string text, Func<Config, bool> get, Action<Config, bool> set)
        {
            var t = new ToggleSwitch { OnContent = "An", OffContent = "Aus", Header = text, IsOn = get(AppState.Cfg) };
            t.Toggled += (_, _) =>
            {
                if (get(AppState.Cfg) == t.IsOn) return;
                set(AppState.Cfg, t.IsOn);
                AppState.Cfg.Save();   // ohne ConfigChanged – die Überwachung muss nicht neu starten
            };
            return t;
        }

        public override void Shown()
        {
            base.Shown();
            var c = AppState.Cfg;
            _host.Text = c.Host;
            _user.Text = c.User;
            _theme.SelectedIndex = c.Theme switch { "light" => 1, "system" => 2, _ => 0 };
            _lang.SelectedIndex = c.Language switch { "de" => 1, "en" => 2, _ => 0 };
            UpdateKeyState();
        }

        void Save()
        {
            var c = AppState.Cfg;
            var host = _host.Text.Trim();
            if (host.Contains(' ') || host.Contains('@')) { AppState.Toast("Host bitte ohne Benutzer und Leerzeichen eintragen.", InfoBarSeverity.Warning); return; }
            var user = _user.Text.Trim();
            if (!Pk.SafeName(user)) { AppState.Toast("Ungültiger Benutzername.", InfoBarSeverity.Warning); return; }
            c.Host = host;
            c.User = user;
            c.Theme = _theme.SelectedIndex switch { 1 => "light", 2 => "system", _ => "dark" };
            var lang = _lang.SelectedIndex switch { 1 => "de", 2 => "en", _ => "" };
            var langChanged = Lang.Resolve(lang) != Lang.Resolve(c.Language);
            c.Language = lang;
            AppState.SaveConfig();
            AppState.Window?.ApplyTheme();
            UpdateKeyState();
            var synced = SyncIntoClusterConfig();
            AppState.Toast(synced ? "Gespeichert – auch in " + Path.GetFileName(c.ActiveConfig) + " übernommen." : "Gespeichert.", InfoBarSeverity.Success);
            if (langChanged) AskRestart();
        }

        /// <summary>Host, Benutzer und Schlüssel der App in die aktive .env schreiben, damit proxkube dieselbe Verbindung nutzt.</summary>
        static bool SyncIntoClusterConfig()
        {
            var c = AppState.Cfg;
            if (!c.HasConfig || !c.HasHost) return false;
            var values = new Dictionary<string, string> { ["PROXMOX_HOST"] = c.Host, ["PROXMOX_USER"] = c.User };
            if (c.HasKey)
            {
                values["PROXMOX_SSH_KEY"] = c.Key;
                values["TEMPLATE_SSH_KEY_FILE"] = c.Key + ".pub";
            }
            try
            {
                var text = EnvFile.Read(c.ActiveConfig);
                var updated = Pk.SetEnvValues(text, values);
                if (updated == text.Replace("\r\n", "\n")) return true;
                ConfigHistory.Backup(c.ActiveConfig);
                EnvFile.Write(c.ActiveConfig, updated);
                return true;
            }
            catch (Exception ex)
            {
                AppState.Toast("Konfiguration konnte nicht angepasst werden: " + ex.Message, InfoBarSeverity.Warning);
                return false;
            }
        }

        /// <summary>Die Sprache wird beim Start gesetzt – anbieten, die App neu zu starten.</summary>
        async void AskRestart()
        {
            if (!await Confirm("Sprache / Language", "Die Sprache wird nach einem Neustart der App übernommen.\nThe language is applied after restarting the app.", "Jetzt neu starten / Restart now")) return;
            try
            {
                System.Diagnostics.Process.Start(new System.Diagnostics.ProcessStartInfo(Environment.ProcessPath!) { UseShellExecute = true });
                AppState.Window?.ExitApp();
            }
            catch (Exception ex) { AppState.Toast(ex.Message, InfoBarSeverity.Error); }
        }

        void UpdateKeyState()
        {
            var c = AppState.Cfg;
            var pub = Tools.PublicKey(c);
            if (!c.HasKey || pub == null)
            {
                _keyState.Text = "Noch kein Schlüssel – zuerst „Schlüssel erzeugen“.";
                _keyState.Foreground = Res.Warn;
                _setupCmd.Text = "";
                _setupCmd.Visibility = Visibility.Collapsed;
                return;
            }
            _keyState.Text = "Schlüssel: " + c.Key;
            _keyState.Foreground = Res.Ok;
            _setupCmd.Text = Tools.SetupCommand(pub);
            _setupCmd.Visibility = Visibility.Visible;
        }

        void CreateKey()
        {
            var c = AppState.Cfg;
            if (c.HasKey) { AppState.Toast("Es gibt schon einen Schlüssel: " + c.Key, InfoBarSeverity.Informational); return; }
            try { Directory.CreateDirectory(Path.GetDirectoryName(c.Key)!); }
            catch (Exception ex) { AppState.Toast("Ordner konnte nicht angelegt werden: " + ex.Message, InfoBarSeverity.Error); return; }
            var step = new Step("SSH-Schlüssel erzeugen", Tools.SshExe("ssh-keygen"),
                new List<string> { "-t", "ed25519", "-N", "", "-C", "proxkube-desktop", "-f", c.Key }) { Utf8 = false };
            step.OnDone = _ => { AppState.SaveConfig(); UpdateKeyState(); SyncIntoClusterConfig(); return File.Exists(c.Key); };
            // braucht keinen Host -> nicht über AppState.Run (das prüft die Verbindung)
            if (AppState.Main.Busy) { AppState.Toast("Es läuft gerade noch eine andere Aktion.", InfoBarSeverity.Warning); return; }
            Output.Clear();
            AppState.Main.Console = Output.AppendLine;
            AppState.Main.Start(new List<Step> { step }, (ok, _) =>
                AppState.Toast(ok ? "Schlüssel erzeugt – jetzt auf dem Host hinterlegen." : "Schlüssel konnte nicht erzeugt werden.", ok ? InfoBarSeverity.Success : InfoBarSeverity.Error));
        }

        void CopyKeyWithPassword()
        {
            var c = AppState.Cfg;
            var pub = Tools.PublicKey(c);
            if (pub == null) { AppState.Toast("Erst den Schlüssel erzeugen.", InfoBarSeverity.Warning); return; }
            if (!c.HasHost) { AppState.Toast("Erst den Host eintragen und speichern.", InfoBarSeverity.Warning); return; }
            Tools.OpenTerminal(c, Tools.SetupCommand(pub) + " && echo Schluessel hinterlegt - Fenster kann geschlossen werden && sleep 5", "Schlüssel übertragen");
            AppState.Toast("Im Terminal das Passwort eingeben, danach „Verbindung testen“.", InfoBarSeverity.Informational);
        }

        void CopySetupCmd()
        {
            if (_setupCmd.Text.Length == 0) { AppState.Toast("Erst den Schlüssel erzeugen.", InfoBarSeverity.Warning); return; }
            var dp = new DataPackage();
            dp.SetText(_setupCmd.Text);
            Clipboard.SetContent(dp);
            AppState.Toast("Befehl kopiert – in der Proxmox-Shell einfügen.", InfoBarSeverity.Success);
        }

        async void Test()
        {
            Save();
            Output.Clear();
            Output.AppendLine(">>> Verbindung testen: " + AppState.Cfg.Target);
            var ok = await AppState.TestConnection(Output.AppendLine);
            if (ok)
            {
                AppState.Cfg.SetupDone = true;
                AppState.SaveConfig();
                Output.AppendLine("[OK] Verbunden.");
                AppState.RefreshSnapshot();
            }
        }
    }
}
