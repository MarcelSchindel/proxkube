using System.Security.Cryptography;
using System.Text;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Cluster-Konfigurationen (.env mit Proxmox-Token und Passwörtern) liegen verschlüsselt auf der Platte:
    /// Windows-DPAPI, gebunden an diesen Windows-Benutzer – ohne Passwort, auf einem anderen PC/Konto nicht lesbar.
    /// Format (gleich wie in der Engine, internal/core/configfile.go): erste Zeile „#proxkube-dpapi:v1“, danach
    /// der DPAPI-Block als Base64. proxkube.exe entschlüsselt die Datei selbst im Speicher – Klartext landet nie auf der Platte.
    /// Unverschlüsselte Dateien werden weiterhin gelesen und beim nächsten Schreiben verschlüsselt.
    /// </summary>
    public static class EnvFile
    {
        public const string Header = "#proxkube-dpapi:v1";

        public static bool IsEncryptedText(string text) => (text ?? "").TrimStart('\uFEFF').StartsWith(Header, StringComparison.Ordinal);

        public static bool IsEncrypted(string path)
        {
            try { return File.Exists(path) && IsEncryptedText(File.ReadAllText(path)); }
            catch { return false; }
        }

        /// <summary>Klartext der Datei (entschlüsselt, falls nötig).</summary>
        public static string Read(string path)
        {
            var text = File.ReadAllText(path);
            if (!IsEncryptedText(text)) return text;
            var body = text.TrimStart('\uFEFF').Substring(Header.Length).Trim();
            var plain = ProtectedData.Unprotect(Convert.FromBase64String(body), null, DataProtectionScope.CurrentUser);
            return new UTF8Encoding(false).GetString(plain);
        }

        /// <summary>Text verschlüsselt speichern (atomar: erst .tmp, dann umbenennen).</summary>
        public static void Write(string path, string text)
        {
            var blob = ProtectedData.Protect(new UTF8Encoding(false).GetBytes((text ?? "").Replace("\r\n", "\n")), null, DataProtectionScope.CurrentUser);
            var tmp = path + ".tmp";
            File.WriteAllText(tmp, Header + "\n" + Convert.ToBase64String(blob) + "\n", new UTF8Encoding(false));
            File.Move(tmp, path, true);
        }

        /// <summary>
        /// Einmalig beim Start: alle unverschlüsselten Konfigurationen samt Versionen (clusters\*.env, *.env.bak_*,
        /// clusters\.history\**\*.env) verschlüsseln. Fehler einzelner Dateien halten den Start nicht auf.
        /// </summary>
        public static int EncryptAll()
        {
            var n = 0;
            if (!Directory.Exists(Config.ClustersDir)) return 0;
            var files = Directory.GetFiles(Config.ClustersDir, "*.env")
                .Concat(Directory.GetFiles(Config.ClustersDir, "*.env.bak_*"));
            var hist = Path.Combine(Config.ClustersDir, ".history");
            if (Directory.Exists(hist))
                files = files.Concat(Directory.GetFiles(hist, "*.env", SearchOption.AllDirectories));
            foreach (var f in files)
            {
                try
                {
                    var text = File.ReadAllText(f);
                    if (IsEncryptedText(text)) continue;
                    var time = File.GetLastWriteTime(f);
                    Write(f, text);
                    File.SetLastWriteTime(f, time);   // Versionslisten sortieren u. a. nach Datum
                    n++;
                }
                catch (Exception ex) { App.Log("EnvFile", ex); }
            }
            return n;
        }
    }
}
