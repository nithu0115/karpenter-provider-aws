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
	"testing"

	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/samber/lo"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	karpv1 "sigs.k8s.io/karpenter/pkg/apis/v1"
	"sigs.k8s.io/karpenter/pkg/cloudprovider"
	"sigs.k8s.io/karpenter/pkg/scheduling"

	v1 "github.com/aws/karpenter-provider-aws/pkg/apis/v1"
)

func TestNitroSandboxSupported(t *testing.T) {
	for name, want := range map[string]bool{
		"m8g.xlarge":     true,  // "All instance types, except" row
		"c7g.large":      true,  // Graviton .large is not excepted
		"c5.large":       false, // listed exception
		"m8g.medium":     false, // listed exception
		"m8g.metal-24xl": false,
		"g5.xlarge":      true,  // explicit list
		"g5.metal":       false, // not in the explicit list (hypothetical size)
		"m7i-flex.large": false, // flex families are not in the tables
		"m5ad.xlarge":    false, // static exclusion from the EKS guide
		"r5a.2xlarge":    false, // static exclusion from the EKS guide
		"zz9.large":      false, // unknown family fails closed
		"m8g":            false, // malformed
	} {
		if got := NitroSandboxSupported(name); got != want {
			t.Errorf("NitroSandboxSupported(%q) = %t, want %t", name, got, want)
		}
	}
}

func testInstanceType(name string, vcpus int32, maxPods int64, enclaves ec2types.NitroEnclavesSupport) (*cloudprovider.InstanceType, ec2types.InstanceTypeInfo, cloudprovider.Offerings) {
	it := &cloudprovider.InstanceType{
		Name:     name,
		Capacity: corev1.ResourceList{corev1.ResourcePods: *resource.NewQuantity(maxPods, resource.DecimalSI)},
	}
	info := ec2types.InstanceTypeInfo{
		InstanceType:         ec2types.InstanceType(name),
		VCpuInfo:             &ec2types.VCpuInfo{DefaultVCpus: lo.ToPtr(vcpus)},
		NitroEnclavesSupport: enclaves,
	}
	offerings := cloudprovider.Offerings{{
		Requirements: scheduling.NewRequirements(
			scheduling.NewRequirement(karpv1.CapacityTypeLabelKey, corev1.NodeSelectorOpIn, karpv1.CapacityTypeOnDemand),
			scheduling.NewRequirement(corev1.LabelTopologyZone, corev1.NodeSelectorOpIn, "us-west-2a"),
		),
		Price:      1,
		Available:  true,
		Compatible: true,
	}}
	return it, info, offerings
}

func nodeClassWithEnclaves(enabled *bool) *v1.EC2NodeClass {
	nc := &v1.EC2NodeClass{}
	if enabled != nil {
		nc.Spec.EnclaveOptions = &v1.EnclaveOptions{Enabled: *enabled}
	}
	return nc
}

func TestNitroSandboxResolver(t *testing.T) {
	r := &NitroSandboxResolver{}
	cases := []struct {
		name      string
		enclaves  *bool
		itName    string
		vcpus     int32
		maxPods   int64
		support   ec2types.NitroEnclavesSupport
		wantLabel string // "" means the label stays undefined
		wantSlots int64  // 0 means no capacity override
	}{
		{name: "enclaves not set: untouched", enclaves: nil, itName: "m8g.xlarge", vcpus: 4, maxPods: 58, support: ec2types.NitroEnclavesSupportSupported},
		{name: "enclaves disabled: untouched", enclaves: lo.ToPtr(false), itName: "m8g.xlarge", vcpus: 4, maxPods: 58, support: ec2types.NitroEnclavesSupportSupported},
		{name: "vCPU bound: 5 x 4 = 20", enclaves: lo.ToPtr(true), itName: "m8g.xlarge", vcpus: 4, maxPods: 58, support: ec2types.NitroEnclavesSupportSupported, wantLabel: "true", wantSlots: 20},
		{name: "maxPods bound: 29 < 5 x 8", enclaves: lo.ToPtr(true), itName: "c7g.2xlarge", vcpus: 8, maxPods: 29, support: ec2types.NitroEnclavesSupportSupported, wantLabel: "true", wantSlots: 29},
		{name: "instance cap: 896", enclaves: lo.ToPtr(true), itName: "m8g.48xlarge", vcpus: 192, maxPods: 2000, support: ec2types.NitroEnclavesSupportSupported, wantLabel: "true", wantSlots: 896},
		{name: "enclave-capable but excepted size: false", enclaves: lo.ToPtr(true), itName: "c5.large", vcpus: 2, maxPods: 29, support: ec2types.NitroEnclavesSupportSupported, wantLabel: "false"},
		{name: "static exclusion: false", enclaves: lo.ToPtr(true), itName: "m5ad.xlarge", vcpus: 4, maxPods: 58, support: ec2types.NitroEnclavesSupportSupported, wantLabel: "false"},
		{name: "no enclave support: false", enclaves: lo.ToPtr(true), itName: "m8g.xlarge", vcpus: 4, maxPods: 58, support: ec2types.NitroEnclavesSupportUnsupported, wantLabel: "false"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			it, info, base := testInstanceType(c.itName, c.vcpus, c.maxPods, c.support)
			out := r.ResolveOfferings(context.Background(), it, base, info, nodeClassWithEnclaves(c.enclaves), nil, nil, nil, nil)
			if len(out) != len(base) {
				t.Fatalf("got %d offerings, want %d", len(out), len(base))
			}
			o := out[0]
			if c.wantLabel == "" {
				if o.Requirements.Has(v1.LabelNitroSandbox) {
					t.Errorf("label set to %v, want undefined", o.Requirements.Get(v1.LabelNitroSandbox).Values())
				}
				if o != base[0] {
					t.Errorf("offering was copied, want the original returned unchanged")
				}
				return
			}
			if got := o.Requirements.Get(v1.LabelNitroSandbox).Any(); got != c.wantLabel {
				t.Errorf("label = %q, want %q", got, c.wantLabel)
			}
			got, ok := o.CapacityOverride[v1.ResourceNitroSandbox]
			if c.wantSlots == 0 {
				if ok {
					t.Errorf("slots = %s, want no override", got.String())
				}
			} else if !ok || got.Value() != c.wantSlots {
				t.Errorf("slots = %s, want %d", got.String(), c.wantSlots)
			}
			if o.Price != base[0].Price || o.Available != base[0].Available || o.Compatible != base[0].Compatible {
				t.Errorf("offering fields not copied from the base offering")
			}
			// The base offering is cached and shared, so it must not change.
			if base[0].Requirements.Has(v1.LabelNitroSandbox) || base[0].CapacityOverride != nil {
				t.Errorf("base offering was mutated")
			}
		})
	}
}
