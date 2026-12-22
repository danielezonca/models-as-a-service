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
	"net/url"
	"path"
	"reflect"
	"strconv"
	"strings"
)

type externalMapping struct {
	upstreamID           string
	modelCredentialID    string
	providerCredentialID string
	clientFacingName     string
	targetModel          string
	apiFormat            string
	externalSource       SourceRef
	usedInference        bool
}

func (m *mapper) mapExternalModel(source *modelRefSource) externalMapping {
	key := objectKey(source.ref.Namespace, source.spec.ModelRef.Name)
	inference := m.sources.inferenceExternal[key]
	legacy := m.sources.legacyExternal[key]

	switch {
	case inference != nil:
		m.referencedExternal[sourceIdentity(inference.ref)] = true
		if legacy != nil {
			m.addNotef(source.ref, "both inference and legacy ExternalModel %s exist; the inference ExternalModel is authoritative", key)
		}
		return m.mapInferenceExternal(source, inference)
	case legacy != nil:
		m.referencedExternal[sourceIdentity(legacy.ref)] = true
		return m.mapLegacyExternal(source, legacy)
	default:
		m.report.AddErrorf("MaaSModelRef %s references ExternalModel %s but no ExternalModel/ExternalProvider was found", canonicalID(source.ref.Namespace, source.ref.Name), key)
		upstreamID := m.putUpstream(key, Upstream{
			ID:       key,
			TenantID: m.tenant,
			Endpoint: UpstreamEndpoint{},
		}, source.ref)
		return externalMapping{
			upstreamID:       upstreamID,
			clientFacingName: source.spec.ModelRef.Name,
			targetModel:      source.spec.ModelRef.Name,
			apiFormat:        "openai",
		}
	}
}

