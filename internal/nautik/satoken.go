package nautik

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// SAName is the ServiceAccount name proxkube creates for Nautik pairings.
// It carries cluster-admin via a ClusterRoleBinding of the same name.
const (
	SAName            = "proxkube-nautik"
	SANamespace       = "default"
	SATokenSecretName = "proxkube-nautik-token"
	SAReadyTimeout    = 30 * time.Second
)

// EnsureNautikServiceAccountToken creates (idempotently) a ServiceAccount, a
// ClusterRoleBinding mapping it to cluster-admin, and a Secret of type
// kubernetes.io/service-account-token attached to the SA. Returns the bearer
// token from that Secret once the kube-controller-manager populates it.
//
// We use the legacy long-lived SA token Secret rather than TokenRequest because
// the imported kubeconfig must work indefinitely from the user's phone. A
// TokenRequest token is bound to a TTL (typically 1h–1y).
func EnsureNautikServiceAccountToken(ctx context.Context, client *kubernetes.Clientset) (string, error) {
	if err := ensureSA(ctx, client); err != nil {
		return "", err
	}
	if err := ensureCRB(ctx, client); err != nil {
		return "", err
	}
	if err := ensureTokenSecret(ctx, client); err != nil {
		return "", err
	}
	return waitForToken(ctx, client)
}

func ensureSA(ctx context.Context, client *kubernetes.Clientset) error {
	sa := &corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{
			Name:      SAName,
			Namespace: SANamespace,
			Labels:    map[string]string{"app.kubernetes.io/managed-by": "proxkube"},
		},
	}
	_, err := client.CoreV1().ServiceAccounts(SANamespace).Create(ctx, sa, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("create serviceaccount: %w", err)
	}
	return nil
}

func ensureCRB(ctx context.Context, client *kubernetes.Clientset) error {
	crb := &rbacv1.ClusterRoleBinding{
		ObjectMeta: metav1.ObjectMeta{
			Name:   SAName,
			Labels: map[string]string{"app.kubernetes.io/managed-by": "proxkube"},
		},
		RoleRef: rbacv1.RoleRef{
			APIGroup: "rbac.authorization.k8s.io",
			Kind:     "ClusterRole",
			Name:     "cluster-admin",
		},
		Subjects: []rbacv1.Subject{{
			Kind:      "ServiceAccount",
			Name:      SAName,
			Namespace: SANamespace,
		}},
	}
	_, err := client.RbacV1().ClusterRoleBindings().Create(ctx, crb, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("create clusterrolebinding: %w", err)
	}
	return nil
}

func ensureTokenSecret(ctx context.Context, client *kubernetes.Clientset) error {
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      SATokenSecretName,
			Namespace: SANamespace,
			Annotations: map[string]string{
				"kubernetes.io/service-account.name": SAName,
			},
			Labels: map[string]string{"app.kubernetes.io/managed-by": "proxkube"},
		},
		Type: corev1.SecretTypeServiceAccountToken,
	}
	_, err := client.CoreV1().Secrets(SANamespace).Create(ctx, secret, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("create token secret: %w", err)
	}
	return nil
}

// waitForToken polls the Secret until kube-controller-manager populates the
// `token` field. Times out per the SAReadyTimeout constant.
func waitForToken(ctx context.Context, client *kubernetes.Clientset) (string, error) {
	deadline := time.Now().Add(SAReadyTimeout)
	for time.Now().Before(deadline) {
		s, err := client.CoreV1().Secrets(SANamespace).Get(ctx, SATokenSecretName, metav1.GetOptions{})
		if err == nil {
			if tok, ok := s.Data["token"]; ok && len(tok) > 0 {
				return string(tok), nil
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	return "", fmt.Errorf("timed out waiting for SA token to be populated in secret %s/%s", SANamespace, SATokenSecretName)
}
