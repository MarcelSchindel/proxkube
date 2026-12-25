using System.Diagnostics;
using System.Text;

namespace ProxkubeDesktop.Core
{
    /// <summary>Direkte Befehle auf dem Proxmox-Host über ssh (Verbindungstest, Host-Infos). Blockiert -> nur aus Task.Run aufrufen.</summary>
    public static class Remote
    {
        static Config C => AppState.Cfg;

        public class RemoteException : Exception
        {
            public RemoteException(string m) : base(m) { }
        }

        /// <summary>Führt einen Befehl auf dem Host aus. stdin optional (binär).</summary>
        public static (int code, byte[] output, string error) Run(string cmd, byte[] stdin = null, int timeoutMs = 120000)
        {
            if (!C.HasHost) throw new RemoteException("Kein Proxmox-Host eingetragen (Einstellungen).");
            if (!C.HasKey) throw new RemoteException("Kein SSH-Schlüssel eingerichtet (Einstellungen).");
            var psi = new ProcessStartInfo(Tools.SshExe("ssh"))
            {
                UseShellExecute = false,
                CreateNoWindow = true,
                RedirectStandardOutput = true,
                RedirectStandardError = true,
                RedirectStandardInput = true,
            };
            foreach (var a in Tools.SshBaseArgs(C)) psi.ArgumentList.Add(a);
            psi.ArgumentList.Add(C.Target);
            psi.ArgumentList.Add(cmd);

            using var p = Process.Start(psi);
            var ms = new MemoryStream();
            var outTask = p.StandardOutput.BaseStream.CopyToAsync(ms);
            var errTask = p.StandardError.ReadToEndAsync();
            try
            {
                if (stdin != null) p.StandardInput.BaseStream.Write(stdin, 0, stdin.Length);
                p.StandardInput.Close();
            }
            catch { }
            if (!p.WaitForExit(timeoutMs))
            {
                try { p.Kill(true); } catch { }
                throw new RemoteException("Zeitüberschreitung bei: " + Short(cmd));
            }
            outTask.Wait(5000);
            return (p.ExitCode, ms.ToArray(), errTask.Result);
        }

        static string Short(string s) => s.Length > 80 ? s.Substring(0, 80) + " …" : s;

        public static string Text(string cmd, int timeoutMs = 120000)
        {
            var (code, output, err) = Run(cmd, null, timeoutMs);
            if (code != 0) throw new RemoteException(FirstLine(err) ?? FirstLine(Decode(output)) ?? $"Befehl fehlgeschlagen (Exitcode {code})");
            return Decode(output);
        }

        /// <summary>Die Zeile einer Ausgabe, die den Fehler nennt. Davor stehen oft Fortschritt oder angefangenes JSON.</summary>
        public static string FirstLine(string s)
        {
            var lines = (s ?? "").Split('\n').Select(x => x.TrimEnd()).Where(x => x.Trim().Length > 0).ToList();
            string[] starts = { "proxkube: ", "Unable to connect", "The connection to the server", "error:", "Error from server", "Error: " };
            var hit = lines.FirstOrDefault(l => starts.Any(l.StartsWith))
                      ?? lines.FirstOrDefault(l => !"{}[] \t\"".Contains(l[0])) ?? lines.FirstOrDefault(l => l.Trim().Length > 2);
            return hit?.Trim();
        }

        public static string Decode(byte[] b) => new UTF8Encoding(false).GetString(b).Replace("\r\n", "\n");
    }
}
