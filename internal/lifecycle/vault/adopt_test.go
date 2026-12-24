package vault

import (
	"context"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

const initJSON = `{"unseal_keys_b64":["k1","k2","k3","k4","k5"],"unseal_keys_hex":[],"root_token":"hvs.root"}`

func TestEnsureKeysSecretAdoptsInitKeys(t *testing.T) {
	client := fake.NewSimpleClientset(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: InitSecretName, Namespace: Namespace},
		Data:       map[string][]byte{"init.json": []byte(initJSON)},
	})
	ctx := context.Background()
	if err := ensureKeysSecret(ctx, client, core.Config{}); err != nil {
		t.Fatalf("ensureKeysSecret: %v", err)
	}
	sec, err := client.CoreV1().Secrets(Namespace).Get(ctx, UnsealSecretName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("unseal secret not created: %v", err)
	}
	if sec.StringData["unseal-key-3"] != "k3" || sec.StringData["root-token"] != "hvs.root" {
		t.Errorf("unexpected secret data: %v", sec.StringData)
	}
}

func TestEnsureKeysSecretMissingBoth(t *testing.T) {
	if err := ensureKeysSecret(context.Background(), fake.NewSimpleClientset(), core.Config{}); err == nil {
		t.Fatal("expected error when no keys secret exists")
	}
}

func TestParseInitJSONRejectsTooFewKeys(t *testing.T) {
	if _, err := ParseInitJSON([]byte(`{"unseal_keys_b64":["a"]}`)); err == nil {
		t.Fatal("expected error for a single key")
	}
}
