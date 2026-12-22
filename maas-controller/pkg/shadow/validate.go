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

import "strings"

// validate mirrors the subset of gateway::ResourceSet::validate_all that can be
// violated by this mapper. It keeps the emitted fixture honest without
// requiring a Rust toolchain in the Go test suite.
func (m *mapper) validate(resources *ResourceSet) {
	if strings.TrimSpace(resources.TenantID) == "" {
		m.report.AddErrorf("resource set tenant_id is empty")
	}
	if strings.TrimSpace(resources.InstanceID) == "" {
		m.report.AddErrorf("resource set instance_id is empty")
	}

	upstreams := map[string]struct{}{}
	for _, upstream := range resources.Upstreams {
		m.validateID("upstream", upstream.ID, upstream.TenantID)
		if duplicateIdentity(upstreams, upstream.ID) {
			m.report.AddErrorf("duplicate upstream identity %q", upstream.ID)
		}
		if strings.TrimSpace(upstream.Endpoint.Host) == "" {
			m.report.AddErrorf("upstream %q has an empty endpoint.host", upstream.ID)
		}
		if upstream.Endpoint.Port == 0 {
			m.report.AddErrorf("upstream %q has endpoint.port 0", upstream.ID)
		}
		if upstream.Endpoint.TLS != nil && strings.TrimSpace(upstream.Endpoint.TLS.ServerName) == "" {
			m.report.AddErrorf("upstream %q has an empty endpoint.tls.server_name", upstream.ID)
		}
	}

	credentials := map[string]struct{}{}
	for _, credential := range resources.UpstreamCredentials {
		m.validateID("upstream credential", credential.ID, credential.TenantID)
		if duplicateIdentity(credentials, credential.ID) {
			m.report.AddErrorf("duplicate upstream credential identity %q", credential.ID)
		}
		if strings.TrimSpace(credential.DisplayName) == "" {
			m.report.AddErrorf("upstream credential %q has an empty display_name", credential.ID)
		}
		if (credential.Source.EnvVar == "") == (credential.Source.File == "") {
			m.report.AddErrorf("upstream credential %q must set exactly one of source.env_var or source.file", credential.ID)
		}
		if credential.Source.EnvVar != "" && strings.TrimSpace(credential.Source.EnvVar) == "" {
			m.report.AddErrorf("upstream credential %q has an empty source.env_var", credential.ID)
		}
		if credential.Source.File != "" && strings.TrimSpace(credential.Source.File) == "" {
			m.report.AddErrorf("upstream credential %q has an empty source.file", credential.ID)
		}
	}

	policies := map[string]struct{}{}
	for _, policy := range resources.AuthPolicies {
		m.validateID("auth policy", policy.ID, policy.TenantID)
		if duplicateIdentity(policies, policy.ID) {
			m.report.AddErrorf("duplicate auth policy identity %q", policy.ID)
		}
		validateSubjects(m, "auth policy "+policy.ID, "users", policy.Users)
		validateSubjects(m, "auth policy "+policy.ID, "groups", policy.Groups)
		for _, ref := range policy.ModelRefs {
			m.validateReference("auth policy "+policy.ID, "model_refs", ref)
		}
	}

	models := map[string]struct{}{}
	for _, model := range resources.Models {
		m.validateID("model", model.ID, model.TenantID)
		if duplicateIdentity(models, model.ID) {
			m.report.AddErrorf("duplicate model identity %q", model.ID)
		}
		if strings.TrimSpace(model.ModelID) == "" {
			m.report.AddErrorf("model %q has an empty model_id", model.ID)
		}
		if strings.TrimSpace(model.TargetModel) == "" {
			m.report.AddErrorf("model %q has an empty target_model", model.ID)
		}
		if strings.TrimSpace(model.APIFormat) == "" {
			m.report.AddErrorf("model %q has an empty api_format", model.ID)
		}
		for _, alias := range model.Aliases {
			if strings.TrimSpace(alias) == "" {
				m.report.AddErrorf("model %q has an empty alias", model.ID)
			}
		}
		m.validateReference("model "+model.ID, "upstream", model.Upstream)
	}

	subscriptions := map[string]struct{}{}
	for _, subscription := range resources.Subscriptions {
		m.validateID("subscription", subscription.ID, subscription.TenantID)
		if duplicateIdentity(subscriptions, subscription.ID) {
			m.report.AddErrorf("duplicate subscription identity %q", subscription.ID)
		}
		validateSubjects(m, "subscription "+subscription.ID+" owner", "users", subscription.Owner.Users)
		validateSubjects(m, "subscription "+subscription.ID+" owner", "groups", subscription.Owner.Groups)
		for _, ref := range subscription.ModelRefs {
			m.validateReference("subscription "+subscription.ID, "model_refs", ref)
		}
	}

	for _, upstream := range resources.Upstreams {
		if upstream.Credential != "" {
			m.checkReference(credentials, "upstream "+upstream.ID, "credential", upstream.Credential)
		}
	}
	for _, policy := range resources.AuthPolicies {
		for _, ref := range policy.ModelRefs {
			m.checkReference(models, "auth policy "+policy.ID, "model_refs", ref)
		}
	}
	for _, model := range resources.Models {
		m.checkReference(upstreams, "model "+model.ID, "upstream", model.Upstream)
		if model.Credential != "" {
			m.checkReference(credentials, "model "+model.ID, "credential", model.Credential)
		}
		if model.AuthPolicy != "" {
			m.checkReference(policies, "model "+model.ID, "auth_policy", model.AuthPolicy)
		}
	}
	for _, subscription := range resources.Subscriptions {
		for _, ref := range subscription.ModelRefs {
			m.checkReference(models, "subscription "+subscription.ID, "model_refs", ref)
		}
		if subscription.AuthPolicy != "" {
			m.checkReference(policies, "subscription "+subscription.ID, "auth_policy", subscription.AuthPolicy)
		}
	}
}

func (m *mapper) validateID(kind, id, tenant string) {
	namespace, name, found := strings.Cut(id, "/")
	if !found || namespace == "" || name == "" {
		m.report.AddErrorf("%s %q has an invalid namespace/name identity", kind, id)
	}
	if tenant != m.tenant {
		m.report.AddErrorf("%s %q tenant %q does not match instance tenant %q", kind, id, tenant, m.tenant)
	}
}

func (m *mapper) validateReference(from, field, target string) {
	if target == "" {
		return
	}
	namespace, name, found := strings.Cut(target, "/")
	if !found || namespace == "" || name == "" {
		m.report.AddErrorf("%s has invalid %s reference %q", from, field, target)
	}
}

func (m *mapper) checkReference(known map[string]struct{}, from, field, target string) {
	if target == "" {
		return
	}
	if _, exists := known[target]; !exists {
		m.report.AddErrorf("%s has dangling %s reference %q", from, field, target)
	}
}

func validateSubjects(m *mapper, resource, field string, subjects []string) {
	for _, subject := range subjects {
		if strings.TrimSpace(subject) == "" {
			m.report.AddErrorf("%s has an empty %s entry", resource, field)
		}
	}
}

func duplicateIdentity(seen map[string]struct{}, id string) bool {
	_, exists := seen[id]
	seen[id] = struct{}{}
	return exists
}