func (m *mapper) mapInferenceExternal(source *modelRefSource, external *inferenceExternalModelSource) externalMapping {
	m.reportUnknownKeys(external.ref, external.rawSpec, stringSet("modelName", "externalProviderRefs", "gatewayRefs"), "spec.")

	result := externalMapping{
		clientFacingName: external.spec.ModelName,
		externalSource:   external.ref,
		usedInference:    true,
	}
	if result.clientFacingName == "" {
		result.clientFacingName = external.ref.Name
	}
	if len(external.spec.GatewayRefs) > 0 {
		m.addUnsupported(external.ref, "spec.gatewayRefs", "the ResourceSet has no gateway attachment field", referenceValues(external.spec.GatewayRefs))
	}

	if len(external.spec.ExternalProviderRefs) == 0 {
		m.report.AddErrorf("inference ExternalModel %s has no externalProviderRefs", canonicalID(external.ref.Namespace, external.ref.Name))
		result.upstreamID = m.putUpstream(objectKey(external.ref.Namespace, external.ref.Name), Upstream{
			ID:       objectKey(external.ref.Namespace, external.ref.Name),
			TenantID: m.tenant,
			Endpoint: UpstreamEndpoint{},
		}, external.ref)
		result.targetModel = result.clientFacingName
		result.apiFormat = "openai"
		m.addMapping(external.ref, TargetRef{Kind: "upstream", ID: result.upstreamID})
		return result
	}

	selected := selectProviderRef(external.spec.ExternalProviderRefs)
	for i, ref := range external.spec.ExternalProviderRefs {
		prefix := fmt.Sprintf("spec.externalProviderRefs[%d]", i)
		m.reportUnknownKeys(external.ref, mustRawMapFromList(external.rawSpec, "externalProviderRefs", i), stringSet("ref", "targetModel", "apiFormat", "path", "config", "auth", "weight"), prefix+".")
		if i != selected {
			m.addUnsupported(external.ref, prefix, "the ResourceSet supports one upstream per model; this provider binding was not selected", providerRefValue(ref))
			continue
		}
		if ref.Path != "" {
			m.addUnsupported(external.ref, prefix+".path", "the ResourceSet upstream endpoint has no request-path field; request path rewriting is not represented", ref.Path)
		}
		if len(ref.Config) > 0 {
			m.addUnsupported(external.ref, prefix+".config", "provider/model-specific config has no ResourceSet field", nil)
		}
		if ref.Weight != nil {
			m.addUnsupported(external.ref, prefix+".weight", "weighted provider selection is not represented; one binding is emitted", *ref.Weight)
		}
		if ref.Auth != nil {
			m.reportUnknownKeys(external.ref, rawNestedMap(mustRawMapFromList(external.rawSpec, "externalProviderRefs", i), "auth"), stringSet("type", "secretRef"), prefix+".auth.")
		}
	}

	providerRef := external.spec.ExternalProviderRefs[selected]
	providerNamespace := providerRef.Ref.Namespace
	if providerNamespace == "" {
		providerNamespace = external.ref.Namespace
	}
	providerKey := objectKey(providerNamespace, providerRef.Ref.Name)
	provider := m.sources.externalProviders[providerKey]

	result.targetModel = providerRef.TargetModel
	if result.targetModel == "" {
		result.targetModel = result.clientFacingName
	}
	result.apiFormat = mapAPIFormat(providerRef.APIFormat)
	if result.apiFormat != "openai" {
		m.addUnsupported(
			external.ref,
			fmt.Sprintf("spec.externalProviderRefs[%d].apiFormat", selected),
			"the PoC consumer serves api_format=openai only; provider translation is not configured by this adapter",
			providerRef.APIFormat,
		)
	}

	upstream := Upstream{
		ID:       providerKey,
		TenantID: m.tenant,
		Endpoint: UpstreamEndpoint{},
	}
	if provider == nil {
		m.report.AddErrorf("inference ExternalModel %s references ExternalProvider %s but it was not found", canonicalID(external.ref.Namespace, external.ref.Name), providerKey)
	} else {
		m.referencedExternal[sourceIdentity(provider.ref)] = true
		m.reportUnknownKeys(provider.ref, provider.rawSpec, stringSet("provider", "endpoint", "auth", "config"), "spec.")
		upstream.Endpoint = m.endpointForProvider(provider)
		if len(provider.spec.Config) > 0 {
			m.addUnsupported(provider.ref, "spec.config", "provider-specific config has no ResourceSet field", nil)
		}
		m.reportUnknownKeys(provider.ref, rawNestedMap(provider.rawSpec, "auth"), stringSet("type", "secretRef"), "spec.auth.")
		if provider.spec.Auth.SecretRef.Name != "" {
			credentialID := m.credentialForSecret(providerNamespace, provider.spec.Auth.SecretRef.Name, provider.spec.Provider, provider.spec.Auth.Type, provider.ref, "spec.auth")
			upstream.Credential = credentialID
			result.providerCredentialID = credentialID
		}
		providerTargets := []TargetRef{{Kind: "upstream", ID: providerKey}}
		if result.providerCredentialID != "" {
			providerTargets = append(providerTargets, TargetRef{Kind: "upstream_credential", ID: result.providerCredentialID})
		}
		m.addMapping(provider.ref, providerTargets...)
	}

	result.upstreamID = m.putUpstream(providerKey, upstream, external.ref)
	externalTargets := []TargetRef{{Kind: "upstream", ID: result.upstreamID}}
	if result.providerCredentialID != "" {
		externalTargets = append(externalTargets, TargetRef{Kind: "upstream_credential", ID: result.providerCredentialID})
	}
	m.addMapping(external.ref, externalTargets...)
	if providerRef.Auth != nil {
		authNamespace := external.ref.Namespace
		authType := providerRef.Auth.Type
		providerType := ""
		if provider != nil {
			providerType = provider.spec.Provider
		}
		if providerRef.Auth.SecretRef.Name == "" {
			m.report.AddErrorf("inference ExternalModel %s provider binding auth has an empty secretRef.name", canonicalID(external.ref.Namespace, external.ref.Name))
		} else {
			result.modelCredentialID = m.credentialForSecret(authNamespace, providerRef.Auth.SecretRef.Name, providerType, authType, external.ref, fmt.Sprintf("spec.externalProviderRefs[%d].auth", selected))
		}
	}
	return result
}

