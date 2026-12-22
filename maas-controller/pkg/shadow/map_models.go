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

import "sort"

func (m *mapper) mapModels() {
	for _, source := range m.sources.modelRefs {
		id := canonicalID(source.ref.Namespace, source.ref.Name)
		m.reportUnknownKeys(source.ref, source.rawSpec, stringSet("modelRef", "endpointOverride", "tenantRef", "guardrails"), "spec.")
		m.reportUnknownKeys(source.ref, rawNestedMap(source.rawSpec, "modelRef"), stringSet("kind", "name"), "spec.modelRef.")
		if len(source.spec.Guardrails) > 0 {
			m.addUnsupported(source.ref, "spec.guardrails", "guardrail attachments have no ResourceSet field", guardrailValues(source))
		}
		m.recordTenantRef(source)

		model := Model{
			ID:        id,
			TenantID:  m.tenant,
			Kind:      "local",
			ModelID:   id,
			Upstream:  "",
			APIFormat: "openai",
		}
		aliases := []string{source.ref.Name, source.spec.ModelRef.Name, source.status.ResolvedModelAlias}
		targets := []TargetRef{}

		switch source.spec.ModelRef.Kind {
		case "", "LLMInferenceService":
			model.Kind = "local"
			model.TargetModel = source.spec.ModelRef.Name
			model.ModelID = localModelID(source)
			upstreamID, endpoint := m.mapLocalEndpoint(source)
			model.Upstream = m.putUpstream(upstreamID, newUpstream(upstreamID, m.tenant, endpoint), source.ref)
			targets = append(targets, TargetRef{Kind: "upstream", ID: model.Upstream})
		case "ExternalModel":
			external := m.mapExternalModel(source)
			model.Kind = "external"
			model.ModelID = firstNonEmpty(source.status.ResolvedModelAlias, external.clientFacingName, source.spec.ModelRef.Name)
			model.TargetModel = external.targetModel
			model.APIFormat = external.apiFormat
			model.Upstream = external.upstreamID
			if external.modelCredentialID != "" {
				model.Credential = external.modelCredentialID
				targets = append(targets, TargetRef{Kind: "upstream_credential", ID: external.modelCredentialID})
			}
			aliases = append(aliases, external.clientFacingName)
			targets = append(targets, TargetRef{Kind: "upstream", ID: external.upstreamID})
		default:
			m.report.AddErrorf("MaaSModelRef %s has unsupported modelRef.kind %q", id, source.spec.ModelRef.Kind)
			continue
		}

		model.Aliases = aliasesFor(model.ModelID, aliases)
		if model.TargetModel == "" {
			m.report.AddErrorf("MaaSModelRef %s has an empty target model", id)
			model.TargetModel = model.ModelID
		}
		if model.APIFormat == "" {
			model.APIFormat = "openai"
		}

		policyRefs := m.modelPolicyRefs[id]
		switch len(policyRefs) {
		case 0:
			m.addNotef(source.ref, "no MaaSAuthPolicy references this model; Praxis will deny access until a policy grants it")
		case 1:
			model.AuthPolicy = policyRefs[0]
			targets = append(targets, TargetRef{Kind: "auth_policy", ID: policyRefs[0]})
		default:
			sort.Strings(policyRefs)
			m.addNotef(source.ref, "multiple MaaSAuthPolicies reference this model (%v); model.auth_policy is left unset so any matching policy can grant access", policyRefs)
		}

		m.models[id] = model
		targets = append([]TargetRef{{Kind: "model", ID: id}}, targets...)
		m.addMapping(source.ref, targets...)
	}
}

func (m *mapper) recordTenantRef(source *modelRefSource) {
	if source.spec.TenantRef == "" && source.status.ResolvedTenantRef == "" {
		return
	}
	m.report.TenantRefs = append(m.report.TenantRefs, TenantRef{
		Source:            source.ref,
		TenantRef:         source.spec.TenantRef,
		ResolvedTenantRef: source.status.ResolvedTenantRef,
		AppliedTenant:     m.tenant,
	})
	if source.spec.TenantRef != "" && source.spec.TenantRef != m.tenant {
		m.report.AddWarningf("MaaSModelRef %s spec.tenantRef %q differs from the single-tenant ResourceSet tenant %q", canonicalID(source.ref.Namespace, source.ref.Name), source.spec.TenantRef, m.tenant)
	}
	if source.status.ResolvedTenantRef != "" && source.status.ResolvedTenantRef != m.tenant {
		m.report.AddWarningf("MaaSModelRef %s status.resolvedTenantRef %q differs from the single-tenant ResourceSet tenant %q", canonicalID(source.ref.Namespace, source.ref.Name), source.status.ResolvedTenantRef, m.tenant)
	}
}

func localModelID(source *modelRefSource) string {
	if source.status.ResolvedModelAlias != "" {
		return source.status.ResolvedModelAlias
	}
	if source.ref.Name != "" {
		return source.ref.Name
	}
	return source.spec.ModelRef.Name
}

func aliasesFor(primary string, candidates []string) []string {
	aliases := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate == "" || candidate == primary {
			continue
		}
		aliases = append(aliases, candidate)
	}
	return sortedStrings(aliases)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func guardrailValues(source *modelRefSource) []map[string]any {
	values := make([]map[string]any, 0, len(source.spec.Guardrails))
	for _, attachment := range source.spec.Guardrails {
		values = append(values, map[string]any{
			"ref":    attachment.Ref.Name,
			"checks": attachment.Checks,
		})
	}
	return values
}

func newUpstream(id, tenant string, endpoint UpstreamEndpoint) Upstream {
	return Upstream{
		ID:       id,
		TenantID: tenant,
		Endpoint: endpoint,
	}
}

func (m *mapper) reportUnreferencedExternal() {
	for _, external := range m.sources.legacyExternal {
		if m.referencedExternal[sourceIdentity(external.ref)] {
			continue
		}
		m.addMapping(external.ref)
		m.addNotef(external.ref, "legacy ExternalModel is not referenced by any MaaSModelRef and was not emitted")
	}
	for _, external := range m.sources.inferenceExternal {
		if m.referencedExternal[sourceIdentity(external.ref)] {
			continue
		}
		m.addMapping(external.ref)
		m.addNotef(external.ref, "inference ExternalModel is not referenced by any MaaSModelRef and was not emitted")
	}
	for _, provider := range m.sources.externalProviders {
		if m.referencedExternal[sourceIdentity(provider.ref)] {
			continue
		}
		m.addMapping(provider.ref)
		m.addNotef(provider.ref, "ExternalProvider is not referenced by an emitted ExternalModel and was not emitted")
	}
}

func sourceIdentity(ref SourceRef) string {
	return ref.APIVersion + "|" + ref.Kind + "|" + ref.Namespace + "|" + ref.Name
}
