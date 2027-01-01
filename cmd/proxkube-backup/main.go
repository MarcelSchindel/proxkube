// Command proxkube-backup saves the data of the apps and brings it back. It runs
// in the cluster, proxkube sets it up; see internal/appbackup.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/MarcelSchindel/proxkube/internal/appbackup"
)

func main() {
	// hints of the API server about stricter levels look like errors
	rest.SetDefaultWarningHandler(rest.NoWarnings{})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil {
		if len(os.Args) > 1 && os.Args[1] == "volume" {
			fmt.Println(err)
		} else {
			appbackup.Fail(err)
		}
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: proxkube-backup prepare | run [app…] | list [app] | restore <app> [run] | replace <app> [run] | spec <app> <annotation> [run]")
	}
	args = append(args, "", "", "")
	switch args[0] {
	case "volume": // a job in the namespace of an app, without any rights there
		return appbackup.Volume(ctx, appbackup.RunRestic, args[1:len(args)-3])
	case "prepare":
		n, err := appbackup.Prepare(ctx, appbackup.RunRestic)
		if err == nil && n > 0 {
			fmt.Printf("✓ There are already %d backups at this place, they can be brought back\n", n)
		}
		return err
	case "list":
		list, err := appbackup.List(ctx, appbackup.RunRestic, args[1])
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(list)
	}
	cfg, err := rest.InClusterConfig()
	if err != nil {
		return err
	}
	client, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return err
	}
	r, err := appbackup.Load(ctx, client)
	if err != nil {
		return err
	}
	switch args[0] {
	case "run":
		return r.Run(ctx, args[1:len(args)-3])
	case "save": // one app, before something risky
		return r.Save(ctx, args[1], args[2], args[3])
	case "restore":
		return r.Restore(ctx, args[1], args[2], true)
	case "replace": // without saving the present state, for a fresh installation
		return r.Restore(ctx, args[1], args[2], false)
	case "spec":
		return r.Spec(ctx, args[1], args[3], args[2])
	}
	return fmt.Errorf("unknown command %q", args[0])
}
