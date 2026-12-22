/*
Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package offering

import (
	"context"

	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/samber/lo"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/sets"
	"sigs.k8s.io/karpenter/pkg/cloudprovider"
	"sigs.k8s.io/karpenter/pkg/scheduling"

	v1 "github.com/aws/karpenter-provider-aws/pkg/apis/v1"
	"github.com/aws/karpenter-provider-aws/pkg/providers/placementgroup"
)

// NitroSandboxResolver models EKS Nitro Sandbox capacity for EC2NodeClasses that enable Nitro Enclaves.
//
// Pods that set runtimeClassName isolated-sandbox or confidential-sandbox get a nodeSelector on
// eks.amazonaws.com/nitro-sandbox=true and a pod overhead of one eks.amazonaws.com/nitro-sandbox slot
// from their RuntimeClass. A sandbox-capable node only reports the slots after its device plugin
// registers, so without this resolver the scheduler finds no instance type that fits the pod
// (aws/karpenter-provider-aws#9904).
//
// The resolver only acts when the NodeClass enables Nitro Enclaves, because a node launched without
// enclaves never advertises sandbox capacity. It cannot tell whether the AMI contains the sandbox
// runtime; an EC2NodeClass that enables enclaves with a non-sandbox AMI gets offerings it cannot honor.
//
// Supported instance types follow the Amazon EKS User Guide, which defers to the EC2 User Guide list,
// minus the families the EKS "Considerations" page marks as temporarily unavailable. The resolver does
// not check NUMA topology. The EKS User Guide says Auto Mode does not provision multi-NUMA instance
// types for sandboxes, and the EC2 User Guide page "Nitro Sandboxes on instances with multiple NUMA
// nodes" describes per-node pools and slots. Restrict sandbox NodePools to sizes known to have one
// NUMA node (check with `lscpu | grep NUMA`).
type NitroSandboxResolver struct{}

func (r *NitroSandboxResolver) ResolveOfferings(
	_ context.Context,
	it *cloudprovider.InstanceType,
	offerings cloudprovider.Offerings,
	info ec2types.InstanceTypeInfo,
	nodeClass NodeClass,
	_ sets.Set[string],
	_ sets.Set[string],
	_ *placementgroup.PlacementGroup,
	_ *ResolveContext,
) cloudprovider.Offerings {
	value, ok := NitroSandboxLabelValue(nodeClass, info)
	if !ok {
		return offerings
	}
	var capacityOverride corev1.ResourceList
	if value == "true" {
		capacityOverride = corev1.ResourceList{
			v1.ResourceNitroSandbox: *resource.NewQuantity(NitroSandboxSlots(it, info), resource.DecimalSI),
		}
	}
	return lo.Map(offerings, func(o *cloudprovider.Offering, _ int) *cloudprovider.Offering {
		reqs := scheduling.NewRequirements(o.Requirements.Values()...)
		reqs.Add(scheduling.NewRequirement(v1.LabelNitroSandbox, corev1.NodeSelectorOpIn, value))
		override := o.CapacityOverride
		if capacityOverride != nil {
			override = lo.Assign(o.CapacityOverride, capacityOverride)
		}
		// Copy rather than mutate: the base resolver caches and shares offering pointers.
		return &cloudprovider.Offering{
			Requirements:        reqs,
			Price:               o.Price,
			Available:           o.Available,
			ReservationCapacity: o.ReservationCapacity,
			CapacityOverride:    override,
			OverheadOverride:    o.OverheadOverride,
		}
	})
}

// NitroSandboxLabelValue returns the eks.amazonaws.com/nitro-sandbox value for instance types of this
// NodeClass. ok is false when the NodeClass does not enable Nitro Enclaves, so the label stays undefined
// and nothing changes for clusters that don't use sandboxes.
//
// The value is "true" only when EC2 reports Nitro Enclaves support and the instance type is in the
// generated EC2 Nitro Sandboxes support list, minus the static exclusions. Enclave support alone is not
// enough: flex types and many .large and .metal sizes support enclaves but not sandboxes.
func NitroSandboxLabelValue(nodeClass NodeClass, info ec2types.InstanceTypeInfo) (value string, ok bool) {
	opts := nodeClass.EnclaveOptions()
	if opts == nil || !opts.Enabled {
		return "", false
	}
	supported := info.NitroEnclavesSupport == ec2types.NitroEnclavesSupportSupported &&
		NitroSandboxSupported(string(info.InstanceType))
	return lo.Ternary(supported, "true", "false"), true
}

// NitroSandboxSlots returns min(maxPods, 5 x vCPU, 896).
func NitroSandboxSlots(it *cloudprovider.InstanceType, info ec2types.InstanceTypeInfo) int64 {
	pods := it.Capacity[corev1.ResourcePods]
	slots := pods.Value()
	if info.VCpuInfo != nil && info.VCpuInfo.DefaultVCpus != nil {
		slots = min(slots, int64(lo.FromPtr(info.VCpuInfo.DefaultVCpus))*NitroSandboxesPerVCPU)
	}
	return min(slots, NitroSandboxesPerInstance)
}
