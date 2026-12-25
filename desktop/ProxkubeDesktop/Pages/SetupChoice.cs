using Microsoft.UI.Xaml.Controls;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>
    /// Erste Frage der Einrichtung: eigener Proxmox (SetupPage) oder Hetzner-Server (HetznerSetupPage). Beide Wege sind eigene
    /// Seiten unter demselben Menüpunkt; diese Karte steht auf beiden oben und wechselt zwischen ihnen.
    /// </summary>
    public sealed class SetupChoice
    {
        static bool? _picked;

        /// <summary>Gewählter Weg. Ohne Wahl: Hetzner nur, wenn dort schon ein Zugang, aber kein eigener Proxmox eingetragen ist.</summary>
        public static bool Hetzner
        {
            get => _picked ?? (!Demo.On && !AppState.Cfg.HasHost && HetznerApi.Login() != null);
            set => _picked = value;
        }

        public static Type Page => Hetzner ? typeof(HetznerSetupPage) : typeof(SetupPage);

        readonly bool _hetzner;
        readonly RadioButton _own, _rent;
        bool _resetting;

        public SetupChoice(bool hetzner)
        {
            _hetzner = hetzner;
            _own = new() { Content = "Auf meinem Proxmox", GroupName = "where" + hetzner };
            _rent = new() { Content = "Auf einem Hetzner-Server", GroupName = "where" + hetzner };
            Reset();
            _own.Checked += (_, _) => Go("setup-proxmox");
            _rent.Checked += (_, _) => Go("setup-hetzner");
        }

        void Go(string tag) { if (!_resetting) AppState.Window?.Navigate(tag); }

        /// <summary>Beim Anzeigen der Seite wieder ihren eigenen Weg markieren.</summary>
        public void Reset()
        {
            _resetting = true;
            (_hetzner ? _rent : _own).IsChecked = true;
            _resetting = false;
        }

        public Border Card() => Ui.Card("Wo soll dein Cluster laufen?",
            "Zu Hause auf einem Rechner mit Proxmox VE oder auf einem Server, den du bei Hetzner mietest.", Ui.Inline(_own, _rent));
    }
}
