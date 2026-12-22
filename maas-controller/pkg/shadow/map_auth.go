/*
Copyright 2025.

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

package shadow

import (
	"encoding/json"
	"fmt"
	"slices"

	maasv1alpha1 "github.com/opendatahub-io/models-as-a-service/maas-controller/api/maas/v1alpha1"
)

func (m *mapper) mapAuthPolicies() {
	for _, source := range m.sources.authPolicies {
		id := canonicalID(source.ref.Namespace, source.ref.Name)
		m.reportUnknownKeys(source.ref, source.rawSpec, stringSet("modelRefs", "subjects", "meteringMetadata"), "spec.")

		users := subjectUsers(source.spec.Subjects.Users)
		groups := groupReferenceNames(source.spec.Subjects.Groups)
		if len(users) == 0 && len(groups) == 0 {
			m.report.AddWarningf("MaaSAuthPolicy %s has no users or groups; it grants no subjects", id)
		}
		if hasEmpty(source.spec.Subjects.Users) {
			m.report.AddWarningf("MaaSAuthPolicy %s contains an empty user entry; it was omitted from the ResourceSet", id)
		}
		if hasEmptyGroup(source.spec.Subjects.Groups) {
			m.report.AddWarningf("MaaSAuthPolicy %s contains an empty group entry; it was omitted from the ResourceSet", id)
		}

		modelRefs := make([]string, 0, len(source.spec.ModelRefs))
		for _, ref := range source.spec.ModelRefs {
			if ref.Namespace == "" || ref.Name == "" {
				m.report.AddErrorf("MaaSAuthPolicy %s has an empty modelRef namespace/name; the reference was omitted", id)
				continue
			}
			modelID := canonicalID(ref.Namespace, ref.Name)
			modelRefs = append(modelRefs, modelID)
			m.modelPolicyRefs[modelID] = uniqueAppend(m.modelPolicyRefs[modelID], id)
		}
		modelRefs = sortedModelRefs(modelRefs)
		if len(modelRefs) == 0 {
			m.report.AddWarningf("MaaSAuthPolicy %s has no modelRefs; it grants no models", id)
		}

		policy := AuthPolicy{
			ID:        id,
			TenantID:  m.tenant,
			Users:     users,
			Groups:    groups,
			ModelRefs: modelRefs,
		}
		m.authPolicies[id] = policy
		m.addMapping(source.ref, TargetRef{Kind: "auth_policy", ID: id})

		m.reportAuthPolicyUnsupported(source)
	}
}

func (m *mapper) reportAuthPolicyUnsupported(source *authPolicySource) {
	if source.spec.MeteringMetadata != nil {
		m.addUnsupported(source.ref, "spec.meteringMetadata", "the ResourceSet AuthPolicy has no metering metadata field; preserved here only", map[string]any{
			"organizationId": source.spec.MeteringMetadata.OrganizationID,
			"costCenter":     source.spec.MeteringMetadata.CostCenter,
			"labels":         source.spec.MeteringMetadata.Labels,
		})
	}
	for i, raw := range rawNestedList(source.rawSpec, "modelRefs") {
		m.reportUnknownKeys(source.ref, mustRawMap(raw), stringSet("name", "namespace"), fmt.Sprintf("spec.modelRefs[%d].", i))
	}
	subjects := rawNestedMap(source.rawSpec, "subjects")
	m.reportUnknownKeys(source.ref, subjects, stringSet("users", "groups"), "spec.subjects.")
	for i, raw := range rawNestedList(subjects, "groups") {
		m.reportUnknownKeys(source.ref, mustRawMap(raw), stringSet("name"), fmt.Sprintf("spec.subjects.groups[%d].", i))
	}
}

func groupReferenceNames(groups []maasv1alpha1.GroupReference) []string {
	values := make([]string, 0, len(groups))
	for _, group := range groups {
		values = append(values, group.Name)
	}
	return sortedStrings(values)
}

func hasEmpty(values []string) bool {
	return slices.Contains(values, "")
}

func hasEmptyGroup(groups []maasv1alpha1.GroupReference) bool {
	for _, group := range groups {
		if group.Name == "" {
			return true
		}
	}
	return false
}

func mustRawMap(raw json.RawMessage) map[string]json.RawMessage {
	values, err := rawMap(raw)
	if err != nil {
		return map[string]json.RawMessage{}
	}
	return values
}
