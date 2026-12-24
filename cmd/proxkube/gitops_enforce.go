package main

import "fmt"

func isGitopsEnforced(cfg runtimeConfig) bool {
	return envBool(cfg, "GITOPS_ENFORCE", false)
}

func blockIfGitopsEnforced(cfg runtimeConfig, action, addon string) error {
	if !isGitopsEnforced(cfg) {
		return nil
	}
	return fmt.Errorf("blocked by GITOPS_ENFORCE=true: addon %s %s is disabled in GitOps mode — commit changes to Git and run 'gitops sync'", action, addon)
}

// checkGitopsEnforcePrereqs verifies that Gitea and ArgoCD are installed
// before allowing GitOps enforce mode to be activated. Returns an error with
// a human-readable message if prerequisites are not met.
func checkGitopsEnforcePrereqs(cfg runtimeConfig) error {
	rows, err := fetchAddonStatus(cfg)
	if err != nil {
		// Can't reach cluster — block enabling to avoid locking out the user.
		return fmt.Errorf("cannot verify prerequisites: %w\nEnsure the cluster is reachable before enabling GitOps mode", err)
	}
	installed := map[string]bool{}
	for _, r := range rows {
		if r.Status == "installed" {
			installed[r.Name] = true
		}
	}
	var missing []string
	if !installed["gitea"] {
		missing = append(missing, "gitea")
	}
	if !installed["argocd"] {
		missing = append(missing, "argocd")
	}
	if len(missing) > 0 {
		msg := "GitOps mode requires Gitea (single source of truth) and ArgoCD (reconciler).\n"
		msg += "Not yet installed: "
		for i, m := range missing {
			if i > 0 {
				msg += ", "
			}
			msg += m
		}
		msg += "\nInstall them first: proxkube addon install gitea  &&  proxkube addon install argocd"
		return fmt.Errorf("%s", msg)
	}
	return nil
}
