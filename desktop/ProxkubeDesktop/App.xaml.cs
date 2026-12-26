using System.Text;
using Microsoft.UI.Xaml;

namespace ProxkubeDesktop
{
    public partial class App : Application
    {
        MainWindow _window;

        public App()
        {
            // Codepages (850/1252) für Ausgaben von ssh-keygen/cmd
            Encoding.RegisterProvider(CodePagesEncodingProvider.Instance);
            AppDomain.CurrentDomain.UnhandledException += (_, e) => Log("Absturz", e.ExceptionObject as Exception);
            TaskScheduler.UnobservedTaskException += (_, e) => { Log("Task", e.Exception); e.SetObserved(); };
            InitializeComponent();
            UnhandledException += (_, e) =>
            {
                e.Handled = true;
                try { Core.AppState.Toast("Fehler: " + e.Exception.Message, Microsoft.UI.Xaml.Controls.InfoBarSeverity.Error); } catch { }
                Log("UI", e.Exception);
            };
        }

        /// <summary>
        /// App beenden. Application.Exit baut die Oberfläche ab, während im Hintergrund noch Abfragen laufen. Kommt deren
        /// Ergebnis genau dann an, stürzt WinUI ab (0xC000027B). Deshalb selbst aufräumen und den Prozess direkt beenden.
        /// </summary>
        public static void Quit()
        {
            try { Core.WebUi.StopAll(); Core.Tray.Remove(); }
            catch (Exception ex) { Log("Beenden", ex); }
            Environment.Exit(0);
        }

        /// <summary>Fehler nach %APPDATA%\ProxkubeDesktop\fehler.log schreiben (auch beim Start, bevor ein Fenster da ist).</summary>
        public static void Log(string where, Exception ex)
        {
            try
            {
                System.IO.Directory.CreateDirectory(Core.Config.Dir);
                System.IO.File.AppendAllText(System.IO.Path.Combine(Core.Config.Dir, "fehler.log"),
                    $"{DateTime.Now:yyyy-MM-dd HH:mm:ss} [{where}] {ex}{Environment.NewLine}");
            }
            catch { }
        }

        protected override void OnLaunched(LaunchActivatedEventArgs args)
        {
            try
            {
                Core.Demo.Parse(Environment.GetCommandLineArgs());
                Core.AppState.Init(Microsoft.UI.Dispatching.DispatcherQueue.GetForCurrentThread());
                if (Environment.GetCommandLineArgs().Contains(Core.HetznerCancel.Argument))
                {
                    // geplante Aufgabe: Kündigungen ausführen, ohne Fenster, dann beenden
                    _ = Task.Run(Core.HetznerCancel.RunDue).ContinueWith(_ => Environment.Exit(0));
                    return;
                }
                if (Environment.GetCommandLineArgs().Contains("--hetzner-task-test"))   // CI
                {
                    _ = Task.Run(Core.HetznerCancel.Schedule).ContinueWith(t => { if (t.Exception != null) Log("Aufgabe", t.Exception); Environment.Exit(0); });
                    return;
                }
                Core.Demo.Fill();
                Core.Lang.Init(Core.AppState.Cfg.Language);
                _window = new MainWindow();
                Core.AppState.Window = _window;
                _window.Activate();
                // Autostart: nur das Symbol im Infobereich, Fenster per Klick darauf
                if (Environment.GetCommandLineArgs().Contains("--tray")) _window.AppWindow.Hide();
                if (!Core.Demo.On && !Environment.GetCommandLineArgs().Contains("--selftest")) Core.Installation.Sync();
            }
            catch (Exception ex)
            {
                Log("Start", ex);
                throw;
            }
        }
    }
}
