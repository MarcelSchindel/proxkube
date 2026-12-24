package install

import "testing"

func TestKubeletServingIssued(t *testing.T) {
	out := `csr-abcde   2m   kubernetes.io/kube-apiserver-client-kubelet   system:node:test-cp-1   <none>   Approved,Issued
csr-fghij   1m   kubernetes.io/kubelet-serving                 system:node:test-cp-1   <none>   Pending
csr-klmno   1m   kubernetes.io/kubelet-serving                 system:node:test-w-1    <none>   Approved,Issued
csr-pqrst   1m   kubernetes.io/kubelet-serving                 system:node:test-w-2    <none>   Approved
`
	if got := kubeletServingIssued(out); got != 1 {
		t.Fatalf("kubeletServingIssued = %d, want 1 (only approved+issued kubelet-serving)", got)
	}
}

func TestKubeletServingIssuedCountsNodesOnce(t *testing.T) {
	out := `csr-a 1m kubernetes.io/kubelet-serving system:node:cp-1 <none> Approved,Issued
csr-b 1m kubernetes.io/kubelet-serving system:node:cp-1 <none> Approved,Issued
csr-c 1m kubernetes.io/kubelet-serving system:node:worker-1 <none> Approved,Issued`
	if got := kubeletServingIssued(out); got != 2 {
		t.Fatalf("two CSRs of the same node must count once, got %d", got)
	}
}
