package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func testCertPEM(t *testing.T, cn string, notAfter time.Time) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: cn}, DNSNames: []string{cn},
		NotBefore: notAfter.Add(-90 * 24 * time.Hour), NotAfter: notAfter}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func TestTLSSecretExpiry(t *testing.T) {
	now := time.Date(2026, 10, 22, 12, 0, 0, 0, time.UTC)
	secrets := []corev1.Secret{
		{ObjectMeta: metav1.ObjectMeta{Namespace: "a", Name: "later"}, Data: map[string][]byte{"tls.crt": testCertPEM(t, "later.example.com", now.Add(60*24*time.Hour))}},
		{ObjectMeta: metav1.ObjectMeta{Namespace: "b", Name: "soon"}, Data: map[string][]byte{"tls.crt": testCertPEM(t, "soon.example.com", now.Add(10*24*time.Hour+time.Hour))}},
		{ObjectMeta: metav1.ObjectMeta{Namespace: "c", Name: "broken"}, Data: map[string][]byte{"tls.crt": []byte("nope")}},
	}
	got := tlsSecretExpiry(secrets, now)
	if len(got) != 2 {
		t.Fatalf("want 2 entries (broken skipped), got %d", len(got))
	}
	if got[0].Name != "b/soon" || got[0].Days != 10 || got[0].Detail != "soon.example.com" {
		t.Errorf("soonest first with 10 days, got %+v", got[0])
	}
	if got[1].Days != 60 {
		t.Errorf("want 60 days, got %d", got[1].Days)
	}
}
