package main

// nautik.go – the link that brings the cluster into the Nautik app.

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/clientcmd/api"
	"rsc.io/qr"

	"github.com/MarcelSchindel/proxkube/internal/nautik"
)

// nautikLink is an address in the tailnet that hands the access to Nautik.
type nautikLink struct {
	url     string
	pairing *nautik.ClusterPairing
}

// makeNautikLink makes a kubeconfig that works over Tailscale and offers it at
// a short address in the tailnet.
func makeNautikLink(cfg runtimeConfig) (nautikLink, error) {
	fail := func(what string, err error) (nautikLink, error) { return nautikLink{}, fmt.Errorf("%s: %w", what, err) }
	cfgAPI, err := clientcmd.LoadFromFile(cfg.KubeconfigPath)
	if err != nil {
		return fail("kubeconfig", err)
	}
	ctx := cfgAPI.CurrentContext
	if cfgAPI.Contexts[ctx] == nil {
		return fail("kubeconfig", fmt.Errorf("context %q not found", ctx))
	}

	// Rewrite API server URL to a Tailnet MagicDNS hostname so the kubeconfig
	// Nautik imports is reachable from the iPhone. kubeadm kubeconfigs point
	// at a LAN-internal control-plane IP (e.g. 10.10.10.198:6443), which times
	// out over cellular. proxkube provisions a persistent LoadBalancer Service
	// `proxkube-k8s-api` that the Tailscale Operator exposes on the tailnet,
	// with manual Endpoints forwarding to the real apiserver IP.
	currentCluster := cfgAPI.Contexts[ctx].Cluster
	clusterInfo := cfgAPI.Clusters[currentCluster]
	if clusterInfo == nil {
		return nautikLink{}, fmt.Errorf("cluster %q not found in kubeconfig", currentCluster)
	}
	serverURL, perr := url.Parse(clusterInfo.Server)
	if perr != nil {
		return nautikLink{}, fmt.Errorf("parse server URL %q: %w", clusterInfo.Server, perr)
	}
	backendHost, backendPortStr, serr := net.SplitHostPort(serverURL.Host)
	if serr != nil {
		backendHost = serverURL.Host
		backendPortStr = "443"
	}
	backendPort, _ := strconv.Atoi(backendPortStr)
	if backendPort == 0 {
		backendPort = 443
	}
	k8sClient, kerr := newKubernetesClient(cfg)
	if kerr != nil {
		return fail("kubernetes client", kerr)
	}
	apiCtx, cancelAPI := context.WithTimeout(context.Background(), nautik.TailnetReadyTimeout+15*time.Second)
	defer cancelAPI()
	apiHost, aerr := nautik.EnsureAPITailnetService(apiCtx, k8sClient, cfg, backendHost, int32(backendPort))
	if aerr != nil {
		return fail("expose API on tailnet", aerr)
	}
	clusterInfo.Server = fmt.Sprintf("https://%s:%d", apiHost, nautik.APITailnetPort)
	// Drop the original cluster CA: with InsecureSkipTLSVerify the CA is
	// unused for the TLS handshake (Nautik connects to the Tailscale
	// hostname whose SAN won't match the apiserver cert anyway), and
	// removing it shrinks the deeplink by ~1.8 KB — staying well below
	// any iOS URL-scheme size limits. Bearer-token auth is self-contained
	// and does not need the CA.
	clusterInfo.CertificateAuthority = ""
	clusterInfo.CertificateAuthorityData = nil
	clusterInfo.InsecureSkipTLSVerify = true

	if err := api.MinifyConfig(cfgAPI); err != nil {
		return fail("minify kubeconfig", err)
	}

	// Replace the kubeadm cluster-admin client cert/key auth with a
	// long-lived ServiceAccount bearer token. Nautik's auto-import URL
	// handler (per the developer's own list of supported schemes) covers
	// Bearer Token cleanly; cert+key auth via deeplink appears not to be
	// supported in the current app build. The token grants cluster-admin
	// (ClusterRoleBinding created on demand) so capabilities match the
	// previous cert-based flow exactly.
	saCtx, cancelSA := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancelSA()
	token, terr := nautik.EnsureNautikServiceAccountToken(saCtx, k8sClient)
	if terr != nil {
		return fail("provision SA token", terr)
	}
	curCtx := cfgAPI.Contexts[cfgAPI.CurrentContext]
	if curCtx == nil {
		return nautikLink{}, fmt.Errorf("no current context after minify")
	}
	authInfo := api.NewAuthInfo()
	authInfo.Token = token
	cfgAPI.AuthInfos = map[string]*api.AuthInfo{curCtx.AuthInfo: authInfo}

	yamlBytes, err := clientcmd.Write(*cfgAPI)
	if err != nil {
		return fail("serialize kubeconfig", err)
	}

	// Nautik's URL handler currently accepts only standard base64 ('+' / '/');
	// URL-safe base64 ('-' / '_') is rejected outright (per Nautik dev).
	// Only '+' and '/' need percent-escaping (browsers/iOS query parsers
	// otherwise turn '+' into a space). The '=' padding must stay raw —
	// url.QueryEscape would also escape it to '%3D', which Nautik does not
	// percent-decode, causing a silent decode failure inside the app.
	b64 := base64.StdEncoding.EncodeToString(yamlBytes)
	escaped := strings.NewReplacer("+", "%2B", "/", "%2F").Replace(b64)
	deeplink := "nautik://import?kubeconfig=" + escaped

	pairing, err := nautik.StartClusterPairing(cfg, yamlBytes, deeplink)
	if err != nil {
		return fail("pairing", err)
	}
	return nautikLink{url: pairing.ShortURL, pairing: pairing}, nil
}

// nautikHelp says what to do about the errors that can be expected.
func nautikHelp(err error) string {
	var tag *nautik.TagNotPermittedError
	switch {
	case errors.Is(err, nautik.ErrNoTailscaleOperator):
		return "This needs the add-on Tailscale: Apps → Add-ons → Tailscale."
	case errors.As(err, &tag):
		return err.Error() + "\n\nAllow the tag in the access rules of Tailscale: https://login.tailscale.com/admin/acls"
	}
	return err.Error()
}

// renderQRHalfBlocks emits the QR as inverted unicode half-blocks so an iPhone
// camera on a dark terminal reads it as a standard QR (phones auto-invert).
// A 2-module white quiet zone is drawn around the code. 1 char encodes a
// 1×2 module slice — modules render as squares (cell aspect ~1:2).
func renderQRHalfBlocks(code *qr.Code) []string {
	size := code.Size
	quiet := 2
	total := size + 2*quiet

	isSet := func(x, y int) bool {
		if x < quiet || y < quiet || x >= size+quiet || y >= size+quiet {
			return false
		}
		return code.Black(x-quiet, y-quiet)
	}

	var lines []string
	for y := 0; y < total; y += 2 {
		var row strings.Builder
		for x := 0; x < total; x++ {
			top := isSet(x, y)
			bot := false
			if y+1 < total {
				bot = isSet(x, y+1)
			}
			switch {
			case !top && !bot:
				row.WriteString("█")
			case !top && bot:
				row.WriteString("▀")
			case top && !bot:
				row.WriteString("▄")
			default:
				row.WriteString(" ")
			}
		}
		lines = append(lines, row.String())
	}
	return lines
}