func (m *mapper) mapLegacyExternal(source *modelRefSource, external *legacyExternalModelSource) externalMapping {
	m.reportUnknownKeys(external.ref, external.rawSpec, stringSet("provider", "targetModel", "endpoint", "credentialRef"), "spec.")
	m.reportUnknownKeys(external.ref, rawNestedMap(external.rawSpec, "credentialRef"), stringSet("name"), "spec.credentialRef.")

	port, tlsEnabled := m.legacyEndpointSettings(external)
	upstream := Upstream{
		ID:       objectKey(external.ref.Namespace, external.ref.Name),
		TenantID: m.tenant,
		Endpoint: UpstreamEndpoint{
			Host: external.spec.Endpoint,
			Port: port,
			TLS: &UpstreamTLS{
				Enabled:    tlsEnabled,
				ServerName: serverName(external.spec.Endpoint, tlsEnabled),
			},
		},
	}
	if external.spec.Endpoint == "" {
		m.report.AddErrorf("legacy ExternalModel %s has an empty endpoint", canonicalID(external.ref.Namespace, external.ref.Name))
	}
	credentialID := ""
	if external.spec.CredentialRef.Name != "" {
		credentialID = m.credentialForSecret(external.ref.Namespace, external.spec.CredentialRef.Name, external.spec.Provider, "apikey", external.ref, "spec.credentialRef")
		upstream.Credential = credentialID
	} else {
		m.report.AddErrorf("legacy ExternalModel %s has an empty credentialRef.name", canonicalID(external.ref.Namespace, external.ref.Name))
	}
	result := externalMapping{
		upstreamID:           m.putUpstream(upstream.ID, upstream, external.ref),
		providerCredentialID: credentialID,
		clientFacingName:     source.spec.ModelRef.Name,
		targetModel:          external.spec.TargetModel,
		apiFormat:            legacyAPIFormat(external.spec.Provider),
		externalSource:       external.ref,
	}
	targets := []TargetRef{{Kind: "upstream", ID: result.upstreamID}}
	if credentialID != "" {
		targets = append(targets, TargetRef{Kind: "upstream_credential", ID: credentialID})
	}
	m.addMapping(external.ref, targets...)
	if result.targetModel == "" {
		result.targetModel = result.clientFacingName
	}
	if result.apiFormat != "openai" {
		m.addUnsupported(external.ref, "spec.provider", "the PoC consumer serves api_format=openai only; provider translation is not configured by this adapter", external.spec.Provider)
	}
	return result
}

func (m *mapper) endpointForProvider(provider *inferenceExternalProviderSource) UpstreamEndpoint {
	port := uint16(443)
	if raw := provider.ref.Annotations["inference.opendatahub.io/port"]; raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 65535 {
			m.report.AddErrorf("ExternalProvider %s has invalid %s=%q; using 443", canonicalID(provider.ref.Namespace, provider.ref.Name), "inference.opendatahub.io/port", raw)
		} else {
			port = uint16(parsed)
		}
	}
	return UpstreamEndpoint{
		Host: provider.spec.Endpoint,
		Port: port,
		TLS: &UpstreamTLS{
			Enabled:    true,
			ServerName: serverName(provider.spec.Endpoint, true),
		},
	}
}

