using Microsoft.UI.Xaml.Controls;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>GitOps mit Gitea + ArgoCD.</summary>
    public sealed class GitOpsPage : ActionPage
    {
        readonly ComboBox _sync = Ui.Combo("Bestehende Werte im Repo", new[] { "behalten (preserve)", "überschreiben (force)" }, 0, 240);

        public GitOpsPage() : base("GitOps", "Gitea + ArgoCD: Cluster-Zustand aus Git, Sync-Verlauf, Rollback und Enforce-Modus.")
        {
            Add(Ui.Card("Status", "Repo, ArgoCD-Anwendungen und Sync-Zustand.",
                Act("GitOps-Status", "", () => Run("GitOps-Status", "gitops status", refreshAfter: false), true)));

            Add(Ui.Card("Einrichten",
                "Legt das Repo in Gitea an, schreibt die Add-on-Werte hinein und verbindet ArgoCD (App-of-Apps). Voraussetzung: Add-ons gitea und argocd.",
                _sync,
                Ui.Row(3,
                    Act("Nur prüfen", "", () => Run("GitOps prüfen", "gitops setup --report-only", refreshAfter: false)),
                    Act("Einrichten …", "", Setup))));

            Add(Ui.Card("Sync-Verlauf, Rollback, Werte-Editor",
                "Die interaktiven GitOps-Werkzeuge laufen im proxkube-Menü (Menü → GitOps).",
                Ui.Btn("proxkube-Menü öffnen (Terminal)", "", (_, _) => { if (AppState.EnsureReady()) Pk.OpenTui(); })));

            Add(Ui.Card("Enforce-Modus",
                "Mit GITOPS_ENFORCE=\"true\" in der Konfiguration sind Add-on-Änderungen nur noch über Git möglich.",
                Ui.Btn("Konfiguration öffnen", "", (_, _) => AppState.Window?.Navigate("config"))));
        }

        async void Setup()
        {
            var mode = _sync.SelectedIndex == 1 ? "force" : "preserve";
            if (!await Confirm("GitOps einrichten",
                    mode == "force" ? "GitOps einrichten und vorhandene Werte im Repo mit dem Cluster-Stand überschreiben?" : "GitOps einrichten?",
                    "Einrichten")) return;
            RunSteps("GitOps einrichten", new List<Step> { Pk.JobStep("GitOps einrichten", "gitops", $"gitops setup --sync-mode {mode}") });
        }
    }
}
