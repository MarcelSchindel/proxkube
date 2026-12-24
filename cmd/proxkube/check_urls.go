package main

import "fmt"

func runCheckURLs(cfg runtimeConfig) error {
	client, err := newKubernetesClient(cfg)
	if err != nil {
		return err
	}
	fail, total := runAddonURLHealth(cfg, client)
	if total == 0 {
		return nil
	}
	if fail > 0 {
		return fmt.Errorf("addon url checks failed: %d/%d unhealthy", fail, total)
	}
	return nil
}
