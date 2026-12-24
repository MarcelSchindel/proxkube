using System.Diagnostics;
using System.Runtime.InteropServices;
using System.Text;

namespace ProxkubeDesktop.Core
{
    public static class Tools
    {
        static string Win(string rel) => Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.Windows), rel);

        /// <summary>OpenSSH aus Windows (System32\OpenSSH), sonst aus dem PATH.</summary>
        public static string SshExe(string name)
        {
            var p = Win(@"System32\OpenSSH\" + name + ".exe");
            return File.Exists(p) ? p : name + ".exe";
        }

        /// <summary>POSIX-Quoting für Befehle, die auf dem Proxmox-Host laufen.</summary>
        public static string Sh(string s) => "'" + (s ?? "").Replace("'", "'\\''") + "'";

        /// <summary>Einmal-Befehl für die Proxmox-Shell: öffentlichen Schlüssel für root hinterlegen.</summary>
        public static string SetupCommand(string pubKey) =>
            "mkdir -p /root/.ssh && chmod 700 /root/.ssh && " +
            $"(grep -qF '{pubKey}' /root/.ssh/authorized_keys 2>/dev/null || echo '{pubKey}' >> /root/.ssh/authorized_keys) && echo OK";

        /// <summary>Öffentlicher Schlüssel der App (oder null).</summary>
        public static string PublicKey(Config c)
        {
            try
            {
                var f = c.Key + ".pub";
                return File.Exists(f) ? File.ReadAllText(f).Trim() : null;
            }
            catch { return null; }
        }

        public static List<string> SshBaseArgs(Config c)
        {
            var a = new List<string> { "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=accept-new", "-o", "ConnectTimeout=8",
                                       "-o", "ServerAliveInterval=30" };
            if (c.HasKey) { a.Add("-i"); a.Add(c.Key); }
            return a;
        }

        public static Step SshStep(Config c, string title, string remoteCmd)
        {
            var args = SshBaseArgs(c);
            args.Add(c.Target);
            args.Add(remoteCmd);
            return new Step(title, SshExe("ssh"), args) { Utf8 = true };
        }

        /// <summary>Kurzer synchroner Prozessaufruf, im Hintergrund-Thread verwenden.</summary>
        public static (int code, string output) RunQuick(string exe, IEnumerable<string> args, int timeoutMs = 30000)
        {
            var psi = new ProcessStartInfo(exe)
            {
                UseShellExecute = false,
                CreateNoWindow = true,
                RedirectStandardOutput = true,
                RedirectStandardError = true,
                StandardOutputEncoding = Encoding.UTF8,
                StandardErrorEncoding = Encoding.UTF8,
            };
            foreach (var a in args) psi.ArgumentList.Add(a);
            using var p = Process.Start(psi);
            var outTask = p.StandardOutput.ReadToEndAsync();
            var errTask = p.StandardError.ReadToEndAsync();
            if (!p.WaitForExit(timeoutMs))
            {
                try { p.Kill(true); } catch { }
                return (-1, "Zeitüberschreitung");
            }
            return (p.ExitCode, outTask.Result + errTask.Result);
        }

        /// <summary>
        /// Interaktive SSH-Sitzung in einem eigenen Konsolenfenster (Windows Terminal, sonst conhost) –
        /// für das proxkube-TUI und Befehle, die eine echte Konsole brauchen.
        /// </summary>
        public static void OpenTerminal(Config c, string remoteCmd, string title)
        {
            var args = new List<string>();
            foreach (var a in SshBaseArgs(c))
                args.Add(a == "BatchMode=yes" ? "BatchMode=no" : a);
            args.Add("-t");
            args.Add(c.Target);
            if (!string.IsNullOrEmpty(remoteCmd)) args.Add(remoteCmd);
            var ssh = SshExe("ssh");

            var wt = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), @"Microsoft\WindowsApps\wt.exe");
            ProcessStartInfo psi;
            if (File.Exists(wt))
            {
                psi = new ProcessStartInfo(wt) { UseShellExecute = false };
                psi.ArgumentList.Add("new-tab");
                psi.ArgumentList.Add("--title");
                psi.ArgumentList.Add(title);
                psi.ArgumentList.Add(ssh);
            }
            else
            {
                psi = new ProcessStartInfo(ssh) { UseShellExecute = true };
            }
            // Windows Terminal trennt Befehle an ';' -> maskieren
            foreach (var a in args) psi.ArgumentList.Add(File.Exists(wt) ? a.Replace(";", "\\;") : a);
            Process.Start(psi);
        }

        /// <summary>
        /// Öffnet einen http(s)-Link im Browser oder einen vorhandenen Ordner im Explorer. Alles andere wird ignoriert:
        /// ShellExecute würde sonst auch Programme starten – und manche Werte (Zugänge) kommen aus dem Cluster.
        /// </summary>
        public static void OpenUrl(string url)
        {
            if (string.IsNullOrWhiteSpace(url)) return;
            var isWeb = Uri.TryCreate(url, UriKind.Absolute, out var u) && (u.Scheme == Uri.UriSchemeHttps || u.Scheme == Uri.UriSchemeHttp);
            if (!isWeb && !Directory.Exists(url)) return;
            try { Process.Start(new ProcessStartInfo(isWeb ? u.AbsoluteUri : url) { UseShellExecute = true }); } catch { }
        }

        [DllImport("kernel32.dll")] static extern uint GetOEMCP();

        /// <summary>Konsolen-Codepage (z.B. 850) für Ausgaben von Windows-Programmen.</summary>
        public static Encoding OemEncoding()
        {
            try { return Encoding.GetEncoding((int)GetOEMCP()); }
            catch { return Encoding.UTF8; }
        }
    }
}
