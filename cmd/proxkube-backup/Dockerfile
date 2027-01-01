# Built by .github/workflows/release.yml; the binaries are cross-compiled before.
# restic brings everything else: itself, ssh and the certificates.
FROM restic/restic:0.18.1
ARG TARGETARCH
COPY proxkube-backup-${TARGETARCH} /usr/bin/proxkube-backup
ENTRYPOINT ["/usr/bin/proxkube-backup"]
