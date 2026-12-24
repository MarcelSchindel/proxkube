package install

import "regexp"

var (
	kubeadmTokenRx   = regexp.MustCompile(`\b[a-z0-9]{6}\.[a-z0-9]{16}\b`)
	kubeadmCertKeyRx = regexp.MustCompile(`\b[0-9a-f]{64}\b`)
	kubeadmHashRx    = regexp.MustCompile(`sha256:[0-9a-f]{64}`)
)

// RedactKubeadmSecrets masks the bootstrap token and the certificate key that
// `kubeadm init --upload-certs` prints. Both grant cluster join (the key even
// decrypts the uploaded CA keys), so they must not end up in install logs.
// The discovery hash is public and stays readable.
func RedactKubeadmSecrets(line string) string {
	line = kubeadmTokenRx.ReplaceAllString(line, "<token>")
	if !kubeadmHashRx.MatchString(line) {
		line = kubeadmCertKeyRx.ReplaceAllString(line, "<certificate-key>")
	}
	return line
}
