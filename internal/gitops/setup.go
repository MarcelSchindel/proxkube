package gitops

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

const (
	gitopsOrg         = "proxkube"
	giteaInternalBase = "http://gitea-http.gitea.svc.cluster.local:3000"
)

// RunSetup is the top-level entry point for `proxkube gitops setup`.
func RunSetup(cfg core.Config, cfgPath string, opts SetupOptions, deps *Deps, checkPrereqs func(cfg core.Config) error, newK8sClient func(cfg core.Config) (*kubernetes.Clientset, error)) error {
	fmt.Println("GitOps Bootstrap")
	fmt.Printf("- Sync mode: %s (report-only=%t)\n", opts.SyncMode, opts.ReportOnly)

	client, err := newK8sClient(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	if _, err := client.CoreV1().Namespaces().Get(ctx, "argocd", metav1.GetOptions{}); err != nil {
		return fmt.Errorf("argocd namespace not reachable: %w", err)
	}
	if _, err := client.CoreV1().Namespaces().Get(ctx, "gitea", metav1.GetOptions{}); err != nil {
		return fmt.Errorf("gitea namespace not reachable: %w", err)
	}
	fmt.Println("- Kubernetes connectivity OK (argocd/gitea reachable)")

	adminPass, err := resolveGiteaAdminPassword(ctx, cfg, client)
	if err != nil {
		return err
	}
	debug := cfg.EnvBool("GITOPS_DEBUG", false)

	gc, giteaURL, giteaUser, err := ResolveGiteaAuth(cfg, client, adminPass, debug, deps)
	if err != nil {
		return err
	}
	fmt.Printf("- Gitea auth OK via %s\n", giteaURL)

	PersistGiteaToken(ctx, client, gc, giteaURL)

	if err := gc.EnsureOrg(gitopsOrg); err != nil {
		return err
	}
	fmt.Println("- Gitea org ensured:", gitopsOrg)

	installed, err := InstalledAddonsNative(ctx, client, deps)
	if err != nil {
		return err
	}
	if len(installed) == 0 {
		fmt.Println("No installed addons detected; only org bootstrap completed.")
		return nil
	}
	sort.Strings(installed)
	installed = FilterGitopsInstalledAddons(installed)
	fmt.Printf("- Installed addons detected: %d\n", len(installed))

	repos, stats, err := syncAddonRepos(ctx, cfg, client, gc, installed, opts, deps)
	if err != nil {
		return err
	}
	fmt.Println("- Gitea addon repos synchronized")
	fmt.Printf("- Sync report: created=%d updated=%d skipped=%d unchanged=%d\n", stats.Created, stats.Updated, stats.Skipped, stats.Unchanged)
	if opts.ReportOnly {
		fmt.Println("- Report-only mode: skipped Argo updates and config changes")
		fmt.Println("GitOps bootstrap report complete (no changes applied).")
		return nil
	}

	if err := ApplyArgoResources(ctx, cfg, client, repos, installed, gc, giteaURL, giteaUser, debug, deps); err != nil {
		return err
	}
	EnsureTraefikInternal(cfg, deps)

	if !opts.NoEnforcePrompt {
		if err := ConfigureEnforcePreference(cfg, cfgPath, checkPrereqs); err != nil {
			return err
		}
	}

	fmt.Println("GitOps bootstrap done (native Go).")
	return nil
}

// resolveGiteaAdminPassword looks for the Gitea admin password in the .env,
// the gitea-admin-secret and finally the Helm release values.
func resolveGiteaAdminPassword(ctx context.Context, cfg core.Config, client *kubernetes.Clientset) (string, error) {
	adminPass := strings.TrimSpace(cfg.EnvString("GITEA_ADMIN_PASSWORD"))
	if adminPass == "" {
		adminPass = strings.TrimSpace(cfg.EnvString("GITEA_ADMIN_PASSWORD_OUT"))
	}
	if adminPass == "" {
		if sec, err := client.CoreV1().Secrets("gitea").Get(ctx, "gitea-admin-secret", metav1.GetOptions{}); err == nil {
			if pw := strings.TrimSpace(string(sec.Data["password"])); pw != "" {
				adminPass = pw
				fmt.Println("- Gitea admin password recovered from gitea/gitea-admin-secret")
			}
		} else if !apierrors.IsNotFound(err) {
			return "", fmt.Errorf("read gitea-admin-secret: %w", err)
		}
	}
	if adminPass == "" {
		if pw := strings.TrimSpace(giteaPasswordFromHelmRelease(cfg)); pw != "" {
			adminPass = pw
			fmt.Println("- Gitea admin password recovered from Helm release values")
		}
	}
	if adminPass == "" {
		return "", fmt.Errorf("GITEA_ADMIN_PASSWORD missing — not in .env, no gitea/gitea-admin-secret, no helm release values")
	}
	return adminPass, nil
}

// ApplyArgoResources applies Argo CD repo secrets and Applications after a sync.
func ApplyArgoResources(ctx context.Context, cfg core.Config, client *kubernetes.Clientset, repos, installed []string, gc *GiteaClient, giteaURL, giteaUser string, debug bool, deps *Deps) error {
	repoBase := giteaInternalBase + "/" + gitopsOrg
	if strings.EqualFold(strings.TrimSpace(cfg.EnvString("GITOPS_ARGO_GIT_URL_MODE")), "public") {
		repoBase = strings.TrimRight(giteaURL, "/") + "/" + gitopsOrg
	}
	secretUser := strings.TrimSpace(gc.Login)
	if secretUser == "" {
		secretUser = giteaUser
	}
	dbgPrintf(debug, "selected gitea endpoint=%s secretUser=%s", giteaURL, secretUser)
	if err := ApplyArgoRepoSecrets(ctx, repos, repoBase, secretUser, gc.Token, client); err != nil {
		return err
	}
	fmt.Println("- Argo repository secrets refreshed")
	if err := ApplyArgoApps(ctx, cfg, client, installed, repoBase, deps); err != nil {
		return err
	}
	fmt.Println("- Argo applications applied/updated")
	return nil
}

// EnsureTraefikInternal redeploys the traefik-internal IngressClass when needed.
func EnsureTraefikInternal(cfg core.Config, deps *Deps) {
	if !deps.AnyAddonUsesTailnet(cfg) {
		return
	}
	fmt.Println("- Ensuring traefik-internal (tailnet gateway) is deployed…")
	if err := deps.DeployTraefikInternal(cfg); err != nil {
		fmt.Printf("  warn: traefik-internal: %v\n", err)
	} else {
		fmt.Println("- traefik-internal IngressClass + tailnet LoadBalancer ready")
	}
}

// ResolveGiteaAuth tries all endpoint candidates and returns an authenticated GiteaClient.
func ResolveGiteaAuth(cfg core.Config, client *kubernetes.Clientset, adminPass string, debug bool, deps *Deps) (*GiteaClient, string, string, error) {
	adminUsers := deriveGiteaAdminUserCandidates(context.Background(), cfg, client)
	preconfiguredToken := FirstNonEmptyEnv(cfg,
		"GITOPS_GITEA_TOKEN",
		"GITEA_API_TOKEN",
		"GITEA_TOKEN",
		"GITOPS_TOKEN",
	)
	dbgPrintf(debug, "gitops setup debug enabled")
	dbgPrintf(debug, "gitea admin users candidates: %v", adminUsers)
	dbgPrintf(debug, "using preconfigured token: %t", strings.TrimSpace(preconfiguredToken) != "")

	candidates := deriveGiteaAPIBases(cfg)
	dbgPrintf(debug, "gitea endpoint candidates: %v", candidates)
	fmt.Printf("- Resolving Gitea auth (%d endpoint candidate(s))\n", len(candidates))

	var gc *GiteaClient
	var tokenErr error
	var endpointErrs []string
	giteaURL := ""
	giteaUser := ""

	if strings.TrimSpace(preconfiguredToken) != "" {
		gc, giteaURL, giteaUser, endpointErrs, tokenErr = resolveGiteaAuthWithToken(cfg, client, candidates, preconfiguredToken, debug, deps)
	} else {
		gc, giteaURL, giteaUser, endpointErrs, tokenErr = resolveGiteaAuthWithBasic(cfg, client, candidates, adminUsers, adminPass, debug, deps)
	}
	if tokenErr != nil {
		return nil, "", "", fmt.Errorf("gitea token creation failed for all endpoints:\n- %s", strings.Join(endpointErrs, "\n- "))
	}
	if gc == nil {
		return nil, "", "", fmt.Errorf("failed to initialize gitea client")
	}
	gc.BaseURL = strings.TrimRight(giteaURL, "/")
	gc.HTTP = &http.Client{Timeout: HTTPClientGiteaTimeout}
	gc.Kube = client
	return gc, giteaURL, giteaUser, nil
}

func resolveGiteaAuthWithToken(cfg core.Config, client *kubernetes.Clientset, candidates []string, token string, debug bool, deps *Deps) (*GiteaClient, string, string, []string, error) {
	var gc *GiteaClient
	var tokenErr error
	var endpointErrs []string
	giteaURL := ""
	giteaUser := ""
	for _, candidate := range candidates {
		gc = &GiteaClient{
			BaseURL: strings.TrimRight(candidate, "/"),
			HTTP:    &http.Client{Timeout: HTTPClientGiteaTimeout},
			Kube:    client,
			Cfg:     cfg,
			Token:   strings.TrimSpace(token),
			Debug:   debug,
			deps:    deps,
		}
		dbgPrintf(debug, "trying endpoint with token auth: %s", candidate)
		tokenErr = gc.ResolveLoginWithToken()
		if tokenErr == nil {
			giteaURL = candidate
			giteaUser = strings.TrimSpace(gc.Login)
			dbgPrintf(debug, "token auth succeeded on %s as login=%s", candidate, giteaUser)
			break
		}
		dbgPrintf(debug, "token auth failed on %s: %v", candidate, tokenErr)
		endpointErrs = append(endpointErrs, fmt.Sprintf("token, %s -> %v", candidate, tokenErr))
	}
	return gc, giteaURL, giteaUser, endpointErrs, tokenErr
}

func resolveGiteaAuthWithBasic(cfg core.Config, client *kubernetes.Clientset, candidates, adminUsers []string, adminPass string, debug bool, deps *Deps) (*GiteaClient, string, string, []string, error) {
	var gc *GiteaClient
	var tokenErr error
	var endpointErrs []string
	giteaURL := ""
	giteaUser := ""
	for _, adminUser := range adminUsers {
		for _, candidate := range candidates {
			gc = &GiteaClient{
				BaseURL: strings.TrimRight(candidate, "/"),
				HTTP:    &http.Client{Timeout: HTTPClientGiteaTimeout},
				Kube:    client,
				Cfg:     cfg,
				Debug:   debug,
				deps:    deps,
			}
			dbgPrintf(debug, "trying endpoint with basic user=%s: %s", adminUser, candidate)
			tokenErr = gc.EnsureToken(adminUser, adminPass)
			if tokenErr == nil {
				giteaURL = candidate
				giteaUser = adminUser
				dbgPrintf(debug, "basic auth token creation succeeded on %s as user=%s", candidate, adminUser)
				break
			}
			dbgPrintf(debug, "basic auth token creation failed on %s user=%s: %v", candidate, adminUser, tokenErr)
			endpointErrs = append(endpointErrs, fmt.Sprintf("user=%s, %s -> %v", adminUser, candidate, tokenErr))
		}
		if tokenErr == nil {
			break
		}
	}
	return gc, giteaURL, giteaUser, endpointErrs, tokenErr
}

// PersistGiteaToken upserts the gitea token into a k8s Secret.
func PersistGiteaToken(ctx context.Context, client *kubernetes.Clientset, gc *GiteaClient, giteaURL string) {
	if gc.Token == "" {
		return
	}
	tokenSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "proxkube-gitops-token",
			Namespace: "gitea",
			Labels:    map[string]string{"app.kubernetes.io/managed-by": "proxkube-gitops"},
		},
		StringData: map[string]string{
			"token": gc.Token,
			"login": gc.Login,
			"url":   giteaURL,
		},
	}
	_, getErr := client.CoreV1().Secrets("gitea").Get(ctx, "proxkube-gitops-token", metav1.GetOptions{})
	if apierrors.IsNotFound(getErr) {
		_, _ = client.CoreV1().Secrets("gitea").Create(ctx, tokenSecret, metav1.CreateOptions{})
	} else if getErr == nil {
		_, _ = client.CoreV1().Secrets("gitea").Update(ctx, tokenSecret, metav1.UpdateOptions{})
	}
	fmt.Println("- Gitea token persisted in k8s secret gitea/proxkube-gitops-token")
}

