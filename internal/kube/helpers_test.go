package kube

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

// resourceListFor builds container requests.
func resourceListFor(cpu, memory string) corev1.ResourceRequirements {
	rr := corev1.ResourceRequirements{Requests: corev1.ResourceList{}}
	if cpu != "" {
		rr.Requests[corev1.ResourceCPU] = resource.MustParse(cpu)
	}
	if memory != "" {
		rr.Requests[corev1.ResourceMemory] = resource.MustParse(memory)
	}
	return rr
}
