package main

// production_unfinished.go – an add-on whose chart is installed but whose setup
// failed (no certificate, no address) looks installed. `production up` keeps a
// note in the cluster, so that the next run sets it up again.

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

const unfinishedName = "proxkube-unfinished"

func unfinishedAddons(cfg runtimeConfig) map[string]bool {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return readUnfinished(ctx, client)
}

func readUnfinished(ctx context.Context, client kubernetes.Interface) map[string]bool {
	out := map[string]bool{}
	if cm, err := client.CoreV1().ConfigMaps("kube-system").Get(ctx, unfinishedName, metav1.GetOptions{}); err == nil {
		for a := range cm.Data {
			out[a] = true
		}
	}
	return out
}

func noteUnfinished(cfg runtimeConfig, addon string, failed bool) {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := writeUnfinished(ctx, client, addon, failed); err != nil {
		fmt.Printf("  warn: could not note the state of %s: %v\n", addon, err)
	}
}

func writeUnfinished(ctx context.Context, client kubernetes.Interface, addon string, failed bool) error {
	maps := client.CoreV1().ConfigMaps("kube-system")
	cm, err := maps.Get(ctx, unfinishedName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		if !failed {
			return nil
		}
		_, err = maps.Create(ctx, &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: unfinishedName},
			Data:       map[string]string{addon: "true"},
		}, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	if _, noted := cm.Data[addon]; noted == failed {
		return nil
	}
	if cm.Data == nil {
		cm.Data = map[string]string{}
	}
	if failed {
		cm.Data[addon] = "true"
	} else {
		delete(cm.Data, addon)
	}
	_, err = maps.Update(ctx, cm, metav1.UpdateOptions{})
	return err
}