func (m *mapper) legacyEndpointSettings(external *legacyExternalModelSource) (uint16, bool) {
	port := uint16(443)
	tlsEnabled := true
	if raw := external.ref.Annotations["maas.opendatahub.io/port"]; raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 65535 {
			m.report.AddErrorf("legacy ExternalModel %s has invalid %s=%q; using 443", canonicalID(external.ref.Namespace, external.ref.Name), "maas.opendatahub.io/port", raw)
		} else {
			port = uint16(parsed)
		}
	}
	if raw := external.ref.Annotations["maas.opendatahub.io/tls"]; raw != "" {
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			m.report.AddErrorf("legacy ExternalModel %s has invalid %s=%q; using true", canonicalID(external.ref.Namespace, external.ref.Name), "maas.opendatahub.io/tls", raw)
		} else {
			tlsEnabled = parsed
		}
	}
	return port, tlsEnabled
}

func serverName(host string, tlsEnabled bool) string {
	if !tlsEnabled || host == "" {
		return ""
	}
	return host
}

func (m *mapper) credentialForSecret(namespace, name, providerType, authType string, source SourceRef, field string) string {
	id := canonicalID(namespace, name)
	headerName, headerPrefix := "", ""
	switch authType {
	case "", "apikey", "simple":
		headerName, headerPrefix = providerHeader(providerType)
	case "sigv4", "oauth2":
		m.addUnsupported(source, field+".type", "only header-based API-key auth can be represented by UpstreamCredential", authType)
	default:
		m.addUnsupported(source, field+".type", "unknown auth type; only an env/file credential reference is preserved", authType)
	}
	credential := UpstreamCredential{
		ID:          id,
		TenantID:    m.tenant,
		DisplayName: "MaaS credential " + id,
		Source: SecretSource{
			File: path.Join(m.options.CredentialMountDir, namespace, name, secretReferenceFileName),
		},
		HeaderName:   headerName,
		HeaderPrefix: headerPrefix,
	}
	return m.putCredential(id, credential, source)
}

func providerHeader(providerType string) (string, string) {
	switch providerType {
	case "anthropic":
		return "x-api-key", ""
	case "azure", "azure-openai":
		return "api-key", ""
	case "openai", "bedrock-openai", "aws-bedrock":
		return "Authorization", "Bearer "
	default:
		return "Authorization", "Bearer "
	}
}

func mapAPIFormat(apiFormat string) string {
	switch apiFormat {
	case "", "openai-chat", "openai":
		return "openai"
	default:
		return apiFormat
	}
}

func legacyAPIFormat(provider string) string {
	switch provider {
	case "anthropic":
		return "messages"
	case "vertex":
		return "vertex"
	default:
		return "openai"
	}
}

func selectProviderRef(refs []inferenceExternalProviderRef) int {
	for i, ref := range refs {
		if ref.Weight == nil || *ref.Weight != 0 {
			return i
		}
	}
	return 0
}

func providerRefValue(ref inferenceExternalProviderRef) map[string]any {
	value := map[string]any{
		"ref":         map[string]any{"namespace": ref.Ref.Namespace, "name": ref.Ref.Name},
		"targetModel": ref.TargetModel,
		"apiFormat":   ref.APIFormat,
	}
	if ref.Path != "" {
		value["path"] = ref.Path
	}
	if ref.Weight != nil {
		value["weight"] = *ref.Weight
	}
	return value
}

func referenceValues(refs []namespacedObjectReference) []map[string]string {
	values := make([]map[string]string, 0, len(refs))
	for _, ref := range refs {
		values = append(values, map[string]string{"namespace": ref.Namespace, "name": ref.Name})
	}
	return values
}

func (m *mapper) putUpstream(id string, upstream Upstream, source SourceRef) string {
	if existing, exists := m.upstreams[id]; exists {
		if reflect.DeepEqual(existing, upstream) {
			return id
		}
		alternate := m.alternateID(id, upstream)
		m.report.AddWarningf("upstream identity %s from %s %s/%s collides with a different endpoint; emitted as %s", id, source.Kind, source.Namespace, source.Name, alternate)
		m.upstreams[alternate] = upstream
		return alternate
	}
	m.upstreams[id] = upstream
	return id
}

