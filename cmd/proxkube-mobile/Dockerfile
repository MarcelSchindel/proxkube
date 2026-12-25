# Built by .github/workflows/release.yml; the binaries are cross-compiled before.
FROM gcr.io/distroless/static-debian12:nonroot
ARG TARGETARCH
COPY proxkube-mobile-${TARGETARCH} /proxkube-mobile
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/proxkube-mobile"]
