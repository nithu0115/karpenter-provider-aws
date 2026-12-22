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
	"strings"

	"k8s.io/apimachinery/pkg/util/sets"
)

// Static, hand-maintained Nitro Sandbox configuration. The per-instance-type support list is generated
// from the EC2 User Guide into zz_generated.nitro_sandbox.go; this file holds what that page does not say.

// Limits from the Amazon EC2 User Guide, "Nitro Sandboxes: Considerations and limitations":
// up to 5 Nitro Sandboxes for each vCPU of the parent instance, and at most 896 on one instance.
// The EKS User Guide adds that the node's maximum pods still applies.
const (
	NitroSandboxesPerVCPU     = 5
	NitroSandboxesPerInstance = 896
)

// NitroSandboxUnsupportedFamilies are families the EC2 page lists as supported but that must not run
// sandbox pods yet. From the Amazon EKS User Guide, "Considerations", "Temporary instance type restriction":
// r5a, r5ad and m5ad are not available for Nitro Sandboxes on EKS Auto Mode, pending a Nitro fix.
// Remove entries when that page drops them.
var NitroSandboxUnsupportedFamilies = sets.New("r5a", "r5ad", "m5ad")

// NitroSandboxFamilySupport is one row of the EC2 "Supported instance types" tables.
type NitroSandboxFamilySupport struct {
	// All is true for "All instance types, except: ...", where Types are the exceptions.
	// All is false for an explicit list, where Types are the supported sizes.
	All   bool
	Types []string
}

// NitroSandboxSupported reports whether the instance type may run Nitro Sandboxes, per the generated EC2
// support list and the static exclusions above. Unknown families fail closed.
func NitroSandboxSupported(instanceType string) bool {
	family, _, ok := strings.Cut(instanceType, ".")
	if !ok || NitroSandboxUnsupportedFamilies.Has(family) {
		return false
	}
	support, ok := NitroSandboxFamilies[family]
	if !ok {
		return false
	}
	listed := sets.New(support.Types...).Has(instanceType)
	if support.All {
		return !listed
	}
	return listed
}
