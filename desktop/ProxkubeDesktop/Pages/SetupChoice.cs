using Microsoft.UI.Xaml.Controls;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>Wege der Einrichtung.</summary>
    public enum SetupWay { Proxmox, Hosts, Hetzner }

    /// <summary>
    /// Erste Frage der Einrichtung: ein Proxmox-Host (SetupPage), mehrere Hosts (HaPage) oder Hetzner (HetznerSetupPage). Jeder
    /// Weg ist eine eigene Seite unter demselben Menüpunkt; diese Karte steht auf allen oben und wechselt zwischen ihnen.
    /// </summary>
    public sealed class SetupChoice
    {
        static SetupWay? _picked;

        /// <summary>Gewählter Weg. Ohne Wahl: Hetzner nur, wenn dort schon ein Zugang, aber kein eigener Proxmox eingetragen ist.</summary>
        public static SetupWay Way
        {
            get => _picked ?? (!Demo.On && !AppState.Cfg.HasHost && HetznerApi.Login() != null ? SetupWay.Hetzner : SetupWay.Proxmox);
            set => _picked = value;
        }

        public static Type Page => Way switch { SetupWay.Hetzner => typeof(HetznerSetupPage), SetupWay.Hosts => typeof(HaPage), _ => typeof(SetupPage) };

        readonly SetupWay _way;
        readonly RadioButton[] _buttons;
        bool _resetting;

        public SetupChoice(SetupWay way)
        {
            _way = way;
            RadioButton B(string text, string tag)
            {
                var b = new RadioButton { Content = text, GroupName = "where" + way };
                b.Checked += (_, _) => { if (!_resetting) AppState.Window?.Navigate(tag); };
                return b;
            }
            _buttons = new[] { B("Auf einem Proxmox-Host", "setup-proxmox"), B("Auf mehreren Proxmox-Hosts (hochverfügbar)", "ha"), B("Auf Servern von Hetzner", "setup-hetzner") };
            Reset();
        }

        /// <summary>Beim Anzeigen der Seite wieder ihren eigenen Weg markieren.</summary>
        public void Reset()
        {
            _resetting = true;
            _buttons[(int)_way].IsChecked = true;
            _resetting = false;
        }

        public Border Card() => Ui.Card("Wo soll dein Cluster laufen?",
            "Zu Hause mit Proxmox VE oder auf Servern, die du bei Hetzner mietest.", Ui.Inline(_buttons));
    }
}
