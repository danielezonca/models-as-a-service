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
	"sort"
)

const (
	defaultTenantID         = "default"
	defaultInstanceID       = "shadow-adapter"
	defaultCredentialMount  = "/var/run/secrets/maas" //nolint:gosec // non-secret mount point used only in file references
	secretReferenceFileName = "api-key"
)

// MapperOptions controls the one-way CR-to-ResourceSet mapping.
type MapperOptions struct {
	// TenantID is the single tenant of the target Praxis instance. When empty,
	// a single distinct MaaSModelRef tenantRef/resolvedTenantRef is used,
	// falling back to "default". Multiple tenant hints require an explicit
	// value because a ResourceSet is single-tenant.
	TenantID string
	// InstanceID is the Praxis gateway instance identity.
	InstanceID string
	// CredentialMountDir is the absolute directory where the caller will mount
	// referenced Secret keys. The adapter only writes file references below it.
	CredentialMountDir string
}

type mapper struct {
	tenant   string
	instance string
	options  MapperOptions
	sources  *sourceSet
	report   *MappingReport

	upstreams     map[string]Upstream
	credentials   map[string]UpstreamCredential
	authPolicies  map[string]AuthPolicy
	models        map[string]Model
	subscriptions map[string]Subscription

	// modelPolicyRefs is the union of AuthPolicy grants per canonical model.
	modelPolicyRefs map[string][]string
	// referencedExternal tracks legacy/inference external objects actually used.
	referencedExternal map[string]bool
}

// MapDirectory loads MaaS CRs from dir and returns a deterministic ResourceSet
// plus its mapping report. It performs no cluster writes and no enforcement.
func MapDirectory(dir string, options MapperOptions) (*ResourceSet, *MappingReport, error) {
	report := &MappingReport{ //nolint:gosec // the SecretHandling text describes reference-only handling
		TenantID:       options.TenantID,
		InstanceID:     options.InstanceID,
		SecretHandling: "Kubernetes Secret references are mapped to env/file references only. Secret data is never read; no plaintext, hashes, or secret values are emitted.",
		Notes: []string{
			"MaaS status is runtime state. Only spec mapping plus status.resolvedModelAlias, status.resolvedTenantRef, status.endpoint, status.httpRouteHostnames, and status.rateLimitIdentity are consumed.",
			"metadata.namespace and metadata.name are preserved in resource IDs. Other labels and annotations are not copied, except the documented port/TLS annotations used to build endpoints.",
			"MaaSSubscription.auth_policy is intentionally left unset. MaaSAuthPolicy grants apply as a union; setting one subscription policy would over-constrain models covered by different policies.",
			"A Model.auth_policy is set only when exactly one MaaSAuthPolicy references that model. Multiple policies keep the MaaS any-policy-grant semantics.",
			"Local-model upstreams use MaaSModelRef endpointOverride or status.endpoint. Those values can be gateway-facing URLs, so they are shadow comparison data, not a production routing recommendation.",
			"This CR-only adapter emits no API keys. Key-ledger migration and live key-validation parity require separate copied/synthetic ledger fixtures.",
		},
	}
	sources, err := LoadDirectory(dir, report)
	if err != nil {
		return nil, report, err
	}

	tenant, err := resolveTenant(sources, options.TenantID, report)
	if err != nil {
		return nil, report, err
	}
	instance := options.InstanceID
	if instance == "" {
		instance = defaultInstanceID
	}
	if options.CredentialMountDir == "" {
		options.CredentialMountDir = defaultCredentialMount
	}
	report.TenantID = tenant
	report.InstanceID = instance

	m := &mapper{
		tenant:             tenant,
		instance:           instance,
		options:            options,
		sources:            sources,
		report:             report,
		upstreams:          map[string]Upstream{},
		credentials:        map[string]UpstreamCredential{},
		authPolicies:       map[string]AuthPolicy{},
		models:             map[string]Model{},
		subscriptions:      map[string]Subscription{},
		modelPolicyRefs:    map[string][]string{},
		referencedExternal: map[string]bool{},
	}

	// Sort source collections so file layout cannot affect tie-breaking.
	sortModelRefs(sources.modelRefs)
	sortSubscriptions(sources.subscriptions)
	sortAuthPolicies(sources.authPolicies)

	m.mapAuthPolicies()
	m.mapModels()
	m.mapSubscriptions()
	m.reportUnreferencedExternal()

	resources := &ResourceSet{
		TenantID:            tenant,
		InstanceID:          instance,
		Upstreams:           sortedUpstreams(m.upstreams),
		UpstreamCredentials: sortedCredentials(m.credentials),
		AuthPolicies:        sortedAuthPolicies(m.authPolicies),
		Models:              sortedModels(m.models),
		Subscriptions:       sortedSubscriptions(m.subscriptions),
	}
	m.validate(resources)
	report.SortReport()
	return resources, report, nil
}

