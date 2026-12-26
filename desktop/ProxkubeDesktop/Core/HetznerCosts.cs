using System.Globalization;
using System.Text.Json;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using ProxkubeDesktop.Pages;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Laufende Kosten der Hetzner-Server („proxkube hetzner costs“). Die Engine rechnet den Stand aus, dazwischen zählt die
    /// Anzeige sekündlich weiter: Stundenpreis mal Zeit, höchstens bis zum Monatspreis.
    /// </summary>
    public static class HetznerCosts
    {
        public sealed record Item(int Server, string Name, string Ip, string Location, string Currency, bool Known, bool Cancelled, bool Ended,
                                  DateTime Start, double Hourly, double Monthly, double Setup, double Month, double Total,
                                  string Order, double KeepHours, DateTime? CancelAt, string CancelError)
        {
            double Added(DateTime now) => !Known || Ended ? 0 : Math.Min(Math.Max(0, (now - AsOf).TotalHours) * Hourly, Math.Max(0, Monthly - Month));
            public double MonthAt(DateTime now) => Month + Added(now);
            public double TotalAt(DateTime now) => Total + Added(now);
        }

        public static List<Item> Items { get; private set; } = new();
        public static DateTime AsOf { get; private set; }
        public static string Error { get; private set; } = "";
        public static event Action Changed;
        static bool _busy;

        /// <summary>Stand holen, wenn ein Zugang gespeichert ist und der letzte älter als maxAge ist.</summary>
        public static async void Refresh(TimeSpan maxAge)
        {
            if (Demo.On || _busy || DateTime.Now - AsOf < maxAge || !Pk.EngineOk || HetznerApi.Login() is not { } login) return;
            _busy = true;
            try
            {
                var (code, text) = await Task.Run(() => Pk.RunQuick("hetzner costs --json", 90000, config: HetznerApi.EmptyConfig, extraEnv: login));
                var start = text.IndexOf('[');
                if (code != 0 || start < 0) Error = Lang.FromEngine((Remote.FirstLine(text) ?? "keine Antwort").Replace("proxkube: ", ""));
                else
                {
                    Items = Parse(text[start..]);
                    Error = "";
                }
            }
            catch (Exception ex) { Error = ex.Message; }
            finally { _busy = false; }
            // auch nach einem Fehler erst später wieder fragen: Hetzner sperrt nach mehreren falschen Anmeldungen
            AsOf = DateTime.Now;
            Changed?.Invoke();
        }

        internal static void ShowDemo()
        {
            AsOf = DateTime.Now;
            Items = new() { new(2345678, "Server Auction #3140446", "203.0.113.24", "FSN1-DC10", "EUR", true, false, false, DateTime.Now.AddDays(-9), 0.1463, 91.27, 0, 31.5984, 31.5984, "B1", 240, DateTime.Now.AddDays(1), "") };
        }

        static List<Item> Parse(string json)
        {
            static string S(JsonElement e, string k) => e.TryGetProperty(k, out var v) && v.ValueKind == JsonValueKind.String ? v.GetString() ?? "" : "";
            static double D(JsonElement e, string k) => e.TryGetProperty(k, out var v) && v.ValueKind == JsonValueKind.Number ? v.GetDouble() : 0;
            static bool B(JsonElement e, string k) => e.TryGetProperty(k, out var v) && v.ValueKind == JsonValueKind.True;
            using var doc = JsonDocument.Parse(json);
            return doc.RootElement.EnumerateArray().Select(e => new Item((int)D(e, "server"), S(e, "name"), S(e, "ip"), S(e, "location"), S(e, "currency"),
                B(e, "known"), B(e, "cancelled"), S(e, "end").Length > 0,
                DateTime.TryParse(S(e, "start"), CultureInfo.InvariantCulture, DateTimeStyles.AdjustToUniversal, out var t) ? t.ToLocalTime() : default,
                D(e, "hourly"), D(e, "monthly"), D(e, "setup"), D(e, "month"), D(e, "total"), S(e, "order"), D(e, "keepHours"),
                DateTime.TryParse(S(e, "cancelAt"), CultureInfo.InvariantCulture, DateTimeStyles.AdjustToUniversal, out var ca) ? ca.ToLocalTime() : null, S(e, "cancelError"))).ToList();
        }

        public static string Money(double v, string cur, string format = "0.00") =>
            v.ToString(format, CultureInfo.CurrentCulture) + (cur == "EUR" ? " €" : cur.Length > 0 ? " " + cur : "");

        /// <summary>„FSN1-DC8“ → „Falkenstein, Deutschland (FSN1-DC8)“.</summary>
        public static string Place(string location) => (location.Length >= 3 ? location[..3].ToUpperInvariant() : "") switch
        {
            "FSN" => $"Falkenstein, Deutschland ({location})",
            "NBG" => $"Nürnberg, Deutschland ({location})",
            "HEL" => $"Helsinki, Finnland ({location})",
            _ => location,
        };
    }

    /// <summary>Kostenzähler für die Hetzner-Seite und die Übersicht. Läuft nur, solange er zu sehen ist.</summary>
    public sealed class HetznerCostView : StackPanel
    {
        readonly TextBlock _sum = new() { FontFamily = Res.Display, FontSize = 32 };
        readonly TextBlock _rate = Ui.Hint("");
        readonly StackPanel _rows = new() { Spacing = 8, Margin = new Thickness(0, 6, 0, 0) };
        readonly List<(HetznerCosts.Item item, TextBlock text)> _live = new();
        readonly DispatcherTimerLike _tick;

        readonly Action<HetznerCosts.Item> _plan, _cancel;

        /// <param name="plan">Knopf zum Planen der Kündigung; ohne ihn nur Anzeige (Übersicht).</param>
        /// <param name="cancel">Knopf zum sofortigen Kündigen.</param>
        public HetznerCostView(Action<HetznerCosts.Item> plan = null, Action<HetznerCosts.Item> cancel = null)
        {
            (_plan, _cancel) = (plan, cancel);
            Spacing = 4;
            Children.Add(_sum);
            Children.Add(_rate);
            Children.Add(_rows);
            _tick = new DispatcherTimerLike(DispatcherQueue, TimeSpan.FromSeconds(1), Tick);
            Loaded += (_, _) => { HetznerCosts.Changed -= Render; HetznerCosts.Changed += Render; Render(); _tick.Start(); };
            Unloaded += (_, _) => { HetznerCosts.Changed -= Render; _tick.Stop(); };
        }

        void Render()
        {
            _rows.Children.Clear();
            _live.Clear();
            var items = HetznerCosts.Items;
            var running = items.Where(i => i.Known && !i.Ended).ToList();
            _sum.Foreground = Res.Text;
            _sum.Visibility = running.Count > 0 ? Visibility.Visible : Visibility.Collapsed;
            _rate.Text = HetznerCosts.Error.Length > 0 ? HetznerCosts.Error
                : running.Count > 0 ? $"in diesem Monat · {HetznerCosts.Money(running.Sum(i => i.Hourly), running[0].Currency, "0.000")} pro Stunde · höchstens {HetznerCosts.Money(running.Sum(i => i.Monthly), running[0].Currency)} pro Monat"
                : "Gerade läuft kein über proxkube bestellter Server.";
            foreach (var i in items)
            {
                var text = Ui.Hint("");
                var row = new StackPanel { Children = { Ui.Strong($"{i.Name} · #{i.Server}"), text } };
                if (i.CancelError.Length > 0) row.Children.Add(new TextBlock { Text = "Automatische Kündigung fehlgeschlagen, neuer Versuch folgt: " + Lang.FromEngine(i.CancelError), Foreground = Res.Err, TextWrapping = TextWrapping.Wrap });
                if (_plan != null && i.Known && !i.Ended && !i.Cancelled)
                {
                    var b = Ui.Btn(i.KeepHours > 0 ? "Kündigung ändern …" : "Automatisch kündigen …", "\uE823", (_, _) => _plan(i));
                    var buttons = Ui.Row(b, Ui.Btn("Sofort kündigen …", "\uE74D", (_, _) => _cancel?.Invoke(i)));
                    buttons.Margin = new Thickness(0, 6, 0, 0);
                    row.Children.Add(buttons);
                }
                _rows.Children.Add(row);
                _live.Add((i, text));
            }
            Tick();
        }

        void Tick()
        {
            var now = DateTime.Now;
            var running = HetznerCosts.Items.Where(i => i.Known && !i.Ended).ToList();
            if (running.Count > 0) _sum.Text = HetznerCosts.Money(running.Sum(i => i.MonthAt(now)), running[0].Currency, "0.0000");
            foreach (var (i, text) in _live)
                text.Text = Lang.T(!i.Known ? "Preis unbekannt, nicht über proxkube bestellt"
                    : i.Ended ? $"beendet · insgesamt {HetznerCosts.Money(i.Total, i.Currency)}"
                    : $"seit {i.Start:dd.MM.yyyy HH:mm} insgesamt {HetznerCosts.Money(i.TotalAt(now), i.Currency)} · {HetznerCosts.Place(i.Location)}" + (i.Cancelled ? " · gekündigt" : i.CancelAt is { } at ? $" · wird am {at:dd.MM.yyyy} um {at:HH:mm} gekündigt" : ""));
        }
    }
}
