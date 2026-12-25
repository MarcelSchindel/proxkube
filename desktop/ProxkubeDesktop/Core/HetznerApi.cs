using System.Text.Json;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Zugang zu „proxkube hetzner …“ und gemeinsame Bausteine der beiden Hetzner-Ansichten (Einrichtung und laufender Betrieb).
    /// </summary>
    public static class HetznerApi
    {
        static string LoginFile => Path.Combine(Config.Dir, "hetzner.env");
        static bool _calling;

        /// <summary>Zugang für die Engine – nur als Umgebungsvariable ihres Prozesses, nie auf der Befehlszeile.</summary>
        public static Dictionary<string, string> Login()
        {
            try
            {
                if (!File.Exists(LoginFile)) return null;
                var env = Pk.ParseEnvText(EnvFile.Read(LoginFile));
                return env.GetValueOrDefault("HETZNER_ROBOT_USER", "").Length > 0 && env.GetValueOrDefault("HETZNER_ROBOT_PASSWORD", "").Length > 0 ? env : null;
            }
            catch (Exception ex) { App.Log("Hetzner-Zugang", ex); return null; }
        }

        public static void SaveLogin(string user, string password)
        {
            Directory.CreateDirectory(Config.Dir);
            EnvFile.Write(LoginFile, $"HETZNER_ROBOT_USER=\"{user}\"\nHETZNER_ROBOT_PASSWORD=\"{password}\"\n");
        }

        /// <summary>Abfragen brauchen keine Cluster-Konfiguration; so liest die Engine auch keine.</summary>
        public static string EmptyConfig => Path.Combine(Config.Dir, "hetzner-none.env");

        /// <summary>Engine-Befehl mit JSON-Antwort; null nach einem Fehler (Meldung steht dann in target).</summary>
        public static async Task<JsonElement?> Call(string args, StackPanel target)
        {
            if (_calling) { AppState.Toast("Die vorige Anfrage an Hetzner läuft noch.", InfoBarSeverity.Informational); return null; }
            if (Login() is not { } login) { AppState.Toast("Erst den Hetzner-Zugang unter Einrichtung speichern.", InfoBarSeverity.Warning); return null; }
            _calling = true;
            target.Children.Clear();
            target.Children.Add(Ui.Hint("Frage Hetzner …"));
            try
            {
                var (code, text) = await Task.Run(() => Pk.RunQuick("hetzner " + args + " --json", 120000, config: EmptyConfig, extraEnv: login));
                target.Children.Clear();
                var start = text.IndexOfAny(new[] { '[', '{' });
                if (code == 0 && start >= 0) return JsonDocument.Parse(text[start..]).RootElement.Clone();
                Fail(target, Remote.FirstLine(text) ?? "keine Antwort");
            }
            catch (Exception ex)
            {
                target.Children.Clear();
                Fail(target, ex.Message);
            }
            finally { _calling = false; }
            return null;
        }

        /// <summary>Fehlertext der Engine für die Oberfläche.</summary>
        public static string Error(string message) => Lang.FromEngine(message.StartsWith("proxkube: ") ? message["proxkube: ".Length..] : message);

        static void Fail(StackPanel target, string message) =>
            target.Children.Add(new TextBlock { Text = Error(message), Foreground = Res.Err, TextWrapping = TextWrapping.Wrap });

        public static string S(JsonElement e, string k) => e.TryGetProperty(k, out var v) ? v.ValueKind == JsonValueKind.String ? v.GetString() ?? "" : v.ToString() : "";
        public static double D(JsonElement e, string k) => e.TryGetProperty(k, out var v) && v.ValueKind == JsonValueKind.Number ? v.GetDouble() : 0;
        public static bool B(JsonElement e, string k) => e.TryGetProperty(k, out var v) && v.ValueKind == JsonValueKind.True;

        public static Border RowCard(string title, string text, params UIElement[] right)
        {
            var g = new Grid { ColumnSpacing = 16 };
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            var sp = new StackPanel { Spacing = 2, VerticalAlignment = VerticalAlignment.Center };
            sp.Children.Add(Ui.Strong(title));
            sp.Children.Add(Ui.Hint(text));
            g.Children.Add(sp);
            var r = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 14, VerticalAlignment = VerticalAlignment.Center };
            foreach (var x in right) r.Children.Add(x);
            Grid.SetColumn(r, 1);
            g.Children.Add(r);
            // schmales Fenster oder offene Ausgabe: Knöpfe unter den Text statt daneben
            g.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            g.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
            g.SizeChanged += (_, e) =>
            {
                var below = right.Length > 1 && e.NewSize.Width < 620;
                if (below == (Grid.GetRow(r) == 1)) return;
                Grid.SetRow(r, below ? 1 : 0);
                Grid.SetColumn(r, below ? 0 : 1);
                r.Margin = new Thickness(0, below ? 8 : 0, 0, 0);
            };
            return new Border { Child = g, Padding = new Thickness(0, 10, 0, 10), BorderThickness = new Thickness(0, 1, 0, 0), BorderBrush = Res.Theme == ElementTheme.Light ? Ui.Color(30, 0, 0, 0) : Ui.Color(30, 255, 255, 255) };
        }

        public const string CancelNote = "Bei der Kündigung gehen ALLE DATEN auf dem Server verloren. Sie läuft über eine Windows-Aufgabe auf diesem PC, auch bei " +
                                  "geschlossener App. Ist der PC dann aus, wird sie beim nächsten Einschalten nachgeholt; bis dahin kostet der Server weiter Geld.";

        public static async Task<bool> ScheduleTask(string consequence)
        {
            try { await Task.Run(HetznerCancel.Schedule); return true; }
            catch (Exception ex)
            {
                App.Log("Hetzner-Kündigung planen", ex);
                AppState.Toast($"Windows konnte die Aufgabe nicht anlegen: {ex.Message} {consequence}", InfoBarSeverity.Error);
                return false;
            }
        }
    }
}