func resolveTenant(sources *sourceSet, explicit string, report *MappingReport) (string, error) {
	if explicit != "" {
		return explicit, nil
	}
	hints := map[string]struct{}{}
	for _, model := range sources.modelRefs {
		if model.spec.TenantRef != "" {
			hints[model.spec.TenantRef] = struct{}{}
		}
		if model.status.ResolvedTenantRef != "" {
			hints[model.status.ResolvedTenantRef] = struct{}{}
		}
	}
	switch len(hints) {
	case 0:
		report.AddWarningf("no tenant hint found in MaaSModelRef spec.tenantRef/status.resolvedTenantRef; using tenant %q", defaultTenantID)
		return defaultTenantID, nil
	case 1:
		for tenant := range hints {
			return tenant, nil
		}
	}
	values := make([]string, 0, len(hints))
	for tenant := range hints {
		values = append(values, tenant)
	}
	sort.Strings(values)
	return "", fmt.Errorf("multiple tenant hints %v require an explicit tenant ID", values)
}

func sortModelRefs(items []*modelRefSource) {
	sort.Slice(items, func(i, j int) bool { return sourceLess(items[i].ref, items[j].ref) })
}

func sortSubscriptions(items []*subscriptionSource) {
	sort.Slice(items, func(i, j int) bool { return sourceLess(items[i].ref, items[j].ref) })
}

func sortAuthPolicies(items []*authPolicySource) {
	sort.Slice(items, func(i, j int) bool { return sourceLess(items[i].ref, items[j].ref) })
}

func canonicalID(namespace, name string) string {
	return namespace + "/" + name
}

func sortedStrings(values []string) []string {
	seen := map[string]struct{}{}
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" {
			continue
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func sortedModelRefs(values []string) []string {
	return sortedStrings(values)
}

func (m *mapper) addMapping(ref SourceRef, targets ...TargetRef) {
	for i := range m.report.Resources {
		if sourceIdentity(m.report.Resources[i].Source) == sourceIdentity(ref) {
			for _, target := range targets {
				if !containsTarget(m.report.Resources[i].Targets, target) {
					m.report.Resources[i].Targets = append(m.report.Resources[i].Targets, target)
				}
			}
			return
		}
	}
	m.report.Resources = append(m.report.Resources, ResourceMapping{Source: ref, Targets: targets})
}

func (m *mapper) addNotef(ref SourceRef, format string, args ...any) {
	note := fmt.Sprintf(format, args...)
	for i := range m.report.Resources {
		if sourceIdentity(m.report.Resources[i].Source) == sourceIdentity(ref) {
			m.report.Resources[i].Notes = append(m.report.Resources[i].Notes, note)
			return
		}
	}
	m.report.Resources = append(m.report.Resources, ResourceMapping{Source: ref, Notes: []string{note}})
}

func containsTarget(values []TargetRef, want TargetRef) bool {
	return slices.Contains(values, want)
}

func (m *mapper) addUnsupported(ref SourceRef, field, reason string, value any) {
	m.report.Unsupported = append(m.report.Unsupported, UnsupportedField{
		Source: ref,
		Field:  field,
		Reason: reason,
		Value:  value,
	})
}

func (m *mapper) reportUnknownKeys(ref SourceRef, raw map[string]json.RawMessage, allowed map[string]struct{}, prefix string) {
	keys := make([]string, 0, len(raw))
	for key := range raw {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if _, exists := allowed[key]; exists {
			continue
		}
		m.addUnsupported(ref, prefix+key, "no corresponding field in the Praxis ResourceSet contract", nil)
	}
}

func rawNestedMap(raw map[string]json.RawMessage, key string) map[string]json.RawMessage {
	nested, err := rawMap(raw[key])
	if err != nil {
		return map[string]json.RawMessage{}
	}
	return nested
}

func rawNestedList(raw map[string]json.RawMessage, key string) []json.RawMessage {
	value, exists := raw[key]
	if !exists {
		return nil
	}
	var list []json.RawMessage
	if err := json.Unmarshal(value, &list); err != nil {
		return nil
	}
	return list
}

func stringSet(values ...string) map[string]struct{} {
	result := make(map[string]struct{}, len(values))
	for _, value := range values {
		result[value] = struct{}{}
	}
	return result
}

func sortedUpstreams(values map[string]Upstream) []Upstream {
	keys := sortedKeys(values)
	result := make([]Upstream, 0, len(keys))
	for _, key := range keys {
		result = append(result, values[key])
	}
	return result
}

func sortedCredentials(values map[string]UpstreamCredential) []UpstreamCredential {
	keys := sortedKeys(values)
	result := make([]UpstreamCredential, 0, len(keys))
	for _, key := range keys {
		result = append(result, values[key])
	}
	return result
}

func sortedAuthPolicies(values map[string]AuthPolicy) []AuthPolicy {
	keys := sortedKeys(values)
	result := make([]AuthPolicy, 0, len(keys))
	for _, key := range keys {
		result = append(result, values[key])
	}
	return result
}

func sortedModels(values map[string]Model) []Model {
	keys := sortedKeys(values)
	result := make([]Model, 0, len(keys))
	for _, key := range keys {
		result = append(result, values[key])
	}
	return result
}

func sortedSubscriptions(values map[string]Subscription) []Subscription {
	keys := sortedKeys(values)
	result := make([]Subscription, 0, len(keys))
	for _, key := range keys {
		result = append(result, values[key])
	}
	return result
}

func sortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func uniqueAppend(values []string, value string) []string {
	if slices.Contains(values, value) {
		return values
	}
	return append(values, value)
}

func subjectUsers(users []string) []string {
	return sortedStrings(users)
}
