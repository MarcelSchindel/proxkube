// proxkube-mobile serves the proxkube web app for phones inside the cluster.
// The proxkube add-on "mobile" installs it; see internal/mobile.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/MarcelSchindel/proxkube/internal/mobile"
)

var version = "dev"

func main() {
	log.SetFlags(0)
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	rc, err := rest.InClusterConfig()
	if errors.Is(err, rest.ErrNotInCluster) { // development
		rc, err = clientcmd.BuildConfigFromFlags("", os.Getenv("KUBECONFIG"))
	}
	if err != nil {
		return err
	}
	s, err := mobile.New(ctx, mobile.Config{
		Cluster: os.Getenv("CLUSTER_NAME"), Version: version, Namespace: os.Getenv("NAMESPACE"),
		AccessCode: os.Getenv("ACCESS_CODE"), APIKeyHash: os.Getenv("API_KEY_HASH"), Actions: os.Getenv("ACTIONS") == "true",
		PVEURL: os.Getenv("PVE_URL"), PVEToken: os.Getenv("PVE_TOKEN"), PVECA: os.Getenv("PVE_CA"),
	}, rc)
	if err != nil {
		return err
	}
	go s.Run(ctx)

	addr := os.Getenv("LISTEN")
	if addr == "" {
		addr = ":8080"
	}
	srv := &http.Server{Addr: addr, Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second, WriteTimeout: 3 * time.Minute, IdleTimeout: 2 * time.Minute}
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(c)
	}()
	log.Printf("proxkube-mobile %s listening on %s", version, addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
