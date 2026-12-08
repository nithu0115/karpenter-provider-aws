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

package cloudprovider

import (
	"github.com/samber/lo"
	corev1 "k8s.io/api/core/v1"
	karpv1 "sigs.k8s.io/karpenter/pkg/apis/v1"
	"sigs.k8s.io/karpenter/pkg/cloudprovider"
	"sigs.k8s.io/karpenter/pkg/scheduling"

	"github.com/aws/karpenter-provider-aws/pkg/providers/instance"
)

// launchedCapacity returns the capacity and allocatable of a NodeClaim that was just launched, taking
// offering-level CapacityOverride and OverheadOverride into account.
//
// InstanceType.Allocatable() is the base group with no overrides. When offerings carry overrides (for
// example Nitro Sandbox slots), a launched NodeClaim reported with the base values hides those resources
// until the node registers. The scheduler then sees no room for the pod that triggered the launch and
// launches another node every batch, once per pending pod, until the first node is ready.
//
// The matching group is the first one with an offering compatible with the NodeClaim's requirements and
// the zone and capacity type the instance launched into. Without a match the base values are returned.
func launchedCapacity(it *cloudprovider.InstanceType, nodeClaim *karpv1.NodeClaim, i *instance.Instance) (corev1.ResourceList, corev1.ResourceList) {
	capacity, allocatable := it.Capacity, it.Allocatable()
	groups := it.AllocatableOfferingsList()
	if len(groups) <= 1 {
		return capacity, allocatable
	}
	reqs := scheduling.NewNodeSelectorRequirementsWithMinValues(nodeClaim.Spec.Requirements...)
	if i != nil {
		if i.Zone != "" {
			reqs.Add(scheduling.NewRequirement(corev1.LabelTopologyZone, corev1.NodeSelectorOpIn, i.Zone))
		}
		if i.CapacityType != "" {
			reqs.Add(scheduling.NewRequirement(karpv1.CapacityTypeLabelKey, corev1.NodeSelectorOpIn, i.CapacityType))
		}
	}
	group, ok := lo.Find(groups, func(g cloudprovider.AllocatableOfferings) bool {
		return len(g.Offerings) > 0 && g.Offerings.HasCompatible(reqs)
	})
	if !ok {
		return capacity, allocatable
	}
	// Every offering in a group shares the same override, so the first one stands for the group.
	// lo.Assign replaces base keys, matching how the core library computes the group's allocatable.
	return lo.Assign(it.Capacity, group.Offerings[0].CapacityOverride), group.Allocatable
}
