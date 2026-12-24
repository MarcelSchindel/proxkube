using Microsoft.Win32;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Windows-Integration: Autostart (HKCU\…\Run, gleicher Eintrag wie im Setup) und die Versionsanzeige unter
    /// „Apps &amp; Features“ nach einer Selbstaktualisierung (das Setup trägt nur die Version bei der Installation ein).
    /// </summary>
    public static class Installation
    {
        const string RunKey = @"Software\Microsoft\Windows\CurrentVersion\Run";
        const string RunValue = "proxkube Desktop";
        const string UninstallKey = @"Software\Microsoft\Windows\CurrentVersion\Uninstall\{C00DDA4A-8426-493D-A345-8F14E632100D}_is1";

        static string Exe => Environment.ProcessPath ?? Path.Combine(AppContext.BaseDirectory, "ProxkubeDesktop.exe");

        /// <summary>Mit dem Setup installiert (statt aus der ZIP-Datei entpackt)?</summary>
        public static bool Installed
        {
            get
            {
                try
                {
                    using var k = Registry.CurrentUser.OpenSubKey(UninstallKey);
                    return k != null;
                }
                catch { return false; }
            }
        }

        public static bool Autostart
        {
            get
            {
                try
                {
                    using var k = Registry.CurrentUser.OpenSubKey(RunKey);
                    return k?.GetValue(RunValue) is string s && s.Contains("ProxkubeDesktop.exe", StringComparison.OrdinalIgnoreCase);
                }
                catch { return false; }
            }
            set
            {
                try
                {
                    using var k = Registry.CurrentUser.CreateSubKey(RunKey);
                    if (value) k.SetValue(RunValue, $"\"{Exe}\" --tray");
                    else k.DeleteValue(RunValue, false);
                }
                catch (Exception ex) { App.Log("Autostart", ex); }
            }
        }

        /// <summary>Beim Start: Version in „Apps &amp; Features“ nachziehen, Autostart auf den aktuellen Ort zeigen lassen.</summary>
        public static void Sync()
        {
            try
            {
                using (var k = Registry.CurrentUser.OpenSubKey(UninstallKey, true))
                    if (k != null && k.GetValue("DisplayVersion") as string != AppState.Version)
                        k.SetValue("DisplayVersion", AppState.Version);
                if (Autostart) Autostart = true;   // App verschoben/neu installiert → Pfad aktualisieren
            }
            catch (Exception ex) { App.Log("Installation", ex); }
        }
    }
}