func (m *mapper) putCredential(id string, credential UpstreamCredential, source SourceRef) string {
	if existing, exists := m.credentials[id]; exists {
		if reflect.DeepEqual(existing, credential) {
			return id
		}
		alternate := m.alternateCredentialID(id, credential)
		m.report.AddWarningf("credential identity %s from %s %s/%s has conflicting provider settings; emitted as %s", id, source.Kind, source.Namespace, source.Name, alternate)
		m.credentials[alternate] = credential
		return alternate
	}
	m.credentials[id] = credential
	return id
}

func (m *mapper) alternateID(base string, upstream Upstream) string {
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s-alt-%d", base, i)
		if existing, exists := m.upstreams[candidate]; !exists || reflect.DeepEqual(existing, upstream) {
			return candidate
		}
	}
}

func (m *mapper) alternateCredentialID(base string, credential UpstreamCredential) string {
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s-alt-%d", base, i)
		if existing, exists := m.credentials[candidate]; !exists || reflect.DeepEqual(existing, credential) {
			return candidate
		}
	}
}

func (m *mapper) mapLocalEndpoint(source *modelRefSource) (string, UpstreamEndpoint) {
	field := "status.endpoint"
	raw := source.spec.EndpointOverride
	if raw != "" {
		field = "spec.endpointOverride"
	} else {
		raw = source.status.Endpoint
	}
	if raw == "" && len(source.status.HTTPRouteHostnames) > 0 {
		field = "status.httpRouteHostnames[0]"
		raw = source.status.HTTPRouteHostnames[0]
	}
	if raw == "" {
		m.report.AddErrorf("MaaSModelRef %s has no endpointOverride, status.endpoint, or status.httpRouteHostnames; upstream endpoint is incomplete", canonicalID(source.ref.Namespace, source.ref.Name))
		return canonicalID(source.ref.Namespace, source.spec.ModelRef.Name), UpstreamEndpoint{}
	}
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	} else if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		m.report.AddErrorf("MaaSModelRef %s endpoint %q is invalid: %v", canonicalID(source.ref.Namespace, source.ref.Name), raw, err)
		return canonicalID(source.ref.Namespace, source.spec.ModelRef.Name), UpstreamEndpoint{}
	}
	host := parsed.Hostname()
	if host == "" {
		m.report.AddErrorf("MaaSModelRef %s endpoint %q has no host", canonicalID(source.ref.Namespace, source.ref.Name), raw)
	}
	tlsEnabled := !strings.EqualFold(parsed.Scheme, "http")
	port := uint16(443)
	if !tlsEnabled {
		port = 80
	}
	if rawPort := parsed.Port(); rawPort != "" {
		parsedPort, err := strconv.Atoi(rawPort)
		if err != nil || parsedPort < 1 || parsedPort > 65535 {
			m.report.AddErrorf("MaaSModelRef %s endpoint %q has invalid port %q", canonicalID(source.ref.Namespace, source.ref.Name), raw, rawPort)
		} else {
			port = uint16(parsedPort)
		}
	}
	if parsed.Path != "" && parsed.Path != "/" {
		m.addUnsupported(source.ref, field+".path", "the ResourceSet upstream endpoint has no path field", parsed.Path)
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		m.addUnsupported(source.ref, field+".query", "the ResourceSet upstream endpoint has no query/fragment field", nil)
	}
	return canonicalID(source.ref.Namespace, source.spec.ModelRef.Name), UpstreamEndpoint{
		Host: host,
		Port: port,
		TLS: &UpstreamTLS{
			Enabled:    tlsEnabled,
			ServerName: serverName(host, tlsEnabled),
		},
	}
}

func mustRawMapFromList(raw map[string]json.RawMessage, key string, index int) map[string]json.RawMessage {
	list := rawNestedList(raw, key)
	if index < 0 || index >= len(list) {
		return map[string]json.RawMessage{}
	}
	return mustRawMap(list[index])
}
