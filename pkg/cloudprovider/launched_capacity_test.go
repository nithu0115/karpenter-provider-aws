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
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	karpv1 "sigs.k8s.io/karpenter/pkg/apis/v1"
	"sigs.k8s.io/karpenter/pkg/cloudprovider"
	"sigs.k8s.io/karpenter/pkg/scheduling"

	v1 "github.com/aws/karpenter-provider-aws/pkg/apis/v1"
	"github.com/aws/karpenter-provider-aws/pkg/providers/instance"
)

func testOffering(zone, sandbox string, slots string) *cloudprovider.Offering {
	o := &cloudprovider.Offering{
		Requirements: scheduling.NewRequirements(
			scheduling.NewRequirement(karpv1.CapacityTypeLabelKey, corev1.NodeSelectorOpIn, karpv1.CapacityTypeOnDemand),
			scheduling.NewRequirement(corev1.LabelTopologyZone, corev1.NodeSelectorOpIn, zone),
			scheduling.NewRequirement(v1.LabelNitroSandbox, corev1.NodeSelectorOpIn, sandbox),
		),
		Price:     1,
		Available: true,
	}
	if slots != "" {
		o.CapacityOverride = corev1.ResourceList{v1.ResourceNitroSandbox: resource.MustParse(slots)}
	}
	return o
}

func testNodeClaim(sandbox string) *karpv1.NodeClaim {
	nc := &karpv1.NodeClaim{}
	if sandbox != "" {
		nc.Spec.Requirements = []karpv1.NodeSelectorRequirementWithMinValues{{
			Key: v1.LabelNitroSandbox, Operator: corev1.NodeSelectorOpIn, Values: []string{sandbox},
		}}
	}
	return nc
}

func TestLaunchedCapacity(t *testing.T) {
	newIT := func(offerings ...*cloudprovider.Offering) *cloudprovider.InstanceType {
		return &cloudprovider.InstanceType{
			Name:      "c7g.large",
			Capacity:  corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2"), corev1.ResourcePods: resource.MustParse("29")},
			Overhead:  &cloudprovider.InstanceTypeOverhead{},
			Offerings: offerings,
		}
	}
	launched := &instance.Instance{Zone: "us-west-2a", CapacityType: karpv1.CapacityTypeOnDemand}

	cases := []struct {
		name      string
		it        *cloudprovider.InstanceType
		nodeClaim *karpv1.NodeClaim
		wantSlots int64 // 0 means the resource must be absent
	}{
		{"no overrides: base values", newIT(testOffering("us-west-2a", "false", "")), testNodeClaim(""), 0},
		{"sandbox offering matched: slots reported", newIT(testOffering("us-west-2a", "true", "10")), testNodeClaim("true"), 10},
		{"sandbox and base offerings, sandbox NodeClaim", newIT(testOffering("us-west-2a", "false", ""), testOffering("us-west-2a", "true", "10")), testNodeClaim("true"), 10},
		{"sandbox and base offerings, base NodeClaim", newIT(testOffering("us-west-2a", "false", ""), testOffering("us-west-2a", "true", "10")), testNodeClaim("false"), 0},
		{"override only in another zone: base values", newIT(testOffering("us-west-2a", "false", ""), testOffering("us-west-2b", "true", "10")), testNodeClaim(""), 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			capacity, allocatable := launchedCapacity(c.it, c.nodeClaim, launched)
			for name, list := range map[string]corev1.ResourceList{"capacity": capacity, "allocatable": allocatable} {
				got, ok := list[v1.ResourceNitroSandbox]
				switch {
				case c.wantSlots == 0 && ok:
					t.Errorf("%s has %s slots, want none", name, got.String())
				case c.wantSlots != 0 && (!ok || got.Value() != c.wantSlots):
					t.Errorf("%s slots = %s, want %d", name, got.String(), c.wantSlots)
				}
			}
			if cpu := capacity[corev1.ResourceCPU]; cpu.Value() != 2 {
				t.Errorf("capacity cpu = %s, want 2 (base capacity must be kept)", cpu.String())
			}
		})
	}
}