// syncAddonRepos ensures each addon has a Gitea repo and syncs its content.
func syncAddonRepos(ctx context.Context, cfg core.Config, client *kubernetes.Clientset, gc *GiteaClient, installed []string, opts SetupOptions, deps *Deps) ([]string, *RepoSyncStats, error) {
	var repos []string
	stats := &RepoSyncStats{}
	for _, addon := range installed {
		repo := "addon-" + addon
		fmt.Printf("  · syncing %s ...\n", addon)
		if err := gc.EnsureRepo(gitopsOrg, repo); err != nil {
			return nil, nil, err
		}
		if err := SyncAddonRepoContent(ctx, cfg, client, gc, addon, repo, opts, stats, deps); err != nil {
			return nil, nil, err
		}
		repos = append(repos, repo)
	}
	return repos, stats, nil
}

// ConnectGiteaClient builds an authenticated GiteaClient from a persisted token.
func ConnectGiteaClient(cfg core.Config, deps *Deps, newK8sClient func(cfg core.Config) (*kubernetes.Clientset, error)) (*GiteaClient, error) {
	k8s, err := newK8sClient(cfg)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	token, giteaURL, login := "", "", ""
	sec, err := k8s.CoreV1().Secrets("gitea").Get(ctx, "proxkube-gitops-token", metav1.GetOptions{})
	if err == nil {
		token = strings.TrimSpace(string(sec.Data["token"]))
		giteaURL = strings.TrimSpace(string(sec.Data["url"]))
		login = strings.TrimSpace(string(sec.Data["login"]))
	}

	if token == "" {
		token = FirstNonEmptyEnv(cfg, "GITOPS_GITEA_TOKEN", "GITEA_API_TOKEN", "GITEA_TOKEN", "GITOPS_TOKEN")
	}
	if token == "" {
		return nil, fmt.Errorf("no Gitea token (run 'GitOps Setup' first or set GITEA_API_TOKEN in config)")
	}

	candidates := deriveGiteaAPIBases(cfg)
	if giteaURL == "" && len(candidates) > 0 {
		giteaURL = candidates[0]
	}
	if giteaURL == "" {
		return nil, fmt.Errorf("cannot determine Gitea URL")
	}

	gc := &GiteaClient{
		BaseURL: strings.TrimRight(giteaURL, "/"),
		HTTP:    &http.Client{Timeout: 4 * time.Second},
		Token:   token,
		Login:   login,
		Kube:    k8s,
		Cfg:     cfg,
		deps:    deps,
	}

	probeAll := append([]string{giteaURL}, candidates...)
	found := false
	for _, candidate := range probeAll {
		gc.BaseURL = strings.TrimRight(candidate, "/")
		if err := gc.ResolveLoginWithToken(); err == nil {
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("gitea unreachable — check GITEA_URL or run 'GitOps Setup' to refresh")
	}
	gc.HTTP = &http.Client{Timeout: HTTPClientGiteaTimeout}
	return gc, nil
}

// OnboardAddon onboards a single addon into GitOps after installation.
func OnboardAddon(cfg core.Config, addon string, deps *Deps, newK8sClient func(cfg core.Config) (*kubernetes.Clientset, error)) error {
	gc, err := ConnectGiteaClient(cfg, deps, newK8sClient)
	if err != nil {
		return fmt.Errorf("gitops onboard: gitea: %w", err)
	}
	k8s, err := newK8sClient(cfg)
	if err != nil {
		return fmt.Errorf("gitops onboard: k8s: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	repo := "addon-" + addon
	if err := gc.EnsureOrg(gitopsOrg); err != nil {
		return fmt.Errorf("gitops onboard: org: %w", err)
	}
	if err := gc.EnsureRepo(gitopsOrg, repo); err != nil {
		return fmt.Errorf("gitops onboard: repo: %w", err)
	}

	opts := SetupOptions{SyncMode: "force", ReportOnly: false, NoEnforcePrompt: true}
	stats := &RepoSyncStats{}
	if err := SyncAddonRepoContent(ctx, cfg, k8s, gc, addon, repo, opts, stats, deps); err != nil {
		return fmt.Errorf("gitops onboard: push values: %w", err)
	}

	repoBase := gc.BaseURL + "/" + gitopsOrg
	if err := ApplyArgoRepoSecrets(ctx, []string{repo}, repoBase, gc.Login, gc.Token, k8s); err != nil {
		return fmt.Errorf("gitops onboard: argocd repo secret: %w", err)
	}
	if err := ApplyArgoApps(ctx, cfg, k8s, []string{addon}, repoBase, deps); err != nil {
		return fmt.Errorf("gitops onboard: argocd app: %w", err)
	}
	fmt.Printf("  gitops: %s onboarded → Gitea repo + ArgoCD app ready\n", addon)
	return nil
}

// FetchAddonValuesFromGitea fetches the values.yaml for a Helm addon from Gitea.
func FetchAddonValuesFromGitea(cfg core.Config, addon string, deps *Deps, newK8sClient func(cfg core.Config) (*kubernetes.Clientset, error)) (content, sha string, err error) {
	gc, err := ConnectGiteaClient(cfg, deps, newK8sClient)
	if err != nil {
		return "", "", err
	}
	repo := "addon-" + addon
	resp, err := gc.Request("GET", "/api/v1/repos/"+gitopsOrg+"/"+repo+"/contents/values.yaml", nil, "", "")
	if err != nil {
		return "", "", fmt.Errorf("fetch values.yaml: %w", err)
	}
	content = DecodeGiteaContent(resp["content"])
	sha = strings.TrimSpace(resp["sha"])
	return content, sha, nil
}

// MaybeGitopsOnboard onboards the addon into GitOps when GITOPS_ENFORCE=true.
// Errors are printed as warnings and never block the install.
func MaybeGitopsOnboard(cfg core.Config, addon string, deps *Deps, newK8sClient func(cfg core.Config) (*kubernetes.Clientset, error)) {
	if !cfg.EnvBool("GITOPS_ENFORCE", false) {
		return
	}
	// Skip bootstrap addons — they are always imperative.
	if deps.IsBootstrapAddon != nil && deps.IsBootstrapAddon(addon) {
		return
	}
	fmt.Printf("  gitops: onboarding %s (GITOPS_ENFORCE=true)…\n", addon)
	if err := OnboardAddon(cfg, addon, deps, newK8sClient); err != nil {
		fmt.Printf("  gitops: warn: onboard %s: %v\n", addon, err)
	}
}

// CommitAddonValuesToGitea commits updated values.yaml back to Gitea.
// content must be the raw YAML string; sha is the current file SHA from Gitea.
func CommitAddonValuesToGitea(cfg core.Config, addon, content, sha string, deps *Deps, newK8sClient func(cfg core.Config) (*kubernetes.Clientset, error)) error {
	gc, err := ConnectGiteaClient(cfg, deps, newK8sClient)
	if err != nil {
		return err
	}
	repo := "addon-" + addon
	// base64-encode via gitea.go's helper (same package, shares encoding/base64 import).
	body := map[string]any{
		"message": "update: values.yaml via proxkube TUI",
		"content": giteaBase64Encode(content),
		"sha":     sha,
	}
	_, err = gc.Request("PUT", "/api/v1/repos/"+gitopsOrg+"/"+repo+"/contents/values.yaml", body, "", "")
	return err
}
