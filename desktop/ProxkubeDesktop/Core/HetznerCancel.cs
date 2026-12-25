using ProxkubeDesktop.Pages;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Geplante Kündigungen von Hetzner-Servern. Hetzner kündigt nur sofort, der Termin liegt deshalb auf diesem PC: Eine
    /// Windows-Aufgabe startet die App alle 10 Minuten unsichtbar mit <see cref="Argument"/>, solange etwas geplant ist. War der
    /// PC aus, holt sie das beim nächsten Start nach.
    /// </summary>
    public static class HetznerCancel
    {
        public const string Argument = "--hetzner-due";
        const string TaskName = "proxkube Hetzner-Kuendigung";

        /// <summary>Aufgabe anlegen. Wirft, wenn Windows das ablehnt – dann darf keine Kündigung als geplant gelten.</summary>
        public static void Schedule()
        {
            static string Q(string s) => "'" + s.Replace("'", "''") + "'";
            Ps($"$a = New-ScheduledTaskAction -Execute {Q(Environment.ProcessPath!)} -Argument {Q(Argument)}; " +
               "$t = New-ScheduledTaskTrigger -Once -At (Get-Date).AddMinutes(1) -RepetitionInterval (New-TimeSpan -Minutes 10); " +
               "$l = New-ScheduledTaskTrigger -AtLogOn -User ([Security.Principal.WindowsIdentity]::GetCurrent().Name); " +
               "$s = New-ScheduledTaskSettingsSet -StartWhenAvailable -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -MultipleInstances IgnoreNew -ExecutionTimeLimit (New-TimeSpan -Minutes 9); " +
               $"Register-ScheduledTask -TaskName {Q(TaskName)} -Action $a -Trigger $t,$l -Settings $s -Force -ErrorAction Stop | Out-Null; " +
               $"if (-not (Get-ScheduledTask -TaskName {Q(TaskName)} -ErrorAction SilentlyContinue)) {{ throw 'task missing' }}");
        }

        public static void Unschedule() =>
            Ps($"Unregister-ScheduledTask -TaskName '{TaskName}' -Confirm:$false -ErrorAction SilentlyContinue; exit 0");

        static void Ps(string script)
        {
            var exe = Path.Combine(Environment.SystemDirectory, "WindowsPowerShell", "v1.0", "powershell.exe");
            var (code, output) = Tools.RunQuick(exe, new[] { "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", "$ErrorActionPreference='Stop'; " + script }, 60000);
            if (code != 0) throw new InvalidOperationException(Remote.FirstLine(output) ?? "Windows-Aufgabenplanung antwortet nicht");
        }

        /// <summary>Fällige Kündigungen ausführen (Aufruf durch die Windows-Aufgabe). Steht nichts mehr an, entfernt sie sich selbst.</summary>
        public static void RunDue()
        {
            try
            {
                if (!Pk.EngineOk || HetznerPage.Login() is not { } login) return;
                var (code, output) = Pk.RunQuick("hetzner cancel-due", 300000, config: HetznerPage.EmptyConfig, extraEnv: login);
                if (code != 0) App.Log("Hetzner-Kündigung", new InvalidOperationException(output.Trim()));
                if (output.Split('\n').Any(l => l.Trim() == "open: 0")) Unschedule();
            }
            catch (Exception ex) { App.Log("Hetzner-Kündigung", ex); }
        }
    }
}
