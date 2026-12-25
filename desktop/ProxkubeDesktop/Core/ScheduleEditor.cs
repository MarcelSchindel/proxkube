using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Zeitplan in Worten statt als Cron-Ausdruck: täglich oder an einem Wochentag, zu einer vollen Stunde. Ein Zeitplan, der
    /// nicht in dieses Schema passt, bleibt als eigener Ausdruck erhalten.
    /// </summary>
    public sealed class ScheduleEditor
    {
        public readonly ToggleSwitch On = new() { OnContent = "An", OffContent = "Aus", MinWidth = 0, VerticalAlignment = VerticalAlignment.Bottom };
        readonly ComboBox _when = Ui.Combo("Wann", new[] { "Täglich" }.Concat(Maintenance.Days.Select(d => "Jeden " + d)).Append("Eigener Zeitplan"), 0, 170);
        readonly NumberBox _hour = Ui.Number("Uhrzeit (Stunde)", 3, 0, 23, 140);
        readonly TextBox _cron = Ui.Input("Cron-Ausdruck", "", "0 3 * * *", 140);
        readonly NumberBox _keep = Ui.Number("Behalten", 7, 1, 365, 120);
        public readonly FlowPanel View;

        const int Custom = 8;

        public ScheduleEditor(string cron, int keep)
        {
            _when.SelectionChanged += (_, _) => Fields();
            View = Ui.Inline(On, _when, _hour, _cron, _keep);
            Set(false, cron, keep);
        }

        void Fields()
        {
            var own = _when.SelectedIndex == Custom;
            _hour.Visibility = own ? Visibility.Collapsed : Visibility.Visible;
            _cron.Visibility = own ? Visibility.Visible : Visibility.Collapsed;
        }

        public void Set(bool on, string cron, int keep)
        {
            On.IsOn = on;
            (_when.SelectedIndex, var hour) = Parse(cron);
            if (hour >= 0) _hour.Value = hour;
            _cron.Text = cron;
            if (keep > 0) _keep.Value = keep;
            Fields();
        }

        /// <summary>0 = täglich, 1–7 = Sonntag bis Samstag, 8 = eigener Ausdruck.</summary>
        internal static (int when, int hour) Parse(string cron)
        {
            var f = (cron ?? "").Split(' ', StringSplitOptions.RemoveEmptyEntries);
            if (f.Length != 5 || f[0] != "0" || !int.TryParse(f[1], out var h) || h is < 0 or > 23 || f[2] != "*" || f[3] != "*") return (Custom, -1);
            if (f[4] == "*") return (0, h);
            return int.TryParse(f[4], out var d) && d is >= 0 and <= 7 ? (1 + d % 7, h) : (Custom, -1);
        }

        public int Keep => double.IsNaN(_keep.Value) ? 7 : (int)_keep.Value;

        /// <summary>Cron-Ausdruck für die Engine; null, wenn der eigene Ausdruck keine fünf Felder hat.</summary>
        public string Cron
        {
            get
            {
                var h = double.IsNaN(_hour.Value) ? 3 : (int)_hour.Value;
                if (_when.SelectedIndex == Custom) return _cron.Text.Split(' ', StringSplitOptions.RemoveEmptyEntries).Length == 5 ? _cron.Text.Trim() : null;
                return _when.SelectedIndex <= 0 ? $"0 {h} * * *" : $"0 {h} * * {_when.SelectedIndex - 1}";
            }
        }
    }
}
