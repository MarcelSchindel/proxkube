using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Media.Imaging;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Offizielle Logos der Add-ons und Apps (Assets\AppIcons\&lt;name&gt;.png, Quellen in QUELLEN.md). Sie liegen auf einer
    /// hellen Kachel, damit auch dunkle Logos (Tailscale, Vaultwarden, Woodpecker) im dunklen Design erkennbar bleiben.
    /// </summary>
    public static class AppIcons
    {
        static readonly Dictionary<string, BitmapImage> _cache = new();

        static string Dir => Path.Combine(AppContext.BaseDirectory, "Assets", "AppIcons");

        public static bool Has(string name) => File.Exists(Path.Combine(Dir, name + ".png"));

        /// <summary>Logo-Kachel; ohne Logo eine neutrale Kachel mit dem Anfangsbuchstaben.</summary>
        public static FrameworkElement Tile(string name, double size = 32)
        {
            var tile = new Border
            {
                Width = size, Height = size, CornerRadius = new CornerRadius(size / 4.5), Padding = new Thickness(size / 8),
                Background = new SolidColorBrush(Windows.UI.Color.FromArgb(255, 246, 247, 249)),
                VerticalAlignment = VerticalAlignment.Center,
            };
            if (Has(name))
            {
                if (!_cache.TryGetValue(name, out var bmp))
                    _cache[name] = bmp = new BitmapImage(new Uri(Path.Combine(Dir, name + ".png"))) { DecodePixelWidth = 96 };
                tile.Child = new Image { Source = bmp, Stretch = Stretch.Uniform };
            }
            else
            {
                tile.Child = new TextBlock
                {
                    Text = name.Length > 0 ? name.Substring(0, 1).ToUpperInvariant() : "?", FontWeight = Microsoft.UI.Text.FontWeights.SemiBold,
                    FontSize = size * 0.45, Foreground = new SolidColorBrush(Windows.UI.Color.FromArgb(255, 60, 64, 72)),
                    HorizontalAlignment = HorizontalAlignment.Center, VerticalAlignment = VerticalAlignment.Center,
                };
            }
            return tile;
        }
    }
}
