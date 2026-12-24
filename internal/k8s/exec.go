package k8s

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/remotecommand"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// ExecInPod runs argv inside ns/pod (optionally within the named container)
// and returns stdout, stderr, and an exec error. If stdin is non-nil it is
// streamed into the pod's stdin.  Mirrors `kubectl exec` semantics without
// shelling out.
func ExecInPod(cfg core.Config, ns, pod, container string, argv []string, stdin io.Reader) (string, string, error) {
	restCfg, err := clientcmd.BuildConfigFromFlags("", cfg.KubeconfigPath)
	if err != nil {
		return "", "", fmt.Errorf("kubeconfig: %w", err)
	}
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return "", "", err
	}

	req := client.CoreV1().RESTClient().
		Post().
		Resource("pods").
		Name(pod).
		Namespace(ns).
		SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Container: container,
			Command:   argv,
			Stdin:     stdin != nil,
			Stdout:    true,
			Stderr:    true,
		}, scheme.ParameterCodec)

	exec, err := remotecommand.NewSPDYExecutor(restCfg, "POST", req.URL())
	if err != nil {
		return "", "", fmt.Errorf("spdy: %w", err)
	}

	var stdoutBuf, stderrBuf bytes.Buffer
	streamErr := exec.StreamWithContext(context.Background(), remotecommand.StreamOptions{
		Stdin:  stdin,
		Stdout: &stdoutBuf,
		Stderr: &stderrBuf,
	})
	return stdoutBuf.String(), stderrBuf.String(), streamErr
}

// ExecInFirstPod resolves a label selector in ns, picks the first Ready pod,
// and dispatches to ExecInPod.
func ExecInFirstPod(cfg core.Config, ns, selector string, argv []string, stdin io.Reader) (string, string, error) {
	client, err := core.NewK8sClient(cfg)
	if err != nil {
		return "", "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	list, err := client.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return "", "", fmt.Errorf("list pods in %s: %w", ns, err)
	}
	for _, p := range list.Items {
		for _, c := range p.Status.ContainerStatuses {
			if c.Ready {
				return ExecInPod(cfg, ns, p.Name, "", argv, stdin)
			}
		}
	}
	return "", "", fmt.Errorf("no ready pod for selector %q in %s", selector, ns)
}
