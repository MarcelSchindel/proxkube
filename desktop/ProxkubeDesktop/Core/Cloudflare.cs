using System.Net.Http;
using System.Net.Http.Headers;
using System.Text.Json;

namespace ProxkubeDesktop.Core
{
    /// <summary>Cloudflare: Token prüfen und die Domains lesen, die er sieht.</summary>
    public static class Cloudflare
    {
        /// <summary>Seite zum Erstellen eines Tokens, die nötigen Rechte sind vorausgefüllt (DNS bearbeiten, Zone lesen).</summary>
        public const string TokenUrl =
            "https://dash.cloudflare.com/profile/api-tokens?name=proxkube" +
            "&permissionGroupKeys=%5B%7B%22key%22%3A%22dns%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22zone%22%2C%22type%22%3A%22read%22%7D%5D";

        public static async Task<List<string>> Zones(string token)
        {
            using var http = new HttpClient { Timeout = TimeSpan.FromSeconds(20) };
            http.DefaultRequestHeaders.Authorization = new AuthenticationHeaderValue("Bearer", token);
            using var verify = JsonDocument.Parse(await http.GetStringAsync("https://api.cloudflare.com/client/v4/user/tokens/verify"));
            if (!verify.RootElement.GetProperty("success").GetBoolean()) throw new InvalidOperationException("Token ungültig");
            using var zones = JsonDocument.Parse(await http.GetStringAsync("https://api.cloudflare.com/client/v4/zones?per_page=50"));
            return zones.RootElement.GetProperty("result").EnumerateArray().Select(z => z.GetProperty("name").GetString() ?? "").Where(z => z.Length > 0).ToList();
        }
    }
}
